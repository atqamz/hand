ALTER TABLE alert ADD COLUMN event_seq INTEGER;

CREATE UNIQUE INDEX alert_event_seq ON alert(event_seq);

CREATE TABLE alert_cursor (
    only INTEGER PRIMARY KEY CHECK (only = 1),
    event_seq INTEGER NOT NULL
) STRICT;

INSERT INTO alert_cursor(only, event_seq) SELECT 1, COALESCE(MAX(seq), 0) FROM event;
