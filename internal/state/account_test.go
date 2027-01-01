package state

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAHomeBeforeAccountsKeepsItsLimitsAttemptsAndSupervisor(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "hand.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	stamp := now.Format(time.RFC3339Nano)
	until := now.Add(3 * time.Hour)
	before := slices.Index(migrations, accountSchema)
	q := schema + strings.Join(migrations[:before], "\n") + fmt.Sprintf(`PRAGMA user_version = %d;`, MinSchemaVersion+before) +
		`INSERT INTO fleet(only, id, name) VALUES (1, 'f0123456789ab', 'old');
		INSERT INTO project(name, repo, created_at) VALUES ('hand', '/repo', '` + stamp + `');
		INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (1, 'hand', 'Work', '', 'active', '` + stamp + `', '` + stamp + `');
		INSERT INTO attempt(id, task_id, harness, model, effort, argv, worktree, branch, status, created_at) VALUES (1, 1, 'claude', 'm', 'low', '["claude"]', '/w', 'b', 'running', '` + stamp + `');
		INSERT INTO supervisor(id, harness, model, effort, argv, status, created_at) VALUES (1, 'claude', 'm', 'low', '["claude"]', 'running', '` + stamp + `');
		INSERT INTO harness_limit(harness, provider, line, since, until, stopped, sup_ref) VALUES ('claude', 'anthropic', 'limit', '` + stamp + `', '` + until.Format(time.RFC3339Nano) + `', 'a1 s1', 's1');`
	if _, err := db.Exec(q); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	old, err := OpenRead(path)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := old.Attempt(ctx, 1); err != nil || a.Account != "" || a.Worktree != "/w" {
		t.Fatalf("attempt read before the migration = %+v, %v", a, err)
	}
	if sup, ok, err := old.LiveSupervisor(ctx); err != nil || !ok || sup.Account != "" || sup.Effort != "low" {
		t.Fatalf("supervisor read before the migration = %+v, %v, %v", sup, ok, err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, err := s.Attempt(ctx, 1)
	if err != nil || a.Account != "" || a.Effort != "low" || a.Worktree != "/w" {
		t.Fatalf("attempt = %+v, %v", a, err)
	}
	sup, ok, err := s.LiveSupervisor(ctx)
	if err != nil || !ok || sup.Account != "" || sup.Effort != "low" {
		t.Fatalf("supervisor = %+v, %v, %v", sup, ok, err)
	}
	l, ok, err := s.ActiveLimit(ctx, "claude", DefaultAccount)
	if err != nil || !ok || l.Account != "" || !l.Until.Equal(until) || l.SupRef != "s1" || strings.Join(l.Stopped, " ") != "a1 s1" {
		t.Fatalf("limit = %+v, %v, %v", l, ok, err)
	}
	if _, ok, err := s.ActiveLimit(ctx, "claude", "work"); err != nil || ok {
		t.Fatalf("the old limit reaches another account: %v, %v", ok, err)
	}
}

func TestALimitBelongsToOneAccount(t *testing.T) {
	ctx := context.Background()
	f := openLimits(t)
	add := func(account string) string {
		t.Helper()
		task, err := f.s.AddTask(ctx, "hand", "Work", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.Transition(ctx, task.ID, StatusActive); err != nil {
			t.Fatal(err)
		}
		a, err := f.s.AddAttempt(ctx, AttemptSpec{TaskID: task.ID, Harness: "claude", Model: "m", Account: account, Argv: []string{"/bin/claude"}}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return AttemptRef(a.ID)
	}
	work, plain := add("work"), add(DefaultAccount)
	until := f.now.Add(3 * time.Hour)
	limited := func(account string) bool {
		t.Helper()
		_, ok, err := f.s.ActiveLimit(ctx, "claude", account)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	lift := func(ref string) {
		t.Helper()
		*f.now = f.now.Add(time.Minute)
		if err := f.s.LiftLimit(ctx, "claude", "anthropic", ref, "sonnet", *f.now); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.NoteAttemptLimited(ctx, 1, "You've hit your limit", "anthropic", until); err != nil {
		t.Fatal(err)
	}
	if !limited("work") || limited(DefaultAccount) {
		t.Fatalf("after a limit on work: work %v, default %v", limited("work"), limited(DefaultAccount))
	}
	lift(plain)
	if !limited("work") {
		t.Fatal("a turn on default ended the limit of work")
	}
	if err := f.s.NoteAttemptLimited(ctx, 2, "You've hit your limit", "anthropic", until); err != nil {
		t.Fatal(err)
	}
	lift(plain)
	if !limited("work") || limited(DefaultAccount) {
		t.Fatalf("after a turn on default: work %v, default %v", limited("work"), limited(DefaultAccount))
	}
	*f.now = until.Add(time.Minute)
	fired, err := f.s.FireLimitResets(ctx, nil)
	if err != nil || len(fired) != 2 ||
		!strings.HasPrefix(fired[0], "claude (anthropic) reset at ") || !strings.HasSuffix(fired[0], plain) ||
		!strings.HasPrefix(fired[1], "claude (work) reset at ") || !strings.HasSuffix(fired[1], work) {
		t.Fatalf("fired = %q, %v", fired, err)
	}
}

func TestOnlyTheNamedSpareIsDropped(t *testing.T) {
	ctx := context.Background()
	f := openLimits(t)
	if _, err := f.s.SetAccountSpare(ctx, "claude", "side"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ drop, left string }{{"work", "side"}, {"side", ""}, {"side", ""}} {
		if err := f.s.DropAccountSpare(ctx, "claude", c.drop); err != nil {
			t.Fatal(err)
		}
		if spare, err := f.s.AccountSpare(ctx, "claude"); err != nil || spare != c.left {
			t.Errorf("after the drop of %s the spare is %q, %v, want %q", c.drop, spare, err, c.left)
		}
	}
}
