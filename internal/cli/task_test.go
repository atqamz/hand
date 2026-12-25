package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

func initWithProject(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.ok("init")
	h.ok("project", "add", "hand", gitRepo(t))
	return h
}

func TestTaskLifecycleThroughCLI(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	out := h.ok("task", "add", "--goal", "users can log in", "hand", "Fix login")
	if !strings.Contains(out, "task: t1") || !strings.Contains(out, "status: inbox") {
		t.Fatalf("task add = %q", out)
	}
	h.ok("task", "start", "t1")
	show := h.ok("task", "show", "1")
	if !strings.Contains(show, "status: active") || !strings.Contains(show, "goal: users can log in") || !strings.Contains(show, "attempt: none") || !strings.Contains(show, "report: none") {
		t.Fatalf("task show = %q", show)
	}
	list := h.ok("task", "list")
	if !strings.Contains(list, "tasks[1]{id,project,status,title}:") || !strings.Contains(list, "t1,hand,active,Fix login") {
		t.Fatalf("task list = %q", list)
	}
}

func TestRepeatedTransitionIsRefusedWithExit3(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Fix login")
	h.ok("task", "start", "t1")
	h.ok("task", "done", "t1")
	_, errOut, code := h.run("task", "done", "t1")
	if code != 3 || !strings.Contains(errOut, "task t1 is done and cannot become done") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestTaskDoneRecordsDeliverables(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Build the brief")
	h.ok("task", "start", "t1")
	for _, bad := range []string{"notes/a.md", "./a.md", "~/a.md", "", " /tmp/a.pdf", "file:///tmp/a.pdf", "ftp://example.com/a", "mailto:a@b.c", "//host/share/a", "https://example.com/a b", "https://"} {
		for _, args := range [][]string{{"--deliverable", "/tmp/ok.pdf", "--deliverable", bad, "t1"}, {"--deliverable", "/tmp/ok.pdf", "t1", "--deliverable", bad}} {
			_, errOut, code := h.run(append([]string{"task", "done"}, args...)...)
			if code != 2 || !strings.Contains(errOut, "invalid value "+strconv.Quote(bad)+" for flag -deliverable") {
				t.Fatalf("%q: code=%d stderr=%q", args, code, errOut)
			}
		}
	}
	for _, args := range [][]string{{"t1", "t2"}, {"t1", "--deliverable", "/tmp/a", "t2"}, {"--deliverable", "/tmp/a"}} {
		if _, errOut, code := h.run(append([]string{"task", "done"}, args...)...); code != 2 || !strings.Contains(errOut, "task done: want 1 argument(s) after flags") {
			t.Fatalf("%q: code=%d stderr=%q", args, code, errOut)
		}
	}
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, "status: active") || !strings.Contains(show, "delivered[0]{kind,ref}:") {
		t.Fatalf("a rejected value changed the task: %q", show)
	}
	out := h.ok("task", "done", "--deliverable", `C:\Users\me\out\brief.docx`, "--deliverable", `\\server\share\brief.md`, "t1", "--deliverable", "/tmp/brief.pdf", "--deliverable", "https://docs.example.com/brief")
	if !strings.Contains(out, "status: done") || !strings.Contains(out, "delivered[4]:\n") || !strings.Contains(out, "  - https://docs.example.com/brief\n") {
		t.Fatalf("task done = %q", out)
	}
	want := "delivered[4]{kind,ref}:\n" + `  link,"https://docs.example.com/brief"` + "\n  file,/tmp/brief.pdf\n" + `  file,\\server\share\brief.md` + "\n" + `  file,"C:\\Users\\me\\out\\brief.docx"` + "\n"
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, want) {
		t.Fatalf("task show = %q, want %q", show, want)
	}
	_, errOut, code := h.run("task", "done", "--deliverable", "/tmp/late.pdf", "t1")
	if code != 3 || !strings.Contains(errOut, "task t1 is done and cannot become done; no deliverable was recorded") {
		t.Fatalf("done again: code=%d stderr=%q", code, errOut)
	}
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, want) || strings.Contains(show, "late.pdf") {
		t.Fatalf("done again changed the deliverables: %q", show)
	}
	h.ok("task", "add", "hand", "Drop it")
	if _, errOut, code := h.run("task", "abandon", "--deliverable", "/tmp/x", "t2"); code != 2 || !strings.Contains(errOut, "-deliverable") {
		t.Fatalf("abandon --deliverable: code=%d stderr=%q", code, errOut)
	}
}

func TestDeliverablesAreNewestFirstAcrossReportsAndDone(t *testing.T) {
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Mixed")
	h.ok("task", "start", "t1")
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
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
	r, err := st.AddReport(ctx, a.ID, state.ReportDone, "Done.\nDelivered: https://github.com/atqamz/hand/pull/7\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.EndAttempt(ctx, a.ID, state.AttemptExited, "terminal exited"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AckReport(ctx, r.ID, "supervisor"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	h.advance(time.Minute)
	h.ok("task", "done", "--deliverable", "/tmp/brief.pdf", "t1")
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, "delivered[2]{kind,ref}:\n  file,/tmp/brief.pdf\n  PR,\"https://github.com/atqamz/hand/pull/7\"\n") {
		t.Fatalf("task show = %q", show)
	}
	if out := h.ok("open", "--print", "--delivered", "t1"); field(out, "path") != "/tmp/brief.pdf" {
		t.Fatalf("open --print --delivered = %q", out)
	}
}

func TestCommandsOutsideAHomeAreRefused(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	_, errOut, code := h.run("task", "list")
	if code != 3 || !strings.Contains(errOut, "run `hand init`") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestBadIDIsUsageError(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	if _, _, code := h.run("task", "show", "tx"); code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
}

func TestBadListFiltersAreUsageErrors(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	for _, args := range [][]string{
		{"task", "list", "--status", "actve"},
		{"task", "list", "--limit", "0"},
		{"decision", "list", "--limit", "-1"},
	} {
		if _, _, code := h.run(args...); code != 2 {
			t.Fatalf("%q code = %d, want 2", args, code)
		}
	}
}

func TestTransitionUsageNamesTheCommand(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	if _, errOut, code := h.run("task", "start"); code != 2 || !strings.Contains(errOut, "task start:") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestTaskListSearchesFinishedTasks(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	for _, title := range []string{"Fix login", "Write docs", "Fix search"} {
		h.ok("task", "add", "hand", title)
	}
	h.ok("task", "start", "t1")
	h.ok("task", "done", "t1")
	h.ok("task", "abandon", "t2")
	list := h.ok("task", "list", "--status", "done,abandoned")
	if !strings.Contains(list, "tasks[2]{id,project,status,title,finished}:") || !strings.Contains(list, "t1,hand,done,Fix login,20") || !strings.Contains(list, "t2,hand,abandoned,Write docs,20") {
		t.Fatalf("finished list = %q", list)
	}
	if out := h.ok("task", "list", "--status", "done,abandoned", "--q", "FIX login"); !strings.Contains(out, "tasks[1]") || !strings.Contains(out, "t1,") {
		t.Fatalf("--q = %q", out)
	}
	if out := h.ok("task", "list", "--status", "done", "--since", "2999-01-01"); !strings.Contains(out, "tasks[0]") {
		t.Fatalf("--since = %q", out)
	}
	if out := h.ok("task", "list", "--status", "done", "--until", "2000-01-01"); !strings.Contains(out, "tasks[0]") {
		t.Fatalf("--until = %q", out)
	}
	if out := h.ok("task", "list"); !strings.Contains(out, "{id,project,status,title}:") || !strings.Contains(out, "t3,hand,inbox,Fix search") {
		t.Fatalf("default list = %q", out)
	}
	if _, _, code := h.run("task", "list", "--since", "yesterday"); code != 2 {
		t.Fatalf("bad --since code = %d, want 2", code)
	}
}

func TestTaskListQuerySearchesEveryStatus(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	for _, title := range []string{"Fix login", "Fix inbox", "Fix search", "Write docs"} {
		h.ok("task", "add", "hand", title)
	}
	h.ok("task", "start", "t1")
	h.ok("task", "start", "t3")
	h.ok("task", "done", "t3")
	h.ok("task", "abandon", "t4")
	out := h.ok("task", "list", "--q", "fix")
	for _, want := range []string{"tasks[3]{id,project,status,title,finished}:", "t3,hand,done,Fix search,20", "t2,hand,inbox,Fix inbox,", "t1,hand,active,Fix login,"} {
		if !strings.Contains(out, want) {
			t.Fatalf("--q fix = %q, missing %q", out, want)
		}
	}
	if out := h.ok("task", "list", "--q", "fix", "--status", "inbox,active"); !strings.Contains(out, "tasks[2]") || strings.Contains(out, "t3,") {
		t.Fatalf("--q with --status = %q", out)
	}
	if out := h.ok("task", "list", "--q", "fix", "--since", "2999-01-01"); !strings.Contains(out, "tasks[0]") {
		t.Fatalf("--q with --since = %q", out)
	}
	if out := h.ok("task", "list", "--status", "all"); !strings.Contains(out, "tasks[4]") {
		t.Fatalf("--status all = %q", out)
	}
}

func TestTaskListStatusWords(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	for _, title := range []string{"Fix login", "Fix inbox", "Fix search"} {
		h.ok("task", "add", "hand", title)
	}
	h.ok("task", "start", "t1")
	h.ok("task", "done", "t1")
	h.ok("task", "abandon", "t3")
	if out := h.ok("task", "list", "--status", "finished"); !strings.Contains(out, "tasks[2]") || strings.Contains(out, "t2,") {
		t.Fatalf("--status finished = %q", out)
	}
	if out := h.ok("task", "list", "--status", "finished,inbox"); !strings.Contains(out, "tasks[3]") {
		t.Fatalf("--status finished,inbox = %q", out)
	}
	_, errOut, code := h.run("task", "list", "--status", "all,done")
	if code != 2 || !strings.Contains(errOut, "all stands alone") {
		t.Fatalf("--status all,done code=%d stderr=%q", code, errOut)
	}
}

func TestTaskDeliverRecordsOnActiveAndDoneTasks(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	for _, title := range []string{"Done", "Active", "Inbox", "Dropped"} {
		h.ok("task", "add", "hand", title)
	}
	h.ok("task", "start", "t1")
	h.ok("task", "done", "t1")
	h.ok("task", "start", "t2")
	h.ok("task", "start", "t4")
	h.ok("task", "abandon", "t4")
	before := h.ok("task", "list", "--status", "all")

	out := h.ok("task", "deliver", "t1", "/abs/out.pdf", "https://example.com/pr/1")
	for _, want := range []string{"task: t1\n", "status: done\n", "delivered[2]:\n  - /abs/out.pdf\n  - https://example.com/pr/1\n", "`hand task show t1`"} {
		if !strings.Contains(out, want) {
			t.Fatalf("task deliver = %q, missing %q", out, want)
		}
	}
	if strings.Contains(out, "already recorded") {
		t.Fatalf("task deliver = %q", out)
	}
	if after := h.ok("task", "list", "--status", "all"); after != before {
		t.Fatalf("task list changed:\n%s\n%s", before, after)
	}
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, "status: done") || !strings.Contains(show, "delivered[2]{kind,ref}:\n  link,\"https://example.com/pr/1\"\n  file,/abs/out.pdf\n") {
		t.Fatalf("task show = %q", show)
	}

	out = h.ok("task", "deliver", "t2", `C:\Users\me\out\brief.docx`, `\\server\share\brief.md`)
	if !strings.Contains(out, "status: active\n") || !strings.Contains(out, "delivered[2]:\n") {
		t.Fatalf("task deliver on active = %q", out)
	}
	if show := h.ok("task", "show", "t2"); !strings.Contains(show, "status: active") || !strings.Contains(show, `file,\\server\share\brief.md`) || !strings.Contains(show, `file,"C:\\Users\\me\\out\\brief.docx"`) {
		t.Fatalf("task show = %q", show)
	}

	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"t3", "/abs/a"}, 3, "task t3 is inbox; only an active or done task takes a deliverable; no deliverable was recorded"},
		{[]string{"t4", "/abs/a"}, 3, "task t4 is abandoned; only an active or done task takes a deliverable; no deliverable was recorded"},
		{[]string{"t99", "/abs/a"}, 3, "task t99"},
		{[]string{"t1"}, 2, "task deliver: want a task and at least 1 PATH_OR_URL"},
		{[]string{}, 2, "task deliver: want a task and at least 1 PATH_OR_URL"},
		{[]string{"/abs/a", "t1"}, 2, "is not a t id"},
		{[]string{"t1", "/abs/a", "notes/a.md"}, 2, `invalid value "notes/a.md"`},
		{[]string{"t1", "notes/a.md", "/abs/a"}, 2, `invalid value "notes/a.md"`},
		{[]string{"t1", "/abs/ok", ""}, 2, `invalid value ""`},
		{[]string{"t1", "/abs/ok", " /abs/a"}, 2, `invalid value " /abs/a"`},
		{[]string{"t1", "/abs/ok", "ftp://example.com/a"}, 2, `invalid value "ftp://example.com/a"`},
		{[]string{"t1", "/abs/ok", "-x"}, 2, `invalid value "-x"`},
		{[]string{"-x", "t1", "/abs/ok"}, 2, "task deliver: flag provided but not defined: -x"},
	} {
		_, errOut, code := h.run(append([]string{"task", "deliver"}, c.args...)...)
		if code != c.code || !strings.Contains(errOut, c.want) {
			t.Fatalf("%q: code=%d stderr=%q, want %d and %q", c.args, code, errOut, c.code, c.want)
		}
	}
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, "delivered[2]{kind,ref}:") || strings.Contains(show, "/abs/ok") || strings.Contains(show, "/abs/a\n") {
		t.Fatalf("a refused call recorded something: %q", show)
	}
	for _, id := range []string{"t3", "t4"} {
		if show := h.ok("task", "show", id); !strings.Contains(show, "delivered[0]{kind,ref}:") {
			t.Fatalf("task show %s = %q", id, show)
		}
	}
	if _, errOut, code := h.run("task", "done", "--deliverable", "/abs/late.pdf", "t1"); code != 3 || !strings.Contains(errOut, "task t1 is done and cannot become done; no deliverable was recorded") {
		t.Fatalf("done --deliverable on a done task: code=%d stderr=%q", code, errOut)
	}
}

func TestTaskDeliverIsIdempotent(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Backfill")
	h.ok("task", "start", "t1")
	h.ok("task", "done", "--deliverable", "/abs/first.pdf", "t1")
	events := func() int {
		st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		e, err := st.DeliveredEvents(context.Background(), 1)
		if err != nil {
			t.Fatal(err)
		}
		return len(e)
	}
	out := h.ok("task", "deliver", "t1", "/abs/first.pdf")
	if !strings.Contains(out, "delivered[0]:") || !strings.Contains(out, "already recorded[1]:\n  - /abs/first.pdf\n") || events() != 1 {
		t.Fatalf("a value done already recorded: %q, %d events", out, events())
	}
	out = h.ok("task", "deliver", "t1", "/abs/first.pdf", "https://example.com/pr/2", "/abs/first.pdf", "https://example.com/pr/2")
	if !strings.Contains(out, "delivered[1]:\n  - https://example.com/pr/2\n") || !strings.Contains(out, "already recorded[1]:\n  - /abs/first.pdf\n") || events() != 2 {
		t.Fatalf("mixed call: %q, %d events", out, events())
	}
	out = h.ok("task", "deliver", "t1", "https://example.com/pr/2", "/abs/first.pdf")
	if !strings.Contains(out, "delivered[0]:") || !strings.Contains(out, "already recorded[2]:\n  - https://example.com/pr/2\n  - /abs/first.pdf\n") || events() != 2 {
		t.Fatalf("repeat run: %q, %d events", out, events())
	}
	if show := h.ok("task", "show", "t1"); strings.Count(show, "first.pdf") != 1 {
		t.Fatalf("task show = %q", show)
	}
}

func TestTaskDeliverBackfillsNewestFirst(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Old")
	h.ok("task", "start", "t1")
	h.ok("task", "done", "--deliverable", "/abs/first.pdf", "t1")
	h.advance(time.Hour)
	h.ok("task", "deliver", "t1", "https://github.com/atqamz/hand/pull/9", "/abs/late.pdf")
	want := "delivered[3]{kind,ref}:\n  file,/abs/late.pdf\n  PR,\"https://github.com/atqamz/hand/pull/9\"\n  file,/abs/first.pdf\n"
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, want) {
		t.Fatalf("task show = %q, want %q", show, want)
	}
	if out := h.ok("open", "--print", "--delivered", "t1"); field(out, "path") != "/abs/late.pdf" {
		t.Fatalf("open --print --delivered = %q", out)
	}
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	events, err := st.TaskEvents(context.Background(), 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	var details []string
	for _, e := range events {
		if e.Kind == "task.delivered" {
			details = append(details, e.Detail)
		}
	}
	if !slices.Equal(details, []string{"/abs/first.pdf", "https://github.com/atqamz/hand/pull/9", "/abs/late.pdf"}) {
		t.Fatalf("details = %q", details)
	}
}

func TestTaskAddParentAndParentCommand(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Epic")
	out := h.ok("task", "add", "--parent", "t1", "hand", "Part")
	if !strings.Contains(out, "task: t2") || !strings.Contains(out, "parent: t1") {
		t.Fatalf("task add --parent = %q", out)
	}
	if _, errOut, code := h.run("task", "add", "--parent", "t999", "hand", "Lost"); code != 3 || !strings.Contains(errOut, "t999") {
		t.Fatalf("missing parent: code=%d stderr=%q", code, errOut)
	}
	h.ok("task", "add", "hand", "Loose")
	if out := h.ok("task", "parent", "t3", "--parent", "t2"); !strings.Contains(out, "task: t3") || !strings.Contains(out, "parent: t2") {
		t.Fatalf("task parent = %q", out)
	}
	if out := h.ok("task", "parent", "t3", "--root"); !strings.Contains(out, "parent: none") {
		t.Fatalf("task parent --root = %q", out)
	}
	_, errOut, code := h.run("task", "parent", "t1", "--parent", "t2")
	if code != 3 || !strings.Contains(errOut, "task t1 cannot sit under t2: t2 is already below it (t2 > t1)") {
		t.Fatalf("cycle: code=%d stderr=%q", code, errOut)
	}
	for _, args := range [][]string{{"task", "parent", "t1"}, {"task", "parent", "t1", "--root", "--parent", "t2"}, {"task", "parent", "--root"}} {
		if _, errOut, code := h.run(args...); code != 2 {
			t.Fatalf("%v: code=%d stderr=%q", args, code, errOut)
		}
	}
}

func TestTaskListNestsChildrenUnderTheirParent(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "A")
	h.ok("task", "add", "hand", "B")
	h.ok("task", "add", "--parent", "t1", "hand", "A child")
	h.ok("task", "add", "--parent", "t3", "hand", "A grandchild")
	h.ok("task", "add", "--parent", "t2", "hand", "B child")
	h.ok("task", "add", "--parent", "t1", "hand", "A second child")
	tree := h.ok("task", "list")
	want := "tasks[6]{id,project,status,title,parent}:\n  t1,hand,inbox,A,\"\"\n  t3,hand,inbox,A child,t1\n  t4,hand,inbox,A grandchild,t3\n  t6,hand,inbox,A second child,t1\n  t2,hand,inbox,B,\"\"\n  t5,hand,inbox,B child,t2\n"
	if !strings.Contains(tree, want) {
		t.Fatalf("task list = %q, want it to contain %q", tree, want)
	}
	flat := h.ok("task", "list", "--flat")
	for _, bad := range []string{"parent", ",t1\n"} {
		if strings.Contains(flat, bad) {
			t.Fatalf("--flat has %q: %q", bad, flat)
		}
	}
	if !strings.Contains(flat, "tasks[6]{id,project,status,title}:\n  t6,hand,inbox,A second child\n  t5,") {
		t.Fatalf("--flat = %q", flat)
	}
}

func TestTaskListHasNoParentColumnWhenNothingIsNested(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "A")
	h.ok("task", "add", "hand", "B")
	if out := h.ok("task", "list"); !strings.Contains(out, "tasks[2]{id,project,status,title}:") || out != h.ok("task", "list", "--flat") {
		t.Fatalf("task list = %q", out)
	}
}

func TestTaskListShowsAnOrphanAsARootWithItsParentRef(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Parent")
	h.ok("task", "add", "--parent", "t1", "hand", "Child")
	h.ok("task", "add", "--parent", "t2", "hand", "Grandchild")
	h.ok("task", "start", "t1")
	h.ok("task", "done", "t1")
	out := h.ok("task", "list")
	if !strings.Contains(out, "tasks[2]{id,project,status,title,parent}:\n  t2,hand,inbox,Child,t1\n  t3,hand,inbox,Grandchild,t2\n") {
		t.Fatalf("task list = %q", out)
	}
	out = h.ok("task", "list", "--limit", "1")
	if !strings.Contains(out, "t3,hand,inbox,Grandchild,t2") {
		t.Fatalf("a --limit cut dropped the parent ref: %q", out)
	}
}

func TestTaskShowPrintsParentAndChildren(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Epic")
	h.ok("task", "add", "--parent", "t1", "hand", "Part")
	root := h.ok("task", "show", "t1")
	if !strings.Contains(root, "parent: none") || !strings.Contains(root, "children[1]{id,status,title}:\n  t2,inbox,Part\n") {
		t.Fatalf("root show = %q", root)
	}
	child := h.ok("task", "show", "t2")
	if !strings.Contains(child, "parent: t1") || strings.Contains(child, "children") {
		t.Fatalf("child show = %q", child)
	}
}

func TestTaskDoneWarnsAboutOpenSubTasksAndStillSucceeds(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Epic")
	h.ok("task", "add", "--parent", "t1", "hand", "Part")
	h.ok("task", "start", "t1")
	out := h.ok("task", "done", "t1")
	if !strings.Contains(out, "status: done") || !strings.Contains(out, "t1 has 1 open sub-task(s)") {
		t.Fatalf("task done = %q", out)
	}
	h.ok("task", "add", "hand", "Solo")
	h.ok("task", "start", "t3")
	if out := h.ok("task", "done", "t3"); strings.Contains(out, "warn") {
		t.Fatalf("task done without children warned: %q", out)
	}
}

func TestTaskParkThroughCLI(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	for _, title := range []string{"One", "Two", "Three", "Four"} {
		h.ok("task", "add", "hand", title)
	}
	h.ok("task", "start", "t1")
	h.ok("task", "start", "t2")
	h.ok("task", "start", "t3")
	if out := h.ok("task", "park", "t1"); out != "task: t1\nstatus: inbox\n" {
		t.Fatalf("park = %q", out)
	}
	if out := h.ok("task", "park", "--note", "paused by operator", "t2"); out != "task: t2\nstatus: inbox\n" {
		t.Fatalf("park --note = %q", out)
	}
	h.ok("task", "start", "t2")
	if out := h.ok("task", "park", "t2", "--note", "after the id"); !strings.Contains(out, "status: inbox") {
		t.Fatalf("park t2 --note = %q", out)
	}
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, "status: inbox") || !strings.Contains(show, "parked: yes\n") {
		t.Fatalf("show t1 = %q", show)
	}
	if show := h.ok("task", "show", "t2"); !strings.Contains(show, "parked: after the id\n") {
		t.Fatalf("show t2 = %q", show)
	}
	for _, id := range []string{"t3", "t4"} {
		if show := h.ok("task", "show", id); strings.Contains(show, "parked") {
			t.Fatalf("show %s = %q", id, show)
		}
	}
	h.ok("task", "start", "t1")
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, "status: active") || strings.Contains(show, "parked") {
		t.Fatalf("show after start = %q", show)
	}
	if orient := h.ok("orient"); !strings.Contains(orient, "tasks: inbox=2 active=2") || !strings.Contains(orient, "inbox[2]{id,project,title,parked}:\n  t2,hand,Two,after the id\n  t4,hand,Four,\"\"\n") {
		t.Fatalf("orient = %q", orient)
	}
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"park", "t4"}, 3, "task t4 is inbox and cannot become inbox"},
		{[]string{"park", "t2"}, 3, "task t2 is inbox and cannot become inbox"},
		{[]string{"park", "t99"}, 3, "task t99"},
		{[]string{"park", "--note", "a\nb", "t1"}, 2, "one line without control characters"},
		{[]string{"park", "--note", strings.Repeat("x", 201), "t1"}, 2, "at most 200 characters"},
		{[]string{"park"}, 2, "task park: want 1 argument(s) after flags"},
		{[]string{"park", "t1", "t3"}, 2, "task park: want 1 argument(s) after flags"},
		{[]string{"done", "--note", "x", "t1"}, 2, "-note"},
		{[]string{"abandon", "--note", "x", "t1"}, 2, "-note"},
	} {
		if _, errOut, code := h.run(append([]string{"task"}, tc.args...)...); code != tc.code || !strings.Contains(errOut, tc.want) {
			t.Fatalf("%q: code=%d stderr=%q", tc.args, code, errOut)
		}
	}
	h.ok("task", "done", "t3")
	if _, errOut, code := h.run("task", "park", "t3"); code != 3 || !strings.Contains(errOut, "task t3 is done and cannot become inbox") {
		t.Fatalf("park done: code=%d stderr=%q", code, errOut)
	}
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, "status: active") {
		t.Fatalf("refusals changed t1: %q", show)
	}
}

func TestTaskAddOfferThroughCLI(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Paused")
	h.ok("task", "start", "t1")
	h.ok("task", "park", "--note", "later", "t1")
	if _, errOut, code := h.run("task", "add", "--offer", "--goal", " ", "hand", "No words"); code != 2 || !strings.Contains(errOut, "an offer takes its words as the goal") {
		t.Fatalf("offer without words: code=%d stderr=%q", code, errOut)
	}
	words := "I can split the file:\n1. by kind\n2. by size"
	if out := h.ok("task", "add", "--offer", "--goal", words, "hand", "Split the file"); !strings.HasPrefix(out, "task: t2\nstatus: inbox\nparked: offer\n") {
		t.Fatalf("add --offer = %q", out)
	}
	if show := h.ok("task", "show", "t2"); !strings.Contains(show, `goal: "I can split the file:\n1. by kind\n2. by size"`) || !strings.Contains(show, "parked: offer\n") {
		t.Fatalf("show = %q", show)
	}
	if orient := h.ok("orient"); !strings.Contains(orient, "inbox[2]{id,project,title,parked}:\n  t1,hand,Paused,later\n  t2,hand,Split the file,offer\n") {
		t.Fatalf("orient = %q", orient)
	}
	list := h.ok("task", "list", "--status", "inbox")
	for _, want := range []string{"{id,project,status,title,parked}:", "t1,hand,inbox,Paused,later\n", "t2,hand,inbox,Split the file,offer\n"} {
		if !strings.Contains(list, want) {
			t.Fatalf("list misses %q: %q", want, list)
		}
	}
	h.ok("task", "start", "t2")
	if list := h.ok("task", "list", "--status", "active"); strings.Contains(list, "parked") {
		t.Fatalf("list of started offer = %q", list)
	}

	exact := "I'll run `touch FILE` if it's fine: \"$HOME\" $(id) 'new' \\ \n\n\tThen I'll stop.\n"
	h.in = strings.NewReader(exact)
	h.ok("task", "add", "--offer", "--goal-file", "-", "hand", "From stdin")
	file := filepath.Join(t.TempDir(), "words.txt")
	if err := os.WriteFile(file, []byte(exact), 0o600); err != nil {
		t.Fatal(err)
	}
	h.ok("task", "add", "--goal-file", file, "hand", "From a file")
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []int64{3, 4} {
		if got, err := st.Task(context.Background(), id); err != nil || got.Goal != exact {
			t.Fatalf("t%d goal = %q, %v", id, got.Goal, err)
		}
	}
	h.in = strings.NewReader(strings.Repeat("x", state.MaxMessageBytes+1))
	if _, errOut, code := h.run("task", "add", "--offer", "--goal-file", "-", "hand", "Too long"); code != 2 || !strings.Contains(errOut, "goal is over 16384 bytes") {
		t.Fatalf("long goal: code=%d stderr=%q", code, errOut)
	}
	if _, errOut, code := h.run("task", "add", "--goal", "a", "--goal-file", "-", "hand", "Both"); code != 2 || !strings.Contains(errOut, "at most one of --goal or --goal-file") {
		t.Fatalf("both goals: code=%d stderr=%q", code, errOut)
	}
	if _, err := st.Task(context.Background(), 5); err == nil {
		t.Fatal("a refused goal was recorded")
	}
}

func TestTaskParkRefusesALiveAttempt(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "One")
	h.ok("task", "start", "t1")
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: 1, Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}}, "/w"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := h.run("task", "park", "t1"); code != 3 || !strings.Contains(errOut, "task t1 has live attempt a1; stop it first") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, "status: active") {
		t.Fatalf("show = %q", show)
	}
}

func TestTaskEditThroughCLI(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "--goal", "first goal", "hand", "Old name")
	h.ok("task", "add", "hand", "Other")
	h.ok("task", "start", "t1")
	if out := h.ok("task", "edit", "--title", "New name", "t1"); out != "task: t1\nstatus: edited\n" {
		t.Fatalf("edit before id = %q", out)
	}
	if out := h.ok("task", "edit", "t1", "--goal", "second goal"); out != "task: t1\nstatus: edited\n" {
		t.Fatalf("edit after id = %q", out)
	}
	if out := h.ok("task", "edit", "--title", "New name", "t1", "--goal", "second goal"); out != "task: t1\nstatus: unchanged\n" {
		t.Fatalf("same values = %q", out)
	}
	show := h.ok("task", "show", "t1")
	for _, want := range []string{"title: New name\n", "status: active\n", "second goal"} {
		if !strings.Contains(show, want) {
			t.Fatalf("show lacks %q: %q", want, show)
		}
	}
	if orient := h.ok("orient"); !strings.Contains(orient, "t1,hand,New name,") || strings.Contains(orient, "Old name") {
		t.Fatalf("orient = %q", orient)
	}
	if list := h.ok("task", "list", "--q", "old name"); !strings.Contains(list, "New name") {
		t.Fatalf("list --q old title = %q", list)
	}
	if search := h.ok("history", "search", "--who", "task", "Old"); !strings.Contains(search, "t1") {
		t.Fatalf("history search = %q", search)
	}
	if out := h.ok("task", "edit", "--goal", "", "t1"); out != "task: t1\nstatus: edited\n" {
		t.Fatalf("clear goal = %q", out)
	}
	if show := h.ok("task", "show", "t1"); strings.Contains(show, "second goal") {
		t.Fatalf("goal not cleared: %q", show)
	}
	h.ok("task", "done", "t1")
	if out := h.ok("task", "edit", "--title", "Finished name", "t1"); !strings.Contains(out, "status: edited") {
		t.Fatalf("edit done task = %q", out)
	}
}

func TestTaskEditRefusals(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Keep")
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"edit", "t1"}, 2, "task edit: give --title or --goal"},
		{[]string{"edit"}, 2, "task edit: want 1 argument(s) after flags"},
		{[]string{"edit", "--title", "x"}, 2, "task edit: want 1 argument(s) after flags"},
		{[]string{"edit", "--title", "x", "t1", "t2"}, 2, "task edit: want 1 argument(s) after flags"},
		{[]string{"edit", "--project", "other", "t1"}, 2, "-project"},
		{[]string{"edit", "--title", "x", "nope"}, 2, "nope"},
		{[]string{"edit", "--title", "", "t1"}, 2, "task title must be one line of 1-200 characters"},
		{[]string{"edit", "--title", strings.Repeat("x", 201), "t1"}, 2, "task title must be one line of 1-200 characters"},
		{[]string{"edit", "--title", "a\nb", "t1"}, 2, "task title must be one line of 1-200 characters"},
		{[]string{"edit", "--title", "x", "t99"}, 3, "task t99"},
	} {
		if _, errOut, code := h.run(append([]string{"task"}, tc.args...)...); code != tc.code || !strings.Contains(errOut, tc.want) {
			t.Fatalf("%q: code=%d stderr=%q", tc.args, code, errOut)
		}
	}
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, "title: Keep\n") {
		t.Fatalf("refusals changed t1: %q", show)
	}
}

func TestTaskShowBoundsItsGoal(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	goal := strings.Repeat(strings.Repeat("g", 99)+"\n", 100)
	h.ok("task", "add", "--goal", goal, "hand", "Fix login")
	cut := field(h.ok("task", "show", "t1"), "goal")
	if !strings.Contains(cut, "bytes omitted") || !strings.Contains(cut, "task show --full t1") || len(cut) > 4<<10+200 {
		t.Fatalf("%d bytes, %q", len(cut), cut[max(0, len(cut)-120):])
	}
	if got := field(h.ok("task", "show", "--full", "t1"), "goal"); got != goal {
		t.Fatalf("--full: %d bytes, want %d", len(got), len(goal))
	}
	h.name = "hand-foo"
	if named := field(h.ok("task", "show", "t1"), "goal"); !strings.Contains(named, "`hand-foo task show --full t1`") {
		t.Fatalf("note does not name the invoked binary: %q", named[max(0, len(named)-120):])
	}
}
