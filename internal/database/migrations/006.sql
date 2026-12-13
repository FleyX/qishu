CREATE TABLE history_policy (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    retention_days INTEGER NOT NULL CHECK (retention_days BETWEEN 1 AND 365),
    disabled INTEGER NOT NULL CHECK (disabled IN (0, 1))
);
