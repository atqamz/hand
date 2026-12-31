package cli_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
)

func TestTheHostHearsOfARunnersWorkerAsOfItsOwn(t *testing.T) {
	old := *cli.RunnerWatchEvery
	*cli.RunnerWatchEvery = 20 * time.Millisecond
	t.Cleanup(func() { *cli.RunnerWatchEvery = old })
	p := joinRunner(t)
	h, rt := p.host.h, p.machine.rt
	handled := watchedEvents(t, p.machine)
	p.machine.h.ok("runner", "project", "add", "app", p.checkout)
	log := startRunner(t, p.machine.h)
	connected := func() bool { return strings.Contains(h.ok("runner", "list"), "laptop,connected") }
	eventually(t, connected)
	h.ok(p.start...)
	eventually(t, func() bool { return rt.srv.Subscribers() > 0 })

	st := openStore(t, h)
	seq, err := st.LastEventSeq(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	after := strconv.FormatInt(seq, 10)
	rt.set(func(rt *fakeRuntime) { rt.onPrompt = func() { rt.status = "working" } })
	publish := func(status, screen string) {
		t.Helper()
		rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = status, screen })
		rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": status, "agent": "claude"})
		handled("pane.agent_status_changed", 1)
	}
	seen := func() []string {
		t.Helper()
		events, err := st.EventsAfter(context.Background(), seq, []string{"attempt.blocked", "attempt.working", "attempt.sent", "attempt.quiet", "attempt.idle", "attempt.limited", "attempt.exited", "attempt.interrupted", "attempt.failed", "limit.reset", "order.failed", "runner.rejected"}, 100)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range events {
			detail, _, _ := strings.Cut(e.Detail, ", ")
			detail, _, _ = strings.Cut(detail, "; recorded")
			out = append(out, e.Kind+" "+strings.TrimSpace(detail))
		}
		return out
	}
	var want []string
	defer func() {
		if t.Failed() {
			t.Logf("the host has\n%s\nwant\n%s\n%s", strings.Join(seen(), "\n"), strings.Join(want, "\n"), log())
		}
	}()
	reaches := func(more ...string) {
		t.Helper()
		want = append(want, more...)
		eventually(t, func() bool { return slices.Equal(seen(), want) })
	}

	rt.set(func(rt *fakeRuntime) { rt.hint = "Do you want to proceed?" })
	publish("blocked", "Do you want to proceed?\n❯ 1. Yes\n  2. No\n"+emptyBox)
	reaches("attempt.blocked a1: Do you want to proceed?")
	has(t, "wake", wakeLines(p.host, after), ",attempt.blocked,t1,")

	p.proxy.cut(true)
	eventually(t, func() bool { return strings.Contains(log(), "trying again") })
	publish("working", emptyBox)
	publish("done", emptyBox)
	eventually(t, func() bool { return len(rt.prompts()) == 1 })
	publish("working", emptyBox)
	publish("done", emptyBox)
	if sent := rt.prompts(); len(sent) != 1 || !strings.HasPrefix(sent[0], "[hand v1 reminder] ") {
		t.Fatalf("typed %q", sent)
	}
	reaches()
	p.proxy.set(func() { p.proxy.lose = true })
	p.proxy.cut(false)
	eventually(t, func() bool { return p.proxy.lost() && connected() })
	reaches("attempt.working a1:", "attempt.quiet a1: turn ended without a new report; Hand reminds it", "attempt.sent a1: reminder", "attempt.quiet a1: turn ended without a new report")
	if out := wakeLines(p.host, after); strings.Contains(out, "attempt.blocked") || strings.Count(out, ",attempt.quiet,t1,") != 2 {
		t.Fatalf("wake = %s", out)
	}

	publish("working", emptyBox)
	publish("done", "  ⎿  "+sessionLimit+"\n"+emptyBox)
	reaches("attempt.working a1:", "attempt.limited a1: "+sessionLimit+" (~2026-09-26T23:10:00Z)")
	p.machine.h.advance(24 * time.Hour)
	reaches("limit.reset claude on runner laptop reset at 2026-09-26T23:10:00Z: waiting a1 (continues by itself)")

	rt.exitAll()
	rt.srv.Publish("terminal.exited", map[string]any{"pane_id": "2", "terminal_id": "term-1", "server_generation": "gen-1", "detail": map[string]any{"exit_code": 3, "signal": nil}})
	reaches("attempt.exited a1: terminal exited (code 3)")
	if typed := rt.prompts(); len(typed) != 1 {
		t.Fatalf("typed %q", typed)
	}
}
