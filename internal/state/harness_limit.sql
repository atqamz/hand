CREATE TABLE harness_limit (
    harness TEXT NOT NULL,
    provider TEXT NOT NULL,
    line TEXT NOT NULL DEFAULT '',
    since TEXT NOT NULL,
    until TEXT NOT NULL DEFAULT '',
    stopped TEXT NOT NULL DEFAULT '',
    woken_at TEXT NOT NULL DEFAULT '',
    sup_ref TEXT NOT NULL DEFAULT '',
    sup_line TEXT NOT NULL DEFAULT '',
    sup_until TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (harness, provider)
) STRICT;
