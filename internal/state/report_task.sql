DROP TRIGGER report_fts_insert;

DROP TRIGGER report_fts_delete;

DROP TRIGGER report_fts_update;

CREATE TABLE report_new (
    id INTEGER PRIMARY KEY,
    attempt_id INTEGER REFERENCES attempt(id),
    task_id INTEGER NOT NULL REFERENCES task(id),
    status TEXT NOT NULL CHECK (status IN ('progress', 'done', 'stuck')),
    body TEXT NOT NULL CHECK (length(body) >= 1),
    created_at TEXT NOT NULL,
    acked_at TEXT NOT NULL DEFAULT '',
    acked_by TEXT NOT NULL DEFAULT ''
) STRICT;

INSERT INTO report_new(id, attempt_id, task_id, status, body, created_at, acked_at, acked_by) SELECT id, attempt_id, task_id, status, body, created_at, acked_at, acked_by FROM report;

DROP TABLE report;

ALTER TABLE report_new RENAME TO report;

CREATE INDEX report_attempt ON report(attempt_id, id);

CREATE INDEX report_task ON report(task_id, id);

CREATE INDEX report_unacked ON report(acked_at, id);

CREATE TRIGGER report_fts_insert AFTER INSERT ON report BEGIN
    INSERT INTO report_fts(rowid, body) VALUES (new.id, new.body);
END;

CREATE TRIGGER report_fts_delete AFTER DELETE ON report BEGIN
    INSERT INTO report_fts(report_fts, rowid, body) VALUES ('delete', old.id, old.body);
END;

CREATE TRIGGER report_fts_update AFTER UPDATE OF body ON report BEGIN
    INSERT INTO report_fts(report_fts, rowid, body) VALUES ('delete', old.id, old.body);
    INSERT INTO report_fts(rowid, body) VALUES (new.id, new.body);
END;

INSERT INTO report_fts(report_fts) VALUES ('rebuild');
