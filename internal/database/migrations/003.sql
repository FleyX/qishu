CREATE TABLE sessions (
    digest TEXT PRIMARY KEY NOT NULL,
    account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    last_seen INTEGER NOT NULL,
    idle_ns INTEGER NOT NULL,
    lifetime_ns INTEGER NOT NULL
);
CREATE INDEX sessions_account ON sessions(account_id);
