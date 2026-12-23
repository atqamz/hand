package state

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreUsageUpsertsAndTaskUsageSumsAttempts(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()

	if err := s.StoreUsage(ctx, Usage{Kind: UsageAttempt, ID: 1, TaskID: 3, Model: "sonnet", EndedAt: "2026-09-26T00:00:00Z", Input: 10, CacheWrite: 1, CacheRead: 2, Output: 3}); err != nil {
		t.Fatal(err)
	}
	if err := s.StoreUsage(ctx, Usage{Kind: UsageAttempt, ID: 2, TaskID: 3, Model: "sonnet", EndedAt: "2026-09-26T00:01:00Z", Input: 100, CacheWrite: 10, CacheRead: 20, Output: 30}); err != nil {
		t.Fatal(err)
	}
	if err := s.StoreUsage(ctx, Usage{Kind: UsageSupervisor, ID: 1, TaskID: 0, Model: "opus", EndedAt: "2026-09-26T00:02:00Z", Input: 5, CacheWrite: 0, CacheRead: 0, Output: 6}); err != nil {
		t.Fatal(err)
	}

	if err := s.StoreUsage(ctx, Usage{Kind: UsageAttempt, ID: 1, TaskID: 3, Model: "sonnet", EndedAt: "2026-09-26T00:00:00Z", Input: 10, CacheWrite: 1, CacheRead: 2, Output: 3}); err != nil {
		t.Fatal(err)
	}

	if err := s.StoreUsage(ctx, Usage{Kind: UsageAttempt, ID: 9, TaskID: 3}); err != nil {
		t.Fatal(err)
	}

	got, err := s.Usages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("usages = %d rows, want 3", len(got))
	}

	tu, err := s.TaskUsage(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	want := Usage{Input: 110, CacheWrite: 11, CacheRead: 22, Output: 33}
	if tu.Input != want.Input || tu.CacheWrite != want.CacheWrite || tu.CacheRead != want.CacheRead || tu.Output != want.Output {
		t.Fatalf("task usage = %+v, want %+v", tu, want)
	}

	if su, err := s.TaskUsage(ctx, 4); err != nil || su.Total() != 0 {
		t.Fatalf("empty task usage = %+v, %v", su, err)
	}
}

func TestAnOlderHomeGainsTheUsageTableAndKeepsItsRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hand.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	q := schema + strings.Join(migrations[:39-MinSchemaVersion], "\n") + `PRAGMA user_version = 39;` +
		`INSERT INTO fleet(only, id, name) VALUES (1, 'f0123456789ab', 'old');`
	if _, err := db.Exec(q); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var v, tables int
	var name string
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != SchemaVersion {
		t.Fatalf("user_version = %d, %v", v, err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'usage'`).Scan(&tables); err != nil || tables != 1 {
		t.Fatalf("usage tables = %d, %v", tables, err)
	}
	if err := s.db.QueryRow(`SELECT name FROM fleet`).Scan(&name); err != nil || name != "old" {
		t.Fatalf("fleet after the migration = %q, %v", name, err)
	}
}

func TestOpenReadLeavesASchema39DatabaseUnmigrated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hand.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	q := schema + strings.Join(migrations[:39-MinSchemaVersion], "\n") + `PRAGMA user_version = 39;` +
		`INSERT INTO fleet(only, id, name) VALUES (1, 'f0123456789ab', 'old');` +
		`INSERT INTO project(name, repo, created_at) VALUES ('p', '/p', 't');` +
		`INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (1, 'p', 'T', '', 'active', 't', 't');` +
		`INSERT INTO attempt(id, task_id, harness, model, effort, argv, worktree, branch, status, created_at) VALUES (1, 1, 'claude', 'sonnet', 'low', '[]', '/w', 'old-branch', 'running', 't');`
	if _, err := db.Exec(q); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := OpenRead(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.Fleet(context.Background())
	if err != nil || f.Name != "old" {
		t.Fatalf("fleet = %+v, %v", f, err)
	}
	var tables int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'usage'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("usage tables = %d, %v", tables, err)
	}
	live, err := s.LiveAttempts(context.Background())
	if err != nil || len(live) != 1 || live[0].Branch != "old-branch" || live[0].Reader {
		t.Fatalf("attempts of a schema 39 home = %+v, %v", live, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if got, _ := headerVersion(path); got != 39 {
		t.Fatalf("read-only open left user_version %d, want 39", got)
	}
	migrated, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	if a, err := migrated.Attempt(context.Background(), 1); err != nil || a.Branch != "old-branch" || a.Reader {
		t.Fatalf("attempt after the migration = %+v, %v", a, err)
	}
}
