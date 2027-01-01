-- name: SearchEntries :many
SELECT entry.*, entry_image.url image_url
FROM entry
    LEFT JOIN entry_image ON (entry.path = entry_image.path)
WHERE visibility = 'public' AND entry.path NOT LIKE '%.en'
ORDER BY published_at DESC
LIMIT ? OFFSET ?;

-- name: ListEnglishEntries :many
/* The path and the date are those of the original entry */
SELECT original.path, english.title, english.body, original.published_at,
    COALESCE(english_image.url, original_image.url, '') image_url
FROM entry original
    INNER JOIN entry english ON (english.path = original.path || '.en')
    LEFT JOIN entry_image english_image ON (english_image.path = english.path)
    LEFT JOIN entry_image original_image ON (original_image.path = original.path)
WHERE original.visibility = 'public' AND english.visibility = 'public'
ORDER BY original.published_at DESC
LIMIT ? OFFSET ?;

-- name: GetEntryByPath :one
SELECT entry.*, entry_image.url image_url
FROM entry
    LEFT JOIN entry_image ON (entry.path = entry_image.path)
WHERE entry.path = ? AND visibility = 'public';

-- name: GetEntriesByPaths :many
SELECT entry.*, entry_image.url image_url
FROM entry
    LEFT JOIN entry_image ON (entry.path = entry_image.path)
WHERE entry.path IN (sqlc.slice('paths')) AND visibility = 'public';

-- name: GetEntryByTitle :one
SELECT *
FROM entry
WHERE title = ? AND visibility = 'public';

-- name: GetAsin :one
SELECT *
FROM amazon_cache
WHERE asin = ?;

-- name: GetRelatedEntries :many
/* Entries that this entry links to, and entries that link to this entry */
SELECT entry.path, entry.title
FROM entry
WHERE entry.path IN (SELECT outgoing.dst_path FROM entry_reference outgoing WHERE outgoing.src_path = sqlc.arg(path)
                     UNION
                     SELECT incoming.src_path FROM entry_reference incoming WHERE incoming.dst_path = sqlc.arg(path))
    AND entry.visibility = 'public' AND entry.path NOT LIKE '%.en'
ORDER BY entry.published_at DESC;
