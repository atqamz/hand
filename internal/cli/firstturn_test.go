package cli_test

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/state"
)

const unknownScreen = "  Help improve this tool\n  ──────────\n  Share usage data with the vendor?\n  token ghp_%s\n  [ Continue ]\n"

func firstTurnScreen() string {
	return strings.Replace(unknownScreen, "%s", strings.Repeat("a", 36), 1)
}

func kindCount(t *testing.T, h *harness, kind string) int {
	t.Helper()
	events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{kind}, 100)
	if err != nil {
		t.Fatal(err)
	}
	return len(events)
}

func ticks(t *testing.T, fx *attemptFixture) {
	t.Helper()
	calls := func() int { return len(fx.rt.srv.Calls("terminal.backend.validate")) }
	n := calls()
	eventually(t, func() bool { return calls() >= n+3 })
}

func TestWatchReportsAFirstTurnThatNeverStarts(t *testing.T) {
	restricted := "\n  Folder access\n  REPO\n\n  Codex opens this folder restricted.\n\n› 1. Open restricted\n  2. Quit\n\n  enter continue · esc quit\n"
	for name, tc := range map[string]struct {
		args           []string
		screen, status string
		untrusted      bool
		launchBlocks   int
	}{
		"claude":                 {args: []string{"claude", "sonnet", "low"}},
		"claude unknown prompt":  {args: []string{"claude", "sonnet", "low"}, status: "blocked"},
		"codex":                  {args: []string{"codex", "gpt-6-luna", "low"}},
		"codex untrusted folder": {args: []string{"codex", "gpt-6-luna", "low"}, screen: restricted, untrusted: true},
		"opencode":               {args: []string{"opencode", "p/m", ""}, launchBlocks: 1},
		"agy":                    {args: []string{"agy", "gemini-3.8-flash-low", ""}},
		"copilot":                {args: []string{"copilot", "auto", ""}},
		"omp":                    {args: []string{"omp", "commandcode/deepseek/deepseek-v4.1-flash", "low"}},
		"commandcode":            {args: []string{"commandcode", "deepseek/deepseek-v4-pro", "low"}},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.args[0] == "commandcode" && runtime.GOOS == "windows" {
				t.Skip("commandcode is unsupported on Windows")
			}
			fx := newAttemptFixture(t)
			if tc.screen == "" {
				tc.screen = firstTurnScreen()
			}
			if tc.status == "" {
				tc.status = "idle"
			}
			switch tc.args[0] {
			case "codex":
				codexCache(t, fx.h)
			case "opencode":
				installOpencode(t, fx.h, fx.rt, nil)
				setWait(t, cli.PrefillWait, 200*time.Millisecond)
				setWait(t, cli.SubmitConfirm, 200*time.Millisecond)
			}
			if tc.untrusted {
				repo, err := filepath.EvalSymlinks(fx.repo)
				if err != nil {
					t.Fatal(err)
				}
				config := "[projects." + strconv.Quote(repo) + "]\ntrust_level = \"untrusted\"\n"
				if err := os.WriteFile(filepath.Join(fx.h.vars["HOME"], ".codex", "config.toml"), []byte(config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = tc.screen, tc.status })
			args := []string{"attempt", "start", "--harness", tc.args[0], "--model", tc.args[1], "--prompt-file", fx.brief}
			if tc.args[2] != "" {
				args = append(args, "--effort", tc.args[2])
			}
			fx.h.ok(append(args, "t1")...)
			keys := len(fx.rt.keysSent())
			if n := kindCount(t, fx.h, "attempt.blocked"); n != tc.launchBlocks {
				t.Fatalf("the launch noted the attempt blocked %d times", n)
			}
			stop := startWatch(t, fx, "--every", "20ms")
			defer func() { stop() }()
			fx.h.advance(5*time.Minute - time.Second)
			ticks(t, fx)
			if n := kindCount(t, fx.h, "attempt.blocked"); n != tc.launchBlocks {
				t.Fatalf("blocked %d times before the limit", n)
			}
			fx.h.advance(time.Second)
			eventually(t, func() bool { return kindCount(t, fx.h, "attempt.blocked") == tc.launchBlocks+1 })
			show := fx.h.ok("attempt", "show", "a1")
			has(t, "show", show, "first_turn: never started", "hand attempt read a1")
			events := fx.h.ok("wait", "--after", "0", "--timeout", "1ms")
			has(t, "wait", events, "a1: the first turn never started; see `hand attempt read a1`")
			eventually(t, func() bool {
				return slices.ContainsFunc(alertRows(t, fx), func(a state.Alert) bool {
					return a.Text == "a1 blocked: the first turn never started; see `hand attempt read a1`"
				})
			})
			lacks(t, "show, wait and alerts", show+events+fmt.Sprintf("%+v", alertRows(t, fx)), "Share usage data", "Open restricted", "ghp_", "last_screen")
			ticks(t, fx)
			stop()
			fx.h.advance(time.Hour)
			stop = startWatch(t, fx, "--every", "20ms")
			ticks(t, fx)
			if blocked, quiet := kindCount(t, fx.h, "attempt.blocked"), kindCount(t, fx.h, "attempt.quiet"); blocked != tc.launchBlocks+1 || quiet != 0 {
				t.Fatalf("after a restart: blocked %d, quiet %d", blocked, quiet)
			}
			if got := len(fx.rt.keysSent()); got != keys {
				t.Fatalf("keys pressed by the watcher: %q", fx.rt.keysSent()[keys:])
			}
			fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = "> ", "working" })
			eventually(t, func() bool { return kindCount(t, fx.h, "attempt.working") == 1 })
			lacks(t, "show after the turn started", fx.h.ok("attempt", "show", "a1"), "first_turn")
		})
	}
}

func TestAFirstTurnThatStartsLateClearsTheBlock(t *testing.T) {
	for name, restart := range map[string]bool{"seen by the running watcher": false, "seen by a new watcher": true} {
		t.Run(name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			startClaudeSupervisor(fx.h)
			fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = firstTurnScreen(), "idle" })
			fx.start()
			stop := startWatch(t, fx, "--every", "20ms")
			defer func() { stop() }()
			fx.h.advance(5 * time.Minute)
			eventually(t, func() bool {
				return slices.ContainsFunc(fx.rt.prompts(), func(p string) bool {
					return strings.Contains(p, "attempt.blocked a1: the first turn never started; see `hand attempt read a1` (t1 ")
				})
			})
			lacks(t, "prompts", strings.Join(fx.rt.prompts(), "\n"), "Share usage data", "ghp_")
			if restart {
				stop()
			}
			fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = "", "working" })
			if restart {
				stop = startWatch(t, fx, "--every", "20ms")
			}
			eventually(t, func() bool { return kindCount(t, fx.h, "attempt.working") == 1 })
			lacks(t, "show", fx.h.ok("attempt", "show", "a1"), "first_turn")
			ticks(t, fx)
			fx.h.advance(time.Minute)
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "done" })
			fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "3", "status": "done", "agent": "claude"})
			eventually(t, func() bool { return kindCount(t, fx.h, "attempt.quiet") == 1 })
			if working, blocked := kindCount(t, fx.h, "attempt.working"), kindCount(t, fx.h, "attempt.blocked"); working != 1 || blocked != 1 {
				t.Fatalf("working %d, blocked %d", working, blocked)
			}
		})
	}
}

func TestAFirstTurnThatStartedIsNotReported(t *testing.T) {
	noted := func(kinds ...string) func(t *testing.T, fx *attemptFixture) {
		return func(t *testing.T, fx *attemptFixture) {
			st := openStore(t, fx.h)
			for _, kind := range kinds {
				if err := st.NoteAttempt(context.Background(), 1, kind, "x"); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for name, tc := range map[string]struct {
		begin  func(t *testing.T, fx *attemptFixture)
		status string
	}{
		"worked, then idle": {begin: func(t *testing.T, fx *attemptFixture) {
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
			eventually(t, func() bool { return kindCount(t, fx.h, "attempt.turn_started") == 1 })
		}},
		"ended between two looks": {begin: func(t *testing.T, fx *attemptFixture) {
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "done" })
			eventually(t, func() bool { return kindCount(t, fx.h, "attempt.turn_started") == 1 })
		}},
		"reported": {begin: func(t *testing.T, fx *attemptFixture) {
			if _, err := openStore(t, fx.h).AddReport(context.Background(), 1, "progress", "started"); err != nil {
				t.Fatal(err)
			}
		}},
		"already blocked at a known prompt":  {begin: noted("blocked")},
		"quiet before the update, then keys": {begin: noted("quiet", "keys"), status: "blocked"},
		"idle before the update, then keys":  {begin: noted("idle", "keys"), status: "blocked"},
		"limited before the update":          {begin: noted("limited", "keys"), status: "blocked"},
		"long before the update":             {begin: noted("long"), status: "blocked"},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = "> ", "idle" })
			fx.start()
			stop := startWatch(t, fx, "--every", "20ms")
			defer func() { stop() }()
			tc.begin(t, fx)
			stop()
			fx.rt.set(func(rt *fakeRuntime) { rt.status = cmp.Or(tc.status, "idle") })
			fx.h.advance(time.Hour)
			stop = startWatch(t, fx, "--every", "20ms")
			ticks(t, fx)
			lacks(t, "events", fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), "first turn")
			if e, _, err := openStore(t, fx.h).AttemptSignal(context.Background(), 1); err != nil || e.Kind == "attempt.turn_started" {
				t.Fatalf("newest state = %q, %v", e.Kind, err)
			}
		})
	}
}

func TestAFirstTurnLimitCountsFromTheLastKeys(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = firstTurnScreen(), "idle" })
	fx.start()
	stop := startWatch(t, fx, "--every", "20ms")
	defer func() { stop() }()
	ticks(t, fx)
	for _, wait := range []time.Duration{time.Minute, 3 * time.Minute} {
		fx.h.advance(wait)
		fx.h.ok("attempt", "keys", "--revision", "0", "a1", "enter")
	}
	for _, wait := range []time.Duration{2 * time.Minute, 3*time.Minute - time.Second} {
		fx.h.advance(wait)
		ticks(t, fx)
		if n := kindCount(t, fx.h, "attempt.blocked"); n != 0 {
			t.Fatalf("blocked %d times within 5 minutes of the last keys", n)
		}
	}
	fx.h.advance(time.Second)
	eventually(t, func() bool { return kindCount(t, fx.h, "attempt.blocked") == 1 })
}

func TestAFirstTurnBlockDoesNotHideWhatFollows(t *testing.T) {
	blockedAfter := func(t *testing.T, fx *attemptFixture, n int) {
		t.Helper()
		eventually(t, func() bool { return kindCount(t, fx.h, "attempt.blocked") == n })
	}
	question := func(restart bool) func(t *testing.T, fx *attemptFixture, watch func()) {
		return func(t *testing.T, fx *attemptFixture, watch func()) {
			if restart {
				watch()
				ticks(t, fx)
			}
			trust := capture(t, "trust")
			fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = trust, "blocked" })
			fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "blocked", "agent": "claude"})
			blockedAfter(t, fx, 2)
			eventually(t, func() bool { return len(alertRows(t, fx)) == 2 })
		}
	}
	for name, follow := range map[string]func(t *testing.T, fx *attemptFixture, restart func()){
		"a known question":                 question(false),
		"a known question after a restart": question(true),
		"a second stop after keys were sent": func(t *testing.T, fx *attemptFixture, _ func()) {
			fx.h.advance(time.Hour)
			fx.h.ok("attempt", "keys", "--revision", "0", "a1", "enter")
			fx.h.advance(5*time.Minute - time.Second)
			ticks(t, fx)
			if n := kindCount(t, fx.h, "attempt.blocked"); n != 1 {
				t.Fatalf("blocked %d times before the limit after the keys", n)
			}
			fx.h.advance(time.Second)
			blockedAfter(t, fx, 2)
		},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = firstTurnScreen(), "idle" })
			fx.start()
			stop := startWatch(t, fx, "--every", "20ms")
			defer func() { stop() }()
			fx.h.advance(5 * time.Minute)
			blockedAfter(t, fx, 1)
			eventually(t, func() bool { return len(alertRows(t, fx)) == 1 })
			follow(t, fx, func() {
				stop()
				stop = startWatch(t, fx, "--every", "20ms")
			})
		})
	}
}

func TestWatchReportsACodexSupervisorThatNeverStartsItsSession(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	screen := "  Background server has incompatible feature settings\n\n  1. Restart it\n  2. Keep it\n› 3. Cancel\n"
	rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = screen, "idle" })
	startCodexSupervisor(t, h)
	fx := &attemptFixture{h: h, rt: rt}
	stop := startWatch(t, fx, "--every", "20ms")
	defer func() { stop() }()
	lacks(t, "show before the limit", h.ok("supervisor", "show"), "first_turn")
	rt.setSession(rt.terms[len(rt.terms)-1].id, "01a1abdf-088f-707d-8973-c784c54b54ed")
	h.advance(5 * time.Minute)
	ticks(t, fx)
	if n := kindCount(t, h, "supervisor.blocked"); n != 0 {
		t.Fatalf("a supervisor whose session Luvus names was reported %d times", n)
	}
	for _, status := range []string{"working", "done"} {
		rt.set(func(rt *fakeRuntime) { rt.sessions, rt.status = nil, status })
		ticks(t, fx)
		if n := kindCount(t, h, "supervisor.blocked"); n != 0 {
			t.Fatalf("a supervisor read as %s was reported %d times", status, n)
		}
	}
	rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "3. Cancel" })
	eventually(t, func() bool { return kindCount(t, h, "supervisor.blocked") == 1 })
	show := h.ok("supervisor", "show")
	has(t, "show", show, "first_turn: never started", "hand attach supervisor")
	lacks(t, "show", show, "Background server", "last_screen")
	eventually(t, func() bool {
		return slices.ContainsFunc(alertRows(t, fx), func(a state.Alert) bool {
			return a.Kind == "supervisor.blocked" && a.Text == "supervisor s1 blocked: the first turn never started; see `hand attach supervisor`"
		})
	})
	if e, _, err := openStore(t, h).LatestEvent(context.Background(), "supervisor.blocked"); err != nil || e.Detail != "s1: the first turn never started; see `hand attach supervisor`" {
		t.Fatalf("event = %q, %v", e.Detail, err)
	}
	rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "idle", "" })
	stop()
	stop = startWatch(t, fx, "--every", "20ms")
	ticks(t, fx)
	if n := kindCount(t, h, "supervisor.blocked"); n != 1 {
		t.Fatalf("supervisor.blocked recorded %d times", n)
	}
	if got := rt.keysSent(); len(got) != 0 {
		t.Fatalf("keys = %q", got)
	}
	codexSession(t, h)
	eventually(t, func() bool { return !strings.Contains(h.ok("supervisor", "show"), "first_turn") })
}

func TestWatchSaysWhenTheSupervisorSessionSearchFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a symlink that cannot be opened")
	}
	h, rt := newSupervisorFixture(t)
	rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = "> ", "idle" })
	startCodexSupervisor(t, h)
	dir := filepath.Join(h.vars["HOME"], ".codex", "sessions", time.Now().Format("2006/01/02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("loop.jsonl", filepath.Join(dir, "loop.jsonl")); err != nil {
		t.Fatal(err)
	}
	h.advance(5 * time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	var out, errOut syncBuffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		env := h.env(&out, &errOut)
		env.Context = ctx
		cli.Run([]string{"watch", "--every", "20ms"}, env)
	}()
	stop := func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	eventually(t, func() bool {
		return strings.Contains(out.String(), "first turn of supervisor s1: session search:")
	})
	stop()
	has(t, "watch", out.String(), "loop.jsonl")
	if n := kindCount(t, h, "supervisor.blocked"); n != 0 {
		t.Fatalf("supervisor.blocked recorded %d times", n)
	}
}
