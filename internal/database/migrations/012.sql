ALTER TABLE channels RENAME TO old_channels;
ALTER TABLE deliveries RENAME TO old_deliveries;
ALTER TABLE delivery_instances RENAME TO old_instances;
ALTER TABLE alert_details RENAME TO old_details;
DROP INDEX delivery_time;
DROP INDEX alert_queue;
CREATE TABLE channels (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    kind TEXT NOT NULL CHECK(kind IN ('webhook','smtp','wecom','dingtalk','feishu','telegram','bark')),
    enabled INTEGER NOT NULL DEFAULT 0 CHECK(enabled IN (0,1)),
    config TEXT NOT NULL
);
CREATE TABLE deliveries (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    created_at INTEGER NOT NULL,
    channel TEXT NOT NULL CHECK(channel IN ('inbox','webhook','smtp','wecom','dingtalk','feishu','telegram','bark')),
    result TEXT NOT NULL CHECK(result IN ('success','failed','suppressed')),
    reason TEXT NOT NULL CHECK(reason IN ('','timeout','rejected','unavailable'))
);
CREATE INDEX delivery_time ON deliveries(created_at);
CREATE TABLE delivery_instances (
    delivery_id INTEGER PRIMARY KEY REFERENCES deliveries(id) ON DELETE CASCADE,
    instance INTEGER NOT NULL,
    trial INTEGER NOT NULL
);
CREATE TABLE alert_details (
    delivery INTEGER PRIMARY KEY REFERENCES deliveries(id) ON DELETE CASCADE,
    summary TEXT NOT NULL,
    phase TEXT NOT NULL DEFAULT '' CHECK(phase IN ('','pending','unknown')),
    suppression TEXT NOT NULL
);
CREATE INDEX alert_queue ON alert_details(delivery) WHERE phase='pending';
INSERT INTO channels SELECT * FROM old_channels;
INSERT INTO deliveries SELECT * FROM old_deliveries;
INSERT INTO delivery_instances SELECT * FROM old_instances;
INSERT INTO alert_details SELECT * FROM old_details;
UPDATE sqlite_sequence SET seq=max(seq,coalesce((SELECT old.seq FROM sqlite_sequence old WHERE old.name='old_'||sqlite_sequence.name),0))
WHERE name IN ('channels','deliveries');
DROP TABLE old_details;
DROP TABLE old_instances;
DROP TABLE old_deliveries;
DROP TABLE old_channels;
