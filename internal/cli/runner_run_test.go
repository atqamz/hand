package cli_test

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/desktop/remote"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/sidecar"
)

type peerProxy struct {
	mu     sync.Mutex
	conns  []net.Conn
	down   bool
	lose   bool
	addr   string
	target string
}

func startPeerProxy(t *testing.T, target, preface string) *peerProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &peerProxy{addr: ln.Addr().String(), target: target}
	t.Cleanup(func() {
		_ = ln.Close()
		p.cut(true)
	})
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			p.mu.Lock()
			down := p.down
			p.mu.Unlock()
			out, err := net.Dial("tcp", p.target)
			if down || err != nil {
				_ = in.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, in, out)
			p.mu.Unlock()
			_, _ = io.WriteString(out, preface)
			deaf := make(chan struct{})
			go func() {
				buf := make([]byte, 32<<10)
				for {
					n, err := in.Read(buf)
					if n > 0 {
						if bytes.Contains(buf[:n], []byte("/api/v1/runner/batch")) && p.takeLose() {
							close(deaf)
						}
						_, _ = out.Write(buf[:n])
					}
					if err != nil {
						_ = out.Close()
						return
					}
				}
			}()
			go func() {
				buf := make([]byte, 32<<10)
				for {
					n, err := out.Read(buf)
					select {
					case <-deaf:
						_ = in.Close()
						_ = out.Close()
						return
					default:
					}
					if n > 0 {
						_, _ = in.Write(buf[:n])
					}
					if err != nil {
						_ = in.Close()
						return
					}
				}
			}()
		}
	}()
	return p
}

func (p *peerProxy) takeLose() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	lose := p.lose
	p.lose = false
	return lose
}

func (p *peerProxy) set(fn func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fn()
}

func (p *peerProxy) lost() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.lose
}

func (p *peerProxy) cut(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = down
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.conns = nil
}

func startRunner(t *testing.T, h *harness) func() string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var log syncBuffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		env := h.env(&log, &log)
		env.Context = ctx
		cli.Run([]string{"runner", "run"}, env)
	}()
	t.Cleanup(func() { cancel(); <-done })
	return log.String
}

type joinedPair struct {
	host, machine *attemptFixture
	proxy         *peerProxy
	checkout      string
	start         []string
	board         string
}

func joinRunner(t *testing.T) joinedPair {
	t.Helper()
	host, machine := newAttemptFixture(t), newAttemptFixture(t)
	tools := host.h.vars["PATH"]
	fakebin.Install(t, tools, "hand-iroh", "sidecar", map[string]string{"log": filepath.Join(t.TempDir(), "log"), "version": sidecar.Version})

	origin := strings.TrimSpace(gitIn(t, host.repo, "remote", "get-url", "origin"))
	checkout := filepath.Join(t.TempDir(), "app")
	if out, err := exec.Command("git", "clone", "-q", origin, checkout).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}

	board, peer, _ := startPeerBoard(t, host.h, "--iroh")
	secret, err := os.ReadFile(peerFile(host.h))
	if err != nil {
		t.Fatal(err)
	}
	proxy := startPeerProxy(t, peer, "HAND-PEER 1 "+strings.Repeat("c", 64)+" "+strings.TrimSpace(string(secret))+"\n")
	old := *cli.RunnerDial
	*cli.RunnerDial = func(context.Context, remote.Link, string) (string, func(), error) {
		return proxy.addr, func() {}, nil
	}
	t.Cleanup(func() { *cli.RunnerDial = old })

	m := machine.h
	m.vars["HAND_HOME"] = ""
	var link string
	eventually(t, func() bool {
		out, _, code := host.h.run("runner", "link")
		link = field(out, "link")
		return code == 0
	})
	m.in = strings.NewReader("yes\n")
	m.ok("runner", "join", "--name", "laptop", link)
	start := []string{"attempt", "start", "--runner", "laptop", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", host.brief, "t1"}
	return joinedPair{host, machine, proxy, checkout, start, board}
}

func TestARunnerRunsTheHostsAttemptAndLosesNothingWhenTheConnectionDrops(t *testing.T) {
	p := joinRunner(t)
	host, machine, proxy, checkout, start := p.host, p.machine, p.proxy, p.checkout, p.start
	m := machine.h
	if _, errOut, code := m.run("runner", "project", "add", "other-name", checkout); code != 0 {
		t.Fatalf("project add: %d %s", code, errOut)
	}
	log := startRunner(t, m)
	connected := func() bool { return strings.Contains(host.h.ok("runner", "list"), "laptop,connected") }
	eventually(t, connected)

	out, errOut, code := host.h.run(start...)
	if code == 0 || !strings.Contains(errOut, "has no project") {
		t.Fatalf("a project the runner does not have: code=%d out=%q stderr=%q\n%s", code, out, errOut, log())
	}
	eventually(t, func() bool { return strings.Contains(host.h.ok("attempt", "show", "a1"), "status: failed") })

	m.ok("runner", "project", "add", "app", checkout)
	out = host.h.ok(start...)
	for _, want := range []string{"attempt: a2", "runner: laptop", "status: running"} {
		if !strings.Contains(out, want) {
			t.Fatalf("start = %q, missing %q\n%s", out, want, log())
		}
	}
	if show := host.h.ok("attempt", "show", "a2"); !strings.Contains(show, "status: running") || !strings.Contains(show, "runner: laptop") || strings.Contains(show, "worktree:") {
		t.Fatalf("show = %q", show)
	}
	status := m.ok("runner", "status")
	for _, want := range []string{"a2,running,claude", "true", "app,"} {
		if !strings.Contains(status, want) {
			t.Fatalf("status = %q, missing %q", status, want)
		}
	}
	call := machine.rt.lastCreate()
	worktree := call.CWD
	if !strings.Contains(worktree, filepath.Join("runner", fleetID(t, host.h), "worktrees")) {
		t.Fatalf("the worker runs outside the runner folder: %q", worktree)
	}
	if brief := call.Command[len(call.Command)-1]; !strings.HasPrefix(brief, "Fix the login bug") || !strings.Contains(brief, "report add") {
		t.Fatalf("brief = %q", brief)
	}
	if read := host.h.ok("attempt", "read", "a2"); !strings.Contains(read, "Do you want to proceed?") || strings.Contains(read, "attempt keys") {
		t.Fatalf("read = %q", read)
	}
	host.h.ok("attempt", "send", "a2", "--text", "carry on")
	if sent := machine.rt.prompts(); len(sent) != 1 || sent[0] != "carry on" {
		t.Fatalf("prompts = %q", sent)
	}
	if _, errOut, code := host.h.run("attempt", "keys", "--revision", "1", "a2", "enter"); code == 0 || !strings.Contains(errOut, "on a runner") {
		t.Fatalf("keys: code=%d stderr=%q", code, errOut)
	}

	worker := func(args ...string) {
		t.Helper()
		m.cwd = worktree
		defer func() { m.cwd = "" }()
		m.ok(args...)
	}
	reports := func() string { return host.h.ok("report", "list") }
	proxy.set(func() { proxy.lose = true })
	worker("report", "add", "--status", "progress", "--text", "first news")
	eventually(t, func() bool { return proxy.lost() && connected() })
	proxy.cut(true)
	worker("report", "add", "--status", "done", "--text", "second news")
	proxy.cut(false)
	eventually(t, func() bool {
		out, _, _ := host.h.run("report", "show", "r2")
		return strings.Contains(out, "second news")
	})
	eventually(t, func() bool { return strings.Contains(m.ok("runner", "status"), ",true,0") })
	if list := reports(); strings.Contains(list, "r3") {
		t.Fatalf("a report arrived twice: %q\n%s", list, log())
	}
	if first := host.h.ok("report", "show", "r1"); !strings.Contains(first, "first news") || !strings.Contains(first, "attempt: a2") || !strings.Contains(first, "task: t1") {
		t.Fatalf("report = %q", first)
	}

	host.h.ok("attempt", "stop", "a2")
	if show := host.h.ok("attempt", "show", "a2"); !strings.Contains(show, "status: stopped") {
		t.Fatalf("show after stop = %q\n%s", show, log())
	}
	host.h.ok("attempt", "clean", "a2")
	if _, err := os.Stat(worktree); !os.IsNotExist(err) {
		t.Fatalf("worktree kept after clean: %v", err)
	}
	if _, errOut, code := host.h.run("attempt", "clean", "a2"); code != 3 || !strings.Contains(errOut, "already cleaned") {
		t.Fatalf("second clean: code=%d stderr=%q", code, errOut)
	}
}

func TestARunnerKeepsAnOrderAndItsItemsTogetherAndSurvivesARestoredHost(t *testing.T) {
	p := joinRunner(t)
	h, m := p.host.h, p.machine.h
	log := startRunner(t, m)
	eventually(t, func() bool { return strings.Contains(h.ok("runner", "list"), "laptop,connected") })
	cache := filepath.Join(m.vars["SECONDHAND_HOME"], "runner", fleetID(t, h), "home", "hand.db")
	edit := func(db, query string) {
		t.Helper()
		d, err := sql.Open("sqlite", db+"?_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		if _, err := d.Exec(query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	host := func(query string) { t.Helper(); edit(filepath.Join(h.home, "hand.db"), query) }
	shows := func(attempt, want string) {
		t.Helper()
		if show := h.ok("attempt", "show", attempt); !strings.Contains(show, want) {
			t.Fatalf("%s = %q, want %q\n%s", attempt, show, want, log())
		}
	}

	edit(cache, `CREATE TRIGGER cut BEFORE UPDATE OF answer ON order_done WHEN NEW.answer != '' BEGIN SELECT RAISE(ABORT, 'answer cut'); END`)
	started := make(chan string, 1)
	go func() {
		out, errOut, _ := h.run(p.start...)
		started <- out + errOut
	}()
	eventually(t, func() bool { return strings.Count(log(), "answer cut") > 1 })
	m.ok("runner", "project", "add", "app", p.checkout)
	edit(cache, `DROP TRIGGER cut`)
	if out := <-started; !strings.Contains(out, "status: running") {
		t.Fatalf("start = %q\n%s", out, log())
	}
	shows("a1", "status: running")

	h.ok("attempt", "send", "a1", "--text", "one")
	h.advance(time.Hour)
	host(`DELETE FROM runner_order WHERE id = 2`)
	host(`UPDATE sqlite_sequence SET seq = 1 WHERE name = 'runner_order'`)
	p.proxy.cut(false)
	eventually(t, func() bool { return strings.Contains(h.ok("runner", "list"), "laptop,connected") })
	h.ok("attempt", "send", "a1", "--text", "two")
	if sent := p.machine.rt.prompts(); len(sent) != 2 || sent[1] != "two" {
		t.Fatalf("prompts after a restore = %q\n%s", sent, log())
	}

	h.ok("attempt", "stop", "a1")
	host(`UPDATE attempt SET status = 'running', ended_at = '' WHERE id = 1`)
	h.ok("attempt", "stop", "a1")
	shows("a1", "status: stopped")

	h.ok("attempt", "clean", "a1")
	host(`UPDATE attempt SET cleaned_at = '' WHERE id = 1`)
	h.ok("attempt", "clean", "a1")
	if _, errOut, code := h.run("attempt", "clean", "a1"); code != 3 || !strings.Contains(errOut, "already cleaned") {
		t.Fatalf("the host did not record the clean: code=%d stderr=%q", code, errOut)
	}

	host(`INSERT INTO attempt(id, task_id, harness, model, effort, argv, worktree, branch, status, pid, start_marker, created_at, runner_id)
		SELECT 9, task_id, harness, model, effort, argv, '', '', 'running', 0, '', created_at, runner_id FROM attempt WHERE id = 1`)
	h.ok("attempt", "stop", "a9")
	shows("a9", "status: interrupted")

	h.advance(time.Hour)
	host(`DELETE FROM attempt`)
	host(`DELETE FROM runner_order`)
	host(`UPDATE sqlite_sequence SET seq = 0 WHERE name = 'runner_order'`)
	p.proxy.cut(false)
	eventually(t, func() bool { return strings.Contains(h.ok("runner", "list"), "laptop,connected") })
	if _, errOut, code := h.run(p.start...); code == 0 || !strings.Contains(errOut, "already has another attempt a1") {
		t.Fatalf("a reused attempt number: code=%d stderr=%q\n%s", code, errOut, log())
	}
	shows("a1", "status: failed")
}
