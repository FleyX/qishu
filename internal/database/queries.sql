-- name: Versions :many
SELECT version FROM schema_versions ORDER BY version;

-- name: RecordVersion :exec
INSERT INTO schema_versions(version) VALUES (?);
