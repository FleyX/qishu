CREATE TABLE task_runs (
    timer TEXT NOT NULL,
    service TEXT NOT NULL,
    invocation TEXT NOT NULL,
    started INTEGER NOT NULL,
    ended INTEGER NOT NULL,
    result TEXT NOT NULL,
    exit_code INTEGER,
    has_logs INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(timer, service, invocation)
);
CREATE INDEX task_expiry ON task_runs(max(started, ended));
