package entryrepo

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadAmazonProducts(t *testing.T) {
	_, client := newFakeGitHub(t, map[string]string{"README.md": "readme"})
	products, err := client.ReadAmazonProducts(t.Context())
	require.NoError(t, err)
	assert.Empty(t, products, "the file does not exist")

	_, client = newFakeGitHub(t, map[string]string{AmazonFile: `[
		{"asin": "B1", "title": "本", "image_url": "https://example.com/1.jpg", "link": "https://example.com/dp/1"},
		{"asin": "B2", "title": null, "image_url": null, "link": "https://example.com/dp/2"}
	]`})
	products, err = client.ReadAmazonProducts(t.Context())
	require.NoError(t, err)
	title, image := "本", "https://example.com/1.jpg"
	assert.Equal(t, []AmazonProduct{
		{ASIN: "B1", Title: &title, ImageURL: &image, Link: "https://example.com/dp/1"},
		{ASIN: "B2", Link: "https://example.com/dp/2"},
	}, products)
}
