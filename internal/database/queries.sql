-- name: Versions :many
SELECT version FROM schema_versions ORDER BY version;

-- name: RecordVersion :exec
INSERT INTO schema_versions(version) VALUES (?);

-- name: InitAdmin :execrows
INSERT INTO accounts(username, password_hash, role)
SELECT ?, ?, 'admin' WHERE NOT EXISTS (SELECT 1 FROM accounts);

-- name: ActiveAccount :one
SELECT * FROM accounts WHERE username = ? AND disabled = 0;

-- name: SetPassword :execrows
UPDATE accounts SET password_hash = sqlc.arg(password_hash) WHERE id = sqlc.arg(id) AND password_hash = sqlc.arg(previous_hash) AND role = sqlc.arg(role) AND disabled = 0;

-- name: RevokeAll :exec
DELETE FROM sessions WHERE account_id = ?;

-- name: Revoke :exec
DELETE FROM sessions WHERE digest = ?;

-- name: AddSession :exec
INSERT INTO sessions(digest, account_id, created_at, last_seen, idle_ns, lifetime_ns) VALUES (?, ?, ?, ?, ?, ?);

-- name: TightenSessions :exec
UPDATE sessions SET idle_ns = min(idle_ns, CAST(sqlc.arg(idle_ns) AS INTEGER)), lifetime_ns = min(lifetime_ns, CAST(sqlc.arg(lifetime_ns) AS INTEGER))
WHERE idle_ns > CAST(sqlc.arg(idle_ns) AS INTEGER) OR lifetime_ns > CAST(sqlc.arg(lifetime_ns) AS INTEGER);

-- name: SessionAccount :one
SELECT accounts.* FROM accounts JOIN sessions ON accounts.id = sessions.account_id
WHERE digest = ? AND disabled = 0 AND created_at + lifetime_ns > CAST(sqlc.arg(now_ns) AS INTEGER)
AND last_seen + idle_ns > CAST(sqlc.arg(now_ns) AS INTEGER);

-- name: Touch :exec
UPDATE sessions SET last_seen = ? WHERE digest = ?;

-- name: Prune :exec
DELETE FROM sessions WHERE created_at + lifetime_ns <= CAST(sqlc.arg(now_ns) AS INTEGER)
OR last_seen + idle_ns <= CAST(sqlc.arg(now_ns) AS INTEGER);
