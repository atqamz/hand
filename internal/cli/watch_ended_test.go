package cli_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/state"
)

type endedFixture struct {
	*attemptFixture
	handled func(string, int)
	stop    func() (string, int)
}

func newEndedFixture(t *testing.T, autoresume bool) *endedFixture {
	t.Helper()
	h, rt := newSupervisorFixture(t)
	policy := `{"supervisor":{"autoresume":` + strconv.FormatBool(autoresume) + `}}`
	if err := os.WriteFile(filepath.Join(h.home, "routing.json"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	startClaudeSupervisor(h)
	fx := &endedFixture{attemptFixture: &attemptFixture{h: h, rt: rt}}
	fx.handled = watchedEvents(t, fx.attemptFixture)
	return fx
}

func (fx *endedFixture) watch(t *testing.T) {
	t.Helper()
	fx.watchExited = make(chan struct{})
	fx.stop = startWatch(t, fx.attemptFixture, "--every", "1h")
	fx.look(t)
}

func (fx *endedFixture) look(t *testing.T) {
	t.Helper()
	fx.rt.srv.Publish("pane.closed", map[string]any{"pane": "none"})
	fx.rt.srv.Publish("test.look", map[string]any{})
	fx.handled("test.look", 1)
}

func (fx *endedFixture) pass(t *testing.T, d time.Duration) {
	t.Helper()
	fx.h.advance(d)
	fx.look(t)
}

func (fx *endedFixture) crash(t *testing.T) {
	t.Helper()
	fx.rt.exitAll()
	fx.look(t)
}

func (fx *endedFixture) supervisor(t *testing.T) state.Supervisor {
	t.Helper()
	sup, _, err := openStore(t, fx.h).LatestSupervisor(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return sup
}

func TestWatchAlertsOnceForASupervisorThatDoesNotComeBack(t *testing.T) {
	setWait(t, cli.SettleQuiet, 10*time.Millisecond)
	for name, tc := range map[string]struct {
		autoresume bool
		run        func(*testing.T, *endedFixture)
		alerts     int
		says       string
		creates    int
	}{
		"it crashed": {alerts: 1, says: "supervisor s1 ended at ", creates: 1, run: func(t *testing.T, fx *endedFixture) {
			fx.watch(t)
			fx.crash(t)
			fx.pass(t, 4*time.Minute)
			if got := alertRows(t, fx.attemptFixture); len(got) != 0 {
				t.Fatalf("alerts after 4m = %+v", got)
			}
			fx.pass(t, time.Minute)
			fx.pass(t, time.Hour)
			fx.stop()
			fx.watch(t)
			fx.pass(t, time.Hour)
		}},
		"Luvus restarted": {alerts: 1, says: "supervisor s1 ended at ", creates: 1, run: func(t *testing.T, fx *endedFixture) {
			fx.rt.srv.SetGeneration("gen-2")
			fx.watch(t)
			fx.pass(t, 5*time.Minute)
		}},
		"nothing else happens after the crash": {alerts: 1, says: "supervisor s1 ended at ", creates: 1, run: func(t *testing.T, fx *endedFixture) {
			fx.stop = startWatch(t, fx.attemptFixture, "--every", "100ms")
			fx.rt.exitAll()
			eventually(t, func() bool { return fx.supervisor(t).Interrupted() })
			fx.h.advance(6 * time.Minute)
			eventually(t, func() bool { return len(alertRows(t, fx.attemptFixture)) == 1 })
		}},
		"it still runs under another Luvus": {autoresume: true, alerts: 1, says: "supervisor s1 ended at ", creates: 1, run: func(t *testing.T, fx *endedFixture) {
			fx.watch(t)
			recordSocket(t, fx.h, "supervisor", otherSocket)
			fx.rt.srv.SetGeneration("gen-2")
			fx.look(t)
			fx.pass(t, 5*time.Minute)
			if sup := fx.supervisor(t); sup.ID != 1 || sup.Status != state.AttemptInterrupted {
				t.Fatalf("supervisor = %+v", sup)
			}
		}},
		"the operator stopped it": {creates: 1, run: func(t *testing.T, fx *endedFixture) {
			fx.watch(t)
			fx.h.ok("supervisor", "stop")
			fx.pass(t, time.Hour)
		}},
		"the operator stopped one that was exiting": {autoresume: true, creates: 1, run: func(t *testing.T, fx *endedFixture) {
			var once sync.Once
			fx.rt.srv.Handle("terminal.backend.validate", func(p json.RawMessage) (any, error) {
				out, err := fx.rt.validate(p)
				once.Do(fx.rt.exitAll)
				return out, err
			})
			has(t, "stop", fx.h.ok("supervisor", "stop"), "status: stopped", "root process already gone")
			fx.watch(t)
			fx.pass(t, time.Hour)
		}},
		"the record fails for a while": {alerts: 1, says: "supervisor s1 ended at ", creates: 1, run: func(t *testing.T, fx *endedFixture) {
			fx.watch(t)
			fx.crash(t)
			secretSQL(t, fx.h.home, noAlert)
			for range 3 {
				fx.pass(t, 5*time.Minute)
			}
			secretSQL(t, fx.h.home, `DROP TRIGGER no_alert`)
			fx.look(t)
			if out, _ := fx.stop(); strings.Count(out, "alert feed: ") != 1 {
				t.Fatalf("a record that keeps failing:\n%s", out)
			}
		}},
		"it was resumed in time": {creates: 2, run: func(t *testing.T, fx *endedFixture) {
			fx.watch(t)
			fx.crash(t)
			fx.pass(t, time.Minute)
			fx.h.ok("supervisor", "resume")
			fx.pass(t, time.Hour)
		}},
		"it ended long ago": {creates: 1, run: func(t *testing.T, fx *endedFixture) {
			fx.watch(t)
			fx.crash(t)
			fx.stop()
			fx.h.advance(25 * time.Hour)
			fx.watch(t)
			fx.pass(t, time.Hour)
		}},
		"autoresume brings it back": {autoresume: true, creates: 2, run: func(t *testing.T, fx *endedFixture) {
			fx.watch(t)
			fx.crash(t)
			if sup := fx.supervisor(t); sup.ID != 2 || sup.Status != state.AttemptRunning {
				t.Fatalf("after the crash the supervisor is %+v", sup)
			}
			fx.pass(t, time.Hour)
		}},
		"it crashes again and is held": {autoresume: true, alerts: 1, says: "supervisor s2 held: ", creates: 2, run: func(t *testing.T, fx *endedFixture) {
			fx.watch(t)
			fx.crash(t)
			fx.crash(t)
			fx.pass(t, 5*time.Minute)
			fx.pass(t, time.Hour)
		}},
		"the resume fails": {autoresume: true, alerts: 1, says: "supervisor s1 ended at ", creates: 2, run: func(t *testing.T, fx *endedFixture) {
			fx.watch(t)
			fx.rt.set(func(rt *fakeRuntime) { rt.createFail, rt.createFails = "create_failed", 100 })
			fx.crash(t)
			fx.look(t)
			fx.pass(t, 5*time.Minute)
			fx.pass(t, time.Hour)
		}},
		"a switch does not start again": {alerts: 1, says: "supervisor s1 ended at ", creates: 2, run: func(t *testing.T, fx *endedFixture) {
			fx.watch(t)
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
			fx.h.ok("supervisor", "switch", "--model", "opus")
			fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.createFail, rt.createFails = "idle", "create_failed", 100 })
			fx.look(t)
			fx.pass(t, 5*time.Minute)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newEndedFixture(t, tc.autoresume)
			tc.run(t, fx)
			fx.stop()
			var got []state.Alert
			for _, a := range alertRows(t, fx.attemptFixture) {
				if a.Kind == "supervisor.blocked" {
					got = append(got, a)
				}
			}
			if len(got) != tc.alerts {
				t.Fatalf("alerts = %+v, want %d", got, tc.alerts)
			}
			if tc.alerts > 0 {
				has(t, "alert", got[0].Text, tc.says, "supervisor resume`")
				if got[0].Ref != "supervisor" {
					t.Fatalf("alert = %+v", got[0])
				}
			}
			if n := len(fx.rt.srv.Calls("terminal.backend.create")); n != tc.creates {
				t.Fatalf("create calls = %d, want %d", n, tc.creates)
			}
		})
	}
}
