package cli_test

import (
	"database/sql"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type continuedPair struct {
	joinedPair
	t       *testing.T
	log     func() string
	origin  string
	branch  string
	attempt int
}

func startContinued(t *testing.T) *continuedPair {
	t.Helper()
	p := &continuedPair{joinedPair: joinRunner(t), t: t, attempt: 1}
	p.log = startRunner(t, p.machine.h)
	eventually(t, p.connected)
	p.machine.h.ok("runner", "project", "add", "app", p.checkout)
	p.host.h.ok(p.start...)
	p.origin = gitIn(t, p.host.repo, "remote", "get-url", "origin")
	p.branch = gitIn(t, p.worktree(), "branch", "--show-current")
	return p
}

func (p *continuedPair) connected() bool {
	return strings.Contains(p.host.h.ok("runner", "list"), "laptop,connected")
}

func (p *continuedPair) worktree() string { return p.machine.rt.lastCreate().CWD }

func (p *continuedPair) brief() string {
	command := p.machine.rt.lastCreate().Command
	return command[len(command)-1]
}

func (p *continuedPair) commit(dir, subject string) string {
	p.t.Helper()
	gitIn(p.t, dir, "commit", "-q", "--allow-empty", "-m", subject)
	return gitIn(p.t, dir, "rev-parse", "HEAD")
}

func (p *continuedPair) end() {
	p.t.Helper()
	ref := "a" + strconv.Itoa(p.attempt)
	p.host.h.ok("attempt", "stop", ref)
	p.host.h.ok("attempt", "clean", ref)
}

func (p *continuedPair) args(ref string, more ...string) []string {
	return append([]string{"attempt", "start", "--continue", ref, "--prompt-file", p.host.brief, "t1"}, more...)
}

func (p *continuedPair) again(want string) string {
	p.t.Helper()
	out, errOut, code := p.host.h.run(p.args("a" + strconv.Itoa(p.attempt))...)
	p.attempt++
	if code != 0 || !strings.Contains(out, "attempt: a"+strconv.Itoa(p.attempt)+"\nrunner: laptop\n") || !strings.Contains(out, "status: running") {
		p.t.Fatalf("continue = %d %q %q\n%s", code, out, errOut, p.log())
	}
	if got := gitIn(p.t, p.worktree(), "branch", "--show-current"); got != p.branch {
		p.t.Fatalf("branch = %q, want %q", got, p.branch)
	}
	if got := gitIn(p.t, p.worktree(), "rev-parse", "HEAD"); got != want {
		p.t.Fatalf("the worktree is at %s, want %s\n%s", got, want, out)
	}
	return out
}

func TestAnAttemptContinuesOnItsRunner(t *testing.T) {
	p := startContinued(t)
	h := p.host.h
	local := p.commit(p.worktree(), "work")
	gitIn(t, p.worktree(), "push", "-q", "origin", "HEAD")
	p.end()
	out := p.again(local)
	has(t, "start", out, "continues: a1")
	if strings.Contains(out, "warning") || !strings.HasPrefix(p.brief(), "Fix the login bug") {
		t.Fatalf("a plain continue = %q, brief %q", out, p.brief())
	}
	has(t, "command", strings.Join(p.machine.rt.lastCreate().Command, " "), "--model sonnet --effort low")
	has(t, "show", h.ok("attempt", "show", "a2"), "continues: a1", "runner: laptop")
	local = p.commit(p.worktree(), "a review fix")
	gitIn(t, p.worktree(), "push", "-q", "origin", "HEAD")
	if pushed := gitIn(t, p.origin, "rev-parse", "refs/heads/"+p.branch); pushed != local {
		t.Fatalf("origin is at %s, want %s", pushed, local)
	}

	gitIn(t, p.worktree(), "push", "-q", "-f", "origin", "HEAD^:"+p.branch)
	remote := p.commit(p.host.repo, "only there")
	gitIn(t, p.host.repo, "push", "-q", "-f", "origin", "HEAD:"+p.branch)
	p.end()
	has(t, "start", p.again(local), "warning: ", "went apart")
	has(t, "brief", p.brief(), "Note from Hand about this worktree: ", "went apart", "Fix the login bug")

	p.end()
	gitIn(t, p.checkout, "branch", "-D", p.branch)
	gitIn(t, p.origin, "update-ref", "-d", "refs/heads/"+p.branch)
	out, errOut, code := h.run(p.args("a3")...)
	if code == 0 || !strings.Contains(errOut, "is neither on this runner nor on origin; start a fresh attempt") {
		t.Fatalf("no branch: code=%d out=%q stderr=%q\n%s", code, out, errOut, p.log())
	}
	has(t, "show", h.ok("attempt", "show", "a4"), "status: failed")
	gitIn(t, p.host.repo, "push", "-q", "origin", remote+":refs/heads/"+p.branch)
	h.ok("attempt", "clean", "a4")
	p.attempt = 4
	p.again(remote)
	has(t, "brief", p.brief(), "the last attempt a4")
}

func TestAContinueThatCannotReachTheBranchSaysWhatToDo(t *testing.T) {
	p := startContinued(t)
	h := p.host.h
	refused := func(name, want string, args ...string) {
		t.Helper()
		if out, errOut, code := h.run(args...); code == 0 || !strings.Contains(errOut, want) {
			t.Fatalf("%s: code=%d out=%q stderr=%q, want %q\n%s", name, code, out, errOut, want, p.log())
		}
	}
	creates := func() string { return p.machine.rt.lastCreate().Label }
	first := creates()

	refused("live", "stop it first", p.args("a1")...)
	h.ok("attempt", "stop", "a1")
	refused("not cleaned", "is not cleaned", p.args("a1")...)
	h.ok("attempt", "clean", "a1")
	refused("base", "--base does not apply", p.args("a1", "--base", "HEAD")...)
	refused("anyway", "do not apply on a runner", p.args("a1", "--anyway")...)
	refused("another runner", "ran on runner laptop and its branch is there; leave out --runner", p.args("a1", "--runner", "desk")...)

	h.ok("task", "add", "app", "Another task")
	h.ok("task", "start", "t2")
	h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", p.host.brief, "t2")
	h.ok("attempt", "stop", "a2")
	h.ok("attempt", "clean", "a2")
	refused("of the host", "ran on this machine and its branch is here; leave out --runner", "attempt", "start", "--runner", "laptop", "--continue", "a2", "--prompt-file", p.host.brief, "t2")
	refused("another task", "belongs to task t1, not t2", "attempt", "start", "--continue", "a1", "--prompt-file", p.host.brief, "t2")
	if shown := h.ok("attempt", "list"); strings.Contains(shown, "a3") {
		t.Fatalf("a refused continue was recorded: %q", shown)
	}

	d, err := sql.Open("sqlite", filepath.Join(h.home, "hand.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`UPDATE runner_order SET created_at = '2001-01-01T00:00:00Z' WHERE kind = 'attempt.start'`); err != nil {
		t.Fatal(err)
	}
	refused("another attempt of that number", "this runner's a1 is another attempt", p.args("a1")...)
	if got := creates(); got != first {
		t.Fatalf("a refused continue started %s", got)
	}

	h.ok("runner", "remove", "laptop", "--yes")
	refused("removed", "was removed, and its branch "+p.branch+" stays on that machine; start a fresh attempt, with `--base origin/"+p.branch+"`", p.args("a1")...)
}

func TestAContinueWhoseConnectionIsCutStartsOneWorker(t *testing.T) {
	p := startContinued(t)
	h := p.host.h
	tip := p.commit(p.worktree(), "work")
	p.end()

	var creates atomic.Int64
	inStart, release := make(chan struct{}), make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	defer free()
	p.machine.rt.onCreate = func(createCall) {
		if creates.Add(1) == 1 {
			close(inStart)
			<-release
		}
	}
	started := make(chan string, 1)
	go func() {
		out, errOut, _ := h.run(p.args("a1")...)
		started <- out + errOut
	}()
	select {
	case <-inStart:
	case out := <-started:
		t.Fatalf("the start ended before a worker started: %q\n%s", out, p.log())
	}
	p.proxy.cut(true)
	out, errOut, code := h.run(p.args("a1")...)
	if code == 0 || !strings.Contains(errOut, "already has live attempt a2") {
		t.Fatalf("a second start during the cut: code=%d out=%q stderr=%q", code, out, errOut)
	}
	free()
	eventually(t, func() bool { return strings.Contains(p.log(), "trying again") })
	p.proxy.set(func() { p.proxy.lose = true })
	p.proxy.cut(false)
	if out := <-started; !strings.Contains(out, "status: running") {
		t.Fatalf("start = %q\n%s", out, p.log())
	}
	eventually(t, func() bool { return p.proxy.lost() && p.connected() })
	h.ok("attempt", "send", "a2", "--text", "carry on")
	if n := creates.Load(); n != 1 {
		t.Fatalf("%d workers started\n%s", n, p.log())
	}
	if got := gitIn(t, p.worktree(), "rev-parse", "HEAD"); got != tip {
		t.Fatalf("the worktree is at %s, want %s", got, tip)
	}
}
