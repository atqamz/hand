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

type limitFleet struct {
	s   *Store
	now *time.Time
}

func openLimits(t *testing.T) limitFleet {
	t.Helper()
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	s, err := Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	seedProject(t, s)
	if _, err := s.CreateFleet(context.Background(), "test"); err != nil {
		t.Fatal(err)
	}
	return limitFleet{s, &now}
}

func (f limitFleet) attempt(t *testing.T, harness string) Attempt {
	t.Helper()
	ctx := context.Background()
	task, err := f.s.AddTask(ctx, "hand", "Work", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Transition(ctx, task.ID, StatusActive); err != nil {
		t.Fatal(err)
	}
	spec := AttemptSpec{TaskID: task.ID, Harness: harness, Model: "m", Argv: []string{"/bin/" + harness}}
	a, err := f.s.AddAttempt(ctx, spec, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (f limitFleet) resets(t *testing.T) []string {
	t.Helper()
	events, err := f.s.EventsAfter(context.Background(), 0, []string{"limit.reset"}, 50)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		out = append(out, e.Detail)
	}
	return out
}

func TestFiveLimitedWorkersWakeOnceAfterTheResetAndNeverAgain(t *testing.T) {
	f := openLimits(t)
	ctx := context.Background()
	until := f.now.Add(3 * time.Hour)
	var ids []int64
	for range 5 {
		a := f.attempt(t, "claude")
		ids = append(ids, a.ID)
		line := "You've hit your limit · resets 1pm (UTC) (~" + until.Format(time.RFC3339) + ")"
		if err := f.s.NoteAttemptLimited(ctx, a.ID, line, "anthropic", until); err != nil {
			t.Fatal(err)
		}
	}
	limits, err := f.s.Limits(ctx)
	if err != nil || len(limits) != 1 || len(limits[0].Stopped) != 5 || !limits[0].Until.Equal(until) {
		t.Fatalf("limits = %+v, %v", limits, err)
	}
	if fired, err := f.s.FireLimitResets(ctx, nil); err != nil || len(fired) != 0 {
		t.Fatalf("fired before the reset = %v, %v", fired, err)
	}
	*f.now = until.Add(time.Minute)
	fired, err := f.s.FireLimitResets(ctx, func(h string) bool { return h == "claude" })
	if err != nil || len(fired) != 1 {
		t.Fatalf("fired = %v, %v", fired, err)
	}
	want := "claude (anthropic) reset at 2026-11-01T13:00:00Z: waiting a1 (continues by itself), a2 (continues by itself), a3 (continues by itself), a4 (continues by itself), a5 (continues by itself)"
	if got := f.resets(t); !slices.Equal(got, []string{want}) {
		t.Fatalf("limit.reset events = %q, want %q", got, want)
	}
	if again, err := f.s.FireLimitResets(ctx, nil); err != nil || len(again) != 0 {
		t.Fatalf("second fire = %v, %v", again, err)
	}
	if n := len(f.resets(t)); n != 1 {
		t.Fatalf("%d limit.reset events after the second fire", n)
	}
}

func TestAResetWithNoWaitingAttemptOrAnUnknownResetFiresNothing(t *testing.T) {
	f := openLimits(t)
	ctx := context.Background()
	a := f.attempt(t, "claude")
	until := f.now.Add(time.Hour)
	if err := f.s.NoteAttemptLimited(ctx, a.ID, "limit", "anthropic", until); err != nil {
		t.Fatal(err)
	}
	b := f.attempt(t, "copilot")
	if err := f.s.NoteAttemptLimited(ctx, b.ID, "Session limit reached.", "github", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.EndAttempt(ctx, a.ID, AttemptFailed, "failed"); err != nil {
		t.Fatal(err)
	}
	*f.now = f.now.Add(2*time.Hour + time.Minute)
	if fired, err := f.s.FireLimitResets(ctx, nil); err != nil || len(fired) != 0 {
		t.Fatalf("fired = %v, %v", fired, err)
	}
	var woken int
	if err := f.s.db.QueryRow(`SELECT count(*) FROM harness_limit WHERE woken_at != ''`).Scan(&woken); err != nil || woken != 2 {
		t.Fatalf("rows marked woken = %d, %v", woken, err)
	}
}

func TestALimitEndsEarlyOnlyForAModelThatCanProveIt(t *testing.T) {
	const account, opus, fable = "You've hit your session limit", "You've hit your Opus limit", "You've hit your Fable limit"
	for name, tc := range map[string]struct {
		lines         []string
		family        string
		unknown       bool
		newer         bool
		lifted, wakes int
	}{
		"any model ends an account limit":    {lines: []string{account}, family: "sonnet", lifted: 1, wakes: 1},
		"an unknown reset wakes nobody":      {lines: []string{account}, unknown: true, lifted: 1},
		"a narrower line is kept over later": {lines: []string{opus, account}, family: "sonnet"},
		"a narrower line replaces":           {lines: []string{account, opus}, family: "sonnet"},
		"the narrower model ends both":       {lines: []string{opus, account}, family: "opus", lifted: 1, wakes: 1},
		"two models' limits never end early": {lines: []string{opus, fable}, family: "opus"},
		"a turn begun before the newer line": {lines: []string{account, "You've hit your weekly limit"}, newer: true, family: "sonnet"},
	} {
		t.Run(name, func(t *testing.T) {
			f := openLimits(t)
			ctx := context.Background()
			a := f.attempt(t, "claude")
			until := f.now.Add(time.Hour)
			if tc.unknown {
				until = time.Time{}
			}
			for i, line := range tc.lines {
				if tc.newer && i == len(tc.lines)-1 {
					*f.now = f.now.Add(90 * time.Second)
				}
				if err := f.s.NoteAttemptLimited(ctx, a.ID, line, "anthropic", until); err != nil {
					t.Fatal(err)
				}
			}
			began := f.now.Add(time.Minute)
			if tc.newer {
				began = f.now.Add(-30 * time.Second)
			}
			*f.now = f.now.Add(2 * time.Minute)
			if err := f.s.LiftLimit(ctx, "claude", "anthropic", "a1", tc.family, began); err != nil {
				t.Fatal(err)
			}
			lifted, err := f.s.EventsAfter(ctx, 0, []string{"limit.lifted"}, 10)
			if err != nil || len(lifted) != tc.lifted {
				t.Fatalf("limit.lifted = %d, %v; want %d", len(lifted), err, tc.lifted)
			}
			*f.now = f.now.Add(2 * time.Hour)
			fired, err := f.s.FireLimitResets(ctx, func(string) bool { return true })
			if tc.lifted == 1 && (err != nil || len(fired) != tc.wakes || strings.Contains(strings.Join(fired, ""), "continues by itself")) {
				t.Fatalf("fired = %v, %v; want %d wakes that leave no worker to continue by itself", fired, err, tc.wakes)
			}
		})
	}
}

func TestALimitHoldsUntilItsResetAndAnUnknownOneForAnHour(t *testing.T) {
	f := openLimits(t)
	ctx := context.Background()
	a := f.attempt(t, "copilot")
	if err := f.s.NoteAttemptLimited(ctx, a.ID, "Session limit reached.", "github", time.Time{}); err != nil {
		t.Fatal(err)
	}
	l, ok, err := f.s.ActiveLimit(ctx, "copilot", "")
	if err != nil || !ok || l.Known() || !l.End().Equal(f.now.Add(UnknownHold)) {
		t.Fatalf("active = %+v, %v, %v", l, ok, err)
	}
	if _, ok, _ := f.s.ActiveLimit(ctx, "claude", ""); ok {
		t.Fatal("claude is limited by a copilot limit")
	}
	*f.now = f.now.Add(UnknownHold)
	if _, ok, err := f.s.ActiveLimit(ctx, "copilot", ""); ok || err != nil {
		t.Fatalf("active after the hold = %v, %v", ok, err)
	}
	if limits, err := f.s.Limits(ctx); err != nil || len(limits) != 0 {
		t.Fatalf("limits after the hold = %+v, %v", limits, err)
	}
}

func TestALimitAfterTheResetOpensANewEpisodeAndTheLaterTimeWins(t *testing.T) {
	f := openLimits(t)
	ctx := context.Background()
	a := f.attempt(t, "claude")
	first := f.now.Add(time.Hour)
	if err := f.s.NoteAttemptLimited(ctx, a.ID, "limit", "anthropic", first); err != nil {
		t.Fatal(err)
	}
	*f.now = first.Add(time.Minute)
	if _, err := f.s.FireLimitResets(ctx, nil); err != nil {
		t.Fatal(err)
	}
	second := f.now.Add(5 * time.Hour)
	if err := f.s.NoteAttemptLimited(ctx, a.ID, "limit", "anthropic", second); err != nil {
		t.Fatal(err)
	}
	l, ok, err := f.s.ActiveLimit(ctx, "claude", "")
	if err != nil || !ok || !l.Until.Equal(second) || l.Woken || !l.Since.Equal(*f.now) {
		t.Fatalf("second episode = %+v, %v, %v", l, ok, err)
	}
}

func TestAnActiveLimitKeepsItsLaterResetWhenAnotherWorkerReportsAnEarlierOne(t *testing.T) {
	f := openLimits(t)
	ctx := context.Background()
	a, b := f.attempt(t, "claude"), f.attempt(t, "claude")
	late := f.now.Add(5 * time.Hour)
	if err := f.s.NoteAttemptLimited(ctx, a.ID, "limit", "anthropic", late); err != nil {
		t.Fatal(err)
	}
	if err := f.s.NoteAttemptLimited(ctx, b.ID, "limit", "anthropic", f.now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	l, ok, err := f.s.ActiveLimit(ctx, "claude", "")
	if err != nil || !ok || !l.Until.Equal(late) || len(l.Stopped) != 2 {
		t.Fatalf("limit after an earlier report = %+v, %v, %v", l, ok, err)
	}
	if err := f.s.NoteAttemptLimited(ctx, b.ID, "limit", "anthropic", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if l, _, _ = f.s.ActiveLimit(ctx, "claude", ""); !l.Until.Equal(late) {
		t.Fatalf("an unknown reset replaced a known one: %+v", l)
	}
}

func TestASupervisorLineAfterAKnownResetIsStaleAndNeverHoldsAgain(t *testing.T) {
	f := openLimits(t)
	ctx := context.Background()
	sup, err := f.s.AddSupervisor(ctx, supervisorSpec)
	if err != nil {
		t.Fatal(err)
	}
	until := f.now.Add(time.Hour)
	line := "You've hit your limit · resets 11am (UTC)"
	stale, err := f.s.NoteSupervisorLimited(ctx, sup.ID, "claude", "anthropic", line+" (~"+until.Format(time.RFC3339)+")", until)
	if err != nil || stale {
		t.Fatalf("first note = %v, %v", stale, err)
	}
	stale, err = f.s.NoteSupervisorLimited(ctx, sup.ID, "claude", "anthropic", line+" (~"+until.Format(time.RFC3339)+")", until)
	if err != nil || stale {
		t.Fatalf("repeat note = %v, %v", stale, err)
	}
	events, err := f.s.EventsAfter(ctx, 0, []string{"supervisor.limited"}, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("supervisor.limited events = %d, %v", len(events), err)
	}
	*f.now = until.Add(time.Minute)
	stale, err = f.s.NoteSupervisorLimited(ctx, sup.ID, "claude", "anthropic", line+" (~"+until.Format(time.RFC3339)+")", until)
	if err != nil || !stale {
		t.Fatalf("note after the reset = %v, %v", stale, err)
	}
}

func TestASupervisorBannerAfterTheResetIsFreshOnlyForANewSupervisorOrAfterTheScreenCleared(t *testing.T) {
	for _, tc := range []struct {
		name    string
		known   bool
		deliver bool
		clear   bool
		other   bool
		worker  bool
		stale   bool
		active  bool
	}{
		{"same screen", true, false, false, false, false, true, false},
		{"same unknown screen", false, false, false, false, false, true, false},
		{"after a delivery", true, true, false, false, false, true, false},
		{"after a worker took the row", true, false, false, false, true, true, true},
		{"new supervisor", true, false, false, true, false, false, true},
		{"after the screen cleared", true, true, true, false, false, false, true},
		{"unknown after the screen cleared", false, false, true, false, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := openLimits(t)
			ctx := context.Background()
			sup, err := f.s.AddSupervisor(ctx, supervisorSpec)
			if err != nil {
				t.Fatal(err)
			}
			line := "You've hit your limit · resets 11am (UTC)"
			until := f.now.Add(time.Hour)
			if !tc.known {
				until = time.Time{}
			}
			if _, err := f.s.NoteSupervisorLimited(ctx, sup.ID, "claude", "anthropic", line, until); err != nil {
				t.Fatal(err)
			}
			*f.now = f.now.Add(2 * time.Hour)
			if tc.worker {
				a := f.attempt(t, "claude")
				if err := f.s.NoteAttemptLimited(ctx, a.ID, "other", "anthropic", f.now.Add(3*time.Hour)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.deliver {
				if err := f.s.AdvanceWakeCursor(ctx, sup.ID, 1); err != nil {
					t.Fatal(err)
				}
			}
			if tc.clear {
				if err := f.s.NoteSupervisorLimitCleared(ctx, sup.ID, "claude", "anthropic"); err != nil {
					t.Fatal(err)
				}
			}
			id := sup.ID
			if tc.other {
				id++
			}
			stale, err := f.s.NoteSupervisorLimited(ctx, id, "claude", "anthropic", line, f.now.Add(24*time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			if stale != tc.stale {
				t.Fatalf("stale = %v, want %v", stale, tc.stale)
			}
			l, active, err := f.s.ActiveLimit(ctx, "claude", "")
			if err != nil || active != tc.active {
				t.Fatalf("active = %v, want %v, %v", active, tc.active, err)
			}
			if tc.worker && slices.Contains(l.Stopped, SupervisorRef(sup.ID)) {
				t.Fatalf("stopped = %q, want no supervisor %s", l.Stopped, SupervisorRef(sup.ID))
			}
			if tc.worker && !l.Until.Equal(f.now.Add(3*time.Hour)) {
				t.Fatalf("until = %v, want the worker's %v", l.Until, f.now.Add(3*time.Hour))
			}
			if tc.worker {
				if events, err := f.s.EventsAfter(ctx, 0, []string{"supervisor.limited"}, 10); err != nil || len(events) != 1 {
					t.Fatalf("supervisor.limited events = %d, %v", len(events), err)
				}
			}
		})
	}
}

func TestARepeatedSupervisorBannerOnAWorkerOpenedEpisodeAddsTheSupervisorWhileItsDeadlineHolds(t *testing.T) {
	f := openLimits(t)
	ctx := context.Background()
	sup, err := f.s.AddSupervisor(ctx, supervisorSpec)
	if err != nil {
		t.Fatal(err)
	}
	a1 := f.attempt(t, "claude")
	if err := f.s.NoteAttemptLimited(ctx, a1.ID, "worker line", "anthropic", f.now.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	line := "You've hit your limit · resets 11am (UTC)"
	if _, err := f.s.NoteSupervisorLimited(ctx, sup.ID, "claude", "anthropic", line, time.Time{}); err != nil {
		t.Fatal(err)
	}
	*f.now = f.now.Add(45 * time.Minute)
	a2 := f.attempt(t, "claude")
	if err := f.s.NoteAttemptLimited(ctx, a2.ID, "second worker", "anthropic", f.now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	stale, err := f.s.NoteSupervisorLimited(ctx, sup.ID, "claude", "anthropic", line, time.Time{})
	if err != nil || stale {
		t.Fatalf("repeat banner = %v, %v", stale, err)
	}
	l, ok, err := f.s.ActiveLimit(ctx, "claude", "")
	if err != nil || !ok {
		t.Fatalf("active = %v, %v", ok, err)
	}
	if !slices.Contains(l.Stopped, AttemptRef(a2.ID)) || !slices.Contains(l.Stopped, SupervisorRef(sup.ID)) {
		t.Fatalf("stopped = %q, want %s and %s", l.Stopped, AttemptRef(a2.ID), SupervisorRef(sup.ID))
	}
	if !l.Until.Equal(f.now.Add(3 * time.Hour)) {
		t.Fatalf("until = %v, want the worker's %v", l.Until, f.now.Add(3*time.Hour))
	}
	if events, err := f.s.EventsAfter(ctx, 0, []string{"supervisor.limited"}, 10); err != nil || len(events) != 2 {
		t.Fatalf("supervisor.limited events = %d, %v", len(events), err)
	}
}

func TestAnUnchangedSupervisorBannerKeepsTheDeadlineUntilTheScreenClears(t *testing.T) {
	f := openLimits(t)
	ctx := context.Background()
	sup, err := f.s.AddSupervisor(ctx, supervisorSpec)
	if err != nil {
		t.Fatal(err)
	}
	line := "Resets in 1h"
	first := f.now.Add(time.Hour)
	note := func() {
		t.Helper()
		if _, err := f.s.NoteSupervisorLimited(ctx, sup.ID, "claude", "anthropic", line, f.now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.s.NoteSupervisorLimited(ctx, sup.ID, "claude", "anthropic", line, first); err != nil {
		t.Fatal(err)
	}
	*f.now = f.now.Add(10 * time.Minute)
	note()
	if l, ok, err := f.s.ActiveLimit(ctx, "claude", ""); err != nil || !ok || !l.Until.Equal(first) {
		t.Fatalf("after a repeated read: %+v, %v, %v; want until %v", l, ok, err, first)
	}
	if events, err := f.s.EventsAfter(ctx, 0, []string{"supervisor.limited"}, 10); err != nil || len(events) != 1 {
		t.Fatalf("supervisor.limited events = %d, %v", len(events), err)
	}
	if err := f.s.NoteSupervisorLimitCleared(ctx, sup.ID, "claude", "anthropic"); err != nil {
		t.Fatal(err)
	}
	if l, ok, err := f.s.ActiveLimit(ctx, "claude", ""); err != nil || !ok || !l.Until.Equal(first) {
		t.Fatalf("a clear read moved the row: %+v, %v, %v", l, ok, err)
	}
	*f.now = f.now.Add(5 * time.Minute)
	note()
	if l, ok, err := f.s.ActiveLimit(ctx, "claude", ""); err != nil || !ok || !l.Until.Equal(f.now.Add(time.Hour)) {
		t.Fatalf("a fresh banner after a clear read: %+v, %v, %v; want until %v", l, ok, err, f.now.Add(time.Hour))
	}
}

func TestAnOlderHomeGainsTheLimitTableAndKeepsItsRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hand.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	q := schema + strings.Join(migrations[:len(migrations)-5], "\n") + fmt.Sprintf(`PRAGMA user_version = %d;`, SchemaVersion-5) +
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
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'harness_limit'`).Scan(&tables); err != nil || tables != 1 {
		t.Fatalf("harness_limit tables = %d, %v", tables, err)
	}
	if err := s.db.QueryRow(`SELECT name FROM fleet`).Scan(&name); err != nil || name != "old" {
		t.Fatalf("fleet after the migration = %q, %v", name, err)
	}
	if limits, err := s.Limits(context.Background()); err != nil || len(limits) != 0 {
		t.Fatalf("limits = %+v, %v", limits, err)
	}
}

func TestASupervisorLimitIsNotActivityForTheStallClock(t *testing.T) {
	f := openLimits(t)
	ctx := context.Background()
	task, err := f.s.AddTask(ctx, "hand", "Work", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Transition(ctx, task.ID, StatusActive); err != nil {
		t.Fatal(err)
	}
	before, err := f.s.Unwatched(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	*f.now = f.now.Add(24 * time.Hour)
	if _, err := f.s.NoteSupervisorLimited(ctx, 1, "claude", "anthropic", "You've hit your session limit", f.now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := f.s.LiftLimit(ctx, "claude", "anthropic", "s1", "", f.now.Add(time.Nanosecond)); err != nil {
		t.Fatal(err)
	}
	after, err := f.s.Unwatched(ctx, true)
	if err != nil || !after.Since.Equal(before.Since) || after.Idle != before.Idle+24*time.Hour {
		t.Fatalf("unwatched %+v then %+v, %v", before, after, err)
	}
}

func TestAShareHoldIsNoUsageLimit(t *testing.T) {
	f := openLimits(t)
	ctx := context.Background()
	a, b, c := f.attempt(t, "claude"), f.attempt(t, "claude"), f.attempt(t, "claude")
	early, late := f.now.Add(time.Hour), f.now.Add(3*time.Hour)
	if err := f.s.NoteAttemptLimited(ctx, a.ID, "You've hit your limit", "anthropic", late); err != nil {
		t.Fatal(err)
	}
	if err := f.s.NoteAttemptLimited(ctx, a.ID, "You've hit your limit", "aa-other", early); err != nil {
		t.Fatal(err)
	}
	if l, ok, err := f.s.ActiveLimit(ctx, "claude", ""); err != nil || !ok || !l.Until.Equal(late) {
		t.Fatalf("two limits: %+v, %v, %v; want the later end", l, ok, err)
	}
	for i, id := range []int64{b.ID, c.ID} {
		if _, err := f.s.AttemptRunning(ctx, id, Terminal{ServerGeneration: "g", TerminalID: fmt.Sprint("t", i), PaneID: fmt.Sprint(i + 2), PID: 1, StartMarker: "1"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.NoteAttemptLimited(ctx, b.ID, "You've hit your limit", "anthropic", late); err != nil {
		t.Fatal(err)
	}
	limited, err := f.s.LastLimit(ctx, b.ID)
	if err != nil || limited == "" {
		t.Fatalf("last limit = %q, %v", limited, err)
	}
	if limits, err := f.s.Limits(ctx); err != nil || len(limits) != 2 {
		t.Fatalf("limits = %+v, %v", limits, err)
	}
	*f.now = late.Add(time.Minute)
	if err := f.s.NoteHeldSend(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if waits, err := f.s.NoteHeldTurnEnd(ctx, b.ID); err != nil || !waits {
		t.Fatalf("a silent turn end waits: %v, %v", waits, err)
	}
	if line, err := f.s.LastLimit(ctx, b.ID); err != nil || line != limited {
		t.Fatalf("last limit beside the hold = %q, %v; want %q", line, err, limited)
	}
	if _, why, err := f.s.HandTarget(ctx, b.TaskID, b.ID); err != nil || why != "" {
		t.Fatalf("a held worker takes no message of Hand: %q, %v", why, err)
	}
	if _, err := f.s.AddReport(ctx, c.ID, ReportDone, "Fixed login"); err != nil {
		t.Fatal(err)
	}
	if waits, err := f.s.NoteHeldTurnEnd(ctx, c.ID); err != nil || waits {
		t.Fatalf("a reported turn end waits: %v, %v", waits, err)
	}
	if err := f.s.NoteHeldStart(ctx, c.TaskID, "claude", ""); err != nil {
		t.Fatal(err)
	}
	if limits, err := f.s.Limits(ctx); err != nil || len(limits) != 0 {
		t.Fatalf("limits beside the hold = %+v, %v", limits, err)
	}
	held := func(string, string) (bool, error) { return true, nil }
	open := func(harness, account string) (bool, error) { return harness != "claude" || account != "", nil }
	if end, ok, err := f.s.EndedLimit(ctx, "claude", ""); err != nil || !ok || end.IsZero() {
		t.Fatalf("the ended limits beside the hold: %s, %v, %v", end, ok, err)
	}
	if fired, err := f.s.FireLimitResets(ctx, nil); err != nil || len(fired) != 2 || strings.Contains(strings.Join(fired, " "), "a2") {
		t.Fatalf("limit resets = %q, %v", fired, err)
	}
	if fired, err := f.s.FireOpenShares(ctx, held); err != nil || len(fired) != 0 {
		t.Fatalf("opened while held: %q, %v", fired, err)
	}
	want := "your own share of claude (default) is open again: waiting a2 (message not sent)"
	for _, wants := range [][]string{{want}, nil} {
		if fired, err := f.s.FireOpenShares(ctx, open); err != nil || !slices.Equal(fired, wants) {
			t.Fatalf("opened = %q, %v; want %q", fired, err, wants)
		}
	}
}

func TestTheNextHoldKeepsWhoStillWaits(t *testing.T) {
	f := openLimits(t)
	ctx := context.Background()
	ended, unsent, sent, again := f.attempt(t, "claude"), f.attempt(t, "claude"), f.attempt(t, "claude"), f.attempt(t, "claude")
	for _, a := range []Attempt{unsent, sent, again} {
		if err := f.s.NoteHeldSend(ctx, a.ID); err != nil {
			t.Fatal(err)
		}
	}
	if waits, err := f.s.NoteHeldTurnEnd(ctx, ended.ID); err != nil || !waits {
		t.Fatalf("a silent turn end waits: %v, %v", waits, err)
	}
	opens := func(want string) {
		t.Helper()
		*f.now = f.now.Add(24 * time.Hour)
		fired, err := f.s.FireOpenShares(ctx, func(string, string) (bool, error) { return false, nil })
		if want = "your own share of claude (default) is open again: " + want; err != nil || !slices.Equal(fired, []string{want}) {
			t.Fatalf("opened = %q, %v; want %q", fired, err, want)
		}
	}
	opens("waiting a2 (message not sent), a3 (message not sent), a4 (message not sent), a1")
	if err := f.s.NoteAttempt(ctx, sent.ID, "sent", "8 bytes"); err != nil {
		t.Fatal(err)
	}
	*f.now = f.now.Add(time.Hour)
	if err := f.s.NoteHeldSend(ctx, again.ID); err != nil {
		t.Fatal(err)
	}
	if rows, err := limitRows(ctx, f.s.db, ` WHERE provider = '`+shareProvider+`'`); err != nil || len(rows) != 1 || !slices.Equal(rows[0].Stopped, []string{"a2", "a4", "a1"}) {
		t.Fatalf("the second hold lists %+v, %v; want a2, a4 and a1", rows, err)
	}
	opens("waiting a2 (message not sent), a4 (message not sent), a1")

	for _, share := range []struct {
		held  bool
		fault error
		want  bool
	}{{false, ErrInvalid, true}, {true, nil, false}, {false, ErrInvalid, false}} {
		fired, err := f.s.FireOpenShares(ctx, func(string, string) (bool, error) { return share.held, share.fault })
		if err != nil || len(fired) != 0 {
			t.Fatalf("held %v, fault %v: opened = %q, %v", share.held, share.fault, fired, err)
		}
		if rows, err := limitRows(ctx, f.s.db, ` WHERE provider = '`+shareProvider+`'`); err != nil || len(rows) != 1 || rows[0].Woken != share.want {
			t.Fatalf("held %v, fault %v: %+v, %v; want woken %v", share.held, share.fault, rows, err, share.want)
		}
	}
	opens("waiting a2 (message not sent), a4 (message not sent), a1")

	hold := func() {
		t.Helper()
		if fired, err := f.s.FireOpenShares(ctx, func(string, string) (bool, error) { return true, nil }); err != nil || len(fired) != 0 {
			t.Fatalf("a further hold = %q, %v", fired, err)
		}
	}
	hold()
	want := "your own share of claude (default) is used up again: a2, a4, a1 still waiting"
	if e, _, err := f.s.LatestEvent(ctx, "limit.held"); err != nil || e.Detail != want {
		t.Fatalf("event of a further hold = %q, %v; want %q", e.Detail, err, want)
	}
	opens("waiting a2 (message not sent), a4 (message not sent), a1")
	for _, a := range []Attempt{ended, unsent, again} {
		if err := f.s.NoteAttempt(ctx, a.ID, "sent", "8 bytes"); err != nil {
			t.Fatal(err)
		}
	}
	last, _, err := f.s.LatestEvent(ctx, "limit.held")
	if err != nil {
		t.Fatal(err)
	}
	hold()
	if e, _, err := f.s.LatestEvent(ctx, "limit.held"); err != nil || e.Seq != last.Seq {
		t.Fatalf("a hold with nobody waiting = %q, %v", e.Detail, err)
	}
	if fired, err := f.s.FireOpenShares(ctx, func(string, string) (bool, error) { return false, nil }); err != nil || len(fired) != 0 {
		t.Fatalf("an opening with nobody waiting = %q, %v", fired, err)
	}
}

func TestARefusedStartIsNamedUntilAWorkerStarts(t *testing.T) {
	f := openLimits(t)
	ctx := context.Background()
	a := f.attempt(t, "claude")
	refused := func() {
		t.Helper()
		if err := f.s.NoteHeldStart(ctx, a.TaskID, "claude", ""); err != nil {
			t.Fatal(err)
		}
	}
	opens := func(want string) {
		t.Helper()
		fired, err := f.s.FireOpenShares(ctx, func(string, string) (bool, error) { return false, nil })
		if want = "your own share of claude (default) is open again: no worker waits" + want; err != nil || !slices.Equal(fired, []string{want}) {
			t.Fatalf("opened = %q, %v; want %q", fired, err, want)
		}
	}
	end := func(id int64) {
		t.Helper()
		if _, err := f.s.EndAttempt(ctx, id, AttemptFailed, "gone"); err != nil {
			t.Fatal(err)
		}
	}
	end(a.ID)
	refused()
	opens("; not started t1")
	refused()
	b, err := f.s.AddAttempt(ctx, AttemptSpec{TaskID: a.TaskID, Harness: "claude", Model: "m", Argv: []string{"/bin/claude"}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	end(b.ID)
	opens("")
}

func TestAHeldWorkerIsWatchedUnlessTheShareHasAFault(t *testing.T) {
	f := openLimits(t)
	ctx := context.Background()
	a := f.attempt(t, "claude")
	if _, err := f.s.AttemptRunning(ctx, a.ID, Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	if waits, err := f.s.NoteHeldTurnEnd(ctx, a.ID); err != nil || !waits {
		t.Fatalf("a silent turn end waits: %v, %v", waits, err)
	}
	for fault, want := range map[bool]int{false: 0, true: 1} {
		if u, err := f.s.UnwatchedSeeing(ctx, true, nil, fault); err != nil || len(u.Tasks) != want {
			t.Fatalf("fault %v: unwatched tasks = %v, %v; want %d", fault, u.Tasks, err, want)
		}
	}
}
