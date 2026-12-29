-- name: InsertAmazonProductDetail :execrows
INSERT INTO amazon_cache (asin, title, image_medium_url, link) VALUES (?, ?, ?, ?);

-- name: GetAmazonImageUrlByAsin :one
SELECT image_medium_url
FROM amazon_cache
WHERE asin = ?;

-- name: ListCachedAsins :many
SELECT asin
FROM amazon_cache;

-- name: ListPublicEntryBodiesWithAsin :many
SELECT body
FROM entry
WHERE visibility = 'public'
    AND body LIKE '%[asin:%';
