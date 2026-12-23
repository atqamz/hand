package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

var oldPlans = []planRow{
	{1, 1, "reproduce, then fix\n", "2026-09-02T10:00:00Z"},
	{1, 2, "fix the session cookie", "2026-09-03T10:00:00Z"},
	{2, 1, "drop the banner", "2026-09-04T10:00:00Z"},
}

var lastPlanSchema = MinSchemaVersion + slices.Index(migrations, planDropSchema)

func planFleet(t *testing.T) (home, path string) {
	t.Helper()
	return planFleetAt(t, lastPlanSchema)
}

func planFleetAt(t *testing.T, from int) (home, path string) {
	t.Helper()
	home = t.TempDir()
	path = filepath.Join(home, "hand.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(schema)
	for _, m := range migrations[:from-MinSchemaVersion] {
		exec(m)
	}
	exec(fmt.Sprintf(`PRAGMA user_version = %d`, from))
	exec(`INSERT INTO project(name, repo, created_at) VALUES ('hand', ?, '2026-11-01T00:00:00Z')`, handRepo)
	for i, status := range []string{StatusActive, StatusAbandoned} {
		exec(`INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (?, 'hand', 'Fix login', '', ?, '2026-11-01T00:00:00Z', '2026-11-01T00:00:00Z')`, i+1, status)
	}
	for _, p := range oldPlans {
		exec(`INSERT INTO plan(task_id, revision, body, created_at) VALUES (?, ?, ?, ?)`, p.taskID, p.revision, p.body, p.createdAt)
	}
	return home, path
}

func planFiles(t *testing.T, home string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(home, "plans"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, e := range entries {
		body, err := os.ReadFile(filepath.Join(home, "plans", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = string(body)
	}
	return files
}

func TestMigrationWritesEveryPlanRevisionAsADeliveredFile(t *testing.T) {
	for _, tc := range []struct {
		name string
		from int
		asks bool
	}{
		{name: "one step before the drop", from: lastPlanSchema, asks: true},
		{name: "before the secret tables", from: MinSchemaVersion + slices.Index(migrations, secretSchema)},
		{name: "before the reader column", from: MinSchemaVersion + slices.Index(migrations, attemptReaderSchema)},
		{name: "the oldest schema", from: MinSchemaVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, path := planFleetAt(t, tc.from)
			if tc.asks {
				db, err := sql.Open("sqlite", "file:"+path)
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec(`INSERT INTO event(at, kind, task_id, detail) VALUES (?, 'decision.asked', 1, 'd1')`, fixed.Add(-time.Minute).Format(time.RFC3339Nano))
				if cerr := db.Close(); err != nil || cerr != nil {
					t.Fatal(err, cerr)
				}
			}
			if err := os.Mkdir(filepath.Join(home, "plans"), 0o700); err != nil {
				t.Fatal(err)
			}
			for name, body := range map[string]string{"t1-p2.md": "my own notes", "t2-p1.md": "drop the banner"} {
				if err := os.WriteFile(filepath.Join(home, "plans", name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for _, open := range []string{"migrating", "second"} {
				s, err := Open(path, clock)
				if err != nil {
					t.Fatalf("%s open: %v", open, err)
				}
				events, err := s.DeliveredEvents(context.Background(), 1, 2)
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, e := range events {
					if filepath.Dir(e.Detail) != filepath.Join(home, "plans") {
						t.Fatalf("%s open: delivered %s", open, e.Detail)
					}
					got = append(got, TaskRef(e.TaskID)+" "+filepath.Base(e.Detail)+" "+e.At)
				}
				if want := []string{"t1 t1-p1.md 2026-09-02T10:00:00Z", "t1 t1-p2-2.md 2026-09-03T10:00:00Z", "t2 t2-p1.md 2026-09-04T10:00:00Z"}; !slices.Equal(got, want) {
					t.Fatalf("%s open: delivered = %v", open, got)
				}
				want := map[string]string{"t1-p1.md": "reproduce, then fix\n", "t1-p2.md": "my own notes", "t1-p2-2.md": "fix the session cookie", "t2-p1.md": "drop the banner"}
				if files := planFiles(t, home); !maps.Equal(files, want) {
					t.Fatalf("%s open: files = %q", open, files)
				}
				var exported, tables, secrets int
				if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM event WHERE kind = 'plan.exported'), (SELECT count(*) FROM sqlite_master WHERE name = 'plan'), (SELECT count(*) FROM sqlite_master WHERE name IN ('secret', 'secret_use'))`).Scan(&exported, &tables, &secrets); err != nil || exported != 1 || tables != 0 || secrets != 2 {
					t.Fatalf("%s open: plan.exported = %d, plan tables = %d, secret tables = %d, %v", open, exported, tables, secrets, err)
				}
				if tc.asks {
					alerts, err := s.AlertEventsAfterCursor(context.Background(), 10)
					if err != nil || len(alerts) != 1 || alerts[0].Kind != "decision.asked" {
						t.Fatalf("%s open: alerts for a question asked just before the migration = %v, %v", open, alerts, err)
					}
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestAFailedPlanExportLeavesTheFleetAsItWas(t *testing.T) {
	for _, tc := range []struct {
		name     string
		readOnly bool
	}{
		{name: "plans is a file"},
		{name: "a later revision fails", readOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.readOnly && (runtime.GOOS == "windows" || os.Getuid() == 0) {
				t.Skip("a folder without write permission does not refuse a write here")
			}
			home, path := planFleet(t)
			plans := filepath.Join(home, "plans")
			unblock := func() error { return os.Remove(plans) }
			if tc.readOnly {
				if err := os.Mkdir(plans, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(plans, "t1-p1.md"), []byte("reproduce, then fix\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(plans, 0o500); err != nil {
					t.Fatal(err)
				}
				unblock = func() error { return os.Chmod(plans, 0o700) }
				t.Cleanup(func() { _ = os.Chmod(plans, 0o700) })
			} else if err := os.WriteFile(plans, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if s, err := Open(path, clock); err == nil {
				_ = s.Close()
				t.Fatal("the fleet migrated")
			} else if !strings.Contains(err.Error(), "its state is unchanged") || !strings.Contains(err.Error(), "then run the command again") {
				t.Fatalf("open = %v", err)
			}
			db, err := sql.Open("sqlite", "file:"+path)
			if err != nil {
				t.Fatal(err)
			}
			var version, rows, events int
			err = db.QueryRow(`SELECT (SELECT user_version FROM pragma_user_version), (SELECT count(*) FROM plan), (SELECT count(*) FROM event)`).Scan(&version, &rows, &events)
			if cerr := db.Close(); err != nil || cerr != nil {
				t.Fatal(err, cerr)
			}
			if version != lastPlanSchema || rows != len(oldPlans) || events != 0 {
				t.Fatalf("schema = %d, plans = %d, events = %d", version, rows, events)
			}
			if err := unblock(); err != nil {
				t.Fatal(err)
			}
			s, err := Open(path, clock)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			want := map[string]string{"t1-p1.md": "reproduce, then fix\n", "t1-p2.md": "fix the session cookie", "t2-p1.md": "drop the banner"}
			if files := planFiles(t, home); !maps.Equal(files, want) {
				t.Fatalf("files = %q", files)
			}
		})
	}
}

func TestAPlanSkipsAFileItCannotRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("a mode of 0 does not refuse a read here")
	}
	home, path := planFleet(t)
	if err := os.Mkdir(filepath.Join(home, "plans"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "plans", "t2-p1.md"), []byte("drop the banner"), 0); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := os.ReadFile(filepath.Join(home, "plans", "t2-p1-2.md")); err != nil || string(got) != "drop the banner" {
		t.Fatalf("t2-p1-2.md = %q, %v", got, err)
	}
}

func TestAPlanIsNotTheDeliveryADoneTaskNeeds(t *testing.T) {
	home, path := planFleet(t)
	s, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "work"); err != nil {
		t.Fatal(err)
	}
	spec := claudeSpec
	spec.TaskID = 1
	a, err := s.AddAttempt(ctx, spec, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AttemptRunning(ctx, a.ID, Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	r, err := s.AddReport(ctx, a.ID, ReportDone, "Written: /w/reports/t1/design.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AckReport(ctx, r.ID, "supervisor"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EndAttempt(ctx, a.ID, AttemptStopped, "done"); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"", filepath.Join(home, "plans", "t1-next.md")} {
		if ref != "" {
			if _, _, err := s.Deliver(ctx, 1, ref); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Transition(ctx, 1, StatusDone); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "no delivered entry") {
			t.Fatalf("done after delivering %q = %v", ref, err)
		}
	}
	if _, _, err := s.Deliver(ctx, 1, "/w/reports/t1/design.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, 1, StatusDone); err != nil {
		t.Fatal(err)
	}
}
