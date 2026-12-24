package cli_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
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
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
	"github.com/atqamz/hand/internal/proc"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

func TestAttemptStartLaunchesAWorkerInItsOwnWorktree(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	out := fx.start()
	for _, want := range []string{"attempt: a1", "status: running", "branch: " + fx.h.branch("t1-a1"), "pane: 2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("start = %q, missing %q", out, want)
		}
	}
	call := fx.rt.lastCreate()
	wt := fx.h.worktree("t1-a1")
	if call.CWD != wt || call.Label != "hand-a1" || !strings.HasPrefix(call.Command[len(call.Command)-1], "Fix the login bug, commit, then stop.") {
		t.Fatalf("create = %+v", call)
	}
	if filepath.Base(call.Command[0]) != exe("", "claude") || call.Command[1] != "--dangerously-skip-permissions" {
		t.Fatalf("argv = %q", call.Command)
	}
	if _, err := os.Stat(filepath.Join(wt, ".git")); err != nil {
		t.Fatalf("worktree not created: %v", err)
	}
	show := fx.h.ok("attempt", "show", "a1")
	if !strings.Contains(show, "\ncreated_at: ") || strings.Contains(show, "ended_at") {
		t.Fatalf("show of a running attempt = %q, want created_at and no ended_at", show)
	}
	for _, want := range []string{"status: running", "agent: working", "launch: " + toon.Value(call.Command[0]+" --dangerously-skip-permissions --session-id "+call.Command[3]+" --model sonnet --effort low --strict-mcp-config")} {
		if !strings.Contains(show, want) {
			t.Fatalf("show = %q, missing %q", show, want)
		}
	}
	if list := fx.h.ok("attempt", "list"); !strings.Contains(list, "a1,t1,claude,sonnet,running") {
		t.Fatalf("list = %q", list)
	}
	_, errOut, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if code != 3 || !strings.Contains(errOut, "already has live attempt a1") {
		t.Fatalf("second start code=%d stderr=%q", code, errOut)
	}
	fx.h.ok("attempt", "stop", "a1")
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "\nended_at: ") {
		t.Fatalf("show of a stopped attempt = %q, want ended_at", show)
	}
}

func TestAttemptStartLeavesAnEmptyEffortToTheHarness(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	out := fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--prompt-file", fx.brief, "t1")
	if !strings.Contains(out, "status: running") || strings.Contains(out, "warn") {
		t.Fatalf("start = %q", out)
	}
	argv := fx.rt.lastCreate().Command
	if slices.ContainsFunc(argv, func(a string) bool { return strings.Contains(a, "--effort") || a == "" }) {
		t.Fatalf("argv = %q", argv)
	}
	if _, errOut, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "Very High", "--prompt-file", fx.brief, "t1"); code != 2 || !strings.Contains(errOut, "claude effort") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestAttemptStartRefusesABriefTooLongForTheArgumentBeforeAnythingStarts(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	long := filepath.Join(t.TempDir(), "long.md")
	if err := os.WriteFile(long, []byte(strings.Repeat("Keep the quotes \"as is\".\n", 700)), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errOut, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", long, "t1")
	if code != 2 {
		t.Fatalf("code=%d stderr=%q, want exit 2", code, errOut)
	}
	for _, want := range []string{"but only ", "are left for it", "write the long text to a file and make the brief say to read that file"} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("stderr=%q, want %q", errOut, want)
		}
	}
	if list := fx.h.ok("attempt", "list"); strings.Contains(list, "a1") {
		t.Fatalf("list = %q, want no attempt", list)
	}
}

func TestAttemptStartRunsNoRepositoryHookAndCreatesWorktreesPrivate(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	hook := filepath.Join(fx.repo, ".git", "hooks", "post-checkout")
	if err := fakebin.WriteExecutable(hook, []byte("#!/bin/sh\ntouch hook-ran\n")); err != nil {
		t.Fatal(err)
	}
	fx.start()
	wt := fx.h.worktree("t1-a1")
	if _, err := os.Stat(filepath.Join(wt, ".git")); err != nil {
		t.Fatalf("worktree not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wt, "hook-ran")); err == nil {
		t.Fatal("post-checkout hook ran under hand's git call")
	}
	if runtime.GOOS == "windows" {
		return
	}
	for _, dir := range []string{filepath.Dir(wt), filepath.Dir(filepath.Dir(wt))} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o700 {
			t.Fatalf("%s mode = %v, want 0700", dir, info.Mode().Perm())
		}
	}
}

func TestAttemptStartTightensExistingWorktreeFoldersOnly(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("modes are not enforced on Windows")
	}
	fx := newAttemptFixture(t)
	fleetDir := filepath.Dir(fx.h.worktree("t1-a1"))
	root := filepath.Dir(fleetDir)
	home := filepath.Dir(root)
	if err := os.MkdirAll(fleetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{home, root, fleetDir} {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fx.start()
	for dir, want := range map[string]os.FileMode{home: 0o755, root: 0o700, fleetDir: 0o700} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("%s mode = %v, want %v", dir, info.Mode().Perm(), want)
		}
	}
}

func TestAttemptStopRunsNoFsmonitorCommand(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the fsmonitor script is a shell script")
	}
	fx := newAttemptFixture(t)
	marker := filepath.Join(t.TempDir(), "fsmonitor-ran")
	script := filepath.Join(t.TempDir(), "fsmonitor.sh")
	if err := fakebin.WriteExecutable(script, []byte("#!/bin/sh\ntouch "+marker+"\n")); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", fx.repo, "config", "core.fsmonitor", script).CombinedOutput(); err != nil {
		t.Fatalf("git config: %s", out)
	}
	fx.h.ok("project", "trust", "app")
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("core.fsmonitor ran under hand's git call")
	}
}

func TestAttemptStartRejectsBadRoutingBeforeTouchingGit(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	_, _, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "gpt 5.5", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if code != 2 {
		t.Fatalf("bad model code = %d, want 2", code)
	}
	if _, err := os.Stat(filepath.Dir(fx.h.worktree("t1-a1"))); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("worktrees dir created: %v", err)
	}
}

const opencodeScreen = "\n  ┃  Fix the login bug, commit, then stop.\n  ┃  When you finish, report to Hand from inside this worktree:\n  " + opencodeBar + "\n"

func hasOpencodeID(id string) bool {
	return regexp.MustCompile(`^ses_hand[0-9a-f]{26}$`).MatchString(id)
}

const opencodeBar = "╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀"

const opencodeBrief = "  ┃\n  ┃  Fix the login bug, commit, then stop.\n  ┃\n  ┃  ---\n  ┃  When you finish, report to Hand from inside this worktree, passing the\n  ┃  report on stdin so no file is left in it:\n  ┃  hand report add --status done --file - <<EOF\n  ┃  YOUR REPORT\n  ┃  EOF\n  ┃\n"

const opencodeWorking80x24 = " ⠧ New session                                                                 +\n  ┃  YOUR REPORT\n  ┃  HAND_REPORT_KD2YGIYM\n  ┃  Use --status stuck instead if you cannot continue, or --status progress\n  ┃  for a milestone. Say what changed and list any commits. End with one line\n  ┃  `Delivered: <link or absolute path>` for each thing you delivered: a PR,\n  ┃  a merge request, a document, a file. Hand reads your report, not your\n  ┃  terminal.\n  ┃  Wait for CI, a review or any slow check inside one blocking foreground\n  ┃  command, for example `gh pr checks URL --watch` or an `until ...; do\n  ┃  sleep 30; done` loop in a single shell call. Keep each call under the\n  ┃  longest tool timeout of your harness (about 9 minutes) and issue it again\n  ┃  until the wait is done. Never end your turn to wait and never wait in a\n  ┃  background shell, because ending a turn wakes the supervisor. Apart from\n  ┃  a milestone, write a report only when the work is done or you are stuck.\n  ┃\n\n  ┃\n  ┃\n  ┃\n  ┃  Build auto · Model Two Local Fake\n  " + opencodeBar + "\n   ⬝⬝⬝⬝⬝⬝⬝⬝ esc interrupt                    shift+tab agents  ctrl+p commands\n\n"

const opencodeDone80x24 = " • PONG                                                                         +\n  ┃  `Delivered: <link or absolute path>` for each thing you delivered: a PR,\n  ┃  a merge request, a document, a file. Hand reads your report, not your\n  ┃  terminal.\n  ┃  Wait for CI, a review or any slow check inside one blocking foreground\n  ┃  command, for example `gh pr checks URL --watch` or an `until ...; do\n  ┃  sleep 30; done` loop in a single shell call. Keep each call under the\n  ┃  longest tool timeout of your harness (about 9 minutes) and issue it again\n  ┃  until the wait is done. Never end your turn to wait and never wait in a\n  ┃  background shell, because ending a turn wakes the supervisor. Apart from\n  ┃  a milestone, write a report only when the work is done or you are stuck.\n  ┃\n\n     PONG\n\n     Build · Model Two · 15.1s · 0.1 tok/s\n\n  ┃\n  ┃\n  ┃\n  ┃  Build auto · Model Two Local Fake\n  " + opencodeBar + "\n  /tmp/proj:master                       7 (0%)  ctrl+p commands\n\n"

const opencodeUnsentScreen = " New session                   +\n\n\n\n\n\n\n\n\n" + opencodeBrief + "  ┃  Build auto · x (unavailable) nope\n  " + opencodeBar + "\n  /tmp/proj:master                              shift+tab agents  ctrl+p commands\n"

func (fx *attemptFixture) opencodeSession(params map[string]string) {
	fx.h.t.Helper()
	params["on --version"], params["on models"] = "fake 1.0\n", ""
	fakebin.Install(fx.h.t, fx.h.vars["PATH"], "opencode", "ocsession", params)
}

func startOpencode(fx *attemptFixture, wait time.Duration) (string, string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	return fx.h.runCtx(ctx, "attempt", "start", "--harness", "opencode", "--prompt-file", fx.brief, "t1")
}

func runOpencode(fx *attemptFixture) (string, string, int) {
	return fx.h.run("attempt", "start", "--harness", "opencode", "--prompt-file", fx.brief, "t1")
}

func TestOpencodeThatSubmitsItsOwnPromptIsSubmitted(t *testing.T) {
	setWait(t, cli.PrefillWait, 30*time.Second)
	for name, c := range map[string]struct{ screen, status string }{
		"working, footer scrolled off": {opencodeWorking80x24, "working"},
		"done, footer scrolled off":    {opencodeDone80x24, "done"},
		"dialog bar above the box":     {"  ┃  Free limit reached\n  " + opencodeBar + "\n" + opencodeWorking80x24, "working"},
	} {
		fx := newAttemptFixture(t)
		fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = c.screen, c.status })
		out, errOut, code := startOpencode(fx, 30*time.Second)
		if code != 0 || !strings.Contains(out, "prompt: submitted") || strings.Contains(out, "Press Enter") || len(fx.rt.keysSent()) != 0 {
			t.Fatalf("%s: code=%d out=%q stderr=%q keys=%q", name, code, out, errOut, fx.rt.keysSent())
		}
		if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); strings.Contains(woke, "attempt.blocked") {
			t.Fatalf("%s: wait = %q", name, woke)
		}
		if orient := fx.h.ok("orient"); strings.Contains(orient, "blocked") {
			t.Fatalf("%s: orient = %q", name, orient)
		}
	}
}

func TestOpencodeSessionWithAUserMessageIsSubmittedWhateverTheScreenShows(t *testing.T) {
	setWait(t, cli.PrefillWait, 30*time.Second)
	fx := newAttemptFixture(t)
	fx.opencodeSession(map[string]string{"messages": "model-switched,user,assistant"})
	fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = opencodeUnsentScreen, "working" })
	out, errOut, code := startOpencode(fx, 30*time.Second)
	if code != 0 || !strings.Contains(out, "prompt: submitted") || len(fx.rt.keysSent()) != 0 {
		t.Fatalf("code=%d out=%q stderr=%q keys=%q", code, out, errOut, fx.rt.keysSent())
	}
}

func TestOpencodeSessionWithoutAUserMessageFallsBackToTheScreen(t *testing.T) {
	setWait(t, cli.PrefillWait, 30*time.Second)
	for name, params := range map[string]map[string]string{
		"no user message": {"messages": "model-switched,assistant,idle"},
		"unexpected":      {"body": `{"error":"nope"}`},
		"not json":        {"body": "oops"},
	} {
		fx := newAttemptFixture(t)
		fx.opencodeSession(params)
		fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = opencodeWorking80x24, "working" })
		out, errOut, code := startOpencode(fx, 30*time.Second)
		if code != 0 || !strings.Contains(out, "prompt: submitted") || len(fx.rt.keysSent()) != 0 {
			t.Fatalf("%s: code=%d out=%q stderr=%q keys=%q", name, code, out, errOut, fx.rt.keysSent())
		}
	}
}

func TestOpencodeSessionWithoutAUserMessageDoesNotHideAnUnsentBrief(t *testing.T) {
	setWait(t, cli.PrefillWait, 600*time.Millisecond)
	fx := newAttemptFixture(t)
	fx.opencodeSession(map[string]string{"messages": "model-switched,assistant"})
	fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = opencodeUnsentScreen, "working" })
	out, errOut, code := runOpencode(fx)
	if code != 0 || !strings.Contains(out, "prompt: not submitted") || len(fx.rt.keysSent()) != 0 {
		t.Fatalf("code=%d out=%q stderr=%q keys=%q", code, out, errOut, fx.rt.keysSent())
	}
}

func TestOpencodeSlowAPIKeepsTheScreenFallback(t *testing.T) {
	setWait(t, cli.PrefillWait, 30*time.Second)
	wait := *cli.APICheckWait
	*cli.APICheckWait = 300 * time.Millisecond
	t.Cleanup(func() { *cli.APICheckWait = wait })
	fx := newAttemptFixture(t)
	setWait(t, &proc.Linger, 2*time.Second)
	setWait(t, &proc.Grace, 500*time.Millisecond)
	pids := filepath.Join(t.TempDir(), "pids")
	fx.opencodeSession(map[string]string{"messages": "user", "apisleep": "300s", "pid": pids})
	fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = opencodeWorking80x24, "working" })
	out, errOut, code := startOpencode(fx, 10*time.Second)
	if code != 0 || !strings.Contains(out, "prompt: submitted") || len(fx.rt.keysSent()) != 0 {
		t.Fatalf("code=%d out=%q stderr=%q keys=%q", code, out, errOut, fx.rt.keysSent())
	}
	if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); strings.Contains(woke, "attempt.blocked") {
		t.Fatalf("wait = %q", woke)
	}
	if orient := fx.h.ok("orient"); strings.Contains(orient, "blocked") {
		t.Fatalf("orient = %q", orient)
	}
	var raw []byte
	eventually(t, func() bool {
		raw, _ = os.ReadFile(pids)
		return len(raw) > 0
	})
	for _, field := range strings.Fields(string(raw)) {
		pid, err := strconv.Atoi(field)
		if err != nil {
			t.Fatal(err)
		}
		eventually(t, func() bool { return !alive(pid) })
	}
}

func TestOpencodeStillLoadingOrHoldingTheBriefingIsNotSubmitted(t *testing.T) {
	for name, c := range map[string]struct{ screen, status string }{
		"loading":                 {"\n", "working"},
		"in the input box":        {opencodeUnsentScreen, "working"},
		"in the input box, done":  {opencodeUnsentScreen, "done"},
		"no bar":                  {"  ┃  Fix the login bug\n  ┃  When you finish, report to Hand\n", "working"},
		"changed box glyph":       {strings.ReplaceAll(opencodeUnsentScreen, "┃", "│"), "working"},
		"empty box without a bar": {"  ┃\n  ┃\n", "working"},
		"bar without a box":       {"\n" + opencodeBar + "\n", "working"},
		"brief above an idle box": {opencodeWorking80x24, "idle"},
		"bar below the real bar":  {opencodeUnsentScreen + "  " + opencodeBar + "\n", "working"},
	} {
		setWait(t, cli.PrefillWait, 300*time.Millisecond)
		fx := newAttemptFixture(t)
		fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = c.screen, c.status })
		out, errOut, code := runOpencode(fx)
		if code != 0 || !strings.Contains(out, "prompt: not submitted") || len(fx.rt.keysSent()) != 0 {
			t.Fatalf("%s: code=%d out=%q stderr=%q keys=%q", name, code, out, errOut, fx.rt.keysSent())
		}
	}
}

func TestOpencodeUnsentBriefingGetsEnterWhenIdle(t *testing.T) {
	setWait(t, cli.PrefillWait, 30*time.Second)
	fx := newAttemptFixture(t)
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screen, rt.revision, rt.status, rt.afterKeys = opencodeUnsentScreen, 7, "idle", "working"
	})
	out := fx.h.ok("attempt", "start", "--harness", "opencode", "--prompt-file", fx.brief, "t1")
	if !strings.Contains(out, "prompt: submitted") || !slices.Equal(fx.rt.keysSent(), []string{"enter"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
}

func TestOpencodeBriefingIsSubmittedOnceItIsOnScreen(t *testing.T) {
	setWait(t, cli.PrefillWait, 30*time.Second)
	fx := newAttemptFixture(t)
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screen, rt.revision, rt.status, rt.afterKeys = opencodeScreen, 7, "idle", "working"
	})
	out := fx.h.ok("attempt", "start", "--harness", "opencode", "--prompt-file", fx.brief, "t1")
	if !strings.Contains(out, "prompt: submitted") || !slices.Equal(fx.rt.keysSent(), []string{"enter"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
	call := fx.rt.lastCreate()
	if filepath.Base(call.Command[0]) != exe("", "opencode") || !slices.Equal(call.Command[1:4], []string{"--standalone", "--auto", "--session"}) || !hasOpencodeID(call.Command[4]) || call.Command[5] != "--prompt" {
		t.Fatalf("argv = %q", call.Command)
	}
	if recent := fx.h.ok("orient"); !strings.Contains(recent, ",attempt.keys,t1") {
		t.Fatalf("orient = %q", recent)
	}
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "harness: opencode\n") {
		t.Fatalf("show = %q", show)
	}
}

func TestOpencodeBriefingThatNeverAppearsIsReported(t *testing.T) {
	setWait(t, cli.PrefillWait, 600*time.Millisecond)
	fx := newAttemptFixture(t)
	out, errOut, code := runOpencode(fx)
	if code != 0 || !strings.Contains(out, "prompt: not submitted") || !strings.Contains(out, "hand attempt keys --revision N a1 enter") || len(fx.rt.keysSent()) != 0 {
		t.Fatalf("code=%d out=%q stderr=%q keys=%q", code, out, errOut, fx.rt.keysSent())
	}
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "status: running") {
		t.Fatalf("show = %q", show)
	}
	if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); !strings.Contains(woke, `,attempt.blocked,t1,"a1: briefing not submitted; press Enter"`) {
		t.Fatalf("wait = %q", woke)
	}
}

func TestOpencodeEnterWithoutAStatusChangeIsNotConfirmed(t *testing.T) {
	setWait(t, cli.PrefillWait, 30*time.Second)
	fx := newAttemptFixture(t)
	fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = opencodeScreen, "idle" })
	out := fx.h.ok("attempt", "start", "--harness", "opencode", "--prompt-file", fx.brief, "t1")
	if !strings.Contains(out, "prompt: sent unconfirmed") || !strings.Contains(out, "only if the briefing is still in the input box") || !slices.Equal(fx.rt.keysSent(), []string{"enter", "enter", "enter"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
	if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); !strings.Contains(woke, `,attempt.blocked,t1,"a1: briefing sent but not confirmed; check the screen"`) {
		t.Fatalf("wait = %q", woke)
	}
}

func TestOpencodeGetsEnterOnlyWhileItIsKnownIdle(t *testing.T) {
	setWait(t, cli.PrefillWait, 600*time.Millisecond)
	for name, set := range map[string]func(*fakeRuntime){
		"working":        func(rt *fakeRuntime) { rt.screen, rt.status = opencodeScreen, "working" },
		"explain failed": func(rt *fakeRuntime) { rt.screen, rt.explainFail = opencodeScreen, "unavailable" },
	} {
		fx := newAttemptFixture(t)
		fx.rt.set(set)
		out, errOut, code := runOpencode(fx)
		if code != 0 || !strings.Contains(out, "prompt: not submitted") || len(fx.rt.keysSent()) != 0 {
			t.Fatalf("%s: code=%d out=%q stderr=%q keys=%q", name, code, out, errOut, fx.rt.keysSent())
		}
	}
}

func TestOpencodeStopsWaitingOnAGoneTerminal(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.rt.set(func(rt *fakeRuntime) { rt.readFail = "terminal_gone" })
	start := time.Now()
	out := fx.h.ok("attempt", "start", "--harness", "opencode", "--prompt-file", fx.brief, "t1")
	if !strings.Contains(out, "prompt: not submitted") || time.Since(start) > 20*time.Second {
		t.Fatalf("start = %q after %s", out, time.Since(start))
	}
}

func TestFailedLaunchRemovesItsWorktreeAndBranch(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.rt.srv.Handle("terminal.backend.create", func(json.RawMessage) (any, error) {
		return nil, fakeuhp.Fail{Code: "create_failed", Message: "terminal failed to start"}
	})
	_, errOut, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if code != 3 || !strings.Contains(errOut, "terminal failed to start") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if _, err := os.Stat(fx.h.worktree("t1-a1")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("worktree left behind: %v", err)
	}
	if out, err := exec.Command("git", "-C", fx.repo, "rev-parse", "--verify", "--quiet", fx.h.branch("t1-a1")).CombinedOutput(); err == nil {
		t.Fatalf("branch left behind: %s", out)
	}
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "status: failed") || !strings.Contains(show, "terminal failed to start") {
		t.Fatalf("show = %q", show)
	}
}

func TestRestartedServerInterruptsRunningAttempts(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.rt.srv.SetGeneration("gen-2")
	show := fx.h.ok("attempt", "show", "a1")
	if !strings.Contains(show, "status: interrupted") || !strings.Contains(show, "reason:") || !strings.Contains(show, "luvus server restarted") {
		t.Fatalf("show = %q", show)
	}
	if out := fx.h.ok("orient"); !strings.Contains(out, "a1 interrupted") {
		t.Fatalf("orient = %q", out)
	}
	if out := fx.start(); !strings.Contains(out, "attempt: a2") {
		t.Fatalf("restart after interrupt = %q", out)
	}
}

func TestExitedWorkerIsRecorded(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.rt.exitAll()
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "status: exited") || !strings.Contains(show, "reason:") || !strings.Contains(show, "terminal exited") {
		t.Fatalf("show = %q", show)
	}
}

func TestStaleLaunchingAttemptBecomesFailed(t *testing.T) {
	fx := newAttemptFixture(t)
	st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), func() time.Time { return fx.h.now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttempt(context.Background(), state.AttemptSpec{TaskID: 1, Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}}, filepath.Dir(fx.h.worktree("t1-a1"))); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	wt := fx.h.worktree("t1-a1")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	orphan := fx.rt.addShell(t, wt, "hand-a1")
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "status: launching") {
		t.Fatalf("fresh launching = %q", show)
	}
	fx.h.now = fx.h.now.Add(3 * time.Minute)
	var show string
	eventually(t, func() bool {
		show = fx.h.ok("attempt", "show", "a1")
		return strings.Contains(show, "status: failed")
	})
	if !strings.Contains(show, "launch did not finish") {
		t.Fatalf("stale launching = %q", show)
	}
	if !fx.rt.isClosed(orphan) {
		t.Fatal("a terminal left by the crashed launch is still open")
	}
}

func TestLaunchStopsTheWorkerWhenRecordingFails(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.rt.srv.Handle("terminal.backend.create", func(params json.RawMessage) (any, error) {
		res, err := fx.rt.create(params)
		st, openErr := state.Open(filepath.Join(fx.h.home, "hand.db"), func() time.Time { return fx.h.now })
		if openErr != nil {
			return nil, openErr
		}
		defer st.Close()
		if _, endErr := st.EndAttempt(context.Background(), 1, state.AttemptFailed, "raced"); endErr != nil {
			return nil, endErr
		}
		return res, err
	})
	if _, _, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1"); code == 0 {
		t.Fatal("start succeeded although the attempt could not be recorded")
	}
	if !gone(fx.rt.lastPID()) {
		t.Fatal("worker left running after its attempt could not be recorded")
	}
}

func TestLostCreateReplyStopsTheWorkerAndKeepsTheWorktree(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.rt.srv.Handle("terminal.backend.create", func(params json.RawMessage) (any, error) {
		if _, err := fx.rt.create(params); err != nil {
			return nil, err
		}
		return nil, fakeuhp.Drop
	})
	if _, _, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1"); code == 0 {
		t.Fatal("start succeeded without a create reply")
	}
	if !gone(fx.rt.lastPID()) {
		t.Fatal("worker from a lost create reply left running")
	}
	if _, err := os.Stat(fx.h.worktree("t1-a1")); err != nil {
		t.Fatalf("worktree removed after an ambiguous failure: %v", err)
	}
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "status: launching") {
		t.Fatalf("ambiguous launch = %q, want it left launching for sync", show)
	}
}

func TestLateWorkerAfterALostReplyIsStoppedBySync(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	late := make(chan int, 1)
	fx.rt.srv.Handle("terminal.backend.create", func(params json.RawMessage) (any, error) {
		go func() {
			time.Sleep(300 * time.Millisecond)
			_, _ = fx.rt.create(params)
			late <- fx.rt.lastPID()
		}()
		return nil, fakeuhp.Drop
	})
	if _, _, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1"); code == 0 {
		t.Fatal("start succeeded without a create reply")
	}
	pid := <-late
	fx.h.now = fx.h.now.Add(3 * time.Minute)
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "status: failed") {
		t.Fatalf("show = %q", show)
	}
	if !gone(pid) {
		t.Fatalf("late worker %d left running without a live attempt", pid)
	}
}

func TestSyncLeavesTheOperatorsTerminalsAlone(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	mine := fx.rt.addShell(t, fx.h.worktree("t1-a1"), "")
	fx.rt.srv.SetGeneration("gen-2")
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "status: interrupted") {
		t.Fatalf("show = %q", show)
	}
	if fx.rt.isClosed(mine) {
		t.Fatal("sync closed a terminal that does not belong to the attempt")
	}
}

func TestRestartStopsAWorkerThatSurvivedIt(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	pid := fx.rt.lastPID()
	fx.rt.srv.SetGeneration("gen-2")
	fx.h.ok("attempt", "show", "a1")
	if !gone(pid) {
		t.Fatalf("worker %d survived the restart and was left running", pid)
	}
}

func TestStaleLaunchStaysLiveWhileItsCleanupFails(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), func() time.Time { return fx.h.now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttempt(context.Background(), state.AttemptSpec{TaskID: 1, Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}}, filepath.Dir(fx.h.worktree("t1-a1"))); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	fx.rt.srv.Handle("terminal.backend.inventory", func(json.RawMessage) (any, error) {
		return nil, fakeuhp.Fail{Code: "unavailable", Message: "inventory is unavailable"}
	})
	fx.h.now = fx.h.now.Add(3 * time.Minute)
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "status: launching") {
		t.Fatalf("show = %q, want the attempt kept live until cleanup succeeds", show)
	}
	fx.rt.srv.Handle("terminal.backend.inventory", fx.rt.inventory)
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "status: failed") {
		t.Fatalf("retry show = %q", show)
	}
}

func TestCodexWorkerStartsInItsWorktree(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	codexHome := filepath.Join(fx.h.vars["HOME"], ".codex")
	if err := os.MkdirAll(codexHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexHome, "models_cache.json"), []byte(`{"models":[{"slug":"gpt-6-luna","supported_reasoning_levels":[{"effort":"low"}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("attempt", "start", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low", "--prompt-file", fx.brief, "t1")
	call := fx.rt.lastCreate()
	wt := fx.h.worktree("t1-a1")
	want := []string{"--dangerously-bypass-approvals-and-sandbox", "--disable", "hooks", "--cd", wt, "-m", "gpt-6-luna", "-c", "model_reasoning_effort=low"}
	if call.CWD != wt || !slices.Equal(call.Command[1:len(call.Command)-1], want) {
		t.Fatalf("create = %+v", call)
	}
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "launch: "+toon.Value(strings.Join(call.Command[:len(call.Command)-1], " "))) {
		t.Fatalf("show = %q, want the stored launch line to carry %q", show, call.Command)
	}
}

func (fx *attemptFixture) startAgy() string {
	fx.h.t.Helper()
	return fx.h.ok("attempt", "start", "--harness", "agy", "--model", "gemini-3.8-flash-low", "--prompt-file", fx.brief, "t1")
}

func trustScreen(path string) string {
	return "Accessing workspace:\n" + path + "\nDo you trust the contents of this project?\nAntigravity CLI requires permission to read, edit, and execute files here.\n> Yes, I trust this folder\n  No, exit\n  ↑/↓ Navigate · enter Confirm"
}

func claudeTrustScreen(path string) string {
	return "Accessing workspace:\n\n" + path + "\n\nQuick safety check: Is this a project you created or one you trust? (Like your\nown code, a well-known open source project, or work from your team). If not,\ntake a moment to review what's in this folder first.\n...\n❯ No, exit\n  Yes, I trust this folder\n\nEnter to confirm · Esc to cancel"
}

func claudeTrustScreenYes(path string) string {
	return strings.Replace(claudeTrustScreen(path), "❯ No, exit\n  Yes, I trust this folder", "  No, exit\n❯ Yes, I trust this folder", 1)
}

func TestAgyWorkersStartWithTheirBrief(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	out := fx.startAgy()
	call := fx.rt.lastCreate()
	want := []string{exe(fx.h.vars["PATH"], "agy"), "--model", "gemini-3.8-flash-low", "--dangerously-skip-permissions", "-i"}
	if !slices.Equal(call.Command[:5], want) || len(call.Command) != 6 || !strings.HasPrefix(call.Command[5], "Fix the login bug, commit, then stop.") {
		t.Fatalf("argv = %q", call.Command)
	}
	if !strings.Contains(out, "trust: not asked") || len(fx.rt.keysSent()) != 0 {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
}

func TestAgyTrustScreenIsAcceptedInItsOwnWorktree(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	wt := fx.h.worktree("t1-a1")
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screen, rt.revision, rt.afterScreen = trustScreen("   \n "+wt[:20]+"    \n "+wt[20:]+"   "), 4, "> \n"
	})
	out := fx.startAgy()
	if !strings.Contains(out, "trust: accepted") || !slices.Equal(fx.rt.keysSent(), []string{"enter"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
	events, err := openStore(t, fx.h).RecentEventsOf(context.Background(), []string{"attempt.keys", "attempt.blocked"}, 10)
	if err != nil || len(events) != 1 || events[0].Kind != "attempt.keys" || events[0].Detail != "a1: enter at launch" {
		t.Fatalf("events = %+v, err %v", events, err)
	}
}

func TestAgyTrustScreenForAnotherPathIsLeftAlone(t *testing.T) {
	t.Parallel()
	for name, path := range map[string]func(wt string) string{
		"elsewhere": func(string) string { return "/tmp/elsewhere" },
		"sibling":   func(wt string) string { return wt + "2" },
		"parent":    filepath.Dir,
		"spaced":    func(wt string) string { return wt[:len(wt)/2] + " " + wt[len(wt)/2:] },
	} {
		t.Run(name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			screen := trustScreen(path(fx.h.worktree("t1-a1")))
			fx.rt.set(func(rt *fakeRuntime) { rt.screen = screen })
			out := fx.startAgy()
			if !strings.Contains(out, "trust: not pressed") || !strings.Contains(out, "hand attempt read a1") || len(fx.rt.keysSent()) != 0 {
				t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
			}
			if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); !strings.Contains(woke, `,attempt.blocked,t1,"a1: agy asks to trust a folder that is not its worktree; check the screen"`) {
				t.Fatalf("wait = %q", woke)
			}
		})
	}
}

func TestAgyTrustScreenThatStaysIsNoted(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	screen := trustScreen(fx.h.worktree("t1-a1"))
	fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.afterScreen = screen, screen })
	out := fx.startAgy()
	if !strings.Contains(out, "trust: accepted") || !strings.Contains(out, "hand attempt read a1") || !slices.Equal(fx.rt.keysSent(), []string{"enter"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
	if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); !strings.Contains(woke, `,attempt.blocked,t1,"a1: agy trust screen did not clear; check the screen"`) {
		t.Fatalf("wait = %q", woke)
	}
}

func TestAgyTrustScreenThatComesLateIsPressed(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	screen := trustScreen(fx.h.worktree("t1-a1"))
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screens, rt.screen, rt.afterScreen, rt.status = []string{"", ""}, screen, "> \n", "idle"
	})
	out := fx.startAgy()
	if !strings.Contains(out, "trust: accepted") || !slices.Equal(fx.rt.keysSent(), []string{"enter"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
}

func TestAgyTrustScreenThatClearsSlowlyIsAccepted(t *testing.T) {
	fx := newAttemptFixture(t)
	setWait(t, cli.TrustWait, time.Second)
	setWait(t, cli.TrustConfirm, 3*time.Second)
	screen := trustScreen(fx.h.worktree("t1-a1"))
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screen = "> \n"
		for range 8 {
			rt.screens = append(rt.screens, screen)
		}
	})
	out := fx.startAgy()
	if !strings.Contains(out, "trust: accepted") || strings.Contains(out, "hand attempt read a1") || !slices.Equal(fx.rt.keysSent(), []string{"enter"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
}

func TestAgyTrustClearCheckIsBoundedByItsDeadline(t *testing.T) {
	fx := newAttemptFixture(t)
	screen := trustScreen(fx.h.worktree("t1-a1"))
	fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.afterScreen, rt.afterStall = screen, "> \n", 4*time.Second })
	began := time.Now()
	out := fx.startAgy()
	if took := time.Since(began); took > 3*time.Second || !strings.Contains(out, "trust: accepted") {
		t.Fatalf("start took %s: %q", took, out)
	}
	if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); !strings.Contains(woke, `"a1: agy trust screen did not clear; check the screen"`) {
		t.Fatalf("wait = %q", woke)
	}
}

func TestAgyTrustScreenSeenButNotPressedIsNoted(t *testing.T) {
	t.Parallel()
	wt := func(fx *attemptFixture) string { return fx.h.worktree("t1-a1") }
	for name, set := range map[string]func(fx *attemptFixture, rt *fakeRuntime){
		"other cursor": func(fx *attemptFixture, rt *fakeRuntime) {
			rt.screen = strings.Replace(trustScreen(wt(fx)), "> Yes", "❯ Yes", 1)
		},
		"conflicts": func(fx *attemptFixture, rt *fakeRuntime) {
			rt.screen, rt.keysFail = trustScreen(wt(fx)), "content_revision_conflict"
		},
		"keys refused": func(fx *attemptFixture, rt *fakeRuntime) {
			rt.screen, rt.keysFail = trustScreen(wt(fx)), "agent_not_ready"
		},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			fx.rt.set(func(rt *fakeRuntime) { set(fx, rt) })
			out := fx.startAgy()
			if !strings.Contains(out, "trust: not pressed") || !strings.Contains(out, "hand attempt read a1") || len(fx.rt.keysSent()) != 0 {
				t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
			}
			if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); !strings.Contains(woke, `,attempt.blocked,t1,"a1: agy trust screen was not pressed; check the screen"`) {
				t.Fatalf("wait = %q", woke)
			}
		})
	}
}

func TestClaudeTrustScreenWithCursorOnNoIsAccepted(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	wt := fx.h.worktree("t1-a1")
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screen, rt.revision, rt.keyScreens = claudeTrustScreen("   \n "+wt[:20]+"    \n "+wt[20:]+"   "), 4, []string{claudeTrustScreenYes(wt), "> \n"}
	})
	out := fx.start()
	if !strings.Contains(out, "trust: accepted") || !slices.Equal(fx.rt.keysSent(), []string{"down", "enter"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
	events, err := openStore(t, fx.h).RecentEventsOf(context.Background(), []string{"attempt.keys", "attempt.blocked"}, 10)
	if err != nil || len(events) != 1 || events[0].Kind != "attempt.keys" || events[0].Detail != "a1: down enter at launch" {
		t.Fatalf("events = %+v, err %v", events, err)
	}
}

func TestClaudeTrustScreenThatFollowsABannerWithinTheGraceIsAccepted(t *testing.T) {
	fx := newAttemptFixture(t)
	setWait(t, cli.TrustGrace, 5*time.Second)
	setWait(t, cli.TrustWait, 20*time.Second)
	wt := fx.h.worktree("t1-a1")
	banners := make([]string, 10)
	for i := range banners {
		banners[i] = "Claude Code v2.1.309\n"
	}
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screens, rt.screen, rt.revision, rt.keyScreens = banners, claudeTrustScreen(wt), 4, []string{claudeTrustScreenYes(wt), "> \n"}
	})
	out := fx.start()
	if !strings.Contains(out, "trust: accepted") || !slices.Equal(fx.rt.keysSent(), []string{"down", "enter"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
}

func TestClaudeThatShowsNoTrustScreenWithinTheGraceIsNotAsked(t *testing.T) {
	fx := newAttemptFixture(t)
	setWait(t, cli.TrustGrace, 400*time.Millisecond)
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = "Claude Code v2.1.309\n❯ \n" })
	start := time.Now()
	out := fx.start()
	if !strings.Contains(out, "trust: not asked") || len(fx.rt.keysSent()) != 0 || time.Since(start) < 400*time.Millisecond {
		t.Fatalf("start = %q after %s, keys = %q", out, time.Since(start), fx.rt.keysSent())
	}
}

func TestClaudeTrustScreenWithCursorOnYesIsAccepted(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	wt := fx.h.worktree("t1-a1")
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screen, rt.revision, rt.afterScreen = claudeTrustScreenYes(wt), 4, "> \n"
	})
	out := fx.start()
	if !strings.Contains(out, "trust: accepted") || !slices.Equal(fx.rt.keysSent(), []string{"enter"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
	events, err := openStore(t, fx.h).RecentEventsOf(context.Background(), []string{"attempt.keys", "attempt.blocked"}, 10)
	if err != nil || len(events) != 1 || events[0].Kind != "attempt.keys" || events[0].Detail != "a1: enter at launch" {
		t.Fatalf("events = %+v, err %v", events, err)
	}
}

func TestClaudeTrustScreenForAnotherPathIsLeftAlone(t *testing.T) {
	t.Parallel()
	for name, path := range map[string]func(wt string) string{
		"elsewhere": func(string) string { return "/tmp/elsewhere" },
		"sibling":   func(wt string) string { return wt + "2" },
		"parent":    filepath.Dir,
		"spaced":    func(wt string) string { return wt[:len(wt)/2] + " " + wt[len(wt)/2:] },
	} {
		t.Run(name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			screen := claudeTrustScreen(path(fx.h.worktree("t1-a1")))
			fx.rt.set(func(rt *fakeRuntime) { rt.screen = screen })
			out := fx.start()
			if !strings.Contains(out, "trust: not pressed") || !strings.Contains(out, "hand attempt read a1") || len(fx.rt.keysSent()) != 0 {
				t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
			}
			if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); !strings.Contains(woke, `,attempt.blocked,t1,"a1: claude asks to trust a folder that is not its worktree; check the screen"`) {
				t.Fatalf("wait = %q", woke)
			}
		})
	}
}

func TestClaudeTrustScreenThatStaysOnNoIsNotConfirmed(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	screen := claudeTrustScreen(fx.h.worktree("t1-a1"))
	fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.afterScreen = screen, screen })
	out := fx.start()
	if !strings.Contains(out, "trust: not pressed") || !strings.Contains(out, "hand attempt read a1") || !slices.Equal(fx.rt.keysSent(), []string{"down"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
	if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); !strings.Contains(woke, `,attempt.blocked,t1,"a1: claude trust screen was not pressed; check the screen"`) {
		t.Fatalf("wait = %q", woke)
	}
	events, err := openStore(t, fx.h).RecentEventsOf(context.Background(), []string{"attempt.keys"}, 10)
	if err != nil || len(events) != 1 || events[0].Detail != "a1: down at launch" {
		t.Fatalf("events = %+v, err %v", events, err)
	}
}

func TestClaudeTrustScreenThatStaysOnYesIsNoted(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	screen := claudeTrustScreenYes(fx.h.worktree("t1-a1"))
	fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.afterScreen = screen, screen })
	out := fx.start()
	if !strings.Contains(out, "trust: accepted") || !slices.Equal(fx.rt.keysSent(), []string{"enter"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
	if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); !strings.Contains(woke, `,attempt.blocked,t1,"a1: claude trust screen did not clear; check the screen"`) {
		t.Fatalf("wait = %q", woke)
	}
}

func TestClaudeTrustScreenDrawnAfterTheAgentReportsWorkingIsAccepted(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	wt := fx.h.worktree("t1-a1")
	blank := strings.Repeat("   \n", 24)
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screens, rt.screen, rt.revision = []string{blank, blank, blank}, claudeTrustScreen(wt), 4
		rt.keyScreens = []string{claudeTrustScreenYes(wt), "> \n"}
	})
	out := fx.start()
	if !strings.Contains(out, "trust: accepted") || !slices.Equal(fx.rt.keysSent(), []string{"down", "enter"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
}

func TestClaudeTrustScreenThatNeverComesEndsAtTheTrustWait(t *testing.T) {
	fx := newAttemptFixture(t)
	blank := strings.Repeat("   \n", 24)
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = blank })
	began := time.Now()
	out := fx.start()
	if took := time.Since(began); took > 4*time.Second || !strings.Contains(out, "trust: not asked") || len(fx.rt.keysSent()) != 0 {
		t.Fatalf("start took %s: %q, keys = %q", time.Since(began), out, fx.rt.keysSent())
	}
}

func TestClaudeTrustScreenIsNotPressedUntilItsRevisionSettles(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	wt := fx.h.worktree("t1-a1")
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screen, rt.revisions = claudeTrustScreen(wt), []int64{4, 5}
		rt.keyScreens = []string{claudeTrustScreenYes(wt), "> \n"}
	})
	out := fx.start()
	if !strings.Contains(out, "trust: accepted") || !slices.Equal(fx.rt.keysSent(), []string{"down", "enter"}) {
		t.Fatalf("start = %q, keys = %q", out, fx.rt.keysSent())
	}
	if revs := fx.rt.keyRevisions(); len(revs) == 0 || revs[0] != 5 {
		t.Fatalf("first key was sent at revision %v, want 5, the one that stayed", revs)
	}
}

func TestAttemptStartWarnsOnceFiveAttemptsAreLive(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	for i := 2; i <= 6; i++ {
		fx.h.ok("task", "add", "app", "Task "+strconv.Itoa(i))
		fx.h.ok("task", "start", "t"+strconv.Itoa(i))
	}
	start := func(task string) string {
		return fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, task)
	}
	for _, task := range []string{"t1", "t2", "t3", "t4", "t5"} {
		if out := start(task); strings.Contains(out, "already live") {
			t.Fatalf("%s warned before five were live: %q", task, out)
		}
	}
	if out := start("t6"); !strings.Contains(out, "5 attempts are already live in this fleet") {
		t.Fatalf("sixth start = %q", out)
	}
}

func TestAgyWarnsWhenItsModelListFailed(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fakebin.Install(t, fx.h.vars["PATH"], "agy", "fake", map[string]string{"exit": "1", "stderr": "Error: Please sign in to view available models."})
	fx.h.ok("models", "--refresh", "agy")
	out, errOut, code := fx.h.run("attempt", "start", "--harness", "agy", "--model", "gemini-3.8-flash-low", "--prompt-file", fx.brief, "t1")
	if code != 0 || !strings.Contains(out, `warn: "agy model gemini-3.8-flash-low could not be checked: agy is not signed in; run agy and sign in`) || !strings.Contains(out, "starting anyway") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if list := fx.h.ok("attempt", "list"); !strings.Contains(list, "a1,") {
		t.Fatalf("list = %q", list)
	}
}

func TestAttemptStopEndsTheRowWhenItsTerminalWillNotClose(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.rt.set(func(rt *fakeRuntime) { rt.closeFail = "backend_error" })
	out, errOut, code := fx.h.run("attempt", "stop", "a1")
	if code != 0 || !strings.Contains(out, "status: stopped") || !strings.Contains(out, "did not close") {
		t.Fatalf("stop: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestAttemptStartContinueInheritsTheRoute(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	out := fx.h.ok("attempt", "start", "--continue", "a1", "--prompt-file", fx.brief, "t1")
	for _, want := range []string{"attempt: a2", "continues: a1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("start = %q, missing %q", out, want)
		}
	}
	if call := fx.rt.lastCreate(); !strings.Contains(strings.Join(call.Command, " "), "--model sonnet --effort low") {
		t.Fatalf("argv = %q, want the route of a1", call.Command)
	}
	if show := fx.h.ok("attempt", "show", "a2"); !strings.Contains(show, "harness: claude sonnet low") {
		t.Fatalf("show = %q", show)
	}
}

func TestAttemptStartContinueOverridesOnlyTheFlagGiven(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	fx.h.ok("attempt", "start", "--continue", "a1", "--effort", "max", "--prompt-file", fx.brief, "t1")
	if call := fx.rt.lastCreate(); !strings.Contains(strings.Join(call.Command, " "), "--model sonnet --effort max") {
		t.Fatalf("argv = %q, want the inherited model and the explicit effort", call.Command)
	}
	if show := fx.h.ok("attempt", "show", "a2"); !strings.Contains(show, "harness: claude sonnet max") {
		t.Fatalf("show = %q", show)
	}
}

func TestAttemptStartContinueHonorsAnExplicitlyEmptyFlag(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	_, errOut, code := fx.h.run("attempt", "start", "--continue", "a1", "--model", "", "--prompt-file", fx.brief, "t1")
	if code == 0 || !strings.Contains(errOut, `claude model ""`) {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestAttemptStartContinueNamesTheAttemptWhenItsModelIsInvalid(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	db, err := sql.Open("sqlite", filepath.Join(fx.h.home, "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE attempt SET model = 'bad model' WHERE id = 1`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	_, errOut, code := fx.h.run("attempt", "start", "--continue", "a1", "--prompt-file", fx.brief, "t1")
	if code == 0 || !strings.Contains(errOut, `model "bad model"`) || !strings.Contains(errOut, "continued attempt a1") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestAttemptStartContinueWithNoRecordedRouteFallsBackToTheFlags(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	db, err := sql.Open("sqlite", filepath.Join(fx.h.home, "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE attempt SET harness = '', model = '', effort = '' WHERE id = 1`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	_, errOut, code := fx.h.run("attempt", "start", "--continue", "a1", "--prompt-file", fx.brief, "t1")
	if code != 2 || !strings.Contains(errOut, "continued attempt a1 recorded no harness") || !strings.Contains(errOut, "give --harness, --model and --effort") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	branch := fx.h.branch("t1-a1")
	out := fx.h.ok("attempt", "start", "--continue", "a1", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	for _, want := range []string{"attempt: a2", "continues: a1", "branch: " + branch} {
		if !strings.Contains(out, want) {
			t.Fatalf("start = %q, missing %q", out, want)
		}
	}
}

func TestAttemptStartWithoutContinueStillNeedsTheFlags(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	_, errOut, code := fx.h.run("attempt", "start", "--prompt-file", fx.brief, "t1")
	if code != 2 || !strings.Contains(errOut, "give --harness, --model and --effort") || strings.Contains(errOut, "a1") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if list := fx.h.ok("attempt", "list"); strings.Contains(list, "a2") {
		t.Fatalf("list = %q, want no a2", list)
	}
}

func TestAttemptStartContinueChecksOutTheEarlierBranch(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	branch := fx.h.branch("t1-a1")
	_, errOut, code := fx.h.run("attempt", "start", "--continue", "a1", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if code != 3 || !strings.Contains(errOut, "stop it first with `hand attempt stop a1`") {
		t.Fatalf("live a1 code=%d stderr=%q", code, errOut)
	}
	fx.h.ok("attempt", "stop", "a1")
	_, errOut, code = fx.h.run("attempt", "start", "--continue", "a1", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if code != 3 || !strings.Contains(errOut, "run `hand attempt clean a1` first") {
		t.Fatalf("uncleaned a1 code=%d stderr=%q", code, errOut)
	}
	wt1 := fx.h.worktree("t1-a1")
	gitIn(t, wt1, "commit", "-q", "--allow-empty", "-m", "first attempt")
	tip := gitIn(t, wt1, "rev-parse", "HEAD")
	fx.h.ok("attempt", "clean", "a1")
	out := fx.h.ok("attempt", "start", "--continue", "a1", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	for _, want := range []string{"attempt: a2", "branch: " + branch, "continues: a1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("start = %q, missing %q", out, want)
		}
	}
	wt2 := fx.h.worktree("t1-a2")
	if got := gitIn(t, wt2, "rev-parse", "--abbrev-ref", "HEAD"); got != branch {
		t.Fatalf("worktree branch = %q, want %q", got, branch)
	}
	if got := gitIn(t, wt2, "rev-parse", "HEAD"); got != tip {
		t.Fatalf("worktree tip = %q, want %q", got, tip)
	}
	if show := fx.h.ok("attempt", "show", "a2"); !strings.Contains(show, "continues: a1") {
		t.Fatalf("show = %q", show)
	}
	fx.h.ok("attempt", "stop", "a2")
	fx.h.ok("attempt", "clean", "a2")
	if got := gitIn(t, fx.repo, "rev-parse", "--verify", "refs/heads/"+branch); got != tip {
		t.Fatalf("branch after clean = %q, want %q", got, tip)
	}
}

func TestAttemptStartContinueRefusesAnotherTasksAttemptAndBase(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	fx.h.ok("task", "add", "app", "Other")
	fx.h.ok("task", "start", "t2")
	_, errOut, code := fx.h.run("attempt", "start", "--continue", "a1", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t2")
	if code != 2 || !strings.Contains(errOut, "attempt a1 belongs to task t1, not t2") {
		t.Fatalf("other task code=%d stderr=%q", code, errOut)
	}
	_, errOut, code = fx.h.run("attempt", "start", "--continue", "a1", "--base", "main", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if code != 2 || !strings.Contains(errOut, "--base does not apply") {
		t.Fatalf("base code=%d stderr=%q", code, errOut)
	}
	if list := fx.h.ok("attempt", "list"); strings.Contains(list, "a2") {
		t.Fatalf("refused starts left an attempt: %q", list)
	}
}

func TestAttemptStartBasesTheWorktreeOnAFetchedOriginMain(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	origin := gitIn(t, fx.repo, "remote", "get-url", "origin")
	other := t.TempDir()
	gitIn(t, other, "clone", "-q", origin, ".")
	gitIn(t, other, "commit", "-q", "--allow-empty", "-m", "ahead")
	gitIn(t, other, "push", "-q", "origin", "main")
	ahead := gitIn(t, other, "rev-parse", "HEAD")
	if gitIn(t, fx.repo, "rev-parse", "main") == ahead {
		t.Fatal("fixture main is not behind origin")
	}
	fx.start()
	if got := gitIn(t, fx.h.worktree("t1-a1"), "rev-parse", "HEAD"); got != ahead {
		t.Fatalf("worktree tip = %q, want origin's %q", got, ahead)
	}
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	fx.h.ok("attempt", "start", "--base", "main", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if got := gitIn(t, fx.h.worktree("t1-a2"), "rev-parse", "HEAD"); got == ahead {
		t.Fatalf("explicit --base main started from origin's %q", got)
	}
}

func (fx *attemptFixture) startDefault() string {
	fx.h.t.Helper()
	return fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
}

func TestAttemptStartFollowsTheBranchOriginHeadPointsTo(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	other := t.TempDir()
	gitIn(t, other, "clone", "-q", gitIn(t, fx.repo, "remote", "get-url", "origin"), ".")
	gitIn(t, other, "checkout", "-q", "-b", "master")
	gitIn(t, other, "commit", "-q", "--allow-empty", "-m", "on master")
	gitIn(t, other, "push", "-q", "origin", "master")
	gitIn(t, fx.repo, "fetch", "-q", "origin")
	gitIn(t, fx.repo, "remote", "set-head", "origin", "master")
	out := fx.startDefault()
	if strings.Contains(out, "warning") {
		t.Fatalf("start = %q", out)
	}
	if got, want := gitIn(t, fx.h.worktree("t1-a1"), "rev-parse", "HEAD"), gitIn(t, other, "rev-parse", "HEAD"); got != want {
		t.Fatalf("worktree tip = %q, want origin/master %q", got, want)
	}
	if out, err := exec.Command("git", "-C", fx.repo, "config", "--get", "branch."+fx.h.branch("t1-a1")+".remote").CombinedOutput(); err == nil {
		t.Fatalf("new branch tracks %q", out)
	}
}

func TestAttemptStartWithoutAnOriginUsesTheLocalBranch(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	gitIn(t, fx.repo, "remote", "remove", "origin")
	gitIn(t, fx.repo, "commit", "-q", "--allow-empty", "-m", "local only")
	out := fx.startDefault()
	if strings.Contains(out, "warning") {
		t.Fatalf("start = %q", out)
	}
	if got, want := gitIn(t, fx.h.worktree("t1-a1"), "rev-parse", "HEAD"), gitIn(t, fx.repo, "rev-parse", "HEAD"); got != want {
		t.Fatalf("worktree tip = %q, want local HEAD %q", got, want)
	}
}

func TestAttemptStartWarnsAndUsesTheLastFetchedRefWhenTheFetchFails(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	known := gitIn(t, fx.repo, "rev-parse", "origin/main")
	gitIn(t, fx.repo, "commit", "-q", "--allow-empty", "-m", "local only")
	gitIn(t, fx.repo, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing.git"))
	out := fx.startDefault()
	if want := "warning: \"fetch failed ("; !strings.Contains(out, want) || !strings.Contains(out, "using origin/main at "+known[:7]) {
		t.Fatalf("start = %q", out)
	}
	if got := gitIn(t, fx.h.worktree("t1-a1"), "rev-parse", "HEAD"); got != known {
		t.Fatalf("worktree tip = %q, want last fetched %q", got, known)
	}
}

func TestAttemptStartWarnsAndUsesTheLocalBranchWhenTheFetchFailsWithNothingFetched(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	gitIn(t, fx.repo, "remote", "remove", "origin")
	gitIn(t, fx.repo, "remote", "add", "origin", filepath.Join(t.TempDir(), "missing.git"))
	out := fx.startDefault()
	if !strings.Contains(out, "warning: \"fetch failed (") || !strings.Contains(out, "using the local HEAD") {
		t.Fatalf("start = %q", out)
	}
	if got, want := gitIn(t, fx.h.worktree("t1-a1"), "rev-parse", "HEAD"), gitIn(t, fx.repo, "rev-parse", "HEAD"); got != want {
		t.Fatalf("worktree tip = %q, want local HEAD %q", got, want)
	}
}

func TestAttemptStartContinueKeepsTheBranchWhenTheWorktreeCannotBeMade(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	branch := fx.h.branch("t1-a1")
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	blocker := fx.h.worktree("t1-a2")
	if err := os.MkdirAll(blocker, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocker, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, code := fx.h.run("attempt", "start", "--continue", "a1", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if code == 0 {
		t.Fatal("start succeeded into an occupied worktree path")
	}
	gitIn(t, fx.repo, "rev-parse", "--verify", "refs/heads/"+branch)
}

func TestAttemptStartContinueRefusesAMissingBranchBeforeRecordingAnAttempt(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	gitIn(t, fx.repo, "branch", "-D", fx.h.branch("t1-a1"))
	_, errOut, code := fx.h.run("attempt", "start", "--continue", "a1", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if code != 3 || !strings.Contains(errOut, "no longer exists") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if list := fx.h.ok("attempt", "list"); strings.Contains(list, "a2") {
		t.Fatalf("refused start left an attempt: %q", list)
	}
}

func TestAttemptListFiltersByStatus(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	start := func() {
		fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	}
	start()
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "clean", "a1")
	start()
	fx.h.ok("attempt", "stop", "a2")
	start()
	for _, tc := range []struct {
		status string
		want   []string
		omit   []string
	}{
		{"live", []string{"a3,t1"}, []string{"a1,t1", "a2,t1"}},
		{"stopped", []string{"a2,t1"}, []string{"a1,t1", "a3,t1"}},
		{"cleaned", []string{"a1,t1"}, []string{"a2,t1", "a3,t1"}},
		{"live,stopped", []string{"a2,t1", "a3,t1"}, []string{"a1,t1"}},
	} {
		out := fx.h.ok("attempt", "list", "--status", tc.status)
		for _, want := range tc.want {
			if !strings.Contains(out, want) {
				t.Fatalf("attempt list --status %s = %q, want %q", tc.status, out, want)
			}
		}
		for _, omit := range tc.omit {
			if strings.Contains(out, omit) {
				t.Fatalf("attempt list --status %s = %q, got %q", tc.status, out, omit)
			}
		}
	}
	if _, errOut, code := fx.h.run("attempt", "list", "--status", "bogus"); code != 2 || !strings.Contains(errOut, `unknown attempt status "bogus"`) {
		t.Fatalf("bad status: code=%d stderr=%q", code, errOut)
	}
}
