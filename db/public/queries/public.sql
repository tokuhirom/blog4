-- name: SearchEntries :many
SELECT entry.*, entry_image.url image_url
FROM entry
    LEFT JOIN entry_image ON (entry.path = entry_image.path)
WHERE visibility = 'public' AND entry.path NOT LIKE '%.en'
ORDER BY published_at DESC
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

-- name: GetRelatedEntries1 :many
/* Entries that this entry links to */
SELECT dst_entry.*
FROM entry dst_entry
         INNER JOIN entry_link ON (dst_entry.title = entry_link.dst_title)
WHERE entry_link.src_path = ? AND dst_entry.visibility = 'public' AND dst_entry.path NOT LIKE '%.en';

-- name: GetRelatedEntries2 :many
/* Entries that link to this entry */
SELECT src_entry.*
FROM entry src_entry
         INNER JOIN entry_link ON (src_entry.path = entry_link.src_path)
WHERE entry_link.dst_title = ? AND src_entry.visibility = 'public' AND src_entry.path NOT LIKE '%.en';

-- name: GetRelatedEntries3 :many
/* Entries linked from the entries that link to this entry */
SELECT dst_entry.*
FROM entry dst_entry
         INNER JOIN entry_link ON (dst_entry.title = entry_link.dst_title)
WHERE entry_link.src_path IN (SELECT src_entry.title
                              FROM entry src_entry
                                       INNER JOIN entry_link ON (src_entry.title = entry_link.src_path)
                              WHERE entry_link.dst_title = ?)
    AND dst_entry.visibility = 'public' AND dst_entry.path NOT LIKE '%.en';
