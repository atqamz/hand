ALTER TABLE runner ADD COLUMN through INTEGER NOT NULL DEFAULT 0;

CREATE TABLE runner_order (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    runner INTEGER NOT NULL REFERENCES runner(id),
    kind TEXT NOT NULL,
    body TEXT NOT NULL,
    created_at TEXT NOT NULL,
    answered_at TEXT NOT NULL DEFAULT '',
    answer TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX runner_order_open ON runner_order(runner, answered_at, id);
