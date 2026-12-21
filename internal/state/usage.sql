CREATE TABLE usage (
    kind TEXT NOT NULL CHECK (kind IN ('attempt', 'supervisor')),
    id INTEGER NOT NULL,
    task_id INTEGER NOT NULL DEFAULT 0,
    model TEXT NOT NULL DEFAULT '',
    ended_at TEXT NOT NULL DEFAULT '',
    input INTEGER NOT NULL DEFAULT 0,
    cache_write INTEGER NOT NULL DEFAULT 0,
    cache_read INTEGER NOT NULL DEFAULT 0,
    output INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (kind, id)
) STRICT;
