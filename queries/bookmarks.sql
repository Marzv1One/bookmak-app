-- name: CreateBookmark :one
INSERT INTO bookmarks (id, owner_id, title, url, notes)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: ListBookmarks :many
SELECT *
FROM bookmarks
WHERE owner_id = sqlc.arg('owner_id')
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg('limit')::integer OFFSET sqlc.arg('offset')::bigint;

-- name: GetBookmark :one
SELECT *
FROM bookmarks
WHERE id = sqlc.arg('id') AND owner_id = sqlc.arg('owner_id');

-- name: UpdateBookmark :one
UPDATE bookmarks
SET title = COALESCE(sqlc.narg('title')::text, title),
    url = COALESCE(sqlc.narg('url')::text, url),
    notes = COALESCE(sqlc.narg('notes')::text, notes),
    updated_at = now()
WHERE id = sqlc.arg('id') AND owner_id = sqlc.arg('owner_id')
RETURNING *;

-- name: DeleteBookmark :execrows
DELETE FROM bookmarks
WHERE id = sqlc.arg('id') AND owner_id = sqlc.arg('owner_id');
