-- name: AppendEvent :exec
INSERT INTO events (
    at_ms, domain, client, action, reason, ip, direct, vless, direct_bytes, vless_bytes, elapsed_ms, tier, observe
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: DeleteOldEvents :exec
DELETE FROM events WHERE at_ms < ?;

-- name: AnonymizeEvents :exec
UPDATE events SET client = '' WHERE client != '' AND at_ms < ?;

-- name: RecentEvents :many
SELECT * FROM events ORDER BY id DESC LIMIT ?;

-- name: DomainEvents :many
SELECT * FROM events WHERE domain = ? ORDER BY id DESC LIMIT ?;

-- name: ClientEvents :many
SELECT * FROM events WHERE client = ? ORDER BY id DESC LIMIT ?;
