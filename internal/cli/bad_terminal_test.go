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

func unchecked(t *testing.T, fx *attemptFixture) int {
	t.Helper()
	events, _, err := openStore(t, fx.h).AttemptEvents(context.Background(), 1, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range events {
		if e.Kind == "attempt.unchecked" {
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
			fx.rt.set(func(rt *fakeRuntime) { killGroup(rt.terms[1].cmd) })
			fx.rt.srv.Publish("terminal.exited", map[string]any{"pane_id": "3", "terminal_id": "term-2", "server_generation": "gen-1"})
			eventually(t, func() bool { return len(alertRows(t, fx)) == 1 })
			if got := alertRows(t, fx)[0]; got.Ref != "a2" {
				t.Fatalf("alert = %+v", got)
			}
			if _, code := stop(); code != 0 {
				t.Fatalf("watch exit %d", code)
			}
			has(t, "attempt list", fx.h.ok("attempt", "list"), "a1,t1,claude,sonnet,running", "a2,t2,claude,sonnet,exited")
			if n := unchecked(t, fx); n != 1 {
				t.Fatalf("attempt.unchecked events = %d, want 1 however often it is checked", n)
			}

			broken.Store(false)
			if out := fx.h.ok("attempt", "show", "a1"); strings.Contains(out, "terminal_check:") {
				t.Fatalf("attempt show still names a failed check: %s", out)
			}
			broken.Store(true)
			fx.h.ok("attempt", "list")
			if n := unchecked(t, fx); n != 2 {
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
	stop := startWatch(t, fx, "--every", "1h")
	eventually(t, func() bool { return len(fx.rt.srv.Calls("agent.read")) >= 2 })
	if woken(fx, "attempt.quiet") {
		t.Fatal("a turn was recorded without its screen after a short failure")
	}
	fx.h.advance(3 * time.Minute)
	eventually(t, func() bool { return woken(fx, "attempt.quiet") })
	eventually(t, func() bool { return fx.rt.srv.Subscribers() == 1 })
	if _, code := stop(); code != 0 {
		t.Fatalf("watch exit %d", code)
	}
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
