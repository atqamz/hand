CREATE TABLE cache (
    only INTEGER PRIMARY KEY CHECK (only = 1),
    last INTEGER NOT NULL DEFAULT 0,
    report INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE cache_attempt (
    id INTEGER PRIMARY KEY,
    status TEXT NOT NULL,
    cleaned INTEGER NOT NULL
) STRICT;

CREATE TABLE outbox (
    seq INTEGER PRIMARY KEY,
    item TEXT NOT NULL
) STRICT;

CREATE TABLE order_done (
    id INTEGER PRIMARY KEY,
    created_at TEXT NOT NULL,
    answer TEXT NOT NULL
) STRICT;

CREATE TABLE start_order (
    attempt INTEGER PRIMARY KEY,
    created_at TEXT NOT NULL
) STRICT;
