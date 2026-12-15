CREATE TABLE file_roots (
    path TEXT PRIMARY KEY NOT NULL,
    revision TEXT NOT NULL,
    proof TEXT NOT NULL,
    defaults_json TEXT NOT NULL
);
