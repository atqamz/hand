ALTER TABLE device ADD COLUMN kind TEXT NOT NULL DEFAULT 'companion' CHECK (kind IN ('companion', 'runner'));

CREATE TABLE runner (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 40),
    device INTEGER NOT NULL UNIQUE REFERENCES device(id),
    last_seen TEXT NOT NULL DEFAULT '',
    version TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL DEFAULT 'paired' CHECK (state IN ('paired', 'connected', 'unreachable'))
) STRICT;

ALTER TABLE attempt ADD COLUMN runner_id INTEGER NOT NULL DEFAULT 0;
