CREATE TABLE alert_policy (
    id INTEGER PRIMARY KEY CHECK(id=1),
    policy TEXT NOT NULL
);
CREATE TABLE alert_runs (
    timer TEXT NOT NULL,
    service TEXT NOT NULL,
    invocation TEXT NOT NULL,
    PRIMARY KEY(timer,service,invocation),
    FOREIGN KEY(timer,service,invocation) REFERENCES task_runs(timer,service,invocation) ON DELETE CASCADE
);
CREATE TABLE alert_details (
    delivery INTEGER PRIMARY KEY REFERENCES deliveries(id) ON DELETE CASCADE,
    summary TEXT NOT NULL,
    phase TEXT NOT NULL DEFAULT '' CHECK(phase IN ('','pending','unknown')),
    suppression TEXT NOT NULL
);
CREATE UNIQUE INDEX alert_execution ON alert_runs(service,invocation);
CREATE INDEX alert_queue ON alert_details(delivery) WHERE phase='pending';
