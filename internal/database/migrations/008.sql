CREATE TABLE channels (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    kind TEXT NOT NULL CHECK(kind IN ('webhook','smtp')),
    enabled INTEGER NOT NULL DEFAULT 0 CHECK(enabled IN (0,1)),
    config TEXT NOT NULL
);
CREATE TABLE delivery_instances (
    delivery_id INTEGER PRIMARY KEY REFERENCES deliveries(id) ON DELETE CASCADE,
    instance INTEGER NOT NULL,
    trial INTEGER NOT NULL
);
