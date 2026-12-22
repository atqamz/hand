package state

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func init() { useTemplate = false }

func dumpDatabase(t *testing.T, s *Store) []string {
	t.Helper()
	read := func(query string) []string {
		rows, err := s.db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for rows.Next() {
			values, into := make([]any, len(cols)), make([]any, len(cols))
			for i := range values {
				into[i] = &values[i]
			}
			if err := rows.Scan(into...); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%#v", values))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	dump := slices.Concat(read(`PRAGMA user_version`), read(`PRAGMA application_id`), read(`PRAGMA journal_mode`), read(`SELECT type, name, tbl_name, sql FROM sqlite_schema ORDER BY rowid`))
	rows, err := s.db.Query(`SELECT name FROM sqlite_schema WHERE type = 'table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range tables {
		for _, row := range read(`SELECT * FROM "` + name + `"`) {
			dump = append(dump, name+" "+row)
		}
	}
	return dump
}

func TestTemplateCopyIsACreatedDatabase(t *testing.T) {
	created, _ := openTest(t)
	path := filepath.Join(t.TempDir(), "hand.db")
	copyTemplate(path)
	copied, err := OpenRead(path)
	if err != nil {
		t.Fatal(err)
	}
	defer copied.Close()
	want, got := dumpDatabase(t, created), dumpDatabase(t, copied)
	for i := range max(len(want), len(got)) {
		if i >= len(want) || i >= len(got) || want[i] != got[i] {
			t.Fatalf("the copy differs from line %d:\ncreated: %q\ncopied:  %q", i, want[i:min(i+1, len(want))], got[i:min(i+1, len(got))])
		}
	}
	wantInfo, err := os.Stat(filepath.Join(created.home, "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != wantInfo.Mode() {
		t.Fatalf("copy mode = %v, want %v", info.Mode(), wantInfo.Mode())
	}

	for _, suffix := range []string{"-wal", "-journal"} {
		path := filepath.Join(t.TempDir(), "hand.db")
		if err := os.WriteFile(path+suffix, []byte("left over"), 0o644); err != nil {
			t.Fatal(err)
		}
		copyTemplate(path)
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("a copy was made beside a leftover %s: %v", suffix, err)
		}
	}
}
