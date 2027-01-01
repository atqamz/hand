package cli_test

import (
	"bytes"
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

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
