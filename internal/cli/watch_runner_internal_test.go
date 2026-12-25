package cli

import (
	"context"
	"database/sql"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/atqamz/hand/internal/state"
)

func wallJumped(t *testing.T, at time.Time, d time.Duration) time.Time {
	t.Helper()
	out := at
	(*struct {
		wall uint64
		ext  int64
		loc  *time.Location
	})(unsafe.Pointer(&out)).wall += uint64(d/time.Second) << 30
	if out.Sub(at) != 0 || out.Round(0).Sub(at.Round(0)) != d {
		t.Fatalf("cannot move the wall clock alone: %v then %v", at, out)
	}
	return out
}

func TestAHostClockOrASlowWatcherNeitherRaisesNorHidesARunnerAlert(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		quiet  int
		jump   time.Duration
		beats  bool
		step   time.Duration
		nudge  time.Duration
		alerts int
		within time.Duration
	}{
		{"the host slept", 0, 8 * time.Hour, false, 20 * time.Second, 0, 1, 0},
		{"the host slept for a short time", 1, 40 * time.Second, false, 20 * time.Second, 0, 1, 0},
		{"the clock was set back", 0, -time.Hour, true, 20 * time.Second, 0, 1, 0},
		{"the clock was set back an hour after an alert", 3, -time.Hour, true, 20 * time.Second, 0, 2, 0},
		{"the clock was set back a little after an alert", 3, -30 * time.Second, true, 20 * time.Second, 0, 2, 0},
		{"a watcher with slow looks", 0, 0, false, 40 * time.Second, 0, 1, 0},
		{"the clock is set back a little again and again", 0, 0, false, 20 * time.Second, time.Second, 1, 0},
		{"the clock steps back between the two reads of one look", 2, 0, false, 5500 * time.Millisecond, 0, 1, time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			home := t.TempDir()
			var ahead, slept time.Duration
			var reads int
			clock := func() time.Time {
				if reads > 0 {
					if reads--; reads == 0 {
						ahead -= c.within
					}
				}
				at := time.Now().Add(ahead)
				if slept != 0 {
					at = wallJumped(t, at, slept)
				}
				return at
			}
			st, err := state.Open(filepath.Join(home, "hand.db"), clock)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			rn, err := st.AddRunner(ctx, "laptop", "iroh:"+strings.Repeat("a", 32), strings.Repeat("b", 64))
			if err != nil {
				t.Fatal(err)
			}
			w := &watcher{st: st, notify: true, r: &runner{home: home, env: Env{Now: clock, Stdout: io.Discard, Stderr: io.Discard,
				Getenv: func(string) string { return "" }, Environ: func() []string { return nil }}}}
			look := func(after time.Duration, beat bool) []state.Alert {
				t.Helper()
				ahead += after
				if beat {
					if _, err := st.SetRunnerState(ctx, rn.ID, state.RunnerConnected, "v0.0.0-old"); err != nil {
						t.Fatal(err)
					}
				}
				if err := w.silentRunners(ctx); err != nil {
					t.Fatal(err)
				}
				w.pending.Wait()
				alerts, err := st.Alerts(ctx)
				if err != nil {
					t.Fatal(err)
				}
				return alerts
			}

			look(0, true)
			look(30*time.Second, true)
			look(30*time.Second, true)
			for range c.quiet {
				look(20*time.Second, false)
			}
			before := len(look(0, false))
			slept = c.jump
			if got := look(0, c.beats); len(got) != before {
				t.Fatalf("the first look after the jump raised %+v", got)
			}
			var got []state.Alert
			for i := range 3 {
				if c.nudge != 0 {
					slept -= c.nudge
					look(0, false)
				}
				if c.within != 0 && i == 0 {
					reads = 3
				}
				got = look(c.step, false)
			}
			if len(got) != c.alerts || !strings.Contains(got[0].Text, "Runner laptop needs update, not heard since") {
				t.Fatalf("a runner that stays silent raised %+v, want %d", got, c.alerts)
			}
			w.silent = nil
			if got := look(c.step, false); len(got) != c.alerts {
				t.Fatalf("a watcher that started again raised the same silence: %+v", got)
			}
		})
	}
}

func TestASilentRunnerAlertThatFailsIsSaidOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	home := t.TempDir()
	now := time.Now()
	clock := func() time.Time { return now }
	st, err := state.Open(filepath.Join(home, "hand.db"), clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rn, err := st.AddRunner(ctx, "laptop", "iroh:"+strings.Repeat("a", 32), strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetRunnerState(ctx, rn.ID, state.RunnerConnected, "v0.0.0-old"); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER no_alert BEFORE INSERT ON alert BEGIN SELECT RAISE(ABORT, 'no room'); END`); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	w := &watcher{st: st, notify: true, r: &runner{home: home, env: Env{Now: clock, Stdout: &out, Stderr: io.Discard,
		Getenv: func(string) string { return "" }, Environ: func() []string { return nil }}}}
	for range 10 {
		now = now.Add(20 * time.Second)
		if err := w.silentRunners(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(out.String(), "alert feed: "); n != 1 {
		t.Fatalf("%d lines for a record that keeps failing:\n%s", n, out.String())
	}
}
