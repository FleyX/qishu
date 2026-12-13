CREATE TABLE sampling_policy (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    active_seconds INTEGER NOT NULL CHECK (active_seconds BETWEEN 5 AND 30),
    idle_seconds INTEGER NOT NULL CHECK (idle_seconds BETWEEN 60 AND 600)
);
