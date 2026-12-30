package state

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestAForeignNewerDatabaseIsRefusedUntouched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hand.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf(`CREATE TABLE legacy (x INTEGER); PRAGMA user_version = %d`, SchemaVersion+1)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, clock); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), fmt.Sprintf("schema %d", SchemaVersion+1)) {
		t.Fatalf("open = %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the refused database changed: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("open left %d entries beside the database", len(entries))
	}
}

func TestAScreenIsTrimmedToItsEndAndMadeSafe(t *testing.T) {
	long := strings.Repeat("é", 3000) + "\x1b[31mend\x1b]0;title\x07 of\tscreen\u202e\u200b\x00\n"
	got := screenTail(long)
	if len(got) > screenMax || !utf8.ValidString(got) || !strings.HasSuffix(got, "end of screen") || strings.ContainsAny(got, "\x1b\x00\x07\r\u202e\u200b") {
		t.Fatalf("tail = %q", got)
	}
	if got := screenTail("\x1b[2J \n\t\x00"); got != "" {
		t.Fatalf("blank screen kept as %q", got)
	}
	if got := screenTail("a\r\nb\xffc"); got != "a\nbc" {
		t.Fatalf("tail = %q", got)
	}
}

func TestADatabaseOlderThanTheMinimumIsRefusedUntouched(t *testing.T) {
	for _, version := range []int{1, MinSchemaVersion - 1} {
		dir := t.TempDir()
		path := filepath.Join(dir, "hand.db")
		db, err := sql.Open("sqlite", "file:"+path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(schema + fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Open(path, clock)
		want := fmt.Sprintf("schema %d, older than this hand reads (%d to %d); hand 0.16.0 is the last release that migrates it", version, MinSchemaVersion, SchemaVersion)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Fatalf("version %d: open = %v", version, err)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("version %d: the refused database changed: %v", version, err)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 1 {
			t.Fatalf("version %d: open left %d entries beside the database", version, len(entries))
		}
	}
}

func TestMigrateRefusesAnOlderSchemaAndRollsBack(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, MinSchemaVersion-1)); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := migrateTx(tx, "", ""); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "last release that migrates it") {
		t.Fatalf("migrateTx = %v", err)
	}
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM sqlite_master`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the refusal created %d objects, %v", n, err)
	}
}

func TestAVersion28HomeKeepsItsRowsAndMigratesToTheCurrentSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hand.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		schema,
		fmt.Sprintf(`PRAGMA user_version = %d`, MinSchemaVersion),
		`INSERT INTO fleet(only, id, name) VALUES (1, 'f0123456789ab', 'old')`,
		`INSERT INTO project(name, repo, created_at) VALUES ('hand', '/r', 'x')`,
		`INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (1, 'hand', 'One', '', 'active', 'x', 'x')`,
		`INSERT INTO attempt(id, task_id, harness, model, effort, argv, worktree, branch, status, created_at) VALUES (1, 1, 'claude', 'sonnet', 'low', '[]', '/w', 'b', 'exited', 'x')`,
		`INSERT INTO decision(id, task_id, question, status, created_at) VALUES (1, 1, 'Keep it?', 'open', 'x')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var v, indexes int
	var kept string
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != SchemaVersion {
		t.Fatalf("user_version = %d, %v", v, err)
	}
	if err := s.db.QueryRow(`SELECT kept FROM attempt WHERE id = 1`).Scan(&kept); err != nil || kept != "" {
		t.Fatalf("kept after the migration = %q, %v", kept, err)
	}
	var home string
	if err := s.db.QueryRow(`SELECT home FROM fleet`).Scan(&home); err != nil || home != "" {
		t.Fatalf("home after the migration = %q, %v", home, err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'event_kind_task'`).Scan(&indexes); err != nil || indexes != 1 {
		t.Fatalf("event_kind_task indexes = %d, %v", indexes, err)
	}
	for _, col := range []string{"approve", "access"} {
		if err := s.db.QueryRow(`SELECT count(*) FROM pragma_table_info('attempt') WHERE name = ?`, col).Scan(&indexes); err != nil || indexes != 0 {
			t.Fatalf("attempt.%s columns after the migration = %d, %v", col, indexes, err)
		}
	}
	if ps, err := s.Projects(context.Background()); err != nil || len(ps) != 1 || ps[0].Name != "hand" {
		t.Fatalf("projects after the migration = %+v, %v", ps, err)
	}
	if d, err := s.Decision(context.Background(), 1); err != nil || d.Question != "Keep it?" || d.PR != (PRApproval{}) {
		t.Fatalf("decision after the migration = %+v, %v", d, err)
	}
	if _, err := s.Answer(context.Background(), 1, "yes", "operator"); err != nil {
		t.Fatalf("answer after the migration: %v", err)
	}
}

func TestAPendingWriteAheadLogHidesTheHeaderVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hand.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 13`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if v, ok := headerVersion(path); !ok || v != 13 {
		t.Fatalf("headerVersion = %d, %v", v, ok)
	}
	if err := os.WriteFile(path+"-wal", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := headerVersion(path); ok {
		t.Fatal("a pending write-ahead log left the stale header trusted")
	}
}

func TestOpenReadsTheSchemaOfADatabaseWhoseNewestCommitIsStillInTheLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hand.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA user_version = 13; PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schema + fmt.Sprintf(`PRAGMA user_version = %d`, MinSchemaVersion)); err != nil {
		t.Fatal(err)
	}
	if _, ok := headerVersion(path); ok {
		t.Fatal("the committed schema is not in the log")
	}
	s, err := Open(path, clock)
	if err != nil {
		t.Fatalf("open refused a healthy database: %v", err)
	}
	defer s.Close()
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != SchemaVersion {
		t.Fatalf("user_version = %d, %v", v, err)
	}
}

func TestAnOlderAttemptCountsAsTheSparesWhenItsAccountWasEverTheSpare(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hand.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	stmts := append([]string{schema}, migrations[:49-MinSchemaVersion]...)
	stmts = append(stmts, `PRAGMA user_version = 49`,
		`INSERT INTO project(name, repo, created_at) VALUES ('hand', '/r', 'x')`,
		`INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (1, 'hand', 'One', '', 'active', 'x', 'x')`,
		`INSERT INTO event(at, kind, task_id, detail) VALUES ('x', 'fleet.spare_set', 0, 'claude - side'), ('x', 'fleet.spare_set', 0, 'claude side -'), ('x', 'fleet.account_set', 0, 'claude - work')`)
	want := map[int64]bool{}
	for i, a := range []struct {
		harness, account string
		spare            bool
	}{{"claude", "side", true}, {"claude", "work", false}, {"claude", "default", false}, {"claude", "", false}, {"claude", "inside", false}, {"codex", "side", false}} {
		want[int64(i+1)] = a.spare
		stmts = append(stmts, fmt.Sprintf(`INSERT INTO attempt(id, task_id, harness, model, effort, account, argv, worktree, branch, status, created_at) VALUES (%d, 1, '%s', 'm', 'low', '%s', '[]', '/w', 'b', 'exited', 'x')`, i+1, a.harness, a.account))
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, spare := range want {
		if a, err := s.Attempt(context.Background(), id); err != nil || a.Spare != spare {
			t.Errorf("%s on %s %q: spare = %v, %v; want %v", AttemptRef(id), a.Harness, a.Account, a.Spare, err, spare)
		}
	}
}
