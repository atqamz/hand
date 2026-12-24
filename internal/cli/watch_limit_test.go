package cli_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
	"github.com/atqamz/hand/internal/state"
)

func limitWakes(fx *attemptFixture) []string {
	var wakes []string
	for _, p := range fx.rt.prompts() {
		if strings.Contains(p, "\nlimit.reset ") {
			wakes = append(wakes, p)
		}
	}
	return wakes
}

func TestWatchWakesTheSupervisorOnceWhenALimitResetsAlsoAfterARestart(t *testing.T) {
	fx, _ := stallFleet(t, `,"stall":"off"`)
	fx.start()
	fx.h.ok("task", "add", "app", "Second")
	fx.h.ok("task", "start", "t2")
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t2")
	until := fx.h.clock().Add(3 * time.Hour)
	st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), fx.h.clock)
	if err != nil {
		t.Fatal(err)
	}
	for id := int64(1); id <= 2; id++ {
		if err := st.NoteAttemptLimited(context.Background(), id, "You've hit your limit · resets 3am (UTC) (~"+until.Format(time.RFC3339)+")", "anthropic", until); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.Close()
	stop := startWatch(t, fx, "--every", "30ms")
	stallTick(t, fx)
	if got := limitWakes(fx); len(got) != 0 {
		t.Fatalf("wake before the reset: %q", got)
	}
	fx.h.advance(3*time.Hour + time.Minute)
	want := "[hand v1 wake]\nlimit.reset claude (anthropic) reset at " + until.Format(time.RFC3339) + ": waiting a1 (continues by itself), a2 (continues by itself)"
	eventually(t, func() bool { return len(limitWakes(fx)) >= 1 })
	stop()
	stop = startWatch(t, fx, "--every", "30ms")
	defer stop()
	stallTick(t, fx)
	if got := limitWakes(fx); len(got) != 1 || !strings.HasPrefix(got[0], want) {
		t.Fatalf("limit wakes = %q, want one starting %q", got, want)
	}
	if n := strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",limit.reset,"); n != 1 {
		t.Fatalf("%d limit.reset events", n)
	}
}

func TestWatchRecordsTheSameLimitBannerAgainAfterItsResetPassed(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = claudeLimit })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.limited") })
	fx.h.advance(24 * time.Hour)
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool {
		return strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.limited,") == 2
	})
}

func TestCommandCodeExitFiresAPendingResetBeforeNotingItsLimit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("commandcode is unsupported on Windows")
	}
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("task", "add", "app", "Second")
	fx.h.ok("task", "start", "t2")
	fx.h.ok("attempt", "start", "--harness", "commandcode", "--model", "deepseek/deepseek-v4-pro", "--effort", "low", "--prompt-file", fx.brief, "t2")
	ready := make(chan struct{}, 1)
	old := *cli.EventHandled
	*cli.EventHandled = func(string) {
		select {
		case ready <- struct{}{}:
		default:
		}
	}
	t.Cleanup(func() { *cli.EventHandled = old })
	stop := startWatch(t, fx, "--every", "1h")
	defer stop()
	fx.rt.srv.Publish("terminal.output_ready", map[string]any{"terminal_id": "term-1"})
	select {
	case <-ready:
	case <-time.After(30 * time.Second):
		t.Fatal("watch did not finish its first reconcile")
	}
	st := openStore(t, fx.h)
	until := fx.h.clock().Add(-time.Minute)
	if err := st.NoteAttemptLimited(context.Background(), 1, "You've hit your limit · resets 11am (UTC) (~"+until.Format(time.RFC3339)+")", "anthropic", until); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	var term *fakeTerm
	fx.rt.mu.Lock()
	for _, x := range fx.rt.terms {
		if x.label == "hand-a2" {
			term = x
		}
	}
	fx.rt.mu.Unlock()
	if term == nil {
		t.Fatal("no terminal for a2")
	}
	if err := term.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return exited(term) })
	fx.rt.srv.Publish("terminal.exited", map[string]any{"pane_id": term.pane, "terminal_id": term.id, "server_generation": fx.rt.srv.Generation(), "detail": map[string]any{"exit_code": 5, "signal": nil}})
	eventually(t, func() bool {
		out := fx.h.ok("wait", "--after", "0", "--timeout", "1ms")
		return strings.Contains(out, ",limit.reset,") && strings.Contains(out, "a2: rate limited")
	})
	out := fx.h.ok("wait", "--after", "0", "--timeout", "1ms")
	if strings.Index(out, ",limit.reset,") > strings.Index(out, "a2: rate limited") {
		t.Fatalf("limit.reset was not recorded before the commandcode attempt.limited:\n%s", out)
	}
}

func TestAStatusEventFromBeforeTheLimitKeepsIt(t *testing.T) {
	const banner = "You've hit your limit · resets 3am (UTC)"
	for _, tc := range []struct {
		name, status, screen string
		events               []string
		later                time.Duration
		want                 string
		limits               int
		readFail             string
		explainFail          string
	}{
		{"old events at the limit", "idle", banner, []string{"working", "done"}, 0, "attempt.limited", 1, "", ""},
		{"a new turn", "working", banner, []string{"working"}, 0, "attempt.working", 1, "", ""},
		{"old events after the banner left", "idle", "> ", []string{"working", "done"}, 0, "attempt.quiet", 1, "", ""},
		{"a short turn that answered", "idle", banner + "\n\n\u25cf Carried on\n\n> ", []string{"working", "done"}, 0, "attempt.quiet", 1, "", ""},
		{"a turn after the reset", "idle", banner, []string{"working", "done"}, 24 * time.Hour, "attempt.limited", 2, "", ""},
		{"a screen that cannot be read", "idle", banner, []string{"idle"}, 0, "attempt.limited", 1, "internal", ""},
		{"a status that cannot be read", "idle", banner, []string{"idle"}, 0, "attempt.limited", 1, "", "internal"},
		{"a new turn whose status cannot be read", "working", banner, []string{"working"}, 0, "attempt.working", 1, "", "internal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			fx.start()
			handled := watchedEvents(t, fx)
			startWatch(t, fx)
			fx.rt.srv.Publish("test.after_first_pass", nil)
			handled("test.after_first_pass", 1)
			st := openStore(t, fx.h)
			publish := func(status, screen string, events ...string) string {
				t.Helper()
				fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = status, screen })
				for _, event := range events {
					fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": event, "agent": "claude"})
					handled("pane.agent_status_changed", 1)
				}
				e, _, err := st.AttemptSignal(context.Background(), 1)
				if err != nil {
					t.Fatal(err)
				}
				return e.Kind
			}
			fx.h.advance(time.Hour)
			if got := publish("idle", banner, "idle"); got != "attempt.limited" {
				t.Fatalf("at the limit recorded %s", got)
			}
			fx.h.advance(tc.later)
			fx.rt.set(func(rt *fakeRuntime) { rt.readFail, rt.explainFail = tc.readFail, tc.explainFail })
			if got := publish(tc.status, tc.screen, tc.events...); got != tc.want {
				t.Fatalf("after %v recorded %s, want %s", tc.events, got, tc.want)
			}
			fx.rt.srv.Publish("test.after_the_events", nil)
			handled("test.after_the_events", 1)
			if got := strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.limited,"); got != tc.limits {
				t.Fatalf("%d attempt.limited events, want %d", got, tc.limits)
			}
		})
	}
}

func TestANewTurnIsNotLostWhenItsStatusReadTimesOutAndOneCheckFails(t *testing.T) {
	setWait(t, cli.LuvusTimeout, time.Second)
	setWait(t, cli.Reconnect, 10*time.Millisecond)
	fx := newAttemptFixture(t)
	fx.start()
	var slow, failCheck atomic.Bool
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	fx.rt.srv.Handle("agent.explain", func(params json.RawMessage) (any, error) {
		if slow.CompareAndSwap(true, false) {
			failCheck.Store(true)
			<-release
		}
		return fx.rt.explain(params)
	})
	fx.rt.srv.Handle("uhp.capabilities", func(json.RawMessage) (any, error) {
		if failCheck.CompareAndSwap(true, false) {
			return nil, fakeuhp.Fail{Code: "internal", Message: "check failed"}
		}
		return map[string]any{"protocol": map[string]any{"name": "luvus-uhp", "major": 1}, "methods": append(slices.Clone(luvus.Required), "events.subscribe"), "server_generation": fx.rt.srv.Generation()}, nil
	})
	st := openStore(t, fx.h)
	recorded := func(kind string) func() bool {
		return func() bool {
			e, _, err := st.AttemptSignal(context.Background(), 1)
			return err == nil && e.Kind == kind
		}
	}
	handled := watchedEvents(t, fx)
	startWatch(t, fx)
	fx.rt.srv.Publish("test.after_first_pass", nil)
	handled("test.after_first_pass", 1)
	publish := func(status string) {
		fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = status, "You've hit your limit · resets 3am (UTC)" })
		fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": status, "agent": "claude"})
	}
	fx.h.advance(time.Hour)
	publish("idle")
	eventually(t, recorded("attempt.limited"))
	slow.Store(true)
	publish("working")
	eventually(t, recorded("attempt.working"))
	if slow.Load() || failCheck.Load() {
		t.Fatal("the status read did not time out and fail its check once")
	}
}
