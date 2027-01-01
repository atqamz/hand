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
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/desktop/remote"
	"github.com/atqamz/hand/internal/fakebin"
	runnerpkg "github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/sidecar"
	"github.com/atqamz/hand/internal/state"
)

var filePiece = regexp.MustCompile(`runner/(?:file|orders/o\d+/files/\d+)\?\S*offset=(\d+)`)

type peerProxy struct {
	mu     sync.Mutex
	conns  []proxied
	down   bool
	lose   bool
	trip   string
	hold   string
	pieces []string
	addr   string
	target string
}

type proxied struct {
	in   net.Conn
	out  *net.TCPConn
	over chan struct{}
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
			host, err := net.Dial("tcp", p.target)
			if err != nil {
				_ = in.Close()
				continue
			}
			out, over := host.(*net.TCPConn), make(chan struct{})
			p.mu.Lock()
			down := p.down
			if !down {
				p.conns = append(p.conns, proxied{in, out, over})
			}
			p.mu.Unlock()
			if down {
				_ = in.Close()
				_ = out.Close()
				continue
			}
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
						if p.tripped(buf[:n]) {
							p.cut(true)
						}
						if p.held(buf[:n]) {
							continue
						}
						_, _ = out.Write(buf[:n])
					}
					if err != nil {
						_ = out.CloseWrite()
						return
					}
				}
			}()
			go func() {
				defer close(over)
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
						_ = out.Close()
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

func (p *peerProxy) held(data []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hold != "" && bytes.Contains(data, []byte(p.hold))
}

func (p *peerProxy) tripped(data []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m := filePiece.FindSubmatch(data); m != nil {
		p.pieces = append(p.pieces, string(m[1]))
	}
	if p.trip == "" || !bytes.Contains(data, []byte(p.trip)) {
		return false
	}
	p.trip = ""
	return true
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
		_ = c.in.Close()
		_ = c.out.CloseWrite()
	}
	for _, c := range p.conns {
		<-c.over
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
	stop          func() string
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

	board, peer, stop := startPeerBoard(t, host.h, "--iroh")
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
	return joinedPair{host, machine, proxy, checkout, start, board, stop}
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
	host(`INSERT INTO runner_order(runner, kind, body, created_at, answered_at, answer) SELECT runner_id, 'attempt.start', '{"attempt":9}', created_at, created_at, '{}' FROM attempt WHERE id = 9`)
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

func TestARefusedStartIsNotTouchedByTheOldAttemptOfThatNumber(t *testing.T) {
	p := joinRunner(t)
	h, m := p.host.h, p.machine.h
	log := startRunner(t, m)
	connected := func() bool { return strings.Contains(h.ok("runner", "list"), "laptop,connected") }
	eventually(t, connected)
	m.ok("runner", "project", "add", "app", p.checkout)
	h.ok(p.start...)

	worktree := p.machine.rt.lastCreate().CWD
	home := filepath.Join(m.vars["SECONDHAND_HOME"], "runner", fleetID(t, h), "home")
	ignored := []string{filepath.Join(worktree, "result.out"), filepath.Join(home, "scratch", "t1-a1", "deliverable.md")}
	writeFiles(t, p.checkout, map[string]string{".git/info/exclude": "result.out\n"})
	for _, path := range ignored {
		writeFiles(t, filepath.Dir(path), map[string]string{filepath.Base(path): "the only copy"})
	}
	report := func(dir, text string) {
		t.Helper()
		m.cwd = dir
		defer func() { m.cwd = "" }()
		m.ok("report", "add", "--status", "done", "--text", text)
	}
	d, err := sql.Open("sqlite", filepath.Join(h.home, "hand.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	orders := func() (n int) {
		if err := d.QueryRow(`SELECT count(*) FROM runner_order`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	p.proxy.cut(true)
	report(worktree, "old news")
	h.advance(10 * time.Second)
	for _, query := range []string{`DELETE FROM attempt`, `DELETE FROM runner_order`, `UPDATE sqlite_sequence SET seq = 0 WHERE name = 'runner_order'`} {
		if _, err := d.Exec(query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	give := func(args ...string) <-chan string {
		answer := make(chan string, 1)
		before := orders()
		go func() {
			out, errOut, _ := h.run(args...)
			answer <- out + errOut
		}()
		eventually(t, func() bool { return orders() > before })
		return answer
	}
	started := give(p.start...)
	stopped := give("attempt", "stop", "a1")
	p.proxy.cut(false)
	if out := <-started; !strings.Contains(out, "already has another attempt a1") || !strings.Contains(out, "attempt stop a1") {
		t.Fatalf("a reused attempt number: %q\n%s", out, log())
	}
	if out := <-stopped; !strings.Contains(out, "is another attempt") {
		t.Fatalf("stop of a refused number: %q\n%s", out, log())
	}
	if show := h.ok("attempt", "show", "a1"); !strings.Contains(show, "status: failed") {
		t.Fatalf("a1 = %q\n%s", show, log())
	}
	if status := m.ok("runner", "status"); !strings.Contains(status, "a1,running,claude") {
		t.Fatalf("the old worker was touched: %q\n%s", status, log())
	}
	if out := h.ok("attempt", "clean", "a1"); !strings.Contains(out, "cleaned: a1") || !strings.Contains(out, worktree) {
		t.Fatalf("clean of a refused number: %q\n%s", out, log())
	}
	for _, path := range ignored {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("the old attempt lost a file: %v\n%s", err, log())
		}
	}

	out, errOut, _ := h.run(p.start...)
	if said := out + errOut; !strings.Contains(said, "task t1 already has live attempt a1 on this runner") || !strings.Contains(said, "attempt stop a1` there") {
		t.Fatalf("a start of a task that is live on the runner: %q\n%s", said, log())
	}
	report(worktree, "older news")
	m.ok("--home", home, "attempt", "stop", "a1")
	m.ok("--home", home, "attempt", "clean", "a1")
	if _, err := os.Stat(worktree); !os.IsNotExist(err) {
		t.Fatalf("the old worktree cannot be removed on the runner: %v", err)
	}
	if out := h.ok(p.start...); !strings.Contains(out, "attempt: a3") || !strings.Contains(out, "status: running") {
		t.Fatalf("the next start = %q\n%s", out, log())
	}
	report(p.machine.rt.lastCreate().CWD, "new news")
	eventually(t, func() bool { return strings.Contains(m.ok("runner", "status"), ",true,0,") })
	eventually(t, func() bool { return strings.Contains(h.ok("report", "list"), "new news") })
	if list := h.ok("report", "list"); strings.Contains(list, "old") {
		t.Fatalf("a report of the old worker reached the host: %q\n%s", list, log())
	}
}

func TestAStopOrACleanOfAnOlderHandFailsAndIsNotRun(t *testing.T) {
	p := joinRunner(t)
	h, m := p.host.h, p.machine.h
	log := startRunner(t, m)
	eventually(t, func() bool { return strings.Contains(h.ok("runner", "list"), "laptop,connected") })
	m.ok("runner", "project", "add", "app", p.checkout)
	h.ok(p.start...)
	worktree := p.machine.rt.lastCreate().CWD
	d, err := sql.Open("sqlite", filepath.Join(h.home, "hand.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	held := func(verb string) string {
		t.Helper()
		p.proxy.cut(true)
		answer := make(chan string, 1)
		go func() {
			out, errOut, _ := h.run("attempt", verb, "a1")
			answer <- out + errOut
		}()
		eventually(t, func() bool {
			res, err := d.Exec(`UPDATE runner_order SET body = json_remove(body, '$.start_created_at') WHERE kind = ? AND answered_at = ''`, "attempt."+verb)
			if err != nil {
				t.Fatal(err)
			}
			n, _ := res.RowsAffected()
			return n == 1
		})
		p.proxy.cut(false)
		return <-answer
	}
	const refused = "an older hand gave this order, so it was not run"

	if out := held("stop"); !strings.Contains(out, refused) {
		t.Fatalf("a held stop without the value: %q\n%s", out, log())
	}
	if show := h.ok("attempt", "show", "a1"); !strings.Contains(show, "status: running") {
		t.Fatalf("a1 = %q\n%s", show, log())
	}
	h.ok("attempt", "stop", "a1")
	if out := held("clean"); !strings.Contains(out, refused) {
		t.Fatalf("a held clean without the value: %q\n%s", out, log())
	}
	if _, err := os.Stat(worktree); err != nil {
		t.Fatalf("a held clean without the value removed the worktree: %v", err)
	}
	var failed int
	if err := d.QueryRow(`SELECT count(*) FROM event WHERE kind = 'order.failed'`).Scan(&failed); err != nil || failed != 2 {
		t.Fatalf("order.failed events = %d, %v\n%s", failed, err, log())
	}
	h.ok("attempt", "clean", "a1")
}

func TestTheResultOfAnOldOrderDoesNotAnswerANewOrderOfItsNumber(t *testing.T) {
	p := joinRunner(t)
	h, m := p.host.h, p.machine.h
	log := startRunner(t, m)
	eventually(t, func() bool { return strings.Contains(h.ok("runner", "list"), "laptop,connected") })
	m.ok("runner", "project", "add", "app", p.checkout)
	d, err := sql.Open("sqlite", filepath.Join(h.home, "hand.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	orders := func() (n int) {
		if err := d.QueryRow(`SELECT count(*) FROM runner_order`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	give := func() <-chan string {
		answer := make(chan string, 1)
		before := orders()
		go func() {
			out, errOut, _ := h.run(p.start...)
			answer <- out + errOut
		}()
		eventually(t, func() bool { return orders() > before })
		return answer
	}
	var inStart atomic.Bool
	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	defer free()
	p.machine.rt.onCreate = func(createCall) {
		if inStart.CompareAndSwap(false, true) {
			<-release
		}
	}

	old := give()
	eventually(t, inStart.Load)
	p.proxy.cut(true)
	h.advance(10 * time.Second)
	for _, query := range []string{`DELETE FROM attempt`, `DELETE FROM runner_order`, `UPDATE sqlite_sequence SET seq = 0 WHERE name = 'runner_order'`} {
		if _, err := d.Exec(query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	started := give()
	p.proxy.cut(false)
	free()
	if out := <-started; !strings.Contains(out, "already has another attempt a1") {
		t.Fatalf("the new order of the same number did not reach the runner: %q\n%s", out, log())
	}
	<-old
	if said := log(); !strings.Contains(said, "no longer knows order o1") {
		t.Fatalf("the result of the old order was not refused:\n%s", said)
	}
}

func TestRunnerStatusShowsARefusedCacheInItsRowAndGoesOn(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.vars["HAND_HOME"] = ""
	broken, good := "f00000000000a", "f00000000000b"
	for id, name := range map[string]string{broken: "broken", good: "good"} {
		if err := runnerpkg.WriteGrant(runnerpkg.Dir(h.vars["SECONDHAND_HOME"], id), runnerpkg.Grant{Fleet: id, FleetName: name, Name: "laptop", Host: strings.Repeat("a", 64)}); err != nil {
			t.Fatal(err)
		}
	}
	pinned := filepath.Join(runnerpkg.Dir(h.vars["SECONDHAND_HOME"], broken), "home")
	if err := os.MkdirAll(pinned, 0o700); err != nil {
		t.Fatal(err)
	}
	putPin(t, pinned, "99.0.0", state.SchemaVersion)

	out := h.ok("runner", "status")
	if strings.Contains(out, "add a checkout") {
		t.Fatalf("the projects of a cache that cannot be read are unknown, not missing: %q", out)
	}
	rows := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		id, rest, _ := strings.Cut(strings.TrimSpace(line), ",")
		rows[id] = rest
	}
	if !strings.Contains(rows[broken], "99.0.0") || !strings.Contains(rows[good], ",false,0,0,not running,") || strings.Contains(rows[good], "99.0.0") {
		t.Fatalf("status = %q", out)
	}

	db, err := sql.Open("sqlite", filepath.Join(runnerpkg.Dir(h.vars["SECONDHAND_HOME"], good), "home", "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO outbox(seq, item) VALUES (1, '{')`); err != nil {
		t.Fatal(err)
	}
	if out = h.ok("runner", "status"); !strings.Contains(out, good+",good,laptop,"+strings.Repeat("a", 64)+`,false,"","",not running,`) {
		t.Fatalf("an outbox that cannot be read has no count: %q", out)
	}
}
