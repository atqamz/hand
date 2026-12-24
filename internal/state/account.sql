ALTER TABLE attempt ADD COLUMN account TEXT NOT NULL DEFAULT '';

ALTER TABLE supervisor ADD COLUMN account TEXT NOT NULL DEFAULT '';

CREATE TABLE account_default (
    project TEXT NOT NULL,
    harness TEXT NOT NULL,
    name TEXT NOT NULL,
    PRIMARY KEY (project, harness)
) STRICT;

CREATE TABLE harness_limit_account (
    harness TEXT NOT NULL,
    provider TEXT NOT NULL,
    account TEXT NOT NULL DEFAULT '',
    line TEXT NOT NULL DEFAULT '',
    since TEXT NOT NULL,
    until TEXT NOT NULL DEFAULT '',
    stopped TEXT NOT NULL DEFAULT '',
    woken_at TEXT NOT NULL DEFAULT '',
    sup_ref TEXT NOT NULL DEFAULT '',
    sup_line TEXT NOT NULL DEFAULT '',
    sup_until TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (harness, provider, account)
) STRICT;

INSERT INTO harness_limit_account(harness, provider, line, since, until, stopped, woken_at, sup_ref, sup_line, sup_until)
SELECT harness, provider, line, since, until, stopped, woken_at, sup_ref, sup_line, sup_until FROM harness_limit;

DROP TABLE harness_limit;

ALTER TABLE harness_limit_account RENAME TO harness_limit;
