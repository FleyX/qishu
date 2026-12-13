CREATE TABLE app_links (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL,
    icon TEXT NOT NULL,
    description TEXT NOT NULL,
    group_name TEXT NOT NULL,
    position INTEGER NOT NULL,
    internal TEXT NOT NULL,
    external TEXT NOT NULL
);
CREATE TABLE favorites (
    account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    link_id TEXT NOT NULL REFERENCES app_links(id) ON DELETE CASCADE,
    PRIMARY KEY(account_id, link_id)
);
CREATE TABLE access_modes (
    account_id INTEGER PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    mode TEXT NOT NULL CHECK(mode IN ('internal', 'external'))
);
