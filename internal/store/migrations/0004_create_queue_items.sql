CREATE TABLE IF NOT EXISTS queue_items (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    title       TEXT NOT NULL,
    url         TEXT NOT NULL,
    author      TEXT,
    local       INTEGER NOT NULL DEFAULT 0,
    position    INTEGER NOT NULL,
    inserted_at TEXT NOT NULL,
    updated_at  TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS queue_items_position_index ON queue_items (position);