package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runnerEvents(t *testing.T, s *Store) []string {
	t.Helper()
	events, err := s.EventsAfter(context.Background(), 0, []string{"runner.added", "runner.connected", "runner.unreachable", "runner.removed", "board.paired", "board.revoked"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.Kind + " " + e.Detail
	}
	return out
}

func TestARunnerIsStoredWithItsDeviceAndEventAndStaysOutOfTheCompanions(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.AddDevice(ctx, "Pixel", "", hashA, ""); err != nil {
		t.Fatal(err)
	}
	r, err := s.AddRunner(ctx, "laptop", "iroh:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", hashB)
	if err != nil || r.ID != 1 || r.Name != "laptop" || r.Device != 2 || r.State != RunnerPaired || r.LastSeen != "" || r.Version != "" {
		t.Fatalf("AddRunner = %+v, %v", r, err)
	}
	if got, err := s.Runner(ctx, r.ID); err != nil || got != r {
		t.Fatalf("Runner = %+v, %v", got, err)
	}
	if got, err := s.RunnerNamed(ctx, "laptop"); err != nil || got != r {
		t.Fatalf("RunnerNamed = %+v, %v", got, err)
	}
	if list, err := s.Runners(ctx); err != nil || len(list) != 1 || list[0] != r {
		t.Fatalf("Runners = %+v, %v", list, err)
	}
	devices, err := s.Devices(ctx)
	if err != nil || len(devices) != 1 || devices[0].Name != "Pixel" || devices[0].Kind != DeviceCompanion {
		t.Fatalf("Devices = %+v, %v", devices, err)
	}
	if _, ok, err := s.DeviceWithSecret(ctx, r.Device, hashB); err != nil || ok {
		t.Fatalf("a runner's secret opened a Companion session: ok=%v, %v", ok, err)
	}
	if _, err := s.RevokeDevice(ctx, r.Device); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RevokeDevice of a runner's device = %v, want ErrNotFound", err)
	}
	if got := runnerEvents(t, s); len(got) != 2 || got[0] != "board.paired 1 Pixel" || got[1] != "runner.added 1 laptop" {
		t.Fatalf("events = %q", got)
	}
}

func TestARunnerNameAndSecretAreChecked(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	for _, name := range []string{"", "Laptop", "my laptop", strings.Repeat("a", MaxRunnerName+1), "a/b"} {
		if _, err := s.AddRunner(ctx, name, "iroh:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", hashA); !errors.Is(err, ErrInvalid) {
			t.Fatalf("name %q = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := s.AddRunner(ctx, "laptop", "iroh:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "short"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short hash = %v, want ErrInvalid", err)
	}
	if _, err := s.AddRunner(ctx, "laptop", "iroh:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", hashA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddRunner(ctx, "laptop", "iroh:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", hashB); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate = %v, want ErrConflict", err)
	}
	if devices := adoptDevices(t, s); devices != 1 {
		t.Fatalf("a refused runner left %d device rows, want 1", devices)
	}
	if got := runnerEvents(t, s); len(got) != 1 {
		t.Fatalf("events = %q", got)
	}
}

func adoptDevices(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM device`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestARunnerStateChangeStampsItAndWritesOneEvent(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	r, err := s.AddRunner(ctx, "laptop", "iroh:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", hashA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetRunnerState(ctx, r.ID, RunnerPaired, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("paired = %v, want ErrInvalid", err)
	}
	if _, err := s.SetRunnerState(ctx, 9, RunnerConnected, "0.16.0"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing = %v, want ErrNotFound", err)
	}
	up, err := s.SetRunnerState(ctx, r.ID, RunnerConnected, "0.16.0")
	if err != nil || up.State != RunnerConnected || up.Version != "0.16.0" || up.LastSeen != fixed.Format("2006-01-02T15:04:05.999999999Z07:00") {
		t.Fatalf("connected = %+v, %v", up, err)
	}
	if again, err := s.SetRunnerState(ctx, r.ID, RunnerConnected, ""); err != nil || again != up {
		t.Fatalf("repeat = %+v, %v", again, err)
	}
	down, err := s.SetRunnerState(ctx, r.ID, RunnerUnreachable, "")
	if err != nil || down.State != RunnerUnreachable || down.Version != "0.16.0" || down.LastSeen != up.LastSeen {
		t.Fatalf("unreachable = %+v, %v", down, err)
	}
	want := []string{"runner.added 1 laptop", "runner.connected 1 laptop", "runner.unreachable 1 laptop"}
	if got := runnerEvents(t, s); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestARunnerAttemptKeepsItsRunnerAndRemovingTheRunnerEndsItsLiveWork(t *testing.T) {
	s, _ := openTest(t)
	task := activeTask(t, s)
	ctx := context.Background()
	spec := claudeSpec
	spec.TaskID = task.ID
	local, err := s.AddAttempt(ctx, spec, t.TempDir())
	if err != nil || local.RunnerID != 0 {
		t.Fatalf("local attempt = %+v, %v", local, err)
	}
	if _, err := s.AttemptRunning(ctx, local.ID, Terminal{PID: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EndAttempt(ctx, local.ID, AttemptStopped, "done"); err != nil {
		t.Fatal(err)
	}
	spec.RunnerID = 7
	if _, err := s.AddAttempt(ctx, spec, t.TempDir()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown runner = %v, want ErrNotFound", err)
	}
	spec.RunnerID = -1
	if _, err := s.AddAttempt(ctx, spec, t.TempDir()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative runner = %v, want ErrInvalid", err)
	}
	r, err := s.AddRunner(ctx, "laptop", "iroh:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", hashA)
	if err != nil {
		t.Fatal(err)
	}
	spec.RunnerID = r.ID
	a, err := s.AddAttempt(ctx, spec, t.TempDir())
	if err != nil || a.RunnerID != r.ID {
		t.Fatalf("runner attempt = %+v, %v", a, err)
	}
	if got, err := s.Attempt(ctx, a.ID); err != nil || got.RunnerID != r.ID {
		t.Fatalf("Attempt = %+v, %v", got, err)
	}
	if _, err := s.AttemptRunning(ctx, a.ID, Terminal{PID: 2}); err != nil {
		t.Fatal(err)
	}
	other, err := s.AddTask(ctx, "hand", "Fix logout", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, other.ID, StatusActive); err != nil {
		t.Fatal(err)
	}
	spec.TaskID = other.ID
	starting, err := s.AddAttempt(ctx, spec, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnqueueOrder(ctx, r.ID, "attempt.send", `{"attempt":2,"text":"go"}`); err != nil {
		t.Fatal(err)
	}
	held, err := s.RunnerHoldings(ctx, r.ID)
	if err != nil || len(held.Live) != 2 || len(held.Uncleaned) != 0 || len(held.Orders) != 1 {
		t.Fatalf("holdings = %+v, %v", held, err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER no_removed BEFORE INSERT ON event WHEN NEW.kind = 'runner.removed' BEGIN SELECT RAISE(ABORT, 'no event'); END`); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.RemoveRunner(ctx, r.ID); err == nil {
		t.Fatal("a removal that failed at its last step reported success")
	}
	if kept, err := s.RunnerHoldings(ctx, r.ID); err != nil || len(kept.Live) != 2 || len(kept.Orders) != 1 || adoptDevices(t, s) != 1 {
		t.Fatalf("a removal that failed at its last step left part of itself: %+v, %v", kept, err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER no_removed`); err != nil {
		t.Fatal(err)
	}
	gone, ended, dropped, err := s.RemoveRunner(ctx, r.ID)
	if err != nil || gone.ID != r.ID || dropped != 1 || len(ended) != 2 {
		t.Fatalf("remove = %+v, %+v, %d, %v", gone, ended, dropped, err)
	}
	for id, want := range map[int64]string{a.ID: AttemptInterrupted, starting.ID: AttemptFailed} {
		kept, err := s.Attempt(ctx, id)
		if err != nil || kept.Status != want || kept.Reason != "runner laptop removed" || kept.EndedAt == "" || kept.RunnerID != r.ID {
			t.Fatalf("attempt %d = %+v, %v; want %s", id, kept, err, want)
		}
	}
	if after, err := s.RunnerHoldings(ctx, r.ID); err != nil || len(after.Live) != 0 || len(after.Uncleaned) != 2 || len(after.Orders) != 0 {
		t.Fatalf("holdings after remove = %+v, %v", after, err)
	}
	spec.RunnerID, spec.TaskID = 0, task.ID
	if _, err := s.AddAttempt(ctx, spec, t.TempDir()); err != nil {
		t.Fatalf("a new attempt after remove = %v", err)
	}
	if _, err := s.Runner(ctx, r.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after remove = %v, want ErrNotFound", err)
	}
	if devices := adoptDevices(t, s); devices != 0 {
		t.Fatalf("remove left %d device rows", devices)
	}
	if _, _, _, err := s.RemoveRunner(ctx, r.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second remove = %v, want ErrNotFound", err)
	}
	if got := runnerEvents(t, s); len(got) != 2 || got[1] != "runner.removed 1 laptop" {
		t.Fatalf("events = %q", got)
	}
}

func TestADatabaseFromEverySupportedSchemaMigratesWithRowsUnchanged(t *testing.T) {
	for v := MinSchemaVersion; v < SchemaVersion; v++ {
		path := filepath.Join(t.TempDir(), "hand.db")
		db, err := sql.Open("sqlite", "file:"+path)
		if err != nil {
			t.Fatal(err)
		}
		stmts := []string{schema}
		stmts = append(stmts, migrations[:v-MinSchemaVersion]...)
		stmts = append(stmts,
			`INSERT INTO project(name, repo, created_at) VALUES ('hand', '/r', '2026-09-26T00:00:00Z')`,
			`INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (1, 'hand', 'Fix', '', 'active', '2026-09-26T00:00:00Z', '2026-09-26T00:00:00Z')`,
			`INSERT INTO attempt(id, task_id, harness, model, effort, argv, worktree, branch, status, created_at) VALUES (1, 1, 'claude', 'sonnet', 'low', '[]', '/w', 'b', 'running', '2026-09-26T00:00:00Z')`,
			`INSERT INTO device(name, secret_hash, paired_at) VALUES ('Pixel', '`+hashA+`', '2026-09-26T00:00:00Z')`,
			fmt.Sprintf(`PRAGMA user_version = %d`, v))
		for _, q := range stmts {
			if _, err := db.Exec(q); err != nil {
				t.Fatalf("schema %d: %v", v, err)
			}
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		s, err := Open(path, clock)
		if err != nil {
			t.Fatalf("schema %d: open: %v", v, err)
		}
		ctx := context.Background()
		var version int
		if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != SchemaVersion {
			t.Fatalf("schema %d: user_version = %d, %v", v, version, err)
		}
		a, err := s.Attempt(ctx, 1)
		if err != nil || a.RunnerID != 0 || a.Status != AttemptRunning || a.Worktree != "/w" {
			t.Fatalf("schema %d: attempt = %+v, %v", v, a, err)
		}
		devices, err := s.Devices(ctx)
		if err != nil || len(devices) != 1 || devices[0].Kind != DeviceCompanion || devices[0].Name != "Pixel" {
			t.Fatalf("schema %d: devices = %+v, %v", v, devices, err)
		}
		if runners, err := s.Runners(ctx); err != nil || len(runners) != 0 {
			t.Fatalf("schema %d: runners = %+v, %v", v, runners, err)
		}
		if _, err := s.AddRunner(ctx, "laptop", "iroh:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", hashB); err != nil {
			t.Fatalf("schema %d: add runner: %v", v, err)
		}
		var made int
		if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name IN ('event_task', 'cache', 'cache_attempt', 'outbox', 'order_done', 'start_order')`).Scan(&made); err != nil || made != 6 {
			t.Fatalf("schema %d: %d of the 6 later objects, %v", v, made, err)
		}
		_ = s.Close()
	}
}

func TestAnOlderHandRefusesARunnerSchemaWithTheDocumentedMessage(t *testing.T) {
	_, path := openTest(t)
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, SchemaVersion+1)); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	want := fmt.Sprintf("newer than this hand (%d)", SchemaVersion)
	if _, err := Open(path, clock); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), want) {
		t.Fatalf("open = %v, want %q", err, want)
	}
}

func TestAReconnectRefreshesLastSeenWithoutAnotherEvent(t *testing.T) {
	now := fixed
	s, err := Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()
	r, err := s.AddRunner(ctx, "laptop", "iroh:"+strings.Repeat("a", 64), hashA)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.SetRunnerState(ctx, r.ID, RunnerConnected, "v1")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	again, err := s.SetRunnerState(ctx, r.ID, RunnerConnected, "v1")
	if err != nil || again.LastSeen == first.LastSeen || again.State != RunnerConnected {
		t.Fatalf("reconnect = %+v, %v; first %+v", again, err, first)
	}
	if got, err := s.Runner(ctx, r.ID); err != nil || got.LastSeen != again.LastSeen {
		t.Fatalf("stored = %+v, %v", got, err)
	}
	if got := runnerEvents(t, s); len(got) != 2 {
		t.Fatalf("events = %q", got)
	}
}
