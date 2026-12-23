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
)

var oldPlans = []planRow{
	{1, 1, "reproduce, then fix\n", "2026-11-02T10:00:00Z"},
	{1, 2, "fix the session cookie", "2026-11-03T10:00:00Z"},
	{2, 1, "drop the banner", "2026-11-04T10:00:00Z"},
}

func planFleet(t *testing.T) (home, path string) {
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
	for _, m := range migrations[:lastPlanSchema-MinSchemaVersion] {
		exec(m)
	}
	exec(fmt.Sprintf(`PRAGMA user_version = %d`, lastPlanSchema))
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
	home, path := planFleet(t)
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
		if want := []string{"t1 t1-p1.md 2026-11-02T10:00:00Z", "t1 t1-p2-2.md 2026-11-03T10:00:00Z", "t2 t2-p1.md 2026-11-04T10:00:00Z"}; !slices.Equal(got, want) {
			t.Fatalf("%s open: delivered = %v", open, got)
		}
		want := map[string]string{"t1-p1.md": "reproduce, then fix\n", "t1-p2.md": "my own notes", "t1-p2-2.md": "fix the session cookie", "t2-p1.md": "drop the banner"}
		if files := planFiles(t, home); !maps.Equal(files, want) {
			t.Fatalf("%s open: files = %q", open, files)
		}
		var exported, tables int
		if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM event WHERE kind = 'plan.exported'), (SELECT count(*) FROM sqlite_master WHERE name = 'plan')`).Scan(&exported, &tables); err != nil || exported != 1 || tables != 0 {
			t.Fatalf("%s open: plan.exported = %d, plan tables = %d, %v", open, exported, tables, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAFailedPlanExportLeavesTheFleetAsItWas(t *testing.T) {
	for _, tc := range []struct {
		name, obstacle, body string
		mode                 os.FileMode
	}{
		{name: "plans is a file", obstacle: "plans", mode: 0o600},
		{name: "a later revision fails", obstacle: "plans/t1-p2.md", body: "fix the session cookie"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.mode == 0 && (runtime.GOOS == "windows" || os.Getuid() == 0) {
				t.Skip("a mode of 0 does not refuse a read here")
			}
			home, path := planFleet(t)
			obstacle := filepath.Join(home, filepath.FromSlash(tc.obstacle))
			if err := os.MkdirAll(filepath.Dir(obstacle), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(obstacle, []byte(tc.body), tc.mode); err != nil {
				t.Fatal(err)
			}
			if s, err := Open(path, clock); err == nil {
				_ = s.Close()
				t.Fatal("the fleet migrated")
			} else if !strings.Contains(err.Error(), "its state is unchanged") {
				t.Fatalf("open = %v", err)
			}
			db, err := sql.Open("sqlite", "file:"+path)
			if err != nil {
				t.Fatal(err)
			}
			var version, plans, events int
			err = db.QueryRow(`SELECT (SELECT user_version FROM pragma_user_version), (SELECT count(*) FROM plan), (SELECT count(*) FROM event)`).Scan(&version, &plans, &events)
			if cerr := db.Close(); err != nil || cerr != nil {
				t.Fatal(err, cerr)
			}
			if version != lastPlanSchema || plans != len(oldPlans) || events != 0 {
				t.Fatalf("schema = %d, plans = %d, events = %d", version, plans, events)
			}
			if err := os.Remove(obstacle); err != nil {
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

func TestAMigratedPlanIsNotTheDeliveryADoneTaskNeeds(t *testing.T) {
	_, path := planFleet(t)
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
	if _, err := s.Transition(ctx, 1, StatusDone); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "no delivered entry") {
		t.Fatalf("done = %v", err)
	}
}
