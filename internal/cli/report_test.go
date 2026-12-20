package cli_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

func TestWorkerReportsFromInsideItsWorktree(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	sub := filepath.Join(fx.h.worktree("t1-a1"), "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	fx.h.cwd = sub
	if out := fx.h.ok("report", "add", "--status", "done", "--text", "Fixed login\nCommit abc123"); !strings.Contains(out, "report: r1") || !strings.Contains(out, "attempt: a1") {
		t.Fatalf("report add = %q", out)
	}
	if show := fx.h.ok("report", "show", "r1"); !strings.Contains(show, `body: "Fixed login\nCommit abc123"`) || !strings.Contains(show, "acked: no") || strings.Index(show, "help[") < strings.Index(show, "body:") {
		t.Fatalf("show = %q", show)
	}
	if list := fx.h.ok("report", "list", "--unacked"); !strings.Contains(list, "r1,a1,t1,done,no,Fixed login") {
		t.Fatalf("list = %q", list)
	}
	if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); !strings.Contains(woke, `,attempt.reported,t1,"a1: r1 done"`) {
		t.Fatalf("wait = %q", woke)
	}
	if show := fx.h.ok("task", "show", "t1"); !strings.Contains(show, "report: r1 done unacked") {
		t.Fatalf("task show = %q", show)
	}
	if out := fx.h.ok("report", "ack", "r1"); !strings.Contains(out, "acked_by: supervisor") {
		t.Fatalf("ack = %q", out)
	}
	if _, errOut, code := fx.h.run("report", "ack", "r1"); code != 3 || !strings.Contains(errOut, "already acknowledged") {
		t.Fatalf("second ack code=%d stderr=%q", code, errOut)
	}
	if list := fx.h.ok("report", "list", "--unacked"); !strings.Contains(list, "reports[0]") {
		t.Fatalf("unacked after ack = %q", list)
	}
	long := strings.Repeat("word ", 200)
	fx.h.ok("report", "add", "--status", "progress", "--text", long)
	if list := fx.h.ok("report", "list", "--unacked"); len(list) > 400 || !strings.Contains(list, "…") {
		t.Fatalf("list not clipped (%d B) = %q", len(list), list)
	}
}

func TestReportOutsideAWorktreeNeedsAnAttempt(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	for _, dir := range []string{t.TempDir(), fx.repo} {
		fx.h.cwd = dir
		if _, errOut, code := fx.h.run("report", "add", "--status", "progress", "--text", "x"); code != 2 || !strings.Contains(errOut, "pass --attempt") {
			t.Fatalf("report from %s: code=%d stderr=%q", dir, code, errOut)
		}
	}
	if out := fx.h.ok("report", "add", "--attempt", "a1", "--status", "progress", "--text", "halfway"); !strings.Contains(out, "report: r1") {
		t.Fatalf("explicit attempt = %q", out)
	}
}

func TestReportForAStoppedAttemptIsRefused(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	if _, errOut, code := fx.h.run("report", "add", "--attempt", "a1", "--status", "done", "--text", "late"); code != 3 || !strings.Contains(errOut, "only a running attempt can report") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestBriefingTellsTheWorkerHowToReport(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	prompt := fx.rt.lastCreate().Command[len(fx.rt.lastCreate().Command)-1]
	reportAdd := "' report add --status done --file - <<'"
	if runtime.GOOS == "windows" {
		reportAdd = " report add --status done --file PATH"
	}
	if !strings.HasPrefix(prompt, "Fix the login bug, commit, then stop.") || !strings.Contains(prompt, reportAdd) || strings.Contains(prompt, "SUMMARY.md") || strings.Contains(prompt, "done|stuck") {
		t.Fatalf("prompt = %q", prompt)
	}
	for _, want := range []string{"one blocking foreground command", "gh pr checks URL --watch", "about 9 minutes", "never wait in a background shell", "write a report only when the work is done or you are stuck"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q", want)
		}
	}
}

func heredocDelimiter(t *testing.T, prompt string) string {
	t.Helper()
	_, after, ok := strings.Cut(prompt, "--file - <<'")
	delim, rest, ok2 := strings.Cut(after, "'\n")
	if !ok || !ok2 || delim == "" {
		t.Fatalf("no heredoc in %q", prompt)
	}
	if !strings.Contains(rest, "\n"+delim+"\n") {
		t.Fatalf("heredoc %q is never closed in %q", delim, prompt)
	}
	return delim
}

func TestEachBriefingClosesItsReportWithAnUnguessableDelimiter(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the Windows footer has no heredoc")
	}
	fx := newAttemptFixture(t)
	fx.start()
	first := heredocDelimiter(t, fx.rt.lastCreate().Command[len(fx.rt.lastCreate().Command)-1])
	fx.h.ok("task", "add", "app", "Second task")
	fx.h.ok("task", "start", "t2")
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t2")
	second := heredocDelimiter(t, fx.rt.lastCreate().Command[len(fx.rt.lastCreate().Command)-1])
	if first == "EOF" || first == second {
		t.Fatalf("delimiters %q and %q: a report line could end the heredoc early", first, second)
	}
}

type endless struct{ read int }

func (e *endless) Read(p []byte) (int, error) {
	if e.read > 4*state.MaxReportBytes {
		return 0, errors.New("read past the report limit")
	}
	for i := range p {
		p[i] = 'x'
	}
	e.read += len(p)
	return len(p), nil
}

func TestEndlessStdinIsCutAtTheReportLimit(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.cwd = fx.h.worktree("t1-a1")
	fx.h.in = &endless{}
	if _, errOut, code := fx.h.run("report", "add", "--status", "done", "--file", "-"); code != 2 || !strings.Contains(errOut, "report body must be 1-65536 bytes") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestReportInsideAWorktreeCannotClaimAnotherAttempt(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("task", "add", "app", "Second task")
	fx.h.ok("task", "start", "t2")
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t2")
	fx.h.cwd = fx.h.worktree("t1-a1")
	if _, errOut, code := fx.h.run("report", "add", "--attempt", "a2", "--status", "done", "--text", "not mine"); code != 3 || !strings.Contains(errOut, "belongs to attempt a1") {
		t.Fatalf("cross-attempt report: code=%d stderr=%q", code, errOut)
	}
	if out := fx.h.ok("report", "add", "--attempt", "a1", "--status", "progress", "--text", "mine"); !strings.Contains(out, "attempt: a1") {
		t.Fatalf("own attempt = %q", out)
	}
}

func TestTaskShowPairsTheReportWithTheLatestAttempt(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("report", "add", "--attempt", "a1", "--status", "done", "--text", "first try")
	fx.h.ok("attempt", "stop", "a1")
	fx.start()
	if show := fx.h.ok("task", "show", "t1"); !strings.Contains(show, "attempt: a2 running") || !strings.Contains(show, "report: none") {
		t.Fatalf("task show = %q", show)
	}
}

func TestReportBodyFromStdinLeavesTheWorktreeClean(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.cwd = fx.h.worktree("t1-a1")
	fx.h.in = strings.NewReader("Fixed login\nCommit abc123\n")
	if out := fx.h.ok("report", "add", "--status", "done", "--file", "-"); !strings.Contains(out, "report: r1") {
		t.Fatalf("report add = %q", out)
	}
	if show := fx.h.ok("report", "show", "r1"); !strings.Contains(show, `body: "Fixed login\nCommit abc123\n"`) {
		t.Fatalf("show = %q", show)
	}
	fx.h.ok("report", "ack", "r1")
	fx.h.ok("attempt", "stop", "a1")
	if out := fx.h.ok("attempt", "clean", "a1"); !strings.Contains(out, "removed: ") {
		t.Fatalf("clean = %q", out)
	}
}

func TestReportBodyFromAFileOutsideTheWorktree(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.cwd = fx.h.worktree("t1-a1")
	file := filepath.Join(t.TempDir(), "report.md")
	if err := os.WriteFile(file, []byte("Done from a file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.h.in = strings.NewReader("not this")
	fx.h.ok("report", "add", "--status", "done", "--file", file)
	if show := fx.h.ok("report", "show", "r1"); !strings.Contains(show, `body: "Done from a file\n"`) {
		t.Fatalf("show = %q", show)
	}
	if _, errOut, code := fx.h.run("report", "add", "--status", "done", "--file", file+".missing"); code != 2 || !strings.Contains(errOut, syscall.ENOENT.Error()) {
		t.Fatalf("missing file: code=%d stderr=%q", code, errOut)
	}
}

func TestGitIgnoresStderrWarnings(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	fakebin.Install(t, bin, "git", "wrap", map[string]string{"stderr": "warning: noisy\n", "exec": real})
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	fx.h.cwd = fx.h.worktree("t1-a1")
	if out := fx.h.ok("report", "add", "--status", "done", "--text", "ok"); !strings.Contains(out, "attempt: a1") {
		t.Fatalf("report add = %q", out)
	}
}

func TestReportShowCutsALongBodyAndFullPrintsIt(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	body := "Fixed login\n" + strings.Repeat(strings.Repeat("x", 99)+"\n", 100) + "Delivered: /abs/mid.md\n" + strings.Repeat(strings.Repeat("y", 99)+"\n", 100) + "Gate: CHANGES\nDelivered: https://example.com/pr/1\n"
	fx.h.in = strings.NewReader(body)
	fx.h.cwd = fx.h.worktree("t1-a1")
	fx.h.ok("report", "add", "--status", "done", "--file", "-")
	fx.h.cwd = ""
	cut := field(fx.h.ok("report", "show", "r1"), "body")
	lines := strings.Split(strings.TrimRight(cut, "\n"), "\n")
	n := len(lines)
	if lines[0] != "Fixed login" || lines[n-1] != "Delivered: https://example.com/pr/1" || lines[n-2] != "Gate: CHANGES" {
		t.Fatalf("summary or closing lines lost: %q ... %q", lines[0], lines[n-2:])
	}
	i := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "bytes omitted") })
	if i < 0 || !strings.Contains(lines[i], "`hand report show --full r1`") || lines[i+1] != "Delivered: /abs/mid.md" {
		t.Fatalf("elision line or kept delivered line wrong: %q", lines)
	}
	if len(cut) > 8<<10+200 {
		t.Fatalf("body is %d bytes", len(cut))
	}
	if full := field(fx.h.ok("report", "show", "--full", "r1"), "body"); full != body {
		t.Fatalf("--full body = %d bytes, want %d", len(full), len(body))
	}
	fx.h.name = "hand-foo"
	if named := field(fx.h.ok("report", "show", "r1"), "body"); !strings.Contains(named, "`hand-foo report show --full r1`") {
		t.Fatalf("note does not name the invoked binary: %q", named)
	}
}

func TestReportShowLeavesAShortBodyAlone(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	body := "Fixed login\nDelivered: https://example.com/pr/1\n"
	fx.h.in = strings.NewReader(body)
	fx.h.cwd = fx.h.worktree("t1-a1")
	fx.h.ok("report", "add", "--status", "done", "--file", "-")
	fx.h.cwd = ""
	if got := field(fx.h.ok("report", "show", "r1"), "body"); got != body {
		t.Fatalf("body = %q", got)
	}
}

func TestReportNextDecidesWhatWakesTheSupervisor(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.cwd = fx.h.worktree("t1-a1")
	for _, c := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"bad who", []string{"--next", "worker"}, 2, "--next"},
		{"until without outside", []string{"--next", "none", "--until", "2999-01-01T00:00:00Z"}, 2, "--until"},
		{"bad time", []string{"--next", "outside", "--until", "soon"}, 2, "--until"},
		{"too soon", []string{"--next", "outside", "--until", "2000-01-01T00:00:00Z"}, 2, ""},
		{"own task", []string{"--next", "task:t1"}, 2, ""},
		{"supervisor report", []string{"--task", "t1", "--next", "none"}, 2, "--next"},
	} {
		args := append([]string{"report", "add", "--status", "progress", "--text", "x"}, c.args...)
		if _, errOut, code := fx.h.run(args...); code != c.code || !strings.Contains(errOut, c.want) {
			t.Fatalf("%s: code=%d stderr=%q", c.name, code, errOut)
		}
	}
	out := fx.h.ok("report", "add", "--status", "progress", "--text", "still going", "--next", "none")
	if !strings.Contains(out, "next: none") {
		t.Fatalf("report add = %q", out)
	}
	if show := fx.h.ok("report", "show", "r1"); !strings.Contains(show, "next: none") {
		t.Fatalf("show = %q", show)
	}
	if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); strings.Contains(woke, "attempt.reported") {
		t.Fatalf("a progress report with --next none woke the supervisor: %q", woke)
	}
	if o := fx.h.ok("orient", "--since", "0"); !strings.Contains(o, "working") {
		t.Fatalf("orient lacks the rule: %q", o)
	}
	fx.h.ok("report", "add", "--status", "progress", "--text", "stuck on review", "--next", "supervisor")
	if woke := fx.h.ok("wait", "--after", "0", "--timeout", "1ms"); !strings.Contains(woke, `attempt.reported,t1,"a1: r2 progress"`) {
		t.Fatalf("--next supervisor did not wake: %q", woke)
	}
}
