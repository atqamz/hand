package cli_test

import (
	"context"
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
		args                  []string
		screen, status, shows string
		untrusted             bool
		launchBlocks          int
	}{
		"claude":                 {args: []string{"claude", "sonnet", "low"}},
		"claude unknown prompt":  {args: []string{"claude", "sonnet", "low"}, status: "blocked"},
		"codex":                  {args: []string{"codex", "gpt-6-luna", "low"}},
		"codex untrusted folder": {args: []string{"codex", "gpt-6-luna", "low"}, screen: restricted, shows: "Open restricted", untrusted: true},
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
				tc.screen, tc.shows = firstTurnScreen(), "Share usage data with the vendor?"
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
			has(t, "show", show, "first_turn: never started", tc.shows)
			events := fx.h.ok("wait", "--after", "0", "--timeout", "1ms")
			has(t, "wait", events, "a1: the first turn never started; last screen:", tc.shows)
			if tc.shows != "Open restricted" {
				has(t, "show", show, "[redacted:github-token]")
				lacks(t, "show and wait", show+events, "ghp_aaaa", "──────────")
			}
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
			fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = "", "working" })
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
					return strings.Contains(p, "attempt.blocked a1: the first turn never started; last screen: Help improve this tool | Share usage data with the vendor? | token [redacted:github-token] | [ Continue ]")
				})
			})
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
	for name, begin := range map[string]func(t *testing.T, fx *attemptFixture){
		"worked, then idle": func(t *testing.T, fx *attemptFixture) {
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
			eventually(t, func() bool { return kindCount(t, fx.h, "attempt.turn_started") == 1 })
		},
		"ended between two looks": func(t *testing.T, fx *attemptFixture) {
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "done" })
			eventually(t, func() bool { return kindCount(t, fx.h, "attempt.turn_started") == 1 })
		},
		"reported": func(t *testing.T, fx *attemptFixture) {
			if _, err := openStore(t, fx.h).AddReport(context.Background(), 1, "progress", "started"); err != nil {
				t.Fatal(err)
			}
		},
		"already blocked at a known prompt": func(t *testing.T, fx *attemptFixture) {
			if err := openStore(t, fx.h).NoteAttempt(context.Background(), 1, "blocked", "Do you trust this folder?"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = "> ", "idle" })
			fx.start()
			stop := startWatch(t, fx, "--every", "20ms")
			defer func() { stop() }()
			begin(t, fx)
			stop()
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
			fx.h.advance(time.Hour)
			stop = startWatch(t, fx, "--every", "20ms")
			ticks(t, fx)
			lacks(t, "events", fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), "first turn")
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
	rt.set(func(rt *fakeRuntime) { rt.sessions = nil })
	eventually(t, func() bool { return kindCount(t, h, "supervisor.blocked") == 1 })
	has(t, "show", h.ok("supervisor", "show"), "first_turn: never started", "Background server has incompatible feature settings")
	eventually(t, func() bool {
		return slices.ContainsFunc(alertRows(t, fx), func(a state.Alert) bool {
			return a.Kind == "supervisor.blocked" && strings.Contains(a.Text, "the first turn never started")
		})
	})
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
