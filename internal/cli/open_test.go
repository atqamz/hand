package cli_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/desktopasset"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

type openFixture struct {
	h    *harness
	id   string
	base string
	stop func() string
	log  string
	dir  string
}

func newOpenFixture(t *testing.T) *openFixture {
	t.Helper()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Fix login")
	h.ok("task", "add", "hand", "Write docs")
	h.ok("task", "start", "t1")
	dir := t.TempDir()
	extra := [][]string{
		{"https://docs.example.com/q3-review", filepath.Join(dir, "notes.md")},
		{`C:\Users\me\out\report.docx`},
		{dir},
		{"https://docs.example.com/older", `\\evil\share\dir\report.docx`},
	}
	for i := range extra {
		h.ok("task", "add", "hand", "Deliverable task")
		h.ok("task", "start", "t"+strconv.Itoa(i+3))
	}
	h.ok("task", "add", "hand", "Supervisor deliverable")
	h.ok("task", "start", "t7")
	h.ok("task", "done", "--deliverable", "https://docs.example.com/supervisor", "--deliverable", filepath.Join(dir, "brief.pdf"), "t7")
	st, err := state.Open(filepath.Join(h.home, "hand.db"), func() time.Time { return h.now })
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: 1, Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}}, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddReport(ctx, a.ID, state.ReportDone, "First try https://github.com/atqamz/hand/pull/40"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddReport(ctx, a.ID, state.ReportDone, "Done: https://github.com/atqamz/hand/pull/41 then https://github.com/atqamz/hand/pull/42"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Ask(ctx, 1, "Keep the old cookie name?"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	for i, refs := range extra {
		deliverByReport(t, h, int64(i+3), refs...)
	}
	fx := &openFixture{h: h, id: field(h.ok("init"), "id"), log: filepath.Join(t.TempDir(), "opened"), dir: dir}
	bin := t.TempDir()
	fakebin.Install(t, bin, openerName(), "opener", nil)
	fakebin.Install(t, bin, "hand-desktop", "deskopen", nil)
	h.vars["PATH"] = bin
	h.vars["XDG_LOG"] = fx.log
	fx.base, fx.stop = startBoard(t, h, "127.0.0.1")
	return fx
}

func (fx *openFixture) hideWindow(t *testing.T) func() {
	t.Helper()
	name := filepath.Join(fx.h.vars["PATH"], "hand-desktop")
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	move := func(from, to string) {
		t.Helper()
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	move(name, name+".hidden")
	return func() { move(name+".hidden", name) }
}

func needDesktop(t *testing.T) {
	t.Helper()
	if !desktopasset.Supported(runtime.GOOS, runtime.GOARCH, cli.Channel) {
		t.Skip("the window is not supported on this host's source build")
	}
}

func deliverByReport(t *testing.T, h *harness, task int64, refs ...string) {
	t.Helper()
	st, err := state.Open(filepath.Join(h.home, "hand.db"), func() time.Time { return h.now })
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	w, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task, Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}}, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AttemptRunning(ctx, w.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	for _, ref := range refs {
		if _, err := st.AddReport(ctx, w.ID, state.ReportProgress, "Done.\nDelivered: "+ref+"\n"); err != nil {
			t.Fatal(err)
		}
	}
}

func (fx *openFixture) deliver(t *testing.T, byReport bool, ref string) string {
	t.Helper()
	task := field(fx.h.ok("task", "add", "hand", "Deliver "+filepath.Base(ref)), "task")
	fx.h.ok("task", "start", task)
	if byReport {
		id, err := strconv.ParseInt(task[1:], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		deliverByReport(t, fx.h, id, ref)
	} else {
		fx.h.ok("task", "done", "--deliverable", ref, task)
	}
	return task
}

func (fx *openFixture) home(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(fx.h.home)
	if err != nil {
		t.Fatal(err)
	}
	return home
}

func (fx *openFixture) opened(t *testing.T, want int) []string {
	t.Helper()
	var lines []string
	eventually(t, func() bool {
		b, _ := os.ReadFile(fx.log)
		lines = nil
		if text := strings.TrimSpace(string(b)); text != "" {
			lines = strings.Split(text, "\n")
		}
		return len(lines) >= want
	})
	return lines
}

func (fx *openFixture) token(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fx.h.home, "board.token"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func TestOpenDeepLinks(t *testing.T) {
	needDesktop(t)
	fx := newOpenFixture(t)
	for i, c := range []struct {
		args []string
		page string
	}{
		{nil, ""},
		{[]string{"supervisor"}, ""},
		{[]string{"t2"}, "task/t2"},
		{[]string{"d1"}, "decision/d1"},
		{[]string{"r2"}, "task/t1#r2"},
		{[]string{"a1"}, "attempt/a1"},
		{[]string{"phone"}, "companion"},
		{[]string{"companion"}, "companion"},
		{[]string{"tasks"}, "tasks"},
		{[]string{"tasks", "login bug&x=1"}, "tasks?q=login+bug%26x%3D1"},
	} {
		out := fx.h.ok(append([]string{"open"}, c.args...)...)
		opened := fx.opened(t, i+1)
		if len(opened) != i+1 {
			t.Fatalf("open %q logged %d launches, want %d", c.args, len(opened), i+1)
		}
		want := "handboard://view/" + fx.id + "/" + c.page
		if got := opened[len(opened)-1]; got != "desktop --open "+want {
			t.Fatalf("open %q = %q, want %q", c.args, got, want)
		}
		if field(out, "opened") != want {
			t.Fatalf("open %q printed %q", c.args, out)
		}
	}
}

func TestOpenScreenIsGone(t *testing.T) {
	t.Parallel()
	fx := newOpenFixture(t)
	for _, args := range [][]string{{"open", "screen"}, {"open", "--print", "screen"}} {
		if out, errOut, code := fx.h.run(args...); code != 2 || out != "" || !strings.Contains(errOut, "hand attach") {
			t.Fatalf("%q: code=%d out=%q stderr=%q", args, code, out, errOut)
		}
	}
	if _, err := os.Stat(fx.log); !os.IsNotExist(err) {
		t.Fatalf("hand open screen launched something: %v", err)
	}
}

func TestOpenWithoutTheWindowExitsOneWithTheLink(t *testing.T) {
	t.Parallel()
	needDesktop(t)
	fx := newOpenFixture(t)
	fx.hideWindow(t)
	for args, want := range map[string]string{"t1": "task/t1", "": "", "companion": "companion"} {
		cmd := []string{"open"}
		if args != "" {
			cmd = append(cmd, args)
		}
		out, errOut, code := fx.h.run(cmd...)
		link := "handboard://view/" + fx.id + "/" + want
		if code != 1 || out != "" || !strings.Contains(errOut, "hand-desktop") || !strings.Contains(errOut, "link: "+link) || strings.Count(strings.TrimSpace(errOut), "\n") != 0 {
			t.Fatalf("open %q without hand-desktop: code=%d out=%q stderr=%q", args, code, out, errOut)
		}
	}
}

func TestOpenOnAHostWithoutAWindowExitsOneWithTheLink(t *testing.T) {
	fx := newOpenFixture(t)
	old := *cli.DesktopUnsupported
	*cli.DesktopUnsupported = func() string { return "unsupported on this host" }
	t.Cleanup(func() { *cli.DesktopUnsupported = old })
	out, errOut, code := fx.h.run("open", "t1")
	if code != 1 || out != "" || !strings.Contains(errOut, "unsupported on this host") || !strings.Contains(errOut, "link: handboard://view/"+fx.id+"/task/t1") {
		t.Fatalf("code=%d out=%q stderr=%q", code, out, errOut)
	}
	if _, err := os.Stat(fx.log); !os.IsNotExist(err) {
		t.Fatalf("an unsupported host launched something: %v", err)
	}
}

func TestOpenReportsAWindowThatFails(t *testing.T) {
	needDesktop(t)
	setWait(t, cli.LaunchWait, 30*time.Second)
	fx := newOpenFixture(t)
	fakebin.Install(t, fx.h.vars["PATH"], "hand-desktop", "quiet", nil)
	if _, errOut, code := fx.h.run("open", "t1"); code != 1 || !strings.Contains(errOut, "hand-desktop could not open") || !strings.Contains(errOut, "handboard://view/"+fx.id+"/task/t1") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestOpenNeverPrintsTheToken(t *testing.T) {
	needDesktop(t)
	fx := newOpenFixture(t)
	fx.h.ok("open")
	tok := fx.token(t)
	check := func(args ...string) {
		t.Helper()
		out, errOut, _ := fx.h.run(append([]string{"open"}, args...)...)
		if strings.Contains(out+errOut, tok) {
			t.Fatalf("open %q leaked the token:\n%s%s", args, out, errOut)
		}
	}
	for _, args := range [][]string{nil, {"supervisor"}, {"screen"}, {"phone"}, {"companion"}, {"tasks", "q"}, {"t1"}, {"d1"}, {"r1"}, {"a1"}, {"t1", "--delivered"}, {"t9"}, {"x1"}} {
		check(args...)
	}
	restore := fx.hideWindow(t)
	check("t1")
	restore()
	fx.stop()
	check("t1")
	if err := os.WriteFile(addrFile(fx.h), []byte("127.0.0.1:1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("t1")
}

func TestOpenDelivered(t *testing.T) {
	t.Parallel()
	fx := newOpenFixture(t)
	for i, c := range []struct {
		args []string
		want string
	}{
		{[]string{"t1", "--delivered"}, "https://github.com/atqamz/hand/pull/42"},
		{[]string{"--delivered", "t1"}, "https://github.com/atqamz/hand/pull/42"},
		{[]string{"t3", "--delivered"}, fx.dir},
		{[]string{"t4", "--delivered"}, `C:\Users\me\out`},
		{[]string{"t5", "--delivered"}, fx.dir},
		{[]string{"t7", "--delivered"}, fx.dir},
	} {
		out := fx.h.ok(append([]string{"open"}, c.args...)...)
		opened := fx.opened(t, i+1)
		if len(opened) != i+1 {
			t.Fatalf("open %q logged %d launches, want %d", c.args, len(opened), i+1)
		}
		if got := opened[len(opened)-1]; got != c.want || !strings.Contains(out, strings.ReplaceAll(c.want, `\`, `\\`)) {
			t.Fatalf("open %q = %q (%q), want %q", c.args, got, out, c.want)
		}
	}
	before := len(fx.opened(t, 6))
	unc := `\\evil\share\dir\report.docx`
	if out := fx.h.ok("open", "--print", "--delivered", "t6"); field(out, "path") != unc {
		t.Fatalf("open --print --delivered t6 = %q", out)
	}
	for _, c := range []struct{ ref, key, want string }{
		{"t1", "url", "https://github.com/atqamz/hand/pull/42"},
		{"t3", "path", filepath.Join(fx.dir, "notes.md")},
		{"t4", "path", `C:\Users\me\out\report.docx`},
		{"t7", "path", filepath.Join(fx.dir, "brief.pdf")},
	} {
		if out := fx.h.ok("open", "--print", "--delivered", c.ref); field(out, c.key) != c.want {
			t.Fatalf("open --print --delivered %s = %q, want %s %q", c.ref, out, c.key, c.want)
		}
	}
	if got := len(fx.opened(t, before)); got != before {
		t.Fatalf("--print opened something: %d lines, was %d", got, before)
	}
	for _, args := range [][]string{{"t6", "--delivered"}, {"--delivered", "t6"}} {
		if _, errOut, code := fx.h.run(append([]string{"open"}, args...)...); code == 0 || !strings.Contains(errOut, "UNC paths are not opened") || !strings.Contains(errOut, unc) || strings.Count(strings.TrimSpace(errOut), "\n") != 0 {
			t.Fatalf("open %q on a UNC deliverable: code=%d stderr=%q", args, code, errOut)
		}
	}
	if got := len(fx.opened(t, before)); got != before {
		t.Fatalf("a UNC deliverable reached the opener: %d lines, was %d", got, before)
	}
	if _, errOut, code := fx.h.run("open", "t2", "--delivered"); code != 3 || !strings.Contains(errOut, "t2 has no deliverable") {
		t.Fatalf("a task with no deliverable: code=%d stderr=%q", code, errOut)
	}
	if _, _, code := fx.h.run("open", "d1", "--delivered"); code != 2 {
		t.Fatalf("--delivered on a decision: code=%d", code)
	}
	for _, args := range [][]string{{"t1", "--pr"}, {"--pr", "t1"}, {"-pr", "t1"}} {
		if _, errOut, code := fx.h.run(append([]string{"open"}, args...)...); code != 2 || !strings.Contains(errOut, "--delivered") {
			t.Fatalf("open %q: code=%d stderr=%q", args, code, errOut)
		}
	}
	fx.stop()
	if _, errOut, code := fx.h.run("open", "t1", "--delivered"); code != 0 {
		t.Fatalf("--delivered needs no board: code=%d stderr=%q", code, errOut)
	}
}

func TestOpenDeliveredOpensTheViewerForAFleetFile(t *testing.T) {
	t.Parallel()
	needDesktop(t)
	fx := newOpenFixture(t)
	dir := filepath.Join(fx.home(t), "reports", "t8")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"notes.md", "my notes.md", "résumé.md", "a#1%.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("# "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range []struct {
		byReport bool
		name     string
		path     string
	}{
		{false, "notes.md", "doc/reports/t8/notes.md"},
		{true, "notes.md", "doc/reports/t8/notes.md"},
		{true, "my notes.md", "doc/reports/t8/my%20notes.md"},
		{false, "résumé.md", "doc/reports/t8/r%C3%A9sum%C3%A9.md"},
		{true, "a#1%.md", "doc/reports/t8/a%231%25.md"},
		{false, "", "doc/reports/t8"},
	} {
		task := fx.deliver(t, c.byReport, filepath.Join(dir, c.name))
		want := "handboard://view/" + fx.id + "/" + c.path
		out := fx.h.ok("open", task, "--delivered")
		opened := fx.opened(t, i+1)
		if len(opened) != i+1 {
			t.Fatalf("open %s logged %d launches, want %d", task, len(opened), i+1)
		}
		if got := opened[len(opened)-1]; got != "desktop --open "+want || field(out, "opened") != want {
			t.Fatalf("open %s --delivered (%q) = %q, printed %q, want %q", task, c.name, got, out, want)
		}
		if got := fx.h.ok("open", "--print", task, "--delivered"); field(got, "link") != want || strings.Contains(got, "token") {
			t.Fatalf("open --print %s --delivered = %q, want %q", task, got, want)
		}
	}
}

func TestOpenDocOpensTheViewerForAFleetPath(t *testing.T) {
	t.Parallel()
	needDesktop(t)
	fx := newOpenFixture(t)
	dir := filepath.Join(fx.home(t), "reports", "t8")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"notes.md", "my notes.md", "a#1%.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("# "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range []struct{ arg, path string }{
		{"reports/t8/notes.md", "doc/reports/t8/notes.md"},
		{"reports//t8/my notes.md", "doc/reports/t8/my%20notes.md"},
		{"reports/t8/a#1%.md", "doc/reports/t8/a%231%25.md"},
		{"reports/t8", "doc/reports/t8"},
	} {
		out := fx.h.ok("open", "--doc", c.arg)
		opened := fx.opened(t, i+1)
		want := "handboard://view/" + fx.id + "/" + c.path
		if got := opened[len(opened)-1]; got != "desktop --open "+want || field(out, "opened") != want {
			t.Fatalf("open --doc %q = %q, printed %q, want %q", c.arg, got, out, want)
		}
		if got := fx.h.ok("open", "--print", "--doc", c.arg); field(got, "link") != want {
			t.Fatalf("open --print --doc %q = %q", c.arg, got)
		}
	}
}

func TestOpenDocRefusesWhatTheViewerRefuses(t *testing.T) {
	t.Parallel()
	fx := newOpenFixture(t)
	home := fx.home(t)
	for _, d := range []string{"reports/t8", "reports/.secret", "luvus", "locks", "projects/app", "backups", "cache/models", "Projects/app", "LUVUS"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(fx.dir, "notes.md")
	for p, body := range map[string]string{
		"reports/t8/ok.md": "ok", "reports/.secret/key": "k", "reports/t8/.draft.md": "d", ".env": "e",
		"luvus/server.pid": "1", "locks/t1.lock": "1", "projects/app/README.md": "r", "Projects/app/README.md": "r",
		"LUVUS/x": "x", "backups/hand.db.1": "b", "cache/models/codex.json": "{}", "AGENTS.md": "a", "board.token": "t",
	} {
		if err := os.WriteFile(filepath.Join(home, p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(outside, []byte("# out\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	refused := []string{
		"../" + filepath.Base(fx.dir) + "/notes.md", "reports/../../x", "reports/t8/../../../x", "..",
		outside, "/reports/t8/ok.md", filepath.Join(home, "reports", "t8", "ok.md"), `\\evil\share\x`, `reports\t8\ok.md`, "C:\\x",
		"reports/.secret/key", "reports/t8/.draft.md", ".env", ".", "./.env",
		"", "luvus", "luvus/server.pid", "locks/t1.lock", "projects", "projects/app/README.md", "Projects/app/README.md",
		"LUVUS/x", "backups", "backups/hand.db.1", "cache/models/codex.json", "hand.db", "AGENTS.md", "board.token",
	}
	if err := os.Symlink(outside, filepath.Join(home, "reports", "t8", "out.md")); err == nil {
		refused = append(refused, "reports/t8/out.md")
	}
	if err := os.Symlink(fx.dir, filepath.Join(home, "reports", "outdir")); err == nil {
		refused = append(refused, "reports/outdir", "reports/outdir/notes.md")
	}
	for _, arg := range refused {
		out, errOut, code := fx.h.run("open", "--doc", arg)
		if code != 2 || out != "" || !strings.Contains(errOut, "--doc") {
			t.Fatalf("open --doc %q: code=%d out=%q stderr=%q, want exit 2", arg, code, out, errOut)
		}
		if out, _, code := fx.h.run("open", "--print", "--doc", arg); code != 2 || out != "" {
			t.Fatalf("open --print --doc %q: code=%d out=%q", arg, code, out)
		}
	}
	if _, errOut, code := fx.h.run("open", "--doc", "reports/t8/gone.md"); code != 3 || !strings.Contains(errOut, "gone.md") {
		t.Fatalf("a missing file: code=%d stderr=%q", code, errOut)
	}
	for _, args := range [][]string{{"--doc", "reports/t8/ok.md", "t1"}, {"t1", "--doc", "reports/t8/ok.md"}, {"--doc", "reports/t8/ok.md", "--delivered"}} {
		if _, _, code := fx.h.run(append([]string{"open"}, args...)...); code != 2 {
			t.Fatalf("open %q: code=%d, want 2", args, code)
		}
	}
	if _, err := os.Stat(fx.log); !os.IsNotExist(err) {
		t.Fatalf("a refused --doc launched something: %v", err)
	}
}

func TestOpenDeliveredKeepsTheFolderOutsideTheFleet(t *testing.T) {
	t.Parallel()
	fx := newOpenFixture(t)
	home := fx.home(t)
	if err := os.WriteFile(filepath.Join(fx.dir, "notes.md"), []byte("# Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reports := filepath.Join(home, "reports", "t8")
	for _, d := range []string{reports, filepath.Join(home, "luvus")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	type delivery struct {
		byReport  bool
		ref, want string
	}
	cases := []delivery{
		{true, filepath.Join(fx.dir, "notes.md"), fx.dir},
		{false, filepath.Join(fx.dir, "notes.md"), fx.dir},
		{true, filepath.Join(reports, "gone.md"), reports},
		{false, filepath.Join(home, "hand.db"), home},
		{true, filepath.Join(home, "luvus"), filepath.Join(home, "luvus")},
	}
	if link := filepath.Join(reports, "out.md"); os.Symlink(filepath.Join(fx.dir, "notes.md"), link) == nil {
		cases = append(cases, delivery{false, link, reports})
	}
	for i, c := range cases {
		task := fx.deliver(t, c.byReport, c.ref)
		out := fx.h.ok("open", task, "--delivered")
		opened := fx.opened(t, i+1)
		if len(opened) != i+1 {
			t.Fatalf("open %s logged %d launches, want %d", task, len(opened), i+1)
		}
		if got := opened[len(opened)-1]; got != c.want || field(out, "opened") != c.want {
			t.Fatalf("open %s --delivered (%s) = %q, printed %q, want %q", task, c.ref, got, out, c.want)
		}
	}
}

func TestOpenDeliveredPrintIsUnchanged(t *testing.T) {
	t.Parallel()
	fx := newOpenFixture(t)
	home := fx.home(t)
	if err := os.WriteFile(filepath.Join(fx.dir, "notes.md"), []byte("# Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ ref, key, want string }{
		{"t1", "url", "https://github.com/atqamz/hand/pull/42"},
		{"t3", "path", filepath.Join(fx.dir, "notes.md")},
		{"t6", "path", `\\evil\share\dir\report.docx`},
	}
	for _, ref := range []string{filepath.Join(home, "reports", "t8", "gone.md"), filepath.Join(home, "hand.db")} {
		cases = append(cases, struct{ ref, key, want string }{fx.deliver(t, false, ref), "path", ref})
	}
	for _, c := range cases {
		out, errOut, code := fx.h.run("open", "--print", "--delivered", c.ref)
		if code != 0 || errOut != "" || field(out, c.key) != c.want || strings.Count(out, "\n") != 1 || strings.Contains(out, "token") {
			t.Fatalf("open --print --delivered %s: code=%d out=%q stderr=%q, want only %s %q", c.ref, code, out, errOut, c.key, c.want)
		}
	}
	if _, err := os.Stat(fx.log); !os.IsNotExist(err) {
		t.Fatalf("open --print --delivered launched something: %v", err)
	}
}

func TestOpenRefusals(t *testing.T) {
	needDesktop(t)
	t.Parallel()
	fx := newOpenFixture(t)
	for _, c := range []struct {
		args []string
		code int
	}{{[]string{"x1"}, 2}, {[]string{"t0"}, 2}, {[]string{"t1", "t2"}, 2}, {[]string{"t9"}, 3}, {[]string{"d9"}, 3}, {[]string{"r9"}, 3}, {[]string{"a9"}, 3}} {
		if _, errOut, code := fx.h.run(append([]string{"open"}, c.args...)...); code != c.code {
			t.Fatalf("open %q: code=%d stderr=%q, want %d", c.args, code, errOut, c.code)
		}
	}
	restore := fx.hideWindow(t)
	if needsWindow := desktopasset.Supported(runtime.GOOS, runtime.GOARCH, cli.Channel); needsWindow {
		_, errOut, code := fx.h.run("open", "t1")
		if code != 1 || !strings.Contains(errOut, "link: handboard://view/"+fx.id+"/task/t1") {
			t.Fatalf("no hand-desktop: code=%d stderr=%q", code, errOut)
		}
	}
	restore()
	fx.stop()
	if _, errOut, code := fx.h.run("open"); code != 3 || !strings.Contains(errOut, "hand board") {
		t.Fatalf("no board.addr: code=%d stderr=%q", code, errOut)
	}
	if err := os.WriteFile(addrFile(fx.h), []byte("127.0.0.1:1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := fx.h.run("open"); code != 3 || !strings.Contains(errOut, "hand board") {
		t.Fatalf("stale board.addr: code=%d stderr=%q", code, errOut)
	}
}

func TestConcurrentOpensAllReachTheWindow(t *testing.T) {
	t.Parallel()
	needDesktop(t)
	fx := newOpenFixture(t)
	codes := make(chan int, 4)
	for range 4 {
		go func() {
			_, _, code := fx.h.run("open")
			codes <- code
		}()
	}
	for range 4 {
		if code := <-codes; code != 0 {
			t.Fatalf("a concurrent open exited %d", code)
		}
	}
	for _, u := range fx.opened(t, 4) {
		if u != "desktop --open handboard://view/"+fx.id+"/" {
			t.Fatalf("a concurrent open sent %q", u)
		}
	}
}

func TestOpenRefusesAnImpostor(t *testing.T) {
	needDesktop(t)
	fx := newOpenFixture(t)
	fx.h.ok("open")
	before := len(fx.opened(t, 1))
	var mu sync.Mutex
	var seen []string
	impostor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.String())
		mu.Unlock()
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(impostor.Close)
	if err := os.WriteFile(addrFile(fx.h), []byte(strings.TrimPrefix(impostor.URL, "http://")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	enableBoard(t, fx.h)
	if _, errOut, code := fx.h.run("open", "t1"); code != 3 || !strings.Contains(errOut, "hand board") {
		t.Fatalf("open against an impostor: code=%d stderr=%q", code, errOut)
	}
	if n := boardSpawns(fx.h); n != 0 {
		t.Fatalf("boards started against an impostor = %d, want 0", n)
	}
	if got := len(fx.opened(t, before)); got != before {
		t.Fatalf("xdg-open ran against an impostor")
	}
	mu.Lock()
	defer mu.Unlock()
	for _, u := range seen {
		if strings.Contains(u, fx.token(t)) {
			t.Fatalf("the impostor saw the token in %q", u)
		}
	}
}

func TestOpenPrintPrintsTheLinkOnly(t *testing.T) {
	t.Parallel()
	fx := newOpenFixture(t)
	out, errOut, code := fx.h.run("open", "--print", "t1")
	if want := "link: \"handboard://view/" + fx.id + "/task/t1\"\n"; code != 0 || errOut != "" || out != want {
		t.Fatalf("open --print: code=%d out=%q stderr=%q, want %q", code, out, errOut, want)
	}
	if _, err := os.Stat(fx.log); !os.IsNotExist(err) {
		t.Fatalf("open --print launched something: %v", err)
	}
}

func TestOpenPrintNeedsNoBoardAndNoWindow(t *testing.T) {
	t.Parallel()
	fx := newOpenFixture(t)
	fx.stop()
	fx.h.vars["PATH"] = t.TempDir()
	for _, c := range []struct {
		args []string
		page string
	}{
		{[]string{"--print"}, ""},
		{[]string{"--print", "phone"}, "companion"},
		{[]string{"--print", "companion"}, "companion"},
		{[]string{"--print", "tasks", "Q"}, "tasks?q=Q"},
		{[]string{"tasks", "a b", "--print"}, "tasks?q=a+b"},
		{[]string{"--print", "tasks", "--", "-x"}, "tasks?q=-x"},
		{[]string{"--print", "r2"}, "task/t1#r2"},
	} {
		out, errOut, code := fx.h.run(append([]string{"open"}, c.args...)...)
		if want := "handboard://view/" + fx.id + "/" + c.page; code != 0 || errOut != "" || field(out, "link") != want {
			t.Fatalf("open %q: code=%d out=%q stderr=%q, want %q", c.args, code, out, errOut, want)
		}
	}
	if _, err := os.Stat(addrFile(fx.h)); !os.IsNotExist(err) {
		t.Fatalf("open --print started a board: %v", err)
	}
}

func openerName() string {
	switch runtime.GOOS {
	case "darwin":
		return "open"
	case "windows":
		return "rundll32"
	}
	return "xdg-open"
}

func notifierName() string {
	if runtime.GOOS == "darwin" {
		return "osascript"
	}
	return "notify-send"
}
