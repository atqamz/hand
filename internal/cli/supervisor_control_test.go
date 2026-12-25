package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
	"github.com/atqamz/hand/internal/state"
)

func TestSupervisorKeysAreLimited(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	has(t, "keys", h.ok("supervisor", "keys", "--revision", "0", "enter"), "keys: enter")
	if _, errOut, code := h.run("supervisor", "keys", "--revision", "0", "ctrl+c"); code != 2 || !strings.Contains(errOut, "ctrl+c") {
		t.Fatalf("ctrl+c code=%d stderr=%q", code, errOut)
	}
	if got := rt.keysSent(); !slices.Equal(got, []string{"enter"}) {
		t.Fatalf("keys = %q", got)
	}
}

func TestStopAndInterruptRefuseAnotherSupervisor(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	if _, errOut, code := h.run("supervisor", "stop", "--expect", "s2"); code != 3 || !strings.Contains(errOut, "s2 is on screen, but s1 is running now; refresh and try again") {
		t.Fatalf("stop --expect s2: code=%d stderr=%q", code, errOut)
	}
	has(t, "after the refused stop", h.ok("supervisor", "show"), "status: running")
	before := rt.keysSent()
	if _, errOut, code := h.run("supervisor", "interrupt", "--expect", "s2"); code != 3 || !strings.Contains(errOut, "refresh and try again") {
		t.Fatalf("interrupt --expect s2: code=%d stderr=%q", code, errOut)
	}
	if got := rt.keysSent(); !slices.Equal(got, before) {
		t.Fatalf("a refused interrupt sent %q", got[len(before):])
	}
	has(t, "interrupt", h.ok("supervisor", "interrupt", "--expect", "s1"), "supervisor: s1", "keys: esc")
	has(t, "stop", h.ok("supervisor", "stop", "--expect", "s1"), "supervisor: s1", "status: stopped")
}

func TestKeysAndForceRefuseAnotherSupervisor(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	before := rt.keysSent()
	if _, errOut, code := h.run("supervisor", "keys", "--revision", "0", "--expect", "s2", "enter"); code != 3 || !strings.Contains(errOut, "s2 is on screen, but s1 is running now; refresh and try again") {
		t.Fatalf("keys --expect s2: code=%d stderr=%q", code, errOut)
	}
	if got := rt.keysSent(); !slices.Equal(got, before) {
		t.Fatalf("a refused key press sent %q", got[len(before):])
	}
	if _, errOut, code := h.run("supervisor", "force", "--expect", "s2"); code != 3 || !strings.Contains(errOut, "s2 is on screen") {
		t.Fatalf("force --expect s2: code=%d stderr=%q", code, errOut)
	}
	has(t, "keys", h.ok("supervisor", "keys", "--revision", "0", "--expect", "s1", "enter"), "supervisor: s1", "keys: enter")
	has(t, "force", h.ok("supervisor", "force", "--expect", "s1"), "delivered normally")
}

func TestInterruptDoesNotWaitForADelivery(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	if err := os.MkdirAll(filepath.Join(h.home, "locks"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(h.home, "locks", "supervisor.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if ok, err := flock.Lock(f, false); !ok || err != nil {
		t.Fatalf("held the delivery lock: %v, %v", ok, err)
	}
	defer flock.Release(f)
	done := make(chan string, 1)
	go func() {
		out, _, _ := h.run("supervisor", "interrupt", "--expect", "s1")
		done <- out
	}()
	select {
	case out := <-done:
		if !strings.Contains(out, "keys: esc") {
			t.Fatalf("interrupt = %q", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("interrupt waited for the delivery lock")
	}
	if got := rt.keysSent(); !slices.Contains(got, "esc") {
		t.Fatalf("keys sent = %q", got)
	}
}

func TestInterruptSendsEscOnAFreshRevision(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	var calls atomic.Int32
	var always atomic.Bool
	rt.srv.Handle("agent.keys", func(params json.RawMessage) (any, error) {
		var p struct {
			Keys     []string `json:"keys"`
			Revision int64    `json:"if_content_revision"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		n := calls.Add(1)
		rt.mu.Lock()
		defer rt.mu.Unlock()
		if always.Load() || n == 1 {
			rt.revision++
			return nil, fakeuhp.Fail{Code: "content_revision_conflict", Message: "moved"}
		}
		if p.Revision != rt.revision {
			return nil, fakeuhp.Fail{Code: "content_revision_conflict", Message: "stale"}
		}
		rt.keyed = append(rt.keyed, p.Keys...)
		return map[string]any{"type": "ok"}, nil
	})
	has(t, "interrupt", h.ok("supervisor", "interrupt"), "supervisor: s1", "keys: esc")
	if got := rt.keysSent(); !slices.Equal(got, []string{"esc"}) || calls.Load() != 2 {
		t.Fatalf("keys = %q after %d calls", got, calls.Load())
	}
	always.Store(true)
	if _, errOut, code := h.run("supervisor", "interrupt"); code != 3 || !strings.Contains(errOut, "nothing was sent") {
		t.Fatalf("always stale: code=%d stderr=%q", code, errOut)
	}
}

func TestControlRunsTheCLIAndMapsItsErrors(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	var out, errOut bytes.Buffer
	control := cli.Control(h.env(&out, &errOut), h.home)
	ctx := context.Background()
	if _, err := control(ctx, "supervisor", "resume"); !errors.Is(err, state.ErrNotFound) && !errors.Is(err, state.ErrConflict) {
		t.Fatalf("resume with none = %v", err)
	}
	if _, err := control(ctx, "supervisor", "start", "--harness", "codex", "--model", "gpt 6", "--effort", "low"); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), `codex model "gpt 6"`) {
		t.Fatalf("bad model = %v", err)
	}
	startClaudeSupervisor(h)
	if _, err := control(ctx, "supervisor", "send", "--text", "hi"); err != nil {
		t.Fatal(err)
	}
	if got := rt.prompts(); !slices.Equal(got, []string{"hi"}) {
		t.Fatalf("prompts = %q", got)
	}
	if _, err := control(ctx, "supervisor", "keys", "--revision", "0", "ctrl+c"); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("bad key = %v", err)
	}
	if out.Len() != 0 || errOut.Len() != 0 {
		t.Fatalf("control wrote to the caller's streams: %q %q", out.String(), errOut.String())
	}
}

func TestControlReturnsTheUnverifiedModelWarning(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	var out, errOut bytes.Buffer
	control := cli.Control(h.env(&out, &errOut), h.home)
	warn, err := control(context.Background(), "supervisor", "start", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low")
	if err != nil || !strings.Contains(warn, "codex model gpt-6-luna could not be checked") || !strings.HasSuffix(warn, "starting anyway") || strings.Contains(warn, h.vars["HOME"]) {
		t.Fatalf("unverified model = %q, %v", warn, err)
	}
}

func TestStartSearchesTheBoardsPath(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	var out, errOut bytes.Buffer
	board := func(path string) func(context.Context, ...string) (string, error) {
		env := h.env(&out, &errOut)
		getenv := env.Getenv
		env.Getenv = func(k string) string {
			if k == "PATH" {
				return path
			}
			return getenv(k)
		}
		return cli.Control(env, h.home)
	}
	tools := h.vars["PATH"]
	h.vars["PATH"] = t.TempDir()
	if _, err := board(t.TempDir())(context.Background(), "supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "medium"); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "claude not found on PATH (searched the board's PATH, the one it started with); install claude or add its folder to PATH, then restart the board: `hand board stop`, then `hand board`, or restart its unit") {
		t.Fatalf("start without claude on the board's PATH = %v", err)
	}
	if _, err := board(tools)(context.Background(), "supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "medium"); err != nil {
		t.Fatalf("start with claude only on the board's PATH = %v", err)
	}
}

func TestOpencodeInterruptPressesEscTwice(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	opencodeSupervisor(t, h, rt, func(int32) { rt.set(func(rt *fakeRuntime) { rt.status = "working" }) })
	h.ok("supervisor", "start", "--harness", "opencode")
	has(t, "interrupt", h.ok("supervisor", "interrupt"), "keys: esc esc")
	if got := rt.keysSent(); !slices.Equal(got, []string{"enter", "esc", "esc"}) {
		t.Fatalf("keys = %q, want two separate fenced esc presses: opencode reads esc+esc in one write as one sequence", got)
	}
}

func TestSupervisorForceTypesQueuedMessagesIntoAMisreadScreen(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) {
		rt.status, rt.hint, rt.revision, rt.ready = "blocked", "⏵⏵ bypass permissions on · ⧉ players", 9, false
		rt.screen = "✻ Worked for 11s\n────\n❯\u00a0\n────\n  ⏵⏵ bypass permissions on · ⧉ players"
	})
	has(t, "send", h.ok("supervisor", "send", "--text", "1. MIT\n2. yes"), "delivered: no")
	has(t, "force", h.ok("supervisor", "force"), "typed: 1")
	want := []string{"1", ".", " ", "M", "I", "T", "\\", "enter", "2", ".", " ", "y", "e", "s", "enter"}
	if got := rt.keysSent(); !slices.Equal(got, want) {
		t.Fatalf("keys = %q, want %q", got, want)
	}
	has(t, "show", h.ok("supervisor", "show"), "pending: 0")
	if events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.delivered"}, 10); err != nil || len(events) != 1 || events[0].Detail != "i1: typed" {
		t.Fatalf("deliveries = %+v, %v", events, err)
	}
	if len(rt.prompts()) != 0 {
		t.Fatalf("force pasted %q instead of typing", rt.prompts())
	}
}

func TestSupervisorForceRecordsWhatItTypedBeforeTheContextWasCancelled(t *testing.T) {
	for name, queue := range map[string]func(*harness){
		"queued message": func(h *harness) { h.ok("supervisor", "send", "--text", "1. MIT") },
		"wake digest": func(h *harness) {
			h.ok("project", "add", "hand", gitRepo(t))
			h.ok("task", "add", "hand", "Fix login")
			h.ok("decision", "ask", "t1", "Keep it?")
			h.ok("decision", "answer", "d1", "yes")
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, rt := newSupervisorFixture(t)
			startClaudeSupervisor(h)
			rt.set(func(rt *fakeRuntime) {
				rt.status, rt.revision, rt.ready, rt.screen = "blocked", 9, false, "────\n❯\u00a0\n────"
			})
			queue(h)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			keys := rt.keys
			rt.srv.Handle("agent.keys", func(params json.RawMessage) (any, error) {
				defer cancel()
				return keys(params)
			})
			var out, errOut bytes.Buffer
			forced := cli.Force(ctx, h.env(&out, &errOut), h.home)
			typed := rt.keysSent()
			again := h.ok("supervisor", "force")
			if got := rt.keysSent(); !slices.Equal(got, typed) {
				t.Fatalf("typed again: %q then %q", typed, got)
			}
			has(t, "force again", again, "typed: 0")
			if forced != nil {
				t.Fatal(forced)
			}
		})
	}
}

func TestSupervisorForceTypesTheWakesWhenNoMessageWaits(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	h.ok("project", "add", "hand", gitRepo(t))
	h.ok("task", "add", "hand", "Fix login")
	h.ok("decision", "ask", "t1", "Keep it?")
	h.ok("decision", "answer", "d1", "yes")
	rt.set(func(rt *fakeRuntime) {
		rt.status, rt.revision, rt.ready, rt.screen = "blocked", 4, false, "────\n❯ \n────"
	})
	has(t, "force", h.ok("supervisor", "force"), "typed: 1")
	typed := strings.ReplaceAll(strings.Join(rt.keysSent(), ""), "\\enter", "\n")
	if !strings.HasPrefix(typed, "[hand v1 wake]\ndecision.answered d1") || !strings.HasSuffix(typed, "enter") {
		t.Fatalf("typed = %q", typed)
	}
	has(t, "force again", h.ok("supervisor", "force"), "typed: 0")
}

func TestSupervisorForceNeverTypesIntoARealQuestion(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.status, rt.hint, rt.ready = "blocked", "Do you want to proceed?", false })
	h.ok("supervisor", "send", "--text", "1")
	if _, errOut, code := h.run("supervisor", "force"); code != 3 || !strings.Contains(errOut, "no empty prompt") {
		t.Fatalf("force on a real question: code=%d stderr=%q", code, errOut)
	}
	if got := rt.keysSent(); len(got) != 0 {
		t.Fatalf("force typed %q into a real question", got)
	}
	has(t, "show", h.ok("supervisor", "show"), "pending: 1")
}

func TestSupervisorForceRefusesAPaneThatNoLongerHoldsTheSupervisor(t *testing.T) {
	fx := newAttemptFixture(t)
	startClaudeSupervisor(fx.h)
	fx.start()
	fx.rt.set(func(rt *fakeRuntime) {
		rt.status, rt.revision, rt.ready, rt.screen = "blocked", 3, false, "────\n❯ \n────"
	})
	fx.h.ok("supervisor", "send", "--text", "hello")
	if _, errOut, code := fx.h.run("supervisor", "force"); code != 3 || !strings.Contains(errOut, "no longer holds") {
		t.Fatalf("force into another terminal: code=%d stderr=%q", code, errOut)
	}
	if got := fx.rt.keysSent(); len(got) != 0 {
		t.Fatalf("force typed %q into another terminal", got)
	}
	has(t, "show", fx.h.ok("supervisor", "show"), "pending: 1")
}

const (
	promptRule  = "────────────────────\n"
	promptFoot  = "\n Esc to cancel · Tab to amend"
	promptEarly = promptRule + "Bash command\n  rm -f $r/$f\n Claude Code will automatically deny this request in 1:59\n Do you want to proceed?\n❯ 1. Yes\n  2. No" + promptFoot
	promptLate  = promptRule + "Bash command\n  rm -f $r/$f\n Claude Code will automatically deny this request in 1:12\n Do you want to proceed?\n❯ 1. Yes\n  2. No" + promptFoot
	promptOther = promptRule + "Edit file\n Claude Code will automatically deny this request in 1:12\n Do you want to make this edit?\n❯ 1. Yes\n  2. No" + promptFoot
)

func TestSupervisorKeysNeverAnswerAQuestionThatIsNotWhollyShown(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	cut := readFixture(t, "claude-2.1.356-countdown-cut.txt")
	rt.set(func(rt *fakeRuntime) {
		rt.status, rt.hint, rt.revision, rt.screen = "blocked", "Do you want to proceed?", 7, cut
	})
	if show := h.ok("supervisor", "show"); strings.Contains(show, "screen_digest") || strings.Contains(show, "hand supervisor keys") || !strings.Contains(show, "hand attach supervisor") {
		t.Fatalf("show = %q", show)
	}
	rt.set(func(rt *fakeRuntime) { rt.revision = 8 })
	if _, errOut, code := h.run("supervisor", "keys", "--revision", "7", "--screen", luvus.ScreenDigest(cut), "1"); code != 3 || !strings.Contains(errOut, "hand attach supervisor") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if got := rt.keysSent(); len(got) != 0 {
		t.Fatalf("keys = %q", got)
	}
}

func TestSupervisorKeysRetryWhenOnlyTheCountdownMoved(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) {
		rt.status, rt.hint, rt.revision, rt.screen = "blocked", "Do you want to proceed?", 7, promptEarly
	})
	show := h.ok("supervisor", "show")
	digest := printedDigest(t, show)
	has(t, "show", show, "hand supervisor keys --revision 7 --screen "+digest+" KEY...")
	rt.set(func(rt *fakeRuntime) { rt.revision, rt.screen = 8, promptLate })
	has(t, "keys", h.ok("supervisor", "keys", "--revision", "7", "--screen", digest, "2"), "keys: 2")
	if got := rt.keysSent(); !slices.Equal(got, []string{"2"}) {
		t.Fatalf("keys = %q", got)
	}
}

func TestSupervisorKeysRefuseWhenTheQuestionChanged(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.status, rt.revision, rt.screen = "blocked", 8, promptOther })
	_, errOut, code := h.run("supervisor", "keys", "--revision", "7", "--screen", luvus.ScreenDigest(promptEarly), "2")
	if code != 3 || !strings.Contains(errOut, "the screen changed") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if got := rt.keysSent(); len(got) != 0 {
		t.Fatalf("keys = %q", got)
	}
}

func TestSupervisorKeysAreRecorded(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	h.ok("supervisor", "keys", "--revision", "0", "enter")
	events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.keys"}, 10)
	if err != nil || len(events) != 1 || events[0].Detail != "s1: enter" {
		t.Fatalf("events = %+v, %v", events, err)
	}
}

func TestSupervisorKeysRetryOnlyDuringACountdown(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	still := "Bash command\n  rm -f $r/$f\n Do you want to proceed?\n❯ 1. Yes\n  2. No"
	rt.set(func(rt *fakeRuntime) { rt.status, rt.revision, rt.screen = "blocked", 8, still })
	if show := h.ok("supervisor", "show"); strings.Contains(show, "screen_digest") {
		t.Fatalf("a screen that does not count printed a digest: %q", show)
	}
	if _, errOut, code := h.run("supervisor", "keys", "--revision", "7", "--screen", luvus.ScreenDigest(still), "2"); code != 3 || !strings.Contains(errOut, "the screen changed") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if got := rt.keysSent(); len(got) != 0 {
		t.Fatalf("keys = %q", got)
	}
}

func TestSupervisorKeysRefuseAfterANewerPress(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.status, rt.revision, rt.screen = "blocked", 7, promptEarly })
	h.ok("supervisor", "keys", "--revision", "7", "--after", "0", "1")
	events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.keys"}, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("keys events = %+v, %v", events, err)
	}
	rt.set(func(rt *fakeRuntime) { rt.revision, rt.screen = 9, promptLate })
	if _, errOut, code := h.run("supervisor", "keys", "--revision", "7", "--screen", luvus.ScreenDigest(promptEarly), "--after", "0", "2"); code != 3 || !strings.Contains(errOut, "a key was pressed on s1 after this screen was read") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if got := rt.keysSent(); !slices.Equal(got, []string{"1"}) {
		t.Fatalf("keys = %q", got)
	}
	has(t, "fresh", h.ok("supervisor", "keys", "--revision", "9", "--after", strconv.FormatInt(events[0].Seq, 10), "2"), "keys: 2")
}

func TestSupervisorStopEndsTheRowWhenItsTerminalWillNotClose(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.closeFail = "backend_error" })
	out, errOut, code := h.run("supervisor", "stop")
	if code != 0 || !strings.Contains(out, "status: stopped") || !strings.Contains(out, "did not close") {
		t.Fatalf("stop: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	has(t, "show", h.ok("supervisor", "show"), "status: stopped")
}

func TestBoardStartSurvivesCancelledRequest(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	rt.set(func(rt *fakeRuntime) { rt.screen, rt.afterScreen = trustScreen(h.home), "> \n" })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rt.srv.Handle("terminal.backend.create", func(params json.RawMessage) (any, error) {
		cancel()
		return rt.create(params)
	})
	var out, errOut bytes.Buffer
	control := cli.Control(h.env(&out, &errOut), h.home)
	if _, err := control(ctx, "supervisor", "start", "--harness", "agy", "--model", "gemini-3.8-flash-low"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rt.keysSent(), []string{"enter"}) {
		t.Fatalf("keys = %q", rt.keysSent())
	}
}

func TestSupervisorForceDeliversNormallyWhenNotBlocked(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	rt.set(func(rt *fakeRuntime) { rt.status, rt.ready = "blocked", false })
	has(t, "send", h.ok("supervisor", "send", "--text", "hello"), "delivered: no")
	rt.set(func(rt *fakeRuntime) { rt.status, rt.ready = "idle", true })
	has(t, "force", h.ok("supervisor", "force"), "the supervisor is idle, so Hand delivered normally")
	if got := rt.prompts(); !slices.Equal(got, []string{"hello"}) || len(rt.keysSent()) != 0 {
		t.Fatalf("prompts = %q, keys = %q", got, rt.keysSent())
	}
}

func TestSupervisorForceReportsAWakeDigestConflict(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	h.ok("project", "add", "hand", gitRepo(t))
	h.ok("task", "add", "hand", "Fix login")
	h.ok("decision", "ask", "t1", "Keep it?")
	h.ok("decision", "answer", "d1", "yes")
	rt.set(func(rt *fakeRuntime) { rt.status, rt.ready = "idle", true })
	rt.srv.Handle("agent.prompt", func(json.RawMessage) (any, error) {
		return nil, fakeuhp.Fail{Code: "content_revision_conflict", Message: "moved"}
	})
	out := h.ok("supervisor", "force")
	has(t, "force", out, "supervisor terminal changed")
	if strings.Contains(out, "delivered normally") {
		t.Fatalf("force = %q", out)
	}
}

func TestSupervisorForceReportsAWakeThatLuvusRefused(t *testing.T) {
	for code, want := range map[string]string{"agent_not_ready": "supervisor is not at a prompt", "no_such_pane": "luvus refused the wake: luvus no_such_pane: gone"} {
		t.Run(code, func(t *testing.T) {
			h, rt := newSupervisorFixture(t)
			startClaudeSupervisor(h)
			h.ok("project", "add", "hand", gitRepo(t))
			h.ok("task", "add", "hand", "Fix login")
			h.ok("decision", "ask", "t1", "Keep it?")
			h.ok("decision", "answer", "d1", "yes")
			rt.set(func(rt *fakeRuntime) { rt.status, rt.ready = "idle", true })
			rt.srv.Handle("agent.prompt", func(json.RawMessage) (any, error) {
				return nil, fakeuhp.Fail{Code: code, Message: "gone"}
			})
			out := h.ok("supervisor", "force")
			has(t, "force", out, want)
			if strings.Contains(out, "delivered normally") {
				t.Fatalf("force = %q", out)
			}
		})
	}
}
