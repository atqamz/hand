package cli_test

import (
	"strings"
	"testing"
)

func TestSupervisorReportsOnATaskWithoutAnAttempt(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Draft the brief")
	h.ok("task", "start", "t1")
	h.ok("task", "add", "hand", "Unrelated")
	h.ok("task", "start", "t2")
	h.in = strings.NewReader("Brief drafted\nat docs/brief.md")
	out := h.ok("report", "add", "--task", "t1", "--status", "done", "--file", "-")
	if want := "report: r1\ntask: t1\nattempt: none\nstatus: done\n"; out != want {
		t.Fatalf("report add = %q, want %q", out, want)
	}
	if show := h.ok("report", "show", "r1"); !strings.Contains(show, "attempt: none") || !strings.Contains(show, "task: t1") || !strings.Contains(show, `body: "Brief drafted\nat docs/brief.md"`) || !strings.Contains(show, "acked: no") {
		t.Fatalf("report show = %q", show)
	}
	if list := h.ok("report", "list"); !strings.Contains(list, "r1,none,t1,done,no,Brief drafted") {
		t.Fatalf("report list = %q", list)
	}
	if list := h.ok("report", "list", "--task", "t1", "--unacked"); !strings.Contains(list, "r1,none,t1,done,no,Brief drafted") {
		t.Fatalf("report list --task = %q", list)
	}
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, "attempt: none") || !strings.Contains(show, "report: r1 done unacked") {
		t.Fatalf("task show = %q", show)
	}
	if show := h.ok("task", "show", "t2"); !strings.Contains(show, "report: none") {
		t.Fatalf("another task shows the report: %q", show)
	}
	orient := h.ok("orient")
	if !strings.Contains(orient, "r1,none,done,Brief drafted") || strings.Count(orient, "r1 done") != 1 {
		t.Fatalf("orient = %q", orient)
	}
	if strings.Contains(orient, "closable") {
		t.Fatalf("a report without an attempt made the task closable:\n%s", orient)
	}
	if _, errOut, code := h.run("task", "done", "t1"); code != 3 || !strings.Contains(errOut, "unread report r1") {
		t.Fatalf("done with an unread report: code=%d stderr=%q", code, errOut)
	}
	if out := h.ok("report", "ack", "r1"); !strings.Contains(out, "acked_by: supervisor") {
		t.Fatalf("ack = %q", out)
	}
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, "report: r1 done\n") {
		t.Fatalf("task show after ack = %q", show)
	}
	if list := h.ok("report", "list", "--unacked"); !strings.Contains(list, "reports[0]") {
		t.Fatalf("unacked after ack = %q", list)
	}
	if orient := h.ok("orient"); strings.Contains(orient, "closable") {
		t.Fatalf("an acked report without an attempt made the task closable:\n%s", orient)
	}
	out = h.ok("task", "done", "t1")
	if strings.Contains(out, "note:") {
		t.Fatalf("task done with a report prints a note: %q", out)
	}
	if out := h.ok("report", "add", "--task", "t2", "--status", "progress", "--text", "halfway"); !strings.Contains(out, "report: r2") {
		t.Fatalf("second report = %q", out)
	}
}

func TestReportTaskIsRefusedWhereItIsNotAllowed(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("task", "add", "app", "Paperwork")
	for _, tc := range []struct {
		name string
		cwd  string
		args []string
		code int
		want string
	}{
		{"with --attempt", "", []string{"--task", "t2", "--attempt", "a1"}, 2, "--task and --attempt are exclusive"},
		{"a task with an attempt", "", []string{"--task", "t1"}, 3, "task t1 has attempt a1"},
		{"a missing task", "", []string{"--task", "t99"}, 3, "task t99"},
		{"a malformed task", "", []string{"--task", "banana"}, 2, "banana"},
		{"from a worker's worktree", fx.h.worktree("t1-a1"), []string{"--task", "t2"}, 3, "a worker reports on its own attempt"},
		{"from a worker's worktree, its own task", fx.h.worktree("t1-a1"), []string{"--task", "t1"}, 3, "a worker reports on its own attempt"},
	} {
		fx.h.cwd = tc.cwd
		_, errOut, code := fx.h.run(append([]string{"report", "add", "--status", "done", "--text", "x"}, tc.args...)...)
		if code != tc.code || !strings.Contains(errOut, tc.want) {
			t.Errorf("%s: code=%d stderr=%q, want %d and %q", tc.name, code, errOut, tc.code, tc.want)
		}
	}
	fx.h.cwd = ""
	if list := fx.h.ok("report", "list"); !strings.Contains(list, "reports[0]") {
		t.Fatalf("a refused report was stored: %q", list)
	}
	if _, errOut, code := fx.h.run("report", "add", "--task", "t2", "--status", "done"); code != 2 || !strings.Contains(errOut, "exactly one of --text or --file") {
		t.Fatalf("no body: code=%d stderr=%q", code, errOut)
	}
	if _, errOut, code := fx.h.run("report", "add", "--task", "t2", "--status", "finished", "--text", "x"); code != 2 || !strings.Contains(errOut, "must be progress, done or stuck") {
		t.Fatalf("bad status: code=%d stderr=%q", code, errOut)
	}
	fx.h.cwd = fx.h.worktree("t1-a1")
	if out := fx.h.ok("report", "add", "--status", "progress", "--text", "mine"); !strings.Contains(out, "attempt: a1") {
		t.Fatalf("a worker's own report = %q", out)
	}
}

func TestTaskDoneNotesATaskWithNoReport(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Paperwork")
	h.ok("task", "start", "t1")
	out := h.ok("task", "done", "t1")
	if !strings.Contains(out, "status: done") || !strings.Contains(out, "note: t1 has no report; `hand task deliver t1 PATH_OR_URL` records") {
		t.Fatalf("task done = %q", out)
	}
	h.ok("task", "deliver", "t1", "https://example.com/minutes")
	h.ok("task", "add", "hand", "Abandoned")
	if out := h.ok("task", "abandon", "t2"); strings.Contains(out, "note:") {
		t.Fatalf("abandon prints a note: %q", out)
	}
}

func TestAListOfATaskThatDoesNotExistIsAnError(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	for _, args := range [][]string{{"report", "list"}, {"attempt", "list"}, {"history", "search", "login"}} {
		if _, errOut, code := h.run(append(args, "--task", "t9")...); code != 2 || !strings.Contains(errOut, "task t9 does not exist") {
			t.Fatalf("%v: code=%d stderr=%q", args, code, errOut)
		}
	}
}

func TestTaskDoneAfterAnAttemptWithoutAReportPrintsNoNote(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("attempt", "stop", "a1")
	if out := fx.h.ok("task", "done", "t1"); strings.Contains(out, "note:") {
		t.Fatalf("task done after an attempt prints a note: %q", out)
	}
}

func TestTaskDoneRefusesAReportedFileWithoutDelivery(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Draft")
	h.ok("task", "start", "t1")
	h.in = strings.NewReader("Final at /home/me/deliverables/out.pdf")
	h.ok("report", "add", "--task", "t1", "--status", "done", "--file", "-")
	h.ok("report", "ack", "r1")
	if _, errOut, code := h.run("task", "done", "t1"); code != 3 || !strings.Contains(errOut, "/home/me/deliverables/out.pdf") || !strings.Contains(errOut, "hand task deliver t1 PATH...") {
		t.Fatalf("done: code=%d stderr=%q", code, errOut)
	}
	if out := h.ok("task", "done", "--no-delivery", "t1"); !strings.Contains(out, "status: done") {
		t.Fatalf("done --no-delivery = %q", out)
	}
}
