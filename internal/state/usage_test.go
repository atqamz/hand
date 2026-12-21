package state

import (
	"context"
	"database/sql"
	"fmt"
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
	q := schema + strings.Join(migrations[:len(migrations)-1], "\n") + fmt.Sprintf(`PRAGMA user_version = %d;`, SchemaVersion-1) +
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
	q := schema + strings.Join(migrations[:len(migrations)-1], "\n") + fmt.Sprintf(`PRAGMA user_version = %d;`, SchemaVersion-1) +
		`INSERT INTO fleet(only, id, name) VALUES (1, 'f0123456789ab', 'old');`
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
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if got, _ := headerVersion(path); got != SchemaVersion-1 {
		t.Fatalf("read-only open left user_version %d, want %d", got, SchemaVersion-1)
	}
}
