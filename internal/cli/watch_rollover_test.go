package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/state"
)

const rolloverBudget = 30 * time.Second

type rolloverFixture struct {
	*attemptFixture
	notify string
}

func newRolloverFixture(t *testing.T, supervisor string) *rolloverFixture {
	t.Helper()
	fx := newAttemptFixture(t)
	notify := filepath.Join(t.TempDir(), "notify.log")
	fakebin.Install(t, fx.h.vars["PATH"], "hand-notify", "notifyenv", map[string]string{"log": notify})
	policy := `{"notify":["hand-notify"],"stall":"off"` + supervisor + `}`
	if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	setWait(t, cli.RolloverWait, rolloverBudget)
	setWait(t, cli.RolloverPoll, 10*time.Millisecond)
	setWait(t, cli.RolloverStill, 10*time.Minute)
	startClaudeSupervisor(fx.h)
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	return &rolloverFixture{fx, notify}
}

func (fx *rolloverFixture) session() string {
	fx.h.t.Helper()
	m := regexp.MustCompile(`session: (\S+)`).FindStringSubmatch(fx.h.ok("supervisor", "show"))
	if m == nil {
		fx.h.t.Fatal("supervisor show names no session")
	}
	return m[1]
}

func writeContext(home, session string, tokens int) error {
	path := filepath.Join(home, ".claude", "projects", "p", session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	line := `{"type":"assistant","timestamp":"2026-09-26T00:00:01Z","message":{"model":"claude-sonnet-5-5","usage":{"input_tokens":` + strconv.Itoa(tokens) + `,"cache_creation_input_tokens":0,"cache_read_input_tokens":0},"content":[]}}` + "\n"
	return os.WriteFile(path, []byte(line), 0o644)
}

func writeTranscript(home, session string, lines ...string) error {
	path := filepath.Join(home, ".claude", "projects", "p", session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

func (fx *rolloverFixture) context(session string, tokens int) {
	fx.h.t.Helper()
	if err := writeContext(fx.h.vars["HOME"], session, tokens); err != nil {
		fx.h.t.Fatal(err)
	}
}

func (fx *rolloverFixture) freshSessionsHold(tokens int) {
	home := fx.h.vars["HOME"]
	fx.rt.set(func(rt *fakeRuntime) {
		rt.onCreate = func(call createCall) {
			for i, a := range call.Command {
				if a == "--session-id" && i+1 < len(call.Command) {
					_ = writeContext(home, call.Command[i+1], tokens)
				}
			}
		}
	})
}

func (fx *rolloverFixture) writesNote() {
	note := filepath.Join(fx.h.home, "memory", "handoff.md")
	fx.rt.set(func(rt *fakeRuntime) {
		rt.onPrompt = func() {
			if p := rt.sent[len(rt.sent)-1]; strings.HasPrefix(p, "[hand v1 rollover]") {
				_ = os.WriteFile(note, []byte(fmt.Sprintf("# Handoff\nt1: wait for CI %d\n", len(rt.sent))), 0o644)
			}
		}
	})
}

func (fx *rolloverFixture) asked() int {
	n := 0
	for _, p := range fx.rt.prompts() {
		if strings.HasPrefix(p, "[hand v1 rollover]") {
			n++
		}
	}
	return n
}

func (fx *rolloverFixture) askTries() int {
	n := 0
	for _, call := range fx.rt.srv.Calls("agent.prompt") {
		if strings.Contains(string(call), "[hand v1 rollover]") {
			n++
		}
	}
	return n
}

func (fx *rolloverFixture) idle(t *testing.T) {
	t.Helper()
	want := explains(fx.rt) + 8
	eventuallyWithin(t, rolloverBudget, func() bool { return explains(fx.rt) >= want })
}

func (fx *rolloverFixture) advanceUntil(t *testing.T, step time.Duration, ok func() bool) {
	t.Helper()
	eventuallyWithin(t, rolloverBudget, func() bool {
		if ok() {
			return true
		}
		fx.h.advance(step)
		return false
	})
}

func (fx *rolloverFixture) runningSupervisor(t *testing.T) bool {
	t.Helper()
	for _, s := range fx.supervisors(t) {
		if s.Status == state.AttemptRunning {
			return true
		}
	}
	return false
}

func (fx *rolloverFixture) supervisors(t *testing.T) []state.Supervisor {
	t.Helper()
	st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), fx.h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sups, err := st.Supervisors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return sups
}

func (fx *rolloverFixture) rolledOver(t *testing.T) []string {
	t.Helper()
	st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), fx.h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	events, err := st.RecentEventsOf(context.Background(), []string{"supervisor.rolled_over"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		out = append(out, e.Detail)
	}
	return out
}

func rolloverAlerts(log string) []string {
	b, _ := os.ReadFile(log)
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "supervisor.rollover|") {
			out = append(out, line)
		}
	}
	return out
}

func TestRolloverStartsAFreshSessionOnceTheSupervisorIsOverTheLimitAndStill(t *testing.T) {
	fx := newRolloverFixture(t, "")
	old := fx.session()
	fx.context(old, 350000)
	fx.writesNote()
	stop := startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	if n := fx.asked(); n != 0 {
		t.Fatalf("asked for a handoff note %d times before the supervisor was still", n)
	}
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.rolledOver(t)) == 1 })
	stop()

	if n := fx.asked(); n != 1 {
		t.Fatalf("asked for a handoff note %d times", n)
	}
	var ask string
	for _, p := range fx.rt.prompts() {
		if strings.HasPrefix(p, "[hand v1 rollover]") {
			ask = p
		}
	}
	note := filepath.Join(fx.h.home, "memory", "handoff.md")
	has(t, "request", ask, "350k tokens", "300k", note, "`done`", "`hand task list --status inbox --limit 500`", "any other question, list or options you put to them that they have not answered, word for word", "`hand task add --offer --goal-file PATH PROJECT TITLE`", "never shortened", "Write that file with your file tool, not the shell", "keep backticks and `$` out of the title", "one you could not record goes in it word for word")
	sups := fx.supervisors(t)
	if sups[0].Status != state.AttemptStopped || !sups[1].Live() || sups[1].Harness != "claude" || sups[1].Model != "sonnet" || sups[1].Effort != "low" || sups[1].Session == old {
		t.Fatalf("supervisors = %+v", sups)
	}
	first := fx.rt.lastCreate().Command
	prompt := first[len(first)-1]
	has(t, "first message", prompt, "run `hand orient` now", "You continue s1, which Hand ended at 350k tokens of context: run the full `hand orient`, then read `"+note+"`")
	lacks(t, "first message", prompt, "last turns")
	if n := strings.Count(prompt, "history search WORDS"); n != 1 || !strings.Contains(prompt, "`hand history search WORDS` finds") {
		t.Fatalf("the first message names the search %d times: %q", n, prompt)
	}
	if _, err := os.Stat(filepath.Join(fx.h.home, "memory", "last-turns.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("last-turns.md after a session with no conversation: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fx.h.home, "memory", "archive")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an archive for a rollover without an old note: %v", err)
	}
	events := fx.rolledOver(t)
	if len(events) != 1 || events[0] != "s2: continues s1 (session "+old+", 350000 tokens); new session "+sups[1].Session {
		t.Fatalf("events = %q", events)
	}
}

func TestRolloverCarriesTheLastTurnsWhenTheNoteOmitsAnOffer(t *testing.T) {
	fx := newRolloverFixture(t, "")
	old := fx.session()
	offer := "Three candidates for the next experiment:\n1. Amber Kiln\n2. Birch Ferry\n3. Cobalt Loom\nWhich one should I brief?"
	text, _ := json.Marshal(offer)
	if err := writeTranscript(fx.h.vars["HOME"], old,
		`{"type":"user","timestamp":"2026-09-26T00:00:01Z","message":{"content":"Suggest the next experiment."}}`,
		`{"type":"assistant","timestamp":"2026-09-26T00:00:02Z","message":{"id":"m1","model":"claude-sonnet-5-5","stop_reason":"end_turn","usage":{"input_tokens":350000,"cache_creation_input_tokens":0,"cache_read_input_tokens":0},"content":[{"type":"text","text":`+string(text)+`}]}}`,
	); err != nil {
		t.Fatal(err)
	}
	fx.writesNote()
	transcriptPath := filepath.Join(fx.h.vars["HOME"], ".claude", "projects", "p", old+".jsonl")
	fx.rt.set(func(rt *fakeRuntime) {
		noteWriter := rt.onPrompt
		rt.onPrompt = func() {
			noteWriter()
			p := rt.sent[len(rt.sent)-1]
			if !strings.HasPrefix(p, "[hand v1 rollover]") {
				return
			}
			ask, _ := json.Marshal(p)
			f, err := os.OpenFile(transcriptPath, os.O_APPEND|os.O_WRONLY, 0o644)
			if err != nil {
				return
			}
			defer f.Close()
			fmt.Fprintln(f, `{"type":"user","timestamp":"2026-09-26T00:00:03Z","message":{"content":`+string(ask)+`}}`)
			fmt.Fprintln(f, `{"type":"assistant","timestamp":"2026-09-26T00:00:04Z","message":{"id":"m2","model":"claude-sonnet-5-5","stop_reason":"end_turn","usage":{"input_tokens":350000,"cache_creation_input_tokens":0,"cache_read_input_tokens":0},"content":[{"type":"text","text":"done"}]}}`)
		}
	})
	stop := startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.rolledOver(t)) == 1 })
	stop()

	source, _ := os.ReadFile(transcriptPath)
	has(t, "source transcript", string(source), "[hand v1 rollover]", `"text":"done"`)
	note, _ := os.ReadFile(filepath.Join(fx.h.home, "memory", "handoff.md"))
	lacks(t, "handoff note", string(note), "Amber Kiln", "Birch Ferry", "Cobalt Loom")
	tailPath := filepath.Join(fx.h.home, "memory", "last-turns.md")
	tail, err := os.ReadFile(tailPath)
	if err != nil {
		t.Fatal(err)
	}
	has(t, "last turns", string(tail), "# Last turns of s1", "## operator, 2026-09-26T00:00:01Z", "Suggest the next experiment.", "1. Amber Kiln", "2. Birch Ferry", "3. Cobalt Loom", "Which one should I brief?")
	lacks(t, "last turns", string(tail), "asked for a handoff note", "[hand v1 rollover]", "done")
	if len(tail) > 4096 {
		t.Fatalf("last-turns.md is %d bytes", len(tail))
	}
	first := fx.rt.lastCreate().Command
	prompt := first[len(first)-1]
	m := regexp.MustCompile("read `([^`]*last-turns\\.md)`").FindStringSubmatch(prompt)
	if m == nil || filepath.Clean(m[1]) != filepath.Clean(tailPath) {
		t.Fatalf("the first message does not name %s: %q", tailPath, prompt)
	}
	named, err := os.ReadFile(m[1])
	if err != nil || !strings.Contains(string(named), "Cobalt Loom") {
		t.Fatalf("the file the first message names does not hold the offer: %v", err)
	}
	lacks(t, "first message", prompt, "Cobalt Loom")
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(tailPath); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("last-turns.md mode: %v, %v", info, err)
		}
	}
	names := []string{}
	entries, _ := os.ReadDir(filepath.Join(fx.h.home, "memory"))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	for _, want := range []string{"handoff.md", "last-turns.md"} {
		if !slices.Contains(names, want) {
			t.Fatalf("memory/ holds %q", names)
		}
	}
	for _, name := range names {
		lacks(t, "memory entry", name, ".last-turns.md-")
	}
	events := fx.rolledOver(t)
	if len(events) != 1 || strings.Contains(events[0], "last-turns") {
		t.Fatalf("events = %q", events)
	}
}

func TestRolloverStillRollsOverWhenTheTailIsEmpty(t *testing.T) {
	fx := newRolloverFixture(t, "")
	old := fx.session()
	fx.context(old, 350000)
	stale := filepath.Join(fx.h.home, "memory", "last-turns.md")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("# Last turns of s0\nOld Offer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.writesNote()
	stop := startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.rolledOver(t)) == 1 })
	stop()

	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the stale last-turns.md stays: %v", err)
	}
	first := fx.rt.lastCreate().Command
	lacks(t, "first message", first[len(first)-1], "last turns")
	if n := fx.asked(); n != 1 {
		t.Fatalf("asked %d times", n)
	}
}

func TestRolloverDoesNothingUnderTheLimitBusyOrWhenTurnedOff(t *testing.T) {
	for _, c := range []struct {
		name, policy string
		tokens       int
		status       string
	}{
		{"under the limit", "", 299999, "idle"},
		{"busy", "", 350000, "working"},
		{"turned off", `,"supervisor":{"rollover_tokens":0}`, 5000000, "idle"},
		{"a lower limit not reached", `,"supervisor":{"rollover_tokens":400000}`, 350000, "idle"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := newRolloverFixture(t, c.policy)
			fx.context(fx.session(), c.tokens)
			fx.rt.set(func(rt *fakeRuntime) { rt.status = c.status })
			startWatch(t, fx.attemptFixture, "--every", "30ms")
			fx.idle(t)
			fx.h.advance(time.Hour)
			fx.idle(t)
			if n, sups := fx.asked(), fx.supervisors(t); n != 0 || len(sups) != 1 || !sups[0].Live() {
				t.Fatalf("asked %d times, supervisors = %+v", n, sups)
			}
		})
	}
}

func TestRolloverUsesTheConfiguredLimit(t *testing.T) {
	fx := newRolloverFixture(t, `,"supervisor":{"rollover_tokens":1000}`)
	fx.context(fx.session(), 1500)
	fx.writesNote()
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.supervisors(t)) == 2 })
	has(t, "request", fx.rt.prompts()[0], "1k tokens", "1k Hand keeps")
}

func TestRolloverKeepsTheSupervisorAndAlertsOnceWithoutANote(t *testing.T) {
	fx := newRolloverFixture(t, "")
	setWait(t, cli.RolloverWait, 300*time.Millisecond)
	fx.context(fx.session(), 350000)
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(rolloverAlerts(fx.notify)) == 1 })
	fx.idle(t)
	fx.h.advance(2 * time.Hour)
	fx.idle(t)
	if n, sups, alerts := fx.asked(), fx.supervisors(t), rolloverAlerts(fx.notify); n != 1 || len(sups) != 1 || !sups[0].Live() || len(alerts) != 1 || !strings.Contains(alerts[0], "s1 holds 350k tokens, over the rollover limit of 300k, and it wrote no handoff note in 300ms") {
		t.Fatalf("asked %d times, supervisors = %+v, alerts = %q", n, sups, alerts)
	}
	if got := fx.rolledOver(t); len(got) != 0 {
		t.Fatalf("events = %q", got)
	}
}

func TestRolloverIgnoresAnOldNoteAndWaitsForANewOne(t *testing.T) {
	fx := newRolloverFixture(t, "")
	setWait(t, cli.RolloverWait, 300*time.Millisecond)
	note := filepath.Join(fx.h.home, "memory", "handoff.md")
	if err := os.WriteFile(note, []byte("# old handoff\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.context(fx.session(), 350000)
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(rolloverAlerts(fx.notify)) == 1 })
	if sups := fx.supervisors(t); len(sups) != 1 || !sups[0].Live() {
		t.Fatalf("supervisors = %+v", sups)
	}
	copies, err := filepath.Glob(filepath.Join(fx.h.home, "memory", "archive", "handoffs", "handoff-*.md"))
	if err != nil || len(copies) != 1 {
		t.Fatalf("copies of the old note = %q, %v", copies, err)
	}
	if body, err := os.ReadFile(copies[0]); err != nil || string(body) != "# old handoff\n" {
		t.Fatalf("copy = %q, %v", body, err)
	}
}

func TestRolloverWaitsForAnUpdate(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.writesNote()
	lock, err := os.OpenFile(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "update.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if ok, err := flock.Lock(lock, false); !ok || err != nil {
		t.Fatalf("lock = %v, %v", ok, err)
	}
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.h.advance(10 * time.Minute)
	fx.idle(t)
	if n := fx.asked(); n != 0 {
		t.Fatalf("asked %d times while hand update ran", n)
	}
	if err := flock.Release(lock); err != nil {
		t.Fatal(err)
	}
	fx.idle(t)
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.supervisors(t)) == 2 })
}

func TestRolloverWaitsForAQueuedMessage(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.writesNote()
	fx.rt.set(func(rt *fakeRuntime) { rt.ready = false })
	fx.h.ok("supervisor", "send", "--text", "operator words")
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.h.advance(10 * time.Minute)
	fx.idle(t)
	if n := fx.askTries(); n != 0 {
		t.Fatalf("tried to send %d prompts while a message waited", n)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.ready = true })
	fx.idle(t)
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.rolledOver(t)) == 1 })
	prompts := fx.rt.prompts()
	if len(prompts) < 2 || prompts[0] != "operator words" {
		t.Fatalf("prompts = %q", prompts)
	}
}

func TestRolloverDoesNotTypeWhileAResumeNoteIsHeld(t *testing.T) {
	setWait(t, cli.SettleQuiet, 10*time.Millisecond)
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.writesNote()
	no, _ := claudeScreen(t, claudeRepository, "/home/me/app", "Opened from "+fx.h.home)
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = no })
	if err := openStore(t, fx.h).NoteSupervisor(context.Background(), 1, "note_held", "[hand v1 resume] you are now s1"); err != nil {
		t.Fatal(err)
	}
	want := explains(fx.rt) + 40
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.rt.prompts()) > 0 || explains(fx.rt) >= want })
	if got := fx.rt.prompts(); len(got) != 0 {
		t.Fatalf("typed %q into an open trust screen", got)
	}
}

func (fx *rolloverFixture) duringAsk(act func(rt *fakeRuntime, st *state.Store)) {
	st := openStore(fx.h.t, fx.h)
	note := filepath.Join(fx.h.home, "memory", "handoff.md")
	fx.rt.set(func(rt *fakeRuntime) {
		rt.onPrompt = func() {
			if p := rt.sent[len(rt.sent)-1]; strings.HasPrefix(p, "[hand v1 rollover]") {
				_ = os.WriteFile(note, []byte(fmt.Sprintf("# Handoff\nt1: wait for CI %d\n", len(rt.sent))), 0o644)
				act(rt, st)
			}
		}
	})
}

func (fx *rolloverFixture) alertedOnce(t *testing.T, want ...string) {
	t.Helper()
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(rolloverAlerts(fx.notify)) >= 1 })
	if fx.runningSupervisor(t) {
		fx.idle(t)
	}
	alerts := rolloverAlerts(fx.notify)
	if len(alerts) != 1 {
		t.Fatalf("alerts = %q", alerts)
	}
	has(t, "alert", alerts[0], want...)
}

func TestRolloverSendsAMessageAndAWakeFromTheExchangeToTheFreshSession(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.duringAsk(func(_ *fakeRuntime, st *state.Store) {
		ctx := context.Background()
		_, _ = st.AddSupervisorInput(ctx, "operator words")
		_ = st.NoteSupervisor(ctx, 1, "stalled", "new wake")
	})
	if err := openStore(t, fx.h).NoteSupervisor(context.Background(), 1, "stalled", "old wake"); err != nil {
		t.Fatal(err)
	}
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	eventuallyWithin(t, rolloverBudget, func() bool { return strings.Contains(strings.Join(fx.rt.prompts(), "\n"), "old wake") })
	fx.idle(t)
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.rolledOver(t)) == 1 })
	eventuallyWithin(t, rolloverBudget, func() bool {
		all := strings.Join(fx.rt.prompts(), "\n")
		return strings.Contains(all, "operator words") && strings.Contains(all, "new wake")
	})
	fx.idle(t)
	if n, alerts := fx.asked(), rolloverAlerts(fx.notify); n != 1 || len(alerts) != 0 {
		t.Fatalf("asked %d times, alerts = %q", n, alerts)
	}
	if got := strings.Count(strings.Join(fx.rt.prompts(), "\n"), "old wake"); got != 1 {
		t.Fatalf("the old wake reached a session %d times", got)
	}
	sups := fx.supervisors(t)
	if len(sups) != 2 || sups[1].WakeCursor <= sups[0].WakeCursor {
		t.Fatalf("supervisors = %+v", sups)
	}
}

func TestRolloverWaitsForAQueuedWake(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.writesNote()
	fx.rt.set(func(rt *fakeRuntime) { rt.ready = false })
	if err := openStore(t, fx.h).NoteSupervisor(context.Background(), 1, "stalled", "waited too long"); err != nil {
		t.Fatal(err)
	}
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.h.advance(10 * time.Minute)
	fx.idle(t)
	if n := fx.askTries(); n != 0 {
		t.Fatalf("tried to send %d prompts while a wake waited", n)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.ready = true })
	fx.idle(t)
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.rolledOver(t)) == 1 })
}

func TestRolloverWaitsWhileTheScreenKeepsChanging(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.writesNote()
	revisions := make([]int64, 5000)
	for i := range revisions {
		revisions[i] = int64(i + 1)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.revisions = revisions })
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.h.advance(10 * time.Minute)
	fx.idle(t)
	if n := fx.asked(); n != 0 {
		t.Fatalf("asked %d times while the screen changed", n)
	}
}

func TestRolloverStartsNothingAgainWithinTheCooldown(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.freshSessionsHold(350000)
	fx.writesNote()
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.rolledOver(t)) == 1 })
	fx.idle(t)
	fx.h.advance(11 * time.Minute)
	fx.idle(t)
	if n, sups := fx.asked(), fx.supervisors(t); n != 1 || len(sups) != 2 {
		t.Fatalf("asked %d times within the cooldown, supervisors = %+v", n, sups)
	}
	fx.advanceUntil(t, time.Hour, func() bool { return len(fx.rolledOver(t)) == 2 })
}

func TestRolloverKeepsTheSupervisorWhenTheBoardGenerationIsStale(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.writesNote()
	writeGeneration(t, fx.h, "dead 1")
	fx.h.vars["HAND_GENERATION"] = "dead 1"
	writeGeneration(t, fx.h, "live 2")
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.alertedOnce(t, "s1 holds 350k tokens", "board generation live 2", "started under dead 1", "nothing was closed", "will not ask it again")
	fx.h.advance(2 * time.Hour)
	fx.idle(t)
	if n, sups := fx.asked(), fx.supervisors(t); n != 0 || fx.askTries() != 0 || len(sups) != 1 || !sups[0].Live() || len(rolloverAlerts(fx.notify)) != 1 {
		t.Fatalf("asked %d times, supervisors = %+v", n, sups)
	}
}

func TestRolloverAsksNothingWhenTheHarnessIsGone(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.writesNote()
	if err := os.Remove(filepath.Join(fx.h.vars["PATH"], exe("", "claude"))); err != nil {
		t.Fatal(err)
	}
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.alertedOnce(t, "s1 holds 350k tokens", "Hand cannot start a fresh session", "will not ask it again")
	if n, sups := fx.asked(), fx.supervisors(t); n != 0 || len(sups) != 1 || !sups[0].Live() {
		t.Fatalf("asked %d times, supervisors = %+v", n, sups)
	}
}

func TestRolloverResumesTheOldSessionWhenTheFreshOneCannotStart(t *testing.T) {
	fx := newRolloverFixture(t, "")
	old := fx.session()
	fx.context(old, 350000)
	fx.duringAsk(func(rt *fakeRuntime, _ *state.Store) { rt.createFail, rt.createFails = "create_refused", 1 })
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.alertedOnce(t, "s1 wrote its handoff note", "the fresh session did not start: s2 did not start, because", "resumed s1 as s3", "will not ask it again")
	fx.h.advance(2 * time.Hour)
	fx.idle(t)
	sups := fx.supervisors(t)
	if len(sups) != 3 || sups[0].Status != state.AttemptStopped || sups[1].Status != state.AttemptFailed || !sups[2].Live() || sups[2].Session != old {
		t.Fatalf("supervisors = %+v", sups)
	}
	if n := fx.asked(); n != 1 {
		t.Fatalf("asked %d times", n)
	}
}

func TestRolloverKeepsTheSupervisorWhenTheAccountsFileBecomesFaulty(t *testing.T) {
	fx := newRolloverFixture(t, "")
	old := fx.session()
	fx.context(old, 350000)
	fx.h.vars["CLAUDE_CONFIG_DIR"] = filepath.Join(fx.h.vars["HOME"], ".claude")
	file := filepath.Join(fx.h.vars["SECONDHAND_HOME"], "accounts.json")
	fx.duringAsk(func(*fakeRuntime, *state.Store) { _ = os.WriteFile(file, []byte("{"), 0o600) })
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.alertedOnce(t, "it wrote its handoff note", "accounts.json", "nothing was stopped")
	lacks(t, "alert", strings.Join(rolloverAlerts(fx.notify), "\n"), file)
	if sups := fx.supervisors(t); len(sups) != 1 || !sups[0].Live() || sups[0].Session != old {
		t.Fatalf("supervisors = %+v", sups)
	}
}

func TestRolloverStandsDownForASwitchRequestedDuringTheExchange(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.duringAsk(func(_ *fakeRuntime, st *state.Store) {
		_, _ = st.SetSupervisorSwitch(context.Background(), 1, "opus", "high")
	})
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.supervisors(t)) == 2 })
	fx.idle(t)
	sups := fx.supervisors(t)
	if n := fx.asked(); n != 1 || len(fx.rolledOver(t)) != 0 || sups[1].Model != "opus" || sups[1].Effort != "high" || sups[1].Session != sups[0].Session {
		t.Fatalf("asked %d times, supervisors = %+v", n, sups)
	}
}

func TestRolloverRetriesAnAskThatFailsTwice(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.writesNote()
	fx.rt.set(func(rt *fakeRuntime) { rt.promptFail, rt.promptFails = "agent_busy", 2 })
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.rolledOver(t)) == 1 })
	if n, tries := len(rolloverAlerts(fx.notify)), fx.askTries(); n != 0 || tries != 3 {
		t.Fatalf("alerts = %d, ask tries = %d", n, tries)
	}
}

func TestRolloverStartsTheFreshSessionOnASwitchSetWhileItStopsTheOldOne(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.writesNote()
	st := openStore(t, fx.h)
	fx.rt.set(func(rt *fakeRuntime) {
		rt.onClose = func() {
			_, _ = st.SetSupervisorSwitch(context.Background(), 1, "opus", "high")
		}
	})
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.rolledOver(t)) == 1 })
	sups := fx.supervisors(t)
	if len(sups) != 2 || sups[1].Model != "opus" || sups[1].Effort != "high" {
		t.Fatalf("supervisors = %+v", sups)
	}
}

func TestRolloverFinishesWhenTheWatcherIsStoppedAfterTheOldSessionWasClosed(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.writesNote()
	stopped := make(chan struct{})
	var stop func() (string, int)
	fx.rt.set(func(rt *fakeRuntime) {
		rt.onClose = func() {
			go func() {
				stop()
				close(stopped)
			}()
			time.Sleep(200 * time.Millisecond)
		}
	})
	stop = startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.h.advance(10 * time.Minute)
	select {
	case <-stopped:
	case <-time.After(20 * time.Second):
		t.Fatal("the watcher did not stop")
	}
	sups := fx.supervisors(t)
	if len(sups) != 2 || sups[0].Status != state.AttemptStopped || !sups[1].Live() || len(fx.rolledOver(t)) != 1 {
		t.Fatalf("supervisors = %+v", sups)
	}
}

func TestRolloverAlertsOnceWhenTheOldSessionCannotBeResumedEither(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.duringAsk(func(rt *fakeRuntime, _ *state.Store) { rt.createFail, rt.createFails = "create_refused", 2 })
	stop := startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.alertedOnce(t, "s1 wrote its handoff note", "the fresh session did not start", "resuming s1 failed too", "`hand supervisor resume`")
	fx.h.advance(2 * time.Hour)
	stop()
	sups := fx.supervisors(t)
	if len(sups) != 3 || sups[0].Status != state.AttemptStopped || sups[1].Status != state.AttemptFailed || sups[2].Status != state.AttemptFailed || fx.asked() != 1 {
		t.Fatalf("asked %d times, supervisors = %+v", fx.asked(), sups)
	}
}

func TestRolloverTellsWhenTheFreshSessionMayStillStart(t *testing.T) {
	fx := newRolloverFixture(t, "")
	fx.context(fx.session(), 350000)
	fx.duringAsk(func(rt *fakeRuntime, _ *state.Store) { rt.createFail, rt.createFails = "drop", 1 })
	startWatch(t, fx.attemptFixture, "--every", "30ms")
	fx.idle(t)
	fx.alertedOnce(t, "s1 wrote its handoff note", "s2 may still start", "then continue s1 with `hand supervisor resume`")
	fx.h.advance(3 * time.Minute)
	eventuallyWithin(t, rolloverBudget, func() bool {
		sups := fx.supervisors(t)
		return len(sups) == 2 && sups[1].Status == state.AttemptFailed
	})
	has(t, "resume", fx.h.ok("supervisor", "resume"), "supervisor: s3", "status: running")
}
