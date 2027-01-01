-- name: GetSettings :one
SELECT * FROM settings WHERE id=1;

-- name: PutSettings :exec
INSERT OR REPLACE INTO settings (id, paused, updated_at) VALUES (1, ?, ?);
