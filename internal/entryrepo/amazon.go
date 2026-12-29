package entryrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// AmazonFile は、記事の [asin:...] に表示する商品情報。Amazon の API が使えなければ取得し直せないので、
// 記事と一緒に残す。
const AmazonFile = "amazon_products.json"

// AmazonProduct は AmazonFile に入る 1 商品
type AmazonProduct struct {
	ASIN     string  `json:"asin"`
	Title    *string `json:"title"`
	ImageURL *string `json:"image_url"`
	Link     string  `json:"link"`
}

// ReadAmazonProducts はリポジトリにある商品情報を読む。ファイルがなければ空を返す。
func (c *Client) ReadAmazonProducts(ctx context.Context) ([]AmazonProduct, error) {
	resp, err := c.request(ctx, http.MethodGet, "/contents/"+AmazonFile+"?ref="+url.QueryEscape(c.branch), "application/vnd.github.raw+json", nil)
	var status *statusError
	if errors.As(err, &status) && status.code == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get %s: %w", AmazonFile, err)
	}
	defer func() { _ = resp.Body.Close() }()
	var products []AmazonProduct
	if err := json.NewDecoder(resp.Body).Decode(&products); err != nil {
		return nil, fmt.Errorf("failed to decode %s: %w", AmazonFile, err)
	}
	return products, nil
}
