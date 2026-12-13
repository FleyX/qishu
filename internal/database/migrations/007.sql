CREATE TABLE notifications (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    created_at INTEGER NOT NULL,
    content TEXT NOT NULL,
    audience TEXT NOT NULL CHECK(audience IN ('admin','all'))
);
CREATE INDEX notification_time ON notifications(created_at);
CREATE TABLE notification_receipts (
    account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    notification_id INTEGER NOT NULL REFERENCES notifications(id) ON DELETE CASCADE,
    seen INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(account_id, notification_id)
);
CREATE INDEX receipt_notification ON notification_receipts(notification_id);
CREATE TABLE deliveries (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    created_at INTEGER NOT NULL,
    channel TEXT NOT NULL CHECK(channel IN ('inbox','webhook','smtp')),
    result TEXT NOT NULL CHECK(result IN ('success','failed','suppressed')),
    reason TEXT NOT NULL CHECK(reason IN ('','timeout','rejected','unavailable'))
);
CREATE INDEX delivery_time ON deliveries(created_at);
