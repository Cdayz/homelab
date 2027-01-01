-- name: ListDomains :many
SELECT * FROM domains;

-- name: PutDomain :exec
INSERT OR REPLACE INTO domains (
    name, tier, rule_expires, last_probe, no_evidence_runs, probe_block_till, evidence, clean_direct
) VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: DeleteDomain :exec
DELETE FROM domains WHERE name = ?;
