-- name: GetAPIKey :one
SELECT hash, created_at_ms FROM api_key WHERE id = 1;

-- name: SaveAPIKey :exec
INSERT INTO api_key (id, hash, created_at_ms) VALUES (1, ?, ?)
ON CONFLICT (id) DO UPDATE SET
    hash          = excluded.hash,
    created_at_ms = excluded.created_at_ms;

-- name: DeleteAPIKey :exec
DELETE FROM api_key;
