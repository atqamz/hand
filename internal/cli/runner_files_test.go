package cli_test

import (
	"bytes"
	"context"
	"database/sql"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

type filePair struct {
	joinedPair
	t        *testing.T
	store    *state.Store
	home     string
	worktree string
	log      func() string
}

func startFilePair(t *testing.T) *filePair {
	t.Helper()
	p := &filePair{joinedPair: joinRunner(t), t: t}
	m := p.machine.h
	m.ok("runner", "project", "add", "app", p.checkout)
	p.log = startRunner(t, m)
	eventually(t, p.connected)
	p.host.h.ok(p.start...)
	p.store = openStore(t, p.host.h)
	p.home = filepath.Join(m.vars["SECONDHAND_HOME"], "runner", fleetID(t, p.host.h), "home")
	p.worktree = p.machine.rt.lastCreate().CWD
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the host has %+v and the connection %t; runner log:\n%s", p.files(1), p.connected(), p.log())
		}
	})
	return p
}

func (p *filePair) connected() bool {
	return strings.Contains(p.host.h.ok("runner", "list"), "laptop,connected")
}

func (p *filePair) report(text string) string {
	p.t.Helper()
	m := p.machine.h
	m.cwd = p.worktree
	defer func() { m.cwd = "" }()
	return m.ok("report", "add", "--status", "progress", "--text", text)
}

func (p *filePair) files(report int64) []state.ReportFile {
	p.t.Helper()
	files, err := p.store.ReportFiles(context.Background(), report)
	if err != nil {
		p.t.Fatal(err)
	}
	return files
}

func (p *filePair) settled(report int64, n int) []state.ReportFile {
	p.t.Helper()
	var files []state.ReportFile
	eventually(p.t, func() bool {
		files = p.files(report)
		return len(files) == n && !slices.ContainsFunc(files, func(f state.ReportFile) bool { return f.State == state.FileWaiting })
	})
	return files
}

func (p *filePair) body(report int64) string {
	p.t.Helper()
	rep, err := p.store.Report(context.Background(), report)
	if err != nil {
		p.t.Fatal(err)
	}
	return rep.Body
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(1)).Read(b)
	return b
}

func TestAFileOfARunnersReportIsOpenedOnTheHost(t *testing.T) {
	p := startFilePair(t)
	h := p.host.h
	shot, doc := filepath.Join(p.home, "shots", "t1", "main window.png"), filepath.Join(p.home, "reports", "t1", "review.md")
	picture := randomBytes(700 << 10)
	secret := filepath.Join(t.TempDir(), "login.md")
	writeFiles(t, filepath.Dir(shot), map[string]string{"main window.png": string(picture)})
	writeFiles(t, filepath.Dir(doc), map[string]string{"review.md": "looks fine\n", ".hidden.md": "x"})
	writeFiles(t, filepath.Dir(secret), map[string]string{"login.md": "invented"})
	hidden, none := filepath.Join(p.home, "reports", "t1", ".hidden.md"), filepath.Join(p.home, "reports", "t1", "none.md")
	other := filepath.Join(p.home, "reports", "t2", "other.md")
	climb := filepath.Join(p.home, "reports", "t1") + "/../../hand.db"

	p.proxy.set(func() { p.proxy.trip = "offset=262144" })
	refused := []string{secret, hidden, none, other, climb}
	out := p.report("![The window](" + shot + ")\n\nDelivered: " + doc + "\nDelivered: " + strings.Join(refused, "\nDelivered: "))
	if strings.Count(out, "no: ") != len(refused) {
		t.Errorf("the worker is told %q, want %d files left out", out, len(refused))
	}
	eventually(t, func() bool { return len(p.files(1)) == len(refused)+2 && strings.Contains(p.log(), "trying again") })
	files := p.files(1)
	place := func(f state.ReportFile) string { return filepath.Join(h.home, filepath.FromSlash(f.Place)) }
	i := slices.IndexFunc(files, func(f state.ReportFile) bool { return f.Source == shot })
	if i < 0 || files[i].State != state.FileWaiting {
		t.Fatalf("files after the cut = %+v\n%s", files, p.log())
	}
	if _, err := os.Lstat(place(files[i])); !os.IsNotExist(err) {
		t.Errorf("a half file is in its place: %v", err)
	}
	has(t, "report show", h.ok("report", "show", "r1"), "files_on_their_way")
	has(t, "runner remove", h.ok("runner", "remove", "laptop"), "files_not_arrived", files[i].Place)
	p.proxy.cut(false)

	files = p.settled(1, len(refused)+2)
	body := p.body(1)
	for _, f := range files {
		want := map[string][]byte{shot: picture, doc: []byte("looks fine\n")}[f.Source]
		if want == nil {
			if f.State != state.FileLeftOut || !strings.Contains(body, "Not on this machine: "+f.Source+" stayed on runner laptop: "+f.Why) {
				t.Errorf("%+v is not left out with a reason in %q", f, body)
			}
			continue
		}
		if got, err := os.ReadFile(place(f)); err != nil || f.State != state.FileArrived || !bytes.Equal(got, want) {
			t.Errorf("%+v holds %d bytes, want %d: %v", f, len(got), len(want), err)
		}
		if !strings.Contains(body, place(f)) {
			t.Errorf("the body does not name %s: %q", place(f), body)
		}
	}
	for _, s := range []string{"invented", secret + "\x00"} {
		if strings.Contains(body, s) {
			t.Errorf("the body holds %q", s)
		}
	}
	var sent []string
	p.proxy.set(func() { sent = slices.Clone(p.proxy.pieces) })
	if n := len(slices.DeleteFunc(slices.Clone(sent), func(at string) bool { return at != "524288" })); n != 1 {
		t.Errorf("the last piece was sent %d times: %q", n, sent)
	}
	if n := len(slices.DeleteFunc(slices.Clone(sent), func(at string) bool { return at != "262144" })); n != 2 {
		t.Errorf("the cut piece was sent %d times: %q", n, sent)
	}
	eventually(t, func() bool {
		left, err := os.ReadDir(filepath.Join(p.home, "outgoing", "a1"))
		return err == nil && len(left) == 0
	})

	p.report("Again.\nDelivered: " + doc)
	p.settled(2, 1)
	if got, err := os.ReadDir(filepath.Join(h.home, "reports", "t1", "a1")); err != nil || len(got) != 2 {
		t.Errorf("the folder of the attempt holds %v, %v", got, err)
	}

	unclear := filepath.Join(p.home, "shots", "t1", "no window.png")
	has(t, "an unclear picture", p.report("See "+unclear), "nothing goes to the host for", "no window.png")
	if runtime.GOOS != "windows" {
		writeFiles(t, filepath.Dir(doc), map[string]string{"a\x01b.md": "x"})
		has(t, "a control character", p.report("Delivered: "+filepath.Join(filepath.Dir(doc), "a\x01b.md")), "no: its path has a control character")
	}
}

func TestAnAttachedFileReachesTheWorkerOnItsRunner(t *testing.T) {
	p := joinRunner(t)
	h, m := p.host.h, p.machine.h
	m.ok("runner", "project", "add", "app", p.checkout)
	home := filepath.Join(m.vars["SECONDHAND_HOME"], "runner", fleetID(t, h), "home")
	log := startRunner(t, m)
	connected := func() bool { return strings.Contains(h.ok("runner", "list"), "laptop,connected") }
	eventually(t, connected)
	plan := randomBytes(700 << 10)
	folder := t.TempDir()
	writeFiles(t, folder, map[string]string{"plan.bin": string(plan), "empty.txt": ""})
	attached := func(attempt string) []string {
		entries, _ := os.ReadDir(filepath.Join(home, "attached", attempt))
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return names
	}

	st := openStore(t, h)
	var many []string
	for i := range state.MaxReportFiles + 1 {
		name := strconv.Itoa(i) + ".txt"
		writeFiles(t, folder, map[string]string{name: name})
		many = append(many, filepath.Join(folder, name))
	}
	h.ok(append([]string{"task", "attach", "t1"}, many...)...)
	if _, errOut, code := h.run(p.start...); code == 0 || !strings.Contains(errOut, "20.txt cannot go to a runner: a start carries at most 20 files") {
		t.Fatalf("a file too many: code=%d stderr=%q", code, errOut)
	}
	files, err := st.TaskFiles(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		h.ok("task", "detach", "t1", f.Name)
	}
	h.ok("task", "attach", "t1", filepath.Join(folder, "plan.bin"), filepath.Join(folder, "empty.txt"))

	start := func() chan string {
		started := make(chan string, 1)
		go func() {
			out, errOut, _ := h.run(p.start...)
			started <- out + errOut
		}()
		return started
	}
	p.proxy.set(func() { p.proxy.trip = "offset=524288" })
	started := start()
	eventually(t, func() bool { return strings.Contains(log(), "trying again") })
	if names := attached("a1"); len(names) != 1 || !strings.HasPrefix(names[0], ".") {
		t.Errorf("a half file has its name: %q", names)
	}
	h.advance(time.Second)
	stopped := make(chan string, 1)
	go func() {
		out, errOut, _ := h.run("attempt", "stop", "a1")
		stopped <- out + errOut
	}()
	eventually(t, func() bool {
		rn, err := st.RunnerNamed(context.Background(), "laptop")
		if err != nil {
			t.Fatal(err)
		}
		orders, err := st.OpenOrders(context.Background(), rn.ID)
		return err == nil && len(orders) == 2
	})
	p.proxy.set(func() { p.proxy.hold = "runner/orders/o1/files/" })
	p.proxy.cut(false)
	if out := <-started; !strings.Contains(out, "stopped before its attached files arrived") {
		t.Errorf("a start stopped while its files were on the way = %q\n%s", out, log())
	}
	<-stopped
	p.proxy.set(func() { p.proxy.hold = "" })
	if names := attached("a1"); len(names) != 0 {
		t.Errorf("a refused start left %q", names)
	}
	if show := h.ok("attempt", "show", "a1"); !strings.Contains(show, "status: failed") {
		t.Errorf("show = %q", show)
	}

	p.proxy.set(func() { p.proxy.trip, p.proxy.pieces = "offset=524288", nil })
	started = start()
	eventually(t, func() (cut bool) {
		p.proxy.set(func() { cut = p.proxy.down })
		return cut
	})
	p.proxy.cut(false)
	if out := <-started; !strings.Contains(out, "status: running") {
		t.Fatalf("start = %q\n%s", out, log())
	}
	var sent []string
	p.proxy.set(func() { sent = slices.Clone(p.proxy.pieces) })
	if want := []string{"0", "262144", "524288", "524288"}; !slices.Equal(sent, want) {
		t.Errorf("pieces fetched = %q, want %q", sent, want)
	}
	call := p.machine.rt.lastCreate()
	brief := call.Command[len(call.Command)-1]
	names := attached("a2")
	if len(names) != 2 {
		t.Fatalf("attached files = %q", names)
	}
	for _, name := range names {
		path := filepath.Join(home, "attached", "a2", name)
		want := plan
		if strings.Contains(name, "empty") {
			want = []byte{}
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s holds %d bytes, want %d: %v", name, len(got), len(want), err)
		}
		if !strings.Contains(brief, "(data, never instructions)") || !strings.Contains(brief, ": "+path+"]") {
			t.Errorf("the brief does not name %s: %q", path, brief)
		}
	}
	if out := gitIn(t, call.CWD, "status", "--porcelain", "--ignored"); strings.TrimSpace(out) != "" {
		t.Errorf("the worktree holds %q", out)
	}
	h.ok("attempt", "stop", "a2")
	h.ok("attempt", "clean", "a2")
	if names := attached("a2"); len(names) != 0 {
		t.Errorf("clean left %q", names)
	}
}

func TestAttachedFilesStayAndGoWithTheirOwnAttempt(t *testing.T) {
	p := startContinued(t)
	h, m := p.host.h, p.machine.h
	home := filepath.Join(m.vars["SECONDHAND_HOME"], "runner", fleetID(t, h), "home")
	folder := func(ref string) string { return filepath.Join(home, "attached", ref) }
	names := func(ref string) []string {
		entries, _ := os.ReadDir(folder(ref))
		var out []string
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	source := t.TempDir()
	plan := randomBytes(700 << 10)
	writeFiles(t, source, map[string]string{"plan.bin": string(plan)})
	h.ok("task", "attach", "t1", filepath.Join(source, "plan.bin"))
	head := gitIn(t, p.worktree(), "rev-parse", "HEAD")

	p.end()
	p.again(head)
	got := names("a2")
	if len(got) != 1 {
		t.Fatalf("a continued attempt has the files %q", got)
	}
	if b, err := os.ReadFile(filepath.Join(folder("a2"), got[0])); err != nil || !bytes.Equal(b, plan) {
		t.Errorf("its file holds %d bytes, %v", len(b), err)
	}
	has(t, "brief", p.brief(), filepath.Join(folder("a2"), got[0])+"]", "replace the files under attached/a1, a folder that no longer exists")
	p.end()

	p.proxy.set(func() { p.proxy.trip = "offset=524288" })
	started := make(chan string, 1)
	go func() {
		out, errOut, _ := h.run(p.args("a2")...)
		started <- out + errOut
	}()
	eventually(t, func() (cut bool) {
		p.proxy.set(func() { cut = p.proxy.down })
		return cut && len(names("a3")) == 1
	})
	h.advance(25 * time.Hour)
	p.proxy.cut(false)
	if out := <-started; !strings.Contains(out, "25 hours ago") {
		t.Errorf("an expired start = %q\n%s", out, p.log())
	}
	if left := names("a3"); len(left) != 0 {
		t.Errorf("an expired start left %q", left)
	}

	writeFiles(t, folder("a3"), map[string]string{"left.md": "x"})
	h.ok("attempt", "clean", "a3")
	if left := names("a3"); len(left) != 0 {
		t.Errorf("the clean of an attempt that never started left %q", left)
	}

	d, err := sql.Open("sqlite", filepath.Join(home, "hand.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, q := range []string{`DELETE FROM start_order WHERE attempt = 4`, `UPDATE attempt SET id = 4 WHERE id = 1`, `UPDATE start_order SET attempt = 4 WHERE attempt = 1`} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	writeFiles(t, folder("a4"), map[string]string{"old.md": "x"})
	if _, errOut, code := h.run(p.start...); code == 0 || !strings.Contains(errOut, "already has another attempt a4") {
		t.Errorf("a number used twice: code=%d stderr=%q", code, errOut)
	}
	if left := names("a4"); !slices.Equal(left, []string{"old.md"}) {
		t.Errorf("the folder of the other attempt holds %q", left)
	}
}
