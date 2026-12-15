CREATE TABLE dashboard_layouts (
    account_id INTEGER PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    layout TEXT NOT NULL
);
