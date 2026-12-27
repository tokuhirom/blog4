package amazon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, tokenRequests *int, getItems http.HandlerFunc) *Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		*tokenRequests++
		var body map[string]string
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, map[string]string{
			"grant_type":    "client_credentials",
			"client_id":     "id",
			"client_secret": "secret",
			"scope":         "creatorsapi::default",
		}, body)
		_, _ = w.Write([]byte(`{"access_token":"tok","token_type":"bearer","expires_in":3600}`))
	})
	mux.HandleFunc("POST /catalog/v1/getItems", getItems)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	c, err := NewClient("id", "secret", "3.3")
	require.NoError(t, err)
	c.tokenURL = server.URL + "/token"
	c.apiBaseURL = server.URL
	return c
}

func TestNewClient(t *testing.T) {
	c, err := NewClient("id", "secret", "3.3")
	require.NoError(t, err)
	assert.Equal(t, "https://api.amazon.co.jp/auth/o2/token", c.tokenURL)

	_, err = NewClient("id", "secret", "2.3")
	assert.ErrorContains(t, err, "unsupported")
	_, err = NewClient("", "", "3.3")
	assert.Error(t, err)
}

func TestClient_GetItems(t *testing.T) {
	// The documents show both names of the container.
	for _, container := range []string{"itemsResult", "itemResults"} {
		t.Run(container, func(t *testing.T) {
			tokenRequests := 0
			c := newTestClient(t, &tokenRequests, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
				assert.Equal(t, "www.amazon.co.jp", r.Header.Get("x-marketplace"))
				var req getItemsRequest
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				assert.Equal(t, []string{"B01M2BOZDL", "B000000000"}, req.ItemIDs)
				assert.Equal(t, "tokuhirom-22", req.PartnerTag)
				_, _ = w.Write([]byte(`{
					"errors": [{"code": "ItemNotAccessible", "message": "B000000000 is not accessible"}],
					"` + container + `": {"items": [{
						"asin": "B01M2BOZDL",
						"detailPageURL": "https://www.amazon.co.jp/dp/B01M2BOZDL?tag=tokuhirom-22",
						"images": {"primary": {"medium": {"url": "https://m.media-amazon.com/a.jpg", "height": 160, "width": 160}}},
						"itemInfo": {"title": {"displayValue": "フォーク", "label": "Title"}}
					}]}
				}`))
			})

			for range 2 {
				products, err := c.GetItems(context.Background(), []string{"B01M2BOZDL", "B000000000"})
				require.NoError(t, err)
				assert.Equal(t, []Product{{
					ASIN:           "B01M2BOZDL",
					Title:          "フォーク",
					ImageMediumURL: "https://m.media-amazon.com/a.jpg",
					Link:           "https://www.amazon.co.jp/dp/B01M2BOZDL?tag=tokuhirom-22",
				}}, products)
			}
			assert.Equal(t, 1, tokenRequests, "the token must be reused")
		})
	}
}

func TestClient_GetItems_Errors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"no item is available", 404, `{"__type":"com.amazon.creators#ResourceNotFoundException"}`, ""},
		{"wrong endpoint", 404, `not found`, "status 404"},
		{"throttled", 429, `{"message":"slow down"}`, "status 429"},
		{"unexpected body", 200, `{}`, "no items container"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tokenRequests := 0
			c := newTestClient(t, &tokenRequests, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			products, err := c.GetItems(context.Background(), []string{"B000000000"})
			assert.Empty(t, products)
			if tt.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, tt.wantErr)
			}
		})
	}
}

func TestClient_GetItems_RenewsRejectedToken(t *testing.T) {
	tokenRequests := 0
	c := newTestClient(t, &tokenRequests, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	for range 2 {
		_, err := c.GetItems(context.Background(), []string{"B000000000"})
		assert.ErrorContains(t, err, "status 401")
	}
	assert.Equal(t, 2, tokenRequests)
}
