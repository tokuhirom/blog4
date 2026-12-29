package entryrepo_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/db/admin/admindb"
	"github.com/tokuhirom/blog4/internal/entryrepo"
	"github.com/tokuhirom/blog4/internal/testutil"
)

func TestPushAllKeepsAmazonProducts(t *testing.T) {
	db := testutil.NewDB(t)
	queries := admindb.New(db)
	fake, client := entryrepo.NewFakeGitHub(t, map[string]string{"README.md": "readme", "entries/old.md": "old"})

	products, err := client.ReadAmazonProducts(t.Context())
	require.NoError(t, err)
	assert.Empty(t, products, "the file does not exist yet")

	_, err = db.Exec(`INSERT INTO amazon_cache (asin, title, image_medium_url, link) VALUES
		('B000000001', '本 <1> & "2"', 'https://example.com/1.jpg', 'https://example.com/dp/1?a=b&c=d'),
		('B000000002', NULL, NULL, 'https://example.com/dp/2')`)
	require.NoError(t, err)
	_, _, err = client.PushAll(t.Context(), queries, false)
	require.Error(t, err, "products alone must not delete all entries")
	assert.Contains(t, fake.Files(), "entries/old.md")

	testutil.InsertEntry(t, db, testutil.Entry{Path: "a", Title: "A", Body: "a"})
	result, _, err := client.PushAll(t.Context(), queries, false)
	require.NoError(t, err)
	assert.Equal(t, 2, result.Written)
	assert.Equal(t, 1, result.Deleted)
	assert.Equal(t, 2, result.AmazonProducts)
	assert.Contains(t, fake.Files(), "README.md")

	products, err = client.ReadAmazonProducts(t.Context())
	require.NoError(t, err)
	title, image := `本 <1> & "2"`, "https://example.com/1.jpg"
	assert.Equal(t, []entryrepo.AmazonProduct{
		{ASIN: "B000000001", Title: &title, ImageURL: &image, Link: "https://example.com/dp/1?a=b&c=d"},
		{ASIN: "B000000002", Link: "https://example.com/dp/2"},
	}, products)
	blobs, err := client.ListEntries(t.Context(), result.Commit)
	require.NoError(t, err)
	assert.Len(t, blobs, 1, "the products are not an entry")

	result, _, err = client.PushAll(t.Context(), queries, false)
	require.NoError(t, err)
	assert.Zero(t, result.Written+result.Deleted)
}
