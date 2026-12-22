package cli

import (
	"context"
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

func TestAJumpOfTheHostClockNeitherRaisesNorDelaysARunnerAlert(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		jump  time.Duration
		beats bool
	}{
		{"the host slept", 8 * time.Hour, false},
		{"the clock was set back", -time.Hour, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			home := t.TempDir()
			var ahead, slept time.Duration
			clock := func() time.Time {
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
			slept = c.jump
			if got := look(0, c.beats); len(got) != 0 {
				t.Fatalf("the first look after the jump raised %+v", got)
			}
			look(20*time.Second, false)
			look(20*time.Second, false)
			got := look(20*time.Second, false)
			if len(got) != 1 || !strings.Contains(got[0].Text, "Runner laptop needs update, not heard since") {
				t.Fatalf("a runner that stays silent after the jump raised %+v", got)
			}
		})
	}
}
