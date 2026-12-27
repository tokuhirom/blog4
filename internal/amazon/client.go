package amazon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

const (
	// MaxItemsPerRequest is the number of ASINs GetItems accepts at once.
	MaxItemsPerRequest = 10

	defaultAPIBaseURL = "https://creatorsapi.amazon"
	tokenScope        = "creatorsapi::default"
	maxResponseBytes  = 4 << 20
)

// tokenURLs maps the credential version to its token endpoint.
// https://affiliate.amazon.co.jp/creatorsapi/docs/en-us/get-started/using-curl
var tokenURLs = map[string]string{
	"3.1": "https://api.amazon.com/auth/o2/token",
	"3.2": "https://api.amazon.co.uk/auth/o2/token",
	"3.3": "https://api.amazon.co.jp/auth/o2/token",
}

// Product is the product information shown on the blog.
type Product struct {
	ASIN           string
	Title          string
	ImageMediumURL string
	Link           string
}

// Client is a client for the Amazon Creators API, the successor of PA-API 5.
// It is not safe for concurrent use.
type Client struct {
	credentialID     string
	credentialSecret string
	tokenURL         string
	apiBaseURL       string
	httpClient       *http.Client

	token          string
	tokenExpiresAt time.Time
}

// NewClient creates a Client. version is the credential version that Associates
// Central shows next to the credential ID (3.3 for accounts in Japan).
func NewClient(credentialID, credentialSecret, version string) (*Client, error) {
	if credentialID == "" || credentialSecret == "" {
		return nil, errors.New("the Creators API credential ID and secret are required")
	}
	tokenURL, ok := tokenURLs[strings.TrimPrefix(version, "v")]
	if !ok {
		return nil, fmt.Errorf("unsupported Creators API credential version: %q", version)
	}
	return &Client{
		credentialID:     credentialID,
		credentialSecret: credentialSecret,
		tokenURL:         tokenURL,
		apiBaseURL:       defaultAPIBaseURL,
		httpClient:       &http.Client{Timeout: 30 * time.Second},
	}, nil
}

type getItemsRequest struct {
	ItemIDs     []string `json:"itemIds"`
	ItemIDType  string   `json:"itemIdType"`
	Marketplace string   `json:"marketplace"`
	PartnerTag  string   `json:"partnerTag"`
	Resources   []string `json:"resources"`
}

type itemsContainer struct {
	Items []struct {
		ASIN          string `json:"asin"`
		DetailPageURL string `json:"detailPageURL"`
		Images        struct {
			Primary struct {
				Medium struct {
					URL string `json:"url"`
				} `json:"medium"`
			} `json:"primary"`
		} `json:"images"`
		ItemInfo struct {
			Title struct {
				DisplayValue string `json:"displayValue"`
			} `json:"title"`
		} `json:"itemInfo"`
	} `json:"items"`
}

// The official documents disagree on the name of the container: the GetItems
// reference says itemResults, the cURL guide says itemsResult. Accept both.
type getItemsResponse struct {
	ItemsResult *itemsContainer `json:"itemsResult"`
	ItemResults *itemsContainer `json:"itemResults"`
	Errors      []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
}

// GetItems fetches the products. ASINs that Amazon does not return, such as
// discontinued ones, are missing from the result without an error.
func (c *Client) GetItems(ctx context.Context, asins []string) ([]Product, error) {
	if len(asins) == 0 {
		return nil, nil
	}
	if len(asins) > MaxItemsPerRequest {
		return nil, fmt.Errorf("too many ASINs: got %d, maximum is %d", len(asins), MaxItemsPerRequest)
	}

	token, err := c.accessToken(ctx)
	if err != nil {
		return nil, err
	}

	status, body, err := c.postJSON(ctx, c.apiBaseURL+"/catalog/v1/getItems", getItemsRequest{
		ItemIDs:     asins,
		ItemIDType:  "ASIN",
		Marketplace: marketplace,
		PartnerTag:  PartnerTag,
		Resources:   []string{"images.primary.medium", "itemInfo.title"},
	}, map[string]string{
		"Authorization": "Bearer " + token,
		"x-marketplace": marketplace,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to call GetItems: %w", err)
	}
	switch {
	case status == http.StatusNotFound && bytes.Contains(body, []byte("ResourceNotFoundException")):
		// None of the ASINs is available.
		return nil, nil
	case status == http.StatusUnauthorized:
		c.token = ""
		fallthrough
	case status != http.StatusOK:
		return nil, fmt.Errorf("GetItems returned status %d: %.500s", status, body)
	}

	var res getItemsResponse
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("failed to decode GetItems response: %w", err)
	}
	for _, e := range res.Errors {
		slog.Warn("GetItems returned a partial error", slog.String("code", e.Code), slog.String("message", e.Message))
	}
	container := res.ItemsResult
	if container == nil {
		container = res.ItemResults
	}
	if container == nil {
		if len(res.Errors) > 0 {
			return nil, nil
		}
		return nil, errors.New("GetItems response has no items container")
	}

	var products []Product
	for _, item := range container.Items {
		products = append(products, Product{
			ASIN:           item.ASIN,
			Title:          item.ItemInfo.Title.DisplayValue,
			ImageMediumURL: item.Images.Primary.Medium.URL,
			Link:           item.DetailPageURL,
		})
	}
	return products, nil
}

func (c *Client) accessToken(ctx context.Context) (string, error) {
	if c.token != "" && time.Now().Before(c.tokenExpiresAt) {
		return c.token, nil
	}

	status, body, err := c.postJSON(ctx, c.tokenURL, map[string]string{
		"grant_type":    "client_credentials",
		"client_id":     c.credentialID,
		"client_secret": c.credentialSecret,
		"scope":         tokenScope,
	}, nil)
	if err != nil {
		return "", fmt.Errorf("failed to request an access token: %w", err)
	}

	var res struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
	}
	decodeErr := json.Unmarshal(body, &res)
	// Do not put the body in errors: it may carry a token.
	if status != http.StatusOK {
		return "", fmt.Errorf("token endpoint returned status %d (%s)", status, res.Error)
	}
	if decodeErr != nil {
		return "", fmt.Errorf("failed to decode token response: %w", decodeErr)
	}
	if res.AccessToken == "" {
		return "", errors.New("token response has no access token")
	}

	c.token = res.AccessToken
	c.tokenExpiresAt = time.Now().Add(time.Duration(res.ExpiresIn)*time.Second - time.Minute)
	return c.token, nil
}

func (c *Client) postJSON(ctx context.Context, url string, payload any, headers map[string]string) (int, []byte, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, body, nil
}
