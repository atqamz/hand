CREATE TABLE secret (
    name TEXT PRIMARY KEY,
    note TEXT NOT NULL DEFAULT '',
    permission TEXT NOT NULL DEFAULT 'ask' CHECK (permission IN ('ask', 'always', 'never')),
    value BLOB,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
) STRICT;

CREATE TABLE secret_use (
    id INTEGER PRIMARY KEY,
    kind TEXT NOT NULL DEFAULT 'run' CHECK (kind IN ('run', 'ask', 'server')),
    task_id INTEGER REFERENCES task(id),
    attempt_id INTEGER REFERENCES attempt(id),
    decision_id INTEGER REFERENCES decision(id),
    who TEXT NOT NULL,
    secrets TEXT NOT NULL DEFAULT '[]',
    command TEXT NOT NULL DEFAULT '[]',
    folder TEXT NOT NULL DEFAULT '',
    search_path TEXT NOT NULL DEFAULT '',
    checked TEXT NOT NULL DEFAULT '',
    purpose TEXT NOT NULL DEFAULT '',
    place TEXT NOT NULL DEFAULT '',
    answer TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL CHECK (state IN ('waiting', 'refused', 'running', 'changed', 'finished', 'cancelled', 'unknown')),
    reason TEXT NOT NULL DEFAULT '',
    exit_code INTEGER,
    output BLOB,
    asked_at TEXT NOT NULL,
    answered_at TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL DEFAULT '',
    ended_at TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX secret_use_task ON secret_use(task_id);
