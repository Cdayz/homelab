CREATE TABLE settings (
    id INTEGER PRIMARY KEY CHECK(id = 1),
    paused BOOLEAN NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE domains (
    name TEXT PRIMARY KEY NOT NULL,
    tier INTEGER NOT NULL,
    rule_expires TEXT NOT NULL,
    last_probe TEXT NOT NULL,
    no_evidence_runs INTEGER NOT NULL,
    probe_block_till TEXT NOT NULL,
    evidence TEXT NOT NULL CHECK(json_valid(evidence)),
    clean_direct TEXT NOT NULL CHECK(json_valid(clean_direct))
);

-- Kept independently of domains so expiry and forget remain explainable.
CREATE TABLE events (
    id INTEGER PRIMARY KEY,
    at_ms INTEGER NOT NULL,
    domain TEXT NOT NULL,
    client TEXT NOT NULL,
    action TEXT NOT NULL,
    reason TEXT NOT NULL,
    ip TEXT NOT NULL,
    direct TEXT NOT NULL,
    vless TEXT NOT NULL,
    direct_bytes INTEGER NOT NULL,
    vless_bytes INTEGER NOT NULL,
    elapsed_ms INTEGER NOT NULL,
    tier INTEGER NOT NULL,
    observe BOOLEAN NOT NULL
);
CREATE INDEX events_domain ON events(domain, id DESC);
CREATE INDEX events_client ON events(client, id DESC);
CREATE INDEX events_time ON events(at_ms);
