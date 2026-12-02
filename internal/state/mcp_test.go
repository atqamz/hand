package state

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func mcpEvents(t *testing.T, s *Store) []string {
	t.Helper()
	events, err := s.EventsAfter(context.Background(), 0, []string{"fleet.mcp_set", "project.mcp_set"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		out = append(out, e.Kind+" "+e.Detail)
	}
	return out
}

func mcpFleet(t *testing.T) *Store {
	t.Helper()
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"app", "lib"} {
		if _, err := s.AddProject(ctx, name, filepath.Join(t.TempDir(), name), ""); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func TestMCPDefaultsSetClearAndNoneEmitOneEventEach(t *testing.T) {
	s := mcpFleet(t)
	ctx := context.Background()
	if d, err := s.MCPDefaults(ctx); err != nil || d.Fleet != "" || len(d.Projects) != 0 {
		t.Fatalf("fresh defaults = %+v, %v", d, err)
	}
	for _, step := range []struct{ project, set, old string }{
		{"", "web", ""},
		{"app", "browser", ""},
		{"app", "none", "browser"},
		{"lib", "web", ""},
		{"lib", "", "web"},
		{"", "", "web"},
	} {
		old, err := s.SetMCPDefault(ctx, step.project, step.set)
		if err != nil || old != step.old {
			t.Fatalf("set %q %q: old = %q, %v; want %q", step.project, step.set, old, err, step.old)
		}
	}
	d, err := s.MCPDefaults(ctx)
	if err != nil || d.Fleet != "" || !slices.Equal(d.Projects, []ProjectMCP{{"app", "none"}}) || d.Project("app") != "none" || d.Project("lib") != "" {
		t.Fatalf("defaults = %+v, %v", d, err)
	}
	want := []string{
		"fleet.mcp_set - web",
		"project.mcp_set app - browser",
		"project.mcp_set app browser none",
		"project.mcp_set lib - web",
		"project.mcp_set lib web -",
		"fleet.mcp_set web -",
	}
	if got := mcpEvents(t, s); !slices.Equal(got, want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestMCPDefaultSettingTheSameValueWritesNoEvent(t *testing.T) {
	s := mcpFleet(t)
	ctx := context.Background()
	for range 2 {
		if _, err := s.SetMCPDefault(ctx, "app", "web"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.SetMCPDefault(ctx, "lib", ""); err != nil {
			t.Fatal(err)
		}
	}
	if got := mcpEvents(t, s); !slices.Equal(got, []string{"project.mcp_set app - web"}) {
		t.Fatalf("events = %q", got)
	}
}

func TestMCPDefaultRefusesWhatIsNotANameAndWritesNothing(t *testing.T) {
	s := mcpFleet(t)
	ctx := context.Background()
	for _, set := range []string{"Web", "a b", "../x", "mcp.json", "-web", "con", strings.Repeat("a", 65)} {
		if _, err := s.SetMCPDefault(ctx, "", set); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q: err = %v, want ErrInvalid", set, err)
		}
	}
	if _, err := s.SetMCPDefault(ctx, "nope", "web"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown project: err = %v", err)
	}
	if _, err := s.SetMCPDefault(ctx, "nope", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown project clear: err = %v", err)
	}
	if got := mcpEvents(t, s); len(got) != 0 {
		t.Fatalf("events = %q", got)
	}
	if d, err := s.MCPDefaults(ctx); err != nil || d.Fleet != "" || len(d.Projects) != 0 {
		t.Fatalf("defaults = %+v, %v", d, err)
	}
}

func TestMCPDefaultNeedsAFleetIdentity(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.SetMCPDefault(ctx, "", "web"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("set: err = %v", err)
	}
	if _, err := s.MCPDefaults(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("read: err = %v", err)
	}
}

func TestAVersion30DatabaseMigratesToMCPDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hand.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{schema}
	stmts = append(stmts, migrations[:len(migrations)-1]...)
	stmts = append(stmts,
		`PRAGMA user_version = 30`,
		`INSERT INTO fleet(only, id, name, home) VALUES (1, 'f00000000e0aa', 'fleet', '/home/me/fleet')`,
		`INSERT INTO project(name, repo, created_at) VALUES ('hand', '/home/me/hand', '2026-09-26T00:00:00Z')`)
	for _, m := range stmts {
		if _, err := db.Exec(m); err != nil {
			t.Fatalf("%.60s: %v", m, err)
		}
	}
	if _, err := db.Exec(`SELECT mcp FROM project`); err == nil {
		t.Fatal("a v30 project has an mcp column")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for round := range 2 {
		s, err := Open(path, clock)
		if err != nil {
			t.Fatal(err)
		}
		var v int
		if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != SchemaVersion {
			t.Fatalf("user_version = %d, %v", v, err)
		}
		d, err := s.MCPDefaults(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if round == 0 {
			if d.Fleet != "" || len(d.Projects) != 0 {
				t.Fatalf("migrated defaults = %+v", d)
			}
			if f, err := s.Fleet(ctx); err != nil || f.ID != "f00000000e0aa" || f.Home != "/home/me/fleet" {
				t.Fatalf("fleet = %+v, %v", f, err)
			}
			if p, err := s.Project(ctx, "hand"); err != nil || p.Name != "hand" {
				t.Fatalf("project = %+v, %v", p, err)
			}
			if _, err := s.SetMCPDefault(ctx, "hand", "browser"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SetMCPDefault(ctx, "", "web"); err != nil {
				t.Fatal(err)
			}
		} else if d.Fleet != "web" || d.Project("hand") != "browser" {
			t.Fatalf("reopened defaults = %+v", d)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBackupCarriesTheMCPDefaults(t *testing.T) {
	s := mcpFleet(t)
	ctx := context.Background()
	if _, err := s.SetMCPDefault(ctx, "", "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetMCPDefault(ctx, "app", "none"); err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "backup.db")
	if err := s.Backup(ctx, copyPath); err != nil {
		t.Fatal(err)
	}
	c, err := Open(copyPath, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	d, err := c.MCPDefaults(ctx)
	if err != nil || d.Fleet != "web" || !slices.Equal(d.Projects, []ProjectMCP{{"app", "none"}}) {
		t.Fatalf("backup defaults = %+v, %v", d, err)
	}
}

func TestMoveHomeKeepsTheMCPDefaults(t *testing.T) {
	parent := t.TempDir()
	setUserHome(t, parent)
	old := filepath.Join(parent, "fleet-hand")
	s := openAt(t, old)
	moveFixture(t, s, old, "~/"+filepath.Base(old))
	ctx := context.Background()
	if _, err := s.SetMCPDefault(ctx, "", "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetMCPDefault(ctx, "app", "browser"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MoveHome(ctx, old, filepath.Join(parent, "fleet-name")); err != nil {
		t.Fatal(err)
	}
	d, err := s.MCPDefaults(ctx)
	if err != nil || d.Fleet != "web" || !slices.Equal(d.Projects, []ProjectMCP{{"app", "browser"}}) {
		t.Fatalf("defaults after the move = %+v, %v", d, err)
	}
}

func TestMCPDefaultsReadsWhileAWriterHoldsTheLock(t *testing.T) {
	s := mcpFleet(t)
	ctx := context.Background()
	if _, err := s.SetMCPDefault(ctx, "app", "web"); err != nil {
		t.Fatal(err)
	}
	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- s.tx(ctx, func(*sql.Tx) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	defer func() {
		close(release)
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	short, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	d, err := s.MCPDefaults(short)
	if err != nil {
		t.Fatalf("MCPDefaults while a writer holds the lock: %v", err)
	}
	if len(d.Projects) != 1 || d.Projects[0] != (ProjectMCP{Name: "app", Set: "web"}) {
		t.Fatalf("projects = %+v", d.Projects)
	}
}
