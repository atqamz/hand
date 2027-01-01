CREATE TABLE report_file (
    id INTEGER PRIMARY KEY,
    report_id INTEGER NOT NULL REFERENCES report(id),
    source TEXT NOT NULL,
    place TEXT NOT NULL,
    size INTEGER NOT NULL CHECK (size >= 0),
    sha256 TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('waiting', 'arrived', 'left_out')),
    why TEXT NOT NULL
) STRICT;

CREATE INDEX report_file_report ON report_file(report_id);
