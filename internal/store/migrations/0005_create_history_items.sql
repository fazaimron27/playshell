CREATE TABLE IF NOT EXISTS history_items (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    title              TEXT NOT NULL,
    url                TEXT NOT NULL,
    author             TEXT,
    local              INTEGER NOT NULL DEFAULT 0,
    played_at          TEXT NOT NULL,
    -- Resume checkpoint, folded in from playmark's seventh migration:
    -- both nullable because ffplay and live media checkpoint nothing.
    resume_position_ms INTEGER,
    duration_ms        INTEGER,
    inserted_at        TEXT NOT NULL,
    updated_at         TEXT NOT NULL
);

-- Unique on url so a rewatch upserts (bumps played_at) instead of adding
-- a duplicate row — the deliberate opposite of queue_items, which allows
-- duplicates.
CREATE UNIQUE INDEX IF NOT EXISTS history_items_url_index ON history_items (url);
CREATE INDEX IF NOT EXISTS history_items_played_at_index ON history_items (played_at);