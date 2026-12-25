package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/state"
)

type deafFixture struct {
	*attemptFixture
	pane    string
	handled func(string, int)
}

func newDeafFixture(t *testing.T, status string, reports int) *deafFixture {
	t.Helper()
	fx := newAttemptFixture(t)
	if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(`{"stall":"off"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	startClaudeSupervisor(fx.h)
	if reports > 0 {
		fx.start()
	}
	for range reports {
		fx.h.ok("report", "add", "--attempt", "a1", "--status", "progress", "--text", "Still on it")
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.ready, rt.keysFail = status, false, "agent_not_ready" })
	fx.h.ok("decision", "ask", "t1", "Keep it?")
	fx.h.ok("decision", "answer", "d1", "yes")
	sup, ok, err := openStore(t, fx.h).LiveSupervisor(context.Background())
	if err != nil || !ok {
		t.Fatalf("no live supervisor: %v", err)
	}
	return &deafFixture{attemptFixture: fx, pane: sup.PaneID}
}

func (fx *deafFixture) watch(t *testing.T) func() (string, int) {
	t.Helper()
	fx.handled = watchedEvents(t, fx.attemptFixture)
	stop := startWatch(t, fx.attemptFixture, "--every", "1h")
	fx.look(t)
	return stop
}

func (fx *deafFixture) look(t *testing.T) {
	t.Helper()
	fx.rt.mu.Lock()
	status := fx.rt.status
	fx.rt.mu.Unlock()
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": fx.pane, "status": status, "agent": "claude"})
	fx.handled("pane.agent_status_changed", 1)
}

func (fx *deafFixture) pass(t *testing.T, d time.Duration) {
	t.Helper()
	fx.h.advance(d)
	fx.look(t)
}

func (fx *deafFixture) becomes(t *testing.T, status string) {
	t.Helper()
	fx.rt.set(func(rt *fakeRuntime) { rt.status = status })
	fx.look(t)
}

func (fx *deafFixture) waiting() bool {
	return strings.Contains(fx.h.ok("supervisor", "show"), "wake_waiting_since: ")
}

func (fx *deafFixture) deafAlerts(t *testing.T) []state.Alert {
	t.Helper()
	var out []state.Alert
	for _, a := range alertRows(t, fx.attemptFixture) {
		if a.Kind == "supervisor.blocked" {
			out = append(out, a)
		}
	}
	return out
}

func TestWatchAlertsOnceForAWakeAnIdleSupervisorKeepsRefusing(t *testing.T) {
	for _, status := range []string{"idle", "done"} {
		t.Run(status, func(t *testing.T) {
			fx := newDeafFixture(t, status, 0)
			if !fx.waiting() {
				t.Fatal("supervisor show names no waiting wake")
			}
			stop := fx.watch(t)
			fx.pass(t, 4*time.Minute)
			if got := fx.deafAlerts(t); len(got) != 0 {
				t.Fatalf("alerts after 4m = %+v", got)
			}
			fx.pass(t, time.Minute)
			fx.pass(t, time.Hour)
			stop()
			stop = fx.watch(t)
			fx.pass(t, 10*time.Minute)
			got := fx.deafAlerts(t)
			if len(got) != 1 || got[0].Ref != "supervisor" {
				t.Fatalf("alerts = %+v", got)
			}
			has(t, "alert", got[0].Text, "supervisor s1 is idle but has not taken a wake that waits since ", "attach supervisor`", "doctor`")

			fx.rt.set(func(rt *fakeRuntime) { rt.ready = true })
			fx.look(t)
			if fx.waiting() {
				t.Fatal("the wake did not arrive")
			}
			fx.rt.set(func(rt *fakeRuntime) { rt.ready = false })
			fx.h.ok("decision", "ask", "t1", "Keep that too?")
			fx.h.ok("decision", "answer", "d2", "yes")
			fx.look(t)
			fx.pass(t, 5*time.Minute)
			if got := fx.deafAlerts(t); len(got) != 2 {
				t.Fatalf("alerts for the next stuck wake = %+v", got)
			}
			if _, code := stop(); code != 0 {
				t.Fatalf("watch exit = %d", code)
			}
		})
	}
}

func TestWatchAlertsForAStuckWake(t *testing.T) {
	setWait(t, cli.SettleQuiet, 10*time.Millisecond)
	refusedWith := func(code string) func(*testing.T, *deafFixture) {
		return func(t *testing.T, fx *deafFixture) {
			fx.rt.set(func(rt *fakeRuntime) { rt.promptFail, rt.promptFails = code, 1000 })
			fx.watch(t)
			fx.pass(t, 5*time.Minute)
		}
	}
	after5m := func(t *testing.T, fx *deafFixture) {
		fx.watch(t)
		fx.pass(t, 5*time.Minute)
	}
	asking := func(t *testing.T, fx *deafFixture) {
		fx.watch(t)
		fx.pass(t, 4*time.Minute)
		if got := fx.deafAlerts(t); len(got) != 0 {
			t.Fatalf("alerts after 4m = %+v", got)
		}
		fx.pass(t, time.Minute)
		fx.pass(t, time.Hour)
		has(t, "alert", fx.deafAlerts(t)[0].Text, "supervisor s1 waits for a key", "attach supervisor`")
		has(t, "orient", fx.h.ok("orient"), "supervisor_waits: ", "s1 waits for a key")
	}
	for name, tc := range map[string]struct {
		reports int
		run     func(*testing.T, *deafFixture)
	}{
		"a permission screen": {run: func(t *testing.T, fx *deafFixture) {
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "blocked" })
			asking(t, fx)
		}},
		"a trust question": {run: func(t *testing.T, fx *deafFixture) {
			fx.rt.set(func(rt *fakeRuntime) {
				rt.screen = "Quick safety check: Is this a project you created or one you trust?\n❯ Yes, I trust this folder\n  No, exit"
			})
			asking(t, fx)
		}},
		"behind 50 progress reports": {reports: 50, run: after5m},
		"the record fails for a while": {run: func(t *testing.T, fx *deafFixture) {
			stop := fx.watch(t)
			secretSQL(t, fx.h.home, noAlert)
			for range 3 {
				fx.pass(t, 5*time.Minute)
			}
			secretSQL(t, fx.h.home, `DROP TRIGGER no_alert`)
			fx.look(t)
			if out, _ := stop(); strings.Count(out, "alert feed: ") != 1 {
				t.Fatalf("a record that keeps failing:\n%s", out)
			}
		}},
		"behind a refused resume note": {run: func(t *testing.T, fx *deafFixture) {
			st := openStore(t, fx.h)
			sup, _, err := st.LiveSupervisor(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if err := st.NoteSupervisor(context.Background(), sup.ID, "note_held", "[hand v1 resume] you are now s1"); err != nil {
				t.Fatal(err)
			}
			after5m(t, fx)
		}},
		"Luvus cannot check its terminal": {run: func(t *testing.T, fx *deafFixture) {
			var broken atomic.Bool
			broken.Store(true)
			fx.rt.srv.Handle("terminal.backend.validate", failFor(&broken, "term-1", fx.rt.validate))
			fx.rt.srv.Handle("agent.explain", failFor(&broken, fx.pane, fx.rt.explain))
			after5m(t, fx)
			broken.Store(false)
			if got := fx.deafAlerts(t); len(got) == 1 {
				has(t, "alert", got[0].Text, "Luvus cannot check the terminal of supervisor s1, so a wake waits since ")
			}
		}},
		"the terminal keeps changing":     {run: refusedWith("content_revision_conflict")},
		"Luvus refuses with another code": {run: refusedWith("agent_busy")},
		"another delivery runs meanwhile": {run: func(t *testing.T, fx *deafFixture) {
			fx.watch(t)
			fx.pass(t, 4*time.Minute)
			lock, err := os.OpenFile(filepath.Join(fx.h.home, "locks", "supervisor.lock"), os.O_CREATE|os.O_RDWR, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := flock.Lock(lock, true); err != nil {
				t.Fatal(err)
			}
			fx.look(t)
			if err := lock.Close(); err != nil {
				t.Fatal(err)
			}
			fx.pass(t, time.Minute)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newDeafFixture(t, "idle", tc.reports)
			tc.run(t, fx)
			if got := fx.deafAlerts(t); len(got) != 1 || !fx.waiting() {
				t.Fatalf("waiting = %v, alerts = %+v", fx.waiting(), got)
			}
		})
	}
}

func TestWatchDoesNotAlertForAWakeThatIsNotStuck(t *testing.T) {
	for name, meanwhile := range map[string]func(*testing.T, *deafFixture){
		"the supervisor is at work": func(t *testing.T, fx *deafFixture) {
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
			fx.h.ok("supervisor", "send", "--text", "are you there?")
			fx.look(t)
			fx.pass(t, time.Hour)
		},
		"the screen was answered in between": func(t *testing.T, fx *deafFixture) {
			fx.becomes(t, "blocked")
			fx.pass(t, 4*time.Minute)
			fx.becomes(t, "working")
			fx.becomes(t, "blocked")
			fx.pass(t, 4*time.Minute)
		},
		"the supervisor worked in between": func(t *testing.T, fx *deafFixture) {
			fx.pass(t, 4*time.Minute)
			fx.becomes(t, "working")
			fx.becomes(t, "idle")
			fx.pass(t, 4*time.Minute)
		},
		"the wake arrived in time": func(t *testing.T, fx *deafFixture) {
			fx.pass(t, 4*time.Minute)
			fx.rt.set(func(rt *fakeRuntime) { rt.ready = true })
			fx.look(t)
			if fx.waiting() {
				t.Fatal("the wake did not arrive")
			}
			fx.pass(t, time.Hour)
		},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newDeafFixture(t, "idle", 0)
			stop := fx.watch(t)
			meanwhile(t, fx)
			if _, code := stop(); code != 0 {
				t.Fatalf("watch exit = %d", code)
			}
			if got := fx.deafAlerts(t); len(got) != 0 {
				t.Fatalf("alerts = %+v", got)
			}
		})
	}
}
