package cli_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
)

func failFor(broken *atomic.Bool, value string, next func(json.RawMessage) (any, error)) func(json.RawMessage) (any, error) {
	return func(params json.RawMessage) (any, error) {
		var p map[string]any
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		for _, v := range p {
			if v == value && broken.Load() {
				return nil, fakeuhp.Fail{Code: "backend_fault", Message: "no answer from the terminal host"}
			}
		}
		return next(params)
	}
}

func twoWorkers(t *testing.T) *attemptFixture {
	t.Helper()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("task", "add", "app", "Fix logout")
	fx.h.ok("task", "start", "t2")
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t2")
	return fx
}

func noted(t *testing.T, fx *attemptFixture, kind string) int {
	t.Helper()
	events, _, err := openStore(t, fx.h).AttemptEvents(context.Background(), 1, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range events {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

func TestOneBadTerminalStopsOnlyItsOwnWorker(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, method, value string }{
		{"terminal check", "terminal.backend.validate", "term-1"},
		{"status read", "agent.explain", "2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx := twoWorkers(t)
			var broken atomic.Bool
			broken.Store(true)
			next := fx.rt.validate
			if c.method == "agent.explain" {
				next = fx.rt.explain
			}
			fx.rt.srv.Handle(c.method, failFor(&broken, c.value, next))

			has(t, "attempt list", fx.h.ok("attempt", "list"), "a1,t1,claude,sonnet,running", "a2,t2,claude,sonnet,running")
			has(t, "attempt show", fx.h.ok("attempt", "show", "a1"), "status: running", "backend_fault")
			if c.method != "terminal.backend.validate" {
				return
			}

			stop := startWatch(t, fx, "--every", "1h")
			var pid int
			fx.rt.set(func(rt *fakeRuntime) {
				pid = rt.terms[1].cmd.Process.Pid
				killGroup(rt.terms[1].cmd)
			})
			eventually(t, func() bool { return !alive(pid) })
			fx.rt.srv.Publish("terminal.exited", map[string]any{"pane_id": "3", "terminal_id": "term-2", "server_generation": "gen-1"})
			eventually(t, func() bool { return len(alertRows(t, fx)) == 1 })
			if got := alertRows(t, fx)[0]; got.Ref != "a2" {
				t.Fatalf("alert = %+v", got)
			}
			if _, code := stop(); code != 0 {
				t.Fatalf("watch exit %d", code)
			}
			has(t, "attempt list", fx.h.ok("attempt", "list"), "a1,t1,claude,sonnet,running", "a2,t2,claude,sonnet,exited")
			if n := noted(t, fx, "attempt.unchecked"); n != 1 {
				t.Fatalf("attempt.unchecked events = %d, want 1 however often it is checked", n)
			}

			broken.Store(false)
			if out := fx.h.ok("attempt", "show", "a1"); strings.Contains(out, "terminal_check:") {
				t.Fatalf("attempt show still names a failed check: %s", out)
			}
			broken.Store(true)
			fx.h.ok("attempt", "list")
			if n := noted(t, fx, "attempt.unchecked"); n != 2 {
				t.Fatalf("attempt.unchecked events = %d, want one for each time it starts to fail", n)
			}
			fx.h.ok("attempt", "stop", "a1")
		})
	}
}

func TestAScreenThatStaysUnreadableStopsOnlyThatRead(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	var broken atomic.Bool
	broken.Store(true)
	fx.rt.srv.Handle("agent.read", failFor(&broken, "2", fx.rt.read))
	defer func(d time.Duration) { *cli.Reconnect = d }(*cli.Reconnect)
	*cli.Reconnect = time.Millisecond
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "done" })
	handled := watchedEvents(t, fx)
	stop := startWatch(t, fx, "--every", "1h")
	status := func(to string) {
		t.Helper()
		fx.rt.set(func(rt *fakeRuntime) { rt.status = to })
		subscribed := len(fx.rt.srv.Calls("events.subscribe"))
		fx.rt.srv.DropSubscribers()
		eventually(t, func() bool {
			return len(fx.rt.srv.Calls("events.subscribe")) > subscribed && fx.rt.srv.Subscribers() == 1
		})
		fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": to, "agent": "claude"})
		handled("pane.agent_status_changed", 1)
	}
	triedAgainAndAgain := func() {
		t.Helper()
		reads := len(fx.rt.srv.Calls("agent.read"))
		eventually(t, func() bool { return len(fx.rt.srv.Calls("agent.read")) >= reads+4 })
		if woken(fx, "attempt.quiet") {
			t.Fatal("a turn was recorded without its screen after a short failure")
		}
	}
	triedAgainAndAgain()
	status("working")
	fx.h.advance(time.Hour)
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "done" })
	fx.rt.srv.DropSubscribers()
	triedAgainAndAgain()
	fx.h.advance(3 * time.Minute)
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	eventually(t, func() bool { return fx.rt.srv.Subscribers() == 1 })
	if _, code := stop(); code != 0 {
		t.Fatalf("watch exit %d", code)
	}
}

func TestAWorkerThatStaysUncheckableWakesTheSupervisorOnce(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	var broken atomic.Bool
	fx.rt.srv.Handle("terminal.backend.validate", failFor(&broken, "term-1", fx.rt.validate))
	check := func(after time.Duration, bad bool, want int) {
		t.Helper()
		broken.Store(bad)
		fx.h.advance(after)
		fx.h.ok("attempt", "list")
		if n := noted(t, fx, "attempt.unreadable"); n != want {
			t.Fatalf("attempt.unreadable events = %d, want %d", n, want)
		}
	}
	check(0, true, 0)
	check(4*time.Minute, true, 0)
	check(0, false, 0)
	check(time.Minute, true, 0)
	check(4*time.Minute, true, 0)
	check(2*time.Minute, true, 1)
	check(time.Hour, true, 1)
	has(t, "wake", fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), "attempt.unreadable", "backend_fault")
	has(t, "attempt show", fx.h.ok("attempt", "show", "a1"), "terminal_check: \"luvus backend_fault: no answer")
	fx.h.ok("attempt", "stop", "a1")
}

func TestOneSlowTerminalDoesNotEndThePass(t *testing.T) {
	setWait(t, cli.LuvusTimeout, 2*time.Second)
	fx := twoWorkers(t)
	var slow atomic.Bool
	slow.Store(true)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	fx.rt.srv.Handle("terminal.backend.validate", func(params json.RawMessage) (any, error) {
		if slow.Load() && strings.Contains(string(params), `"term-1"`) {
			<-release
		}
		return fx.rt.validate(params)
	})
	has(t, "attempt list", fx.h.ok("attempt", "list"), "a1,t1,claude,sonnet,running", "a2,t2,claude,sonnet,running")
	has(t, "attempt show", fx.h.ok("attempt", "show", "a1"), "terminal_check: ", "i/o timeout")
	slow.Store(false)
	fx.h.ok("attempt", "stop", "a1")
}

func TestTimeWithoutChecksDoesNotCountTowardsUnreadable(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	var broken, away atomic.Bool
	var checks, refused atomic.Int64
	broken.Store(true)
	validate := failFor(&broken, "term-1", fx.rt.validate)
	fx.rt.srv.Handle("terminal.backend.validate", func(p json.RawMessage) (any, error) {
		checks.Add(1)
		return validate(p)
	})
	fx.rt.srv.Handle("events.subscribe", func(json.RawMessage) (any, error) {
		if away.Load() {
			refused.Add(1)
			return nil, fakeuhp.Drop
		}
		return map[string]any{"type": "subscription_started", "replayed": 0}, nil
	})
	passes := func() {
		t.Helper()
		want := checks.Load() + 3
		eventually(t, func() bool { return checks.Load() >= want })
	}
	unreadable := func(when string, want int) {
		t.Helper()
		if n := noted(t, fx, "attempt.unreadable"); n != want {
			t.Fatalf("%s: attempt.unreadable events = %d, want %d", when, n, want)
		}
	}
	fx.h.ok("attempt", "list")
	fx.h.advance(8 * time.Hour)
	startWatch(t, fx, "--every", "20ms")
	passes()
	unreadable("after a stopped watcher", 0)
	away.Store(true)
	fx.rt.srv.DropSubscribers()
	eventually(t, func() bool { return refused.Load() > 0 })
	fx.h.advance(8 * time.Hour)
	away.Store(false)
	eventually(t, func() bool { return fx.rt.srv.Subscribers() == 1 })
	passes()
	unreadable("after a time without Luvus", 0)
	for range 7 {
		fx.h.advance(50 * time.Second)
		passes()
	}
	unreadable("after 5 minutes of checks", 1)
}

func TestABadSupervisorTerminalDoesNotEndThePass(t *testing.T) {
	t.Parallel()
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	var broken atomic.Bool
	broken.Store(true)
	rt.srv.Handle("terminal.backend.validate", failFor(&broken, "term-1", rt.validate))
	h.ok("attempt", "list")
	has(t, "supervisor show", h.ok("supervisor", "show"), "running")
}
