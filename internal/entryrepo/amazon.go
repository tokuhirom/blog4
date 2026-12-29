package entryrepo

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/tokuhirom/blog4/db/admin/admindb"
)

// amazonFile は、記事の [asin:...] に表示する商品情報。Amazon の API が使えなければ取得し直せないので、
// 記事と一緒に残す。
const amazonFile = "amazon_products.json"

// AmazonProduct は amazonFile に入る 1 商品
type AmazonProduct struct {
	ASIN     string  `json:"asin"`
	Title    *string `json:"title"`
	ImageURL *string `json:"image_url"`
	Link     string  `json:"link"`
}

// loadAmazonFile は DB の amazon_cache をファイルの内容にし、商品の件数と一緒に返す
func loadAmazonFile(ctx context.Context, queries *admindb.Queries) ([]byte, int, error) {
	rows, err := queries.ListAmazonCache(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list Amazon products: %w", err)
	}
	products := make([]AmazonProduct, 0, len(rows))
	for _, row := range rows {
		products = append(products, AmazonProduct{
			ASIN:     row.Asin,
			Title:    stringPointer(row.Title),
			ImageURL: stringPointer(row.ImageMediumUrl),
			Link:     row.Link,
		})
	}
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(products); err != nil {
		return nil, 0, fmt.Errorf("failed to encode Amazon products: %w", err)
	}
	return buf.Bytes(), len(products), nil
}

func stringPointer(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	return &s.String
}

// ReadAmazonProducts は PushAll が保存した商品情報を読む。ファイルがなければ空を返す。
func (c *Client) ReadAmazonProducts(ctx context.Context) ([]AmazonProduct, error) {
	resp, err := c.request(ctx, http.MethodGet, "/contents/"+amazonFile+"?ref="+url.QueryEscape(c.branch), "application/vnd.github.raw+json", nil)
	var status *statusError
	if errors.As(err, &status) && status.code == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get %s: %w", amazonFile, err)
	}
	defer func() { _ = resp.Body.Close() }()
	var products []AmazonProduct
	if err := json.NewDecoder(resp.Body).Decode(&products); err != nil {
		return nil, fmt.Errorf("failed to decode %s: %w", amazonFile, err)
	}
	return products, nil
}
