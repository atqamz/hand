package cli_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func originPusher(t *testing.T, fx *attemptFixture) (string, func(branch string) string) {
	t.Helper()
	origin := gitIn(t, fx.repo, "remote", "get-url", "origin")
	other := t.TempDir()
	gitIn(t, other, "clone", "-q", origin, ".")
	return origin, func(branch string) string {
		t.Helper()
		gitIn(t, other, "checkout", "-q", "-B", branch)
		gitIn(t, other, "commit", "-q", "--allow-empty", "-m", "ahead")
		gitIn(t, other, "push", "-q", "origin", branch)
		return gitIn(t, other, "rev-parse", "HEAD")
	}
}

func TestAttemptStartFetchesAgainOnlyAfterAMinuteOrForAMissingRef(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	origin, push := originPusher(t, fx)
	n := 0
	start := func(want, step string, extra ...string) string {
		t.Helper()
		n++
		attempt := "a" + strconv.Itoa(n)
		out := fx.h.ok(append([]string{"attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1"}, extra...)...)
		if got := gitIn(t, fx.h.worktree("t1-"+attempt), "rev-parse", "HEAD"); got != want {
			t.Fatalf("%s: worktree tip = %s, want %s: %q", step, got, want, out)
		}
		fx.h.ok("attempt", "stop", attempt)
		fx.h.ok("attempt", "clean", attempt)
		return out
	}

	first := push("main")
	start(first, "the first start")
	second := push("main")
	note := "not fetched again: origin/main is at " + gitIn(t, fx.repo, "rev-parse", "--short", first) + ", fetched 0 s ago"
	if out := start(first, "at once"); !strings.Contains(out, note) {
		t.Fatalf("start at once = %q, want %q", out, note)
	}
	fx.h.advance(time.Minute - time.Nanosecond)
	start(first, "just under a minute")
	fx.h.advance(time.Nanosecond)
	if out := start(second, "after a minute"); strings.Contains(out, "not fetched again") {
		t.Fatalf("start after a minute = %q", out)
	}
	later := push("main")
	fx.h.advance(-time.Second)
	start(later, "the clock went back")
	second = push("main")
	gitIn(t, fx.repo, "remote", "set-url", "origin", origin+"/.")
	start(second, "another origin address")
	gitIn(t, fx.repo, "remote", "set-url", "origin", origin)

	third := push("main")
	fx.h.advance(time.Minute)
	if err := os.Rename(origin, origin+".away"); err != nil {
		t.Fatal(err)
	}
	if out := start(second, "origin away"); !strings.Contains(out, "fetch failed (") {
		t.Fatalf("start with origin away = %q", out)
	}
	out, errOut, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "--base", "origin/nothing", "t1")
	if code == 0 || !strings.Contains(errOut, "fetching origin for --base origin/nothing") || !strings.Contains(out+errOut, "the fetch for it failed") {
		t.Fatalf("missing base with origin away: exit %d: %s%s", code, out, errOut)
	}
	if err := os.Rename(origin+".away", origin); err != nil {
		t.Fatal(err)
	}
	start(third, "after a failed fetch")

	feature := push("feature")
	start(feature, "a base not fetched yet", "--base", "origin/feature")

	fourth := push("main")
	start(third, "a base that is there", "--base", "origin/main")
	gitIn(t, fx.repo, "update-ref", "-d", "refs/remotes/origin/main")
	start(fourth, "no remote-tracking branch")
}

func TestAttemptStartsAtTheSameMomentShareARecentFetch(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	_, push := originPusher(t, fx)
	tasks := []string{"t1", "t2", "t3", "t4"}
	for _, task := range tasks[1:] {
		fx.h.ok("task", "add", "app", "Also "+task)
		fx.h.ok("task", "start", task)
	}
	want := push("main")
	fx.startDefault()
	push("main")
	var wg sync.WaitGroup
	for _, task := range tasks[1:] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, errOut, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, task)
			if code != 0 || strings.Contains(out, "fetch failed") {
				t.Errorf("%s: exit %d: %s%s", task, code, out, errOut)
			}
		}()
	}
	wg.Wait()
	worktrees, err := filepath.Glob(filepath.Join(filepath.Dir(fx.h.worktree("t1-a1")), "*"))
	if err != nil || len(worktrees) != len(tasks) {
		t.Fatalf("worktrees = %q, %v", worktrees, err)
	}
	for _, dir := range worktrees {
		if got := gitIn(t, dir, "rev-parse", "HEAD"); got != want {
			t.Fatalf("%s began from %s, want the fetched %s", dir, got, want)
		}
	}
}
