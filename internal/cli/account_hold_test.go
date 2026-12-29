package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/luvus/fakeuhp"
)

const heldLine = "claude (default) is at your own share: 61% of the week used, 48% open: held until Mon 00:00"

func atShare(t *testing.T, h *harness) time.Time {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows gets no status line")
	}
	reset := h.clock().Add(110 * time.Hour)
	writeBudget(t, h, `{"claude":{"default":20}}`)
	usageReading(t, h, "default", 61, reset)
	return reset
}

func activeTask(h *harness, id int) string {
	h.t.Helper()
	h.ok("task", "add", "app", "Another task")
	ref := "t" + strconv.Itoa(id)
	h.ok("task", "start", ref)
	return ref
}

func TestAStartAndAMessageWaitAtTheOperatorsShare(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	h := fx.h
	fx.start()
	activeTask(h, 2)
	activeTask(h, 3)
	budgetFile := filepath.Join(h.vars["SECONDHAND_HOME"], "budget.json")
	refused := func(what string, code int, args []string, wants ...string) {
		t.Helper()
		out, errOut, got := h.run(args...)
		if got != code || out != "" {
			t.Fatalf("%s: exit %d, want %d: %s%s", what, got, code, out, errOut)
		}
		has(t, what, errOut, wants...)
	}
	send := []string{"attempt", "send", "--text", "go on", "a1"}
	anyway := []string{"attempt", "send", "--anyway", "--text", "go on", "a1"}
	typed := func(n int) {
		t.Helper()
		if got := fx.rt.prompts(); len(got) != n {
			t.Fatalf("typed %d messages, want %d: %q", len(got), n, got)
		}
	}

	h.ok(send...)
	atShare(t, h)
	refused("send", 3, send, heldLine, "nothing was sent, and a wake names a1", "--anyway")
	refused("start", 2, accountStart(fx, "t2"), heldLine+". Pass --anyway to go on now")
	typed(1)
	if _, err := os.Stat(h.worktree("t2-a2")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused start left a worktree: %v", err)
	}
	has(t, "orient", h.ok("orient"), "61% used, 48% open: held until Mon 00:00 (68% opens)")

	h.ok(anyway...)
	h.ok(accountStart(fx, "t2", "--anyway")...)
	refused("a send after --anyway", 3, send, heldLine)
	refused("a start after --anyway", 2, accountStart(fx, "t3"), heldLine)
	typed(2)

	writeBudget(t, h, `{"claude":{"default":40}}`)
	h.ok(send...)
	typed(3)
	writeBudget(t, h, `{"claude":{"default":20}}`)
	refused("the lower number", 3, send, heldLine)

	writeBudget(t, h, `{"claude":{"default":150}}`)
	refused("a start with a fault", 2, accountStart(fx, "t3"), budgetFile, "at most 100", "--anyway")
	h.ok(send...)
	typed(4)
	h.ok(accountStart(fx, "t3", "--anyway")...)

	activeTask(h, 4)
	if err := os.Remove(budgetFile); err != nil {
		t.Fatal(err)
	}
	h.ok(send...)
	typed(5)
	h.ok(accountStart(fx, "t4")...)
	lacks(t, "orient without the file", h.ok("orient"), "share")
}

func TestARefusalNamesTheLaterEndOfTheLimitAndTheShare(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name        string
		limit       time.Duration
		want, other string
	}{
		{"the share ends later", 3 * time.Hour, heldLine, "at its usage limit"},
		{"the limit ends later", 80 * time.Hour, "claude is at its usage limit", "your own share"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			fx.start()
			activeTask(fx.h, 2)
			atShare(t, fx.h)
			if err := openStore(t, fx.h).NoteAttemptLimited(context.Background(), 1, "You've hit your limit", "anthropic", fx.h.clock().Add(c.limit)); err != nil {
				t.Fatal(err)
			}
			_, errOut, code := fx.h.run(accountStart(fx, "t2")...)
			if code != 2 {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			has(t, c.name, errOut, c.want)
			lacks(t, c.name, errOut, c.other)
		})
	}
}

func watchTicks(t *testing.T, fx *attemptFixture) {
	t.Helper()
	checks := func() int { return len(fx.rt.srv.Calls("terminal.backend.validate")) }
	want := checks() + 16
	eventually(t, func() bool { return checks() >= want })
}

func TestAMessageOfHandWaitsForTheShareAndThenArrives(t *testing.T) {
	for _, c := range []struct {
		name string
		handed
		busy bool
	}{{"findings", findingsToAuthor, false}, {"a fix", fixToReviewer, false}, {"an answer", answerToWorker, false}, {"findings to a worker that stays busy", findingsToAuthor, true}} {
		t.Run(c.name, func(t *testing.T) {
			fx, st, after := c.fixture(t)
			atShare(t, fx.h)
			fx.rt.set(func(rt *fakeRuntime) {
				rt.status = "idle"
				rt.onPrompt = func() { rt.status = "working" }
			})
			stop := startWatch(t, fx, "--every", "20ms")
			c.send(fx)
			for range 3 {
				fx.h.advance(11 * time.Minute)
				watchTicks(t, fx)
			}
			if got := fx.rt.prompts(); len(got) != 0 {
				t.Fatalf("typed at the share: %q", got)
			}
			lacks(t, "wakes while held", wakeLines(fx, after), "order.failed")

			fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
			fx.h.advance(48 * time.Hour)
			watchTicks(t, fx)
			lacks(t, "a busy worker just after the opening", wakeLines(fx, after), "order.failed")
			if c.busy {
				fx.h.advance(11 * time.Minute)
				eventually(t, func() bool { return strings.Contains(wakeLines(fx, after), "order.failed") })
				return
			}
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
			eventually(t, func() bool { return lastDetail(t, st, "attempt.sent") != "" })
			stop()
			if got := fx.rt.prompts(); len(got) != 1 {
				t.Fatalf("typed %d messages after the opening: %q", len(got), got)
			}
			has(t, "attempt.sent", lastDetail(t, st, "attempt.sent"), c.to+": "+c.ref+", ")
		})
	}
}

func shareWakes(fx *attemptFixture) []string {
	var wakes []string
	for _, p := range fx.rt.prompts() {
		if strings.Contains(p, "limit.reset your own share") {
			wakes = append(wakes, p)
		}
	}
	return wakes
}

func emptyPanes(fx *attemptFixture) {
	fx.rt.srv.Handle("agent.read", func(params json.RawMessage) (any, error) {
		var p struct{ Target string }
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		fx.rt.mu.Lock()
		defer fx.rt.mu.Unlock()
		for _, term := range fx.rt.terms {
			if term.pane == p.Target {
				return map[string]any{"text": emptyBox, "content_revision": 1, "terminal_id": term.id}, nil
			}
		}
		return nil, fakeuhp.Fail{Code: "not_found", Message: "no pane " + p.Target}
	})
}

func TestTheOpeningWakeNamesTheWaitingWorkers(t *testing.T) {
	fx, _ := stallFleet(t, `,"stall":"off"`)
	h := fx.h
	fx.start()
	for id := 2; id <= 4; id++ {
		h.ok(accountStart(fx, activeTask(h, id))...)
	}
	activeTask(h, 5)
	st := openStore(t, h)
	atShare(t, h)
	emptyPanes(fx)
	fx.rt.set(func(rt *fakeRuntime) { rt.paneStatus = map[string]string{"6": "idle"} })
	h.ok("report", "add", "--attempt", "a2", "--status", "progress", "--text", "Half")
	if err := st.NoteAttemptLimited(context.Background(), 4, "You've hit your limit", "anthropic", h.clock().Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	stop := startWatch(t, fx, "--every", "20ms")
	for _, status := range []string{"working", "done"} {
		for _, pane := range []string{"3", "4", "5"} {
			publishStatus(fx, pane, status)
		}
		watchTicks(t, fx)
		h.advance(time.Minute)
	}
	eventually(t, func() bool { return lastDetail(t, st, "attempt.quiet") == "a2: turn ended; reported r1 progress" })
	eventually(t, func() bool { return lastDetail(t, st, "attempt.limited") == "a3: waits at your own share" })
	has(t, "orient", h.ok("orient"), "a1 running limited: waits at your own share", "a3 running limited: waits at your own share")
	if _, _, code := h.run("attempt", "send", "--text", "go on", "a3"); code != 3 {
		t.Fatalf("send at the share: exit %d", code)
	}
	if _, _, code := h.run(accountStart(fx, "t5")...); code != 2 {
		t.Fatalf("start at the share: exit %d", code)
	}
	h.advance(3 * time.Hour)
	eventually(t, func() bool { return len(limitWakes(fx)) == 1 })
	stop()
	stop = startWatch(t, fx, "--every", "20ms")
	watchTicks(t, fx)
	if got := shareWakes(fx); len(got) != 0 {
		t.Fatalf("an opening wake while held: %q", got)
	}
	for _, p := range fx.rt.prompts() {
		if strings.Contains(p, "reminder") {
			t.Fatalf("a reminder at the share: %q", p)
		}
	}

	h.advance(48 * time.Hour)
	eventually(t, func() bool { return len(shareWakes(fx)) == 1 })
	watchTicks(t, fx)
	stop()
	got := shareWakes(fx)
	if len(got) != 1 {
		t.Fatalf("opening wakes = %q", got)
	}
	has(t, "wake", got[0], "limit.reset your own share of claude (default) is open again: waiting a1, a3 (message not sent); not started t5")
	lacks(t, "wake", got[0], "continues by itself", "a2", "a4")
}

func TestNoStallWakeAsksForAWorkerWhileTheDefaultAccountIsHeld(t *testing.T) {
	fx, _ := stallFleet(t, "")
	fx.start()
	atShare(t, fx.h)
	emptyPanes(fx)
	st := openStore(t, fx.h)
	startWatch(t, fx, "--every", "30ms")
	for _, status := range []string{"working", "done"} {
		publishStatus(fx, "3", status)
		watchTicks(t, fx)
		fx.h.advance(time.Minute)
	}
	eventually(t, func() bool { return lastDetail(t, st, "attempt.limited") == "a1: waits at your own share" })
	stallTick(t, fx)
	noStall(t, fx)
	has(t, "a message to the supervisor", fx.h.ok("supervisor", "send", "--text", "hello"), "delivered: yes")
	writeBudget(t, fx.h, `{"claude":{"default":150}}`)
	stallTick(t, fx)
	fx.h.advance(time.Hour)
	eventually(t, func() bool { return stalls(fx) == 1 })
}

func TestAFaultInTheBudgetIsNoOpening(t *testing.T) {
	fx, _ := stallFleet(t, `,"stall":"off"`)
	h := fx.h
	fx.start()
	activeTask(h, 2)
	atShare(t, h)
	emptyPanes(fx)
	if _, _, code := h.run("attempt", "send", "--text", "go on", "a1"); code != 3 {
		t.Fatalf("send at the share: exit %d", code)
	}
	if _, _, code := h.run(accountStart(fx, "t2")...); code != 2 {
		t.Fatalf("start at the share: exit %d", code)
	}
	startWatch(t, fx, "--every", "20ms")
	for _, text := range []string{`{"claude":{"default":150}}`, `{"cla`, `{"claude":{"default":20}}`} {
		writeBudget(t, h, text)
		watchTicks(t, fx)
		if got := shareWakes(fx); len(got) != 0 {
			t.Fatalf("budget.json %s opened the share: %q", text, got)
		}
	}
	h.advance(48 * time.Hour)
	eventually(t, func() bool { return len(shareWakes(fx)) == 1 })
	has(t, "wake", shareWakes(fx)[0], "is open again: waiting a1 (message not sent); not started t2")
}
