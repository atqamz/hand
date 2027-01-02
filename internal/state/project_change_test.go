package state

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type projectFleet struct {
	t    *testing.T
	s    *Store
	path string
	home string
	task Task
}

func newProjectFleet(t *testing.T) projectFleet {
	t.Helper()
	s, path := openTest(t)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"app", "lib"} {
		if _, err := s.AddProject(ctx, name, filepath.Join(t.TempDir(), name), ""); err != nil {
			t.Fatal(err)
		}
	}
	task, err := s.AddTask(ctx, "app", "Draw the map", "")
	if err != nil {
		t.Fatal(err)
	}
	return projectFleet{t, s, path, filepath.Dir(path), task}
}

func (f projectFleet) found(word string) []string {
	f.t.Helper()
	res, err := f.s.SearchHistory(context.Background(), HistoryQuery{Q: word, Limit: 10})
	if err != nil {
		f.t.Fatal(err)
	}
	var refs []string
	for _, h := range res.Hits {
		refs = append(refs, h.Ref)
	}
	return refs
}

func (f projectFleet) names() []string {
	f.t.Helper()
	ps, err := f.s.Projects(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, p := range ps {
		out = append(out, p.Name)
	}
	return out
}

func (f projectFleet) events() []string {
	f.t.Helper()
	events, err := f.s.EventsAfter(context.Background(), 0, []string{"project.moved", "project.retired", "project.restored"}, 50)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		out = append(out, e.Kind+" "+e.Detail)
	}
	return out
}

func TestProjectChangesAreRefusedWhileWorkDependsOnIt(t *testing.T) {
	changes := map[string]func(*Store) error{
		"move": func(s *Store) error {
			_, _, err := s.MoveProject(context.Background(), "app", filepath.Join(s.home, "elsewhere"), "")
			return err
		},
		"retire": func(s *Store) error {
			_, _, err := s.RetireProject(context.Background(), "app")
			return err
		},
	}
	attempt := func(f projectFleet) Attempt {
		ctx := context.Background()
		if _, err := f.s.Transition(ctx, f.task.ID, StatusActive); err != nil {
			f.t.Fatal(err)
		}
		a, err := f.s.AddAttempt(ctx, AttemptSpec{TaskID: f.task.ID, Harness: "claude", Argv: []string{"claude"}}, filepath.Join(f.home, "worktrees"))
		if err != nil {
			f.t.Fatal(err)
		}
		return a
	}
	for _, c := range []struct {
		name  string
		setup func(projectFleet)
		want  []string
	}{
		{"live attempt", func(f projectFleet) { attempt(f) }, []string{"attempt a1 of t1 is launching"}},
		{"open worktree", func(f projectFleet) {
			a := attempt(f)
			if _, err := f.s.EndAttempt(context.Background(), a.ID, AttemptFailed, "test"); err != nil {
				f.t.Fatal(err)
			}
		}, []string{"t1-a1", "hand attempt clean a1"}},
		{"queued order", func(f projectFleet) {
			ctx := context.Background()
			rn, err := f.s.AddRunner(ctx, "lab", runnerLogin, strings.Repeat("a", 64))
			if err != nil {
				f.t.Fatal(err)
			}
			if _, err := f.s.EnqueueOrder(ctx, rn.ID, "attempt.start", `{"project":"app"}`); err != nil {
				f.t.Fatal(err)
			}
		}, []string{"order o1 (attempt.start) is queued on runner lab"}},
	} {
		for change, run := range changes {
			t.Run(change+"/"+c.name, func(t *testing.T) {
				f := newProjectFleet(t)
				c.setup(f)
				err := run(f.s)
				if !errors.Is(err, ErrConflict) {
					t.Fatalf("err = %v", err)
				}
				for _, want := range c.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("refusal lacks %q: %v", want, err)
					}
				}
				if len(f.events()) != 0 || !slices.Equal(f.names(), []string{"app", "lib"}) {
					t.Errorf("a refused change left %v and %v", f.events(), f.names())
				}
			})
		}
	}
}

func TestARetiredProjectTakesNoWorkAndKeepsItsRecords(t *testing.T) {
	f := newProjectFleet(t)
	ctx := context.Background()
	if _, err := f.s.SetAccountDefault(ctx, "app", "claude", "work"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Transition(ctx, f.task.ID, StatusActive); err != nil {
		t.Fatal(err)
	}
	retired, open, err := f.s.RetireProject(ctx, "app")
	if err != nil || !retired || !slices.Equal(open, []int64{f.task.ID}) {
		t.Fatalf("retire = %v %v %v", retired, open, err)
	}
	accounts, _ := f.s.AccountDefaults(ctx)
	if !slices.Equal(f.names(), []string{"lib"}) || len(accounts) != 0 || !slices.Equal(f.found("app"), []string{"t1"}) {
		t.Fatalf("projects %v, accounts %v, history %v", f.names(), accounts, f.found("app"))
	}
	if _, err := f.s.AddTask(ctx, "app", "More", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("task add = %v", err)
	}
	spec := AttemptSpec{TaskID: f.task.ID, Harness: "claude", Argv: []string{"claude"}}
	if _, err := f.s.AddAttempt(ctx, spec, f.home); !errors.Is(err, ErrConflict) {
		t.Fatalf("attempt = %v", err)
	}
	if _, err := f.s.AddProject(ctx, "app", f.home, ""); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "restore") {
		t.Fatalf("add again = %v", err)
	}
	if restored, err := f.s.RestoreProject(ctx, "app"); err != nil || !restored {
		t.Fatalf("restore = %v %v", restored, err)
	}
	accounts, _ = f.s.AccountDefaults(ctx)
	if _, err := f.s.AddAttempt(ctx, spec, f.home); err != nil || accounts.Named("app", "claude") != "work" {
		t.Fatalf("after restore: %v, accounts %v", err, accounts)
	}
}

func TestAFleetNotYetMigratedStillReadsItsProjects(t *testing.T) {
	f := newProjectFleet(t)
	ctx := context.Background()
	if _, err := f.s.SetAccountDefault(ctx, "app", "claude", "work"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`ALTER TABLE project DROP COLUMN retired_at`, `PRAGMA user_version = 51`} {
		if _, err := f.s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	old, err := OpenRead(f.path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	projects, err := old.AllProjects(ctx)
	accounts, accountsErr := old.AccountDefaults(ctx)
	if err != nil || accountsErr != nil || len(projects) != 2 || accounts.Named("app", "claude") != "work" {
		t.Fatalf("projects %+v %v, accounts %+v %v", projects, err, accounts, accountsErr)
	}
}
