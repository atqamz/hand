package state

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExplain(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run := func(path, query string, statements ...string) error {
		db, err := sql.Open("sqlite", "file:"+uriPath.Replace(path)+query)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		db.SetMaxOpenConns(1)
		for _, s := range statements {
			if _, err := db.Exec(s); err != nil {
				return err
			}
		}
		return nil
	}
	sound := filepath.Join(dir, "sound.db")
	if err := run(sound, "", `CREATE TABLE t (x BLOB UNIQUE)`); err != nil {
		t.Fatal(err)
	}
	junk := filepath.Join(dir, "junk.db")
	if err := os.WriteFile(junk, []byte(strings.Repeat("junk", 4096)), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, words string
		err         error
	}{
		{"full", "the disk that holds the database is full", run(sound, "", `PRAGMA max_page_count = 1`, `INSERT INTO t VALUES (zeroblob(100000))`)},
		{"read-only", "the database is read-only", run(sound, "?mode=ro", `INSERT INTO t VALUES (1)`)},
		{"not a database", "the database is damaged", run(junk, "", `SELECT * FROM t`)},
		{"another SQLite error", "", run(sound, "", `INSERT INTO t VALUES (1)`, `INSERT INTO t VALUES (1)`)},
		{"not SQLite", "", ErrNoFleet},
	} {
		if tc.err == nil {
			t.Fatalf("%s: no error to explain", tc.name)
		}
		got := Explain(tc.err)
		switch {
		case !errors.Is(got, tc.err):
			t.Errorf("%s: %v lost its cause %v", tc.name, got, tc.err)
		case tc.words == "" && got.Error() != tc.err.Error():
			t.Errorf("%s: %v, want it unchanged", tc.name, got)
		case !strings.Contains(got.Error(), tc.words) || !strings.Contains(got.Error(), tc.err.Error()):
			t.Errorf("%s: %v, want %q and the SQLite text", tc.name, got, tc.words)
		case tc.words != "" && got.Error() == tc.err.Error():
			t.Errorf("%s: %v, want plain words", tc.name, got)
		}
	}
}
