package state

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var handRepo, _ = filepath.Abs("/home/me/hand")

func seedProject(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.AddProject(context.Background(), "hand", handRepo, ""); err != nil {
		t.Fatal(err)
	}
}

func TestAddProjectValidatesNameRepoAndDuplicates(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	for _, tc := range []struct{ name, repo string }{{"Hand", "/r"}, {"-x", "/r"}, {"con", "/r"}, {"lpt1", "/r"}, {"ok", "relative/path"}} {
		if _, err := s.AddProject(ctx, tc.name, tc.repo, ""); !errors.Is(err, ErrInvalid) {
			t.Fatalf("AddProject(%q, %q) err = %v, want ErrInvalid", tc.name, tc.repo, err)
		}
	}
	seedProject(t, s)
	other, _ := filepath.Abs("/other")
	if _, err := s.AddProject(ctx, "hand", other, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate err = %v, want ErrConflict", err)
	}
}

func TestAddTaskStartsInInboxAndNeedsProject(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.AddTask(ctx, "missing", "Fix login", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing project err = %v", err)
	}
	seedProject(t, s)
	for _, title := range []string{"", "  ", "two\nlines"} {
		if _, err := s.AddTask(ctx, "hand", title, ""); !errors.Is(err, ErrInvalid) {
			t.Fatalf("title %q err = %v, want ErrInvalid", title, err)
		}
	}
	task, err := s.AddTask(ctx, "hand", "Fix login", "users can log in again")
	if err != nil || task.ID != 1 || task.Status != StatusInbox {
		t.Fatalf("task = %+v, %v", task, err)
	}
}

func TestTransitionTable(t *testing.T) {
	allowed := map[[2]string]bool{
		{StatusInbox, StatusActive}:     true,
		{StatusInbox, StatusAbandoned}:  true,
		{StatusActive, StatusDone}:      true,
		{StatusActive, StatusAbandoned}: true,
		{StatusActive, StatusInbox}:     true,
	}
	path := [][]string{
		{StatusInbox},
		{StatusInbox, StatusActive},
		{StatusInbox, StatusActive, StatusDone},
		{StatusInbox, StatusAbandoned},
	}
	for _, from := range path {
		for _, to := range []string{StatusInbox, StatusActive, StatusDone, StatusAbandoned} {
			s, _ := openTest(t)
			seedProject(t, s)
			ctx := context.Background()
			task, err := s.AddTask(ctx, "hand", "Fix login", "")
			if err != nil {
				t.Fatal(err)
			}
			for _, step := range from[1:] {
				if _, err := s.Transition(ctx, task.ID, step); err != nil {
					t.Fatal(err)
				}
			}
			cur := from[len(from)-1]
			_, err = s.Transition(ctx, task.ID, to)
			if allowed[[2]string{cur, to}] != (err == nil) {
				t.Fatalf("%s -> %s err = %v", cur, to, err)
			}
			if err != nil && !errors.Is(err, ErrConflict) {
				t.Fatalf("%s -> %s err = %v, want ErrConflict", cur, to, err)
			}
			got, _ := s.Task(ctx, task.ID)
			if err != nil && got.Status != cur {
				t.Fatalf("refused transition changed status to %s", got.Status)
			}
		}
	}
}

func TestConcurrentStartHasOneWinner(t *testing.T) {
	s, path := openTest(t)
	seedProject(t, s)
	task, err := s.AddTask(context.Background(), "hand", "Fix login", "")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	start := make(chan struct{})
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			other, err := Open(path, clock)
			if err != nil {
				errs <- err
				return
			}
			defer other.Close()
			<-start
			_, err = other.Transition(context.Background(), task.ID, StatusActive)
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	var ok, conflict int
	for err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrConflict):
			conflict++
		default:
			t.Fatalf("unexpected err: %v", err)
		}
	}
	if ok != 1 || conflict != 1 {
		t.Fatalf("ok=%d conflict=%d, want 1 and 1", ok, conflict)
	}
}

func TestTransitionRecordsEvent(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	ctx := context.Background()
	task, _ := s.AddTask(ctx, "hand", "Fix login", "")
	if _, err := s.Transition(ctx, task.ID, StatusActive); err != nil {
		t.Fatal(err)
	}
	events, _ := s.RecentEvents(ctx, 10)
	last := events[len(events)-1]
	if last.Kind != "task.active" || last.TaskID != task.ID || last.Detail != "inbox->active" {
		t.Fatalf("last event = %+v", last)
	}
}

func TestDoneRecordsOneEventPerDeliverable(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	ctx := context.Background()
	one, _ := s.AddTask(ctx, "hand", "One", "")
	two, _ := s.AddTask(ctx, "hand", "Two", "")
	_, _ = s.Transition(ctx, one.ID, StatusActive)
	_, _ = s.Transition(ctx, two.ID, StatusActive)
	if _, err := s.Transition(ctx, one.ID, StatusAbandoned, TransitionOpts{Delivered: []string{"/out/a.pdf"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("abandon with a deliverable err = %v", err)
	}
	if _, err := s.Transition(ctx, one.ID, StatusDone, TransitionOpts{Delivered: []string{"/out/a.pdf", "https://docs.example.com/b"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, two.ID, StatusDone, TransitionOpts{Delivered: []string{"/out/c.pdf"}}); err != nil {
		t.Fatal(err)
	}
	events, err := s.DeliveredEvents(ctx, one.ID)
	if err != nil || len(events) != 2 || events[0].Detail != "/out/a.pdf" || events[1].Detail != "https://docs.example.com/b" {
		t.Fatalf("events = %+v, %v", events, err)
	}
	all, _ := s.TaskEvents(ctx, one.ID, 10)
	if kinds := []string{all[2].Kind, all[3].Kind, all[4].Kind}; !slices.Equal(kinds, []string{"task.done", "task.delivered", "task.delivered"}) || all[3].At != all[2].At {
		t.Fatalf("task events = %+v", all)
	}
	if both, err := s.DeliveredEvents(ctx, two.ID, one.ID); err != nil || len(both) != 3 || both[0].TaskID != one.ID || both[2].TaskID != two.ID {
		t.Fatalf("both = %+v, %v", both, err)
	}
	if none, err := s.DeliveredEvents(ctx); err != nil || none != nil {
		t.Fatalf("no tasks = %+v, %v", none, err)
	}
	if _, err := s.Transition(ctx, one.ID, StatusDone, TransitionOpts{Delivered: []string{"/out/late.pdf"}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("done twice err = %v", err)
	}
	if events, _ := s.DeliveredEvents(ctx, one.ID); len(events) != 2 {
		t.Fatalf("a refused done recorded a deliverable: %+v", events)
	}
}

func TestSearchTasks(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	seedProject(t, s)
	other, _ := filepath.Abs("/other")
	if _, err := s.AddProject(ctx, "docs", other, ""); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	finish := func(project, title, goal, to string) Task {
		task, err := s.AddTask(ctx, project, title, goal)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Transition(ctx, task.ID, StatusActive); err != nil {
			t.Fatal(err)
		}
		s.now = func() time.Time { return day }
		if _, err := s.Transition(ctx, task.ID, to); err != nil {
			t.Fatal(err)
		}
		day = day.Add(24 * time.Hour)
		return task
	}
	finish("hand", "Fix Login cookie", "", StatusDone)
	finish("hand", "Write docs", "mention the login page", StatusDone)
	finish("docs", "Drop chore", "", StatusAbandoned)
	finish("hand", "Fix search", "find École", StatusDone)
	open, err := s.AddTask(ctx, "hand", "Fix inbox", "")
	if err != nil {
		t.Fatal(err)
	}

	refs := func(q TaskQuery) (string, int) {
		t.Helper()
		if q.Limit == 0 {
			q.Limit = 50
		}
		tasks, total, err := s.SearchTasks(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, task := range tasks {
			out = append(out, TaskRef(task.ID))
		}
		return strings.Join(out, " "), total
	}
	done := []string{StatusDone, StatusAbandoned}
	for _, tc := range []struct {
		name  string
		q     TaskQuery
		want  string
		total int
	}{
		{"newest first", TaskQuery{Statuses: done}, "t4 t3 t2 t1", 4},
		{"every word, any case", TaskQuery{Q: "LOGIN fix", Statuses: done}, "t1", 1},
		{"goal", TaskQuery{Q: "login page", Statuses: done}, "t2", 1},
		{"a capital outside A to Z", TaskQuery{Q: "école"}, "t4", 1},
		{"ref", TaskQuery{Q: "t3", Statuses: done}, "t3", 1},
		{"a bare number is not a ref", TaskQuery{Q: "3", Statuses: done}, "", 0},
		{"status", TaskQuery{Statuses: []string{StatusAbandoned}}, "t3", 1},
		{"project", TaskQuery{Project: "hand", Statuses: done}, "t4 t2 t1", 3},
		{"since", TaskQuery{Since: "2026-10-02", Statuses: done}, "t4 t3 t2", 3},
		{"until", TaskQuery{Until: "2026-10-02", Statuses: done}, "t2 t1", 2},
		{"both dates", TaskQuery{Since: "2026-10-02", Until: "2026-10-03", Statuses: done}, "t3 t2", 2},
		{"empty", TaskQuery{Q: "nothing here", Statuses: done}, "", 0},
		{"unfinished fall back to the update", TaskQuery{Statuses: []string{StatusInbox}}, TaskRef(open.ID), 1},
		{"every status", TaskQuery{Q: "fix"}, "t5 t4 t1", 3},
		{"every status, ref", TaskQuery{Q: "t5"}, "t5", 1},
		{"every status, project", TaskQuery{Project: "docs"}, "t3", 1},
		{"every status, since", TaskQuery{Q: "fix", Since: "2026-10-03"}, "t5 t4", 2},
		{"every status, one status", TaskQuery{Q: "fix", Statuses: []string{StatusInbox}}, "t5", 1},
		{"page", TaskQuery{Statuses: done, Limit: 2, Offset: 2}, "t2 t1", 4},
		{"past the end", TaskQuery{Statuses: done, Limit: 2, Offset: 8}, "", 4},
	} {
		if got, total := refs(tc.q); got != tc.want || total != tc.total {
			t.Errorf("%s: got %q of %d, want %q of %d", tc.name, got, total, tc.want, tc.total)
		}
	}
	tasks, _, _ := s.SearchTasks(ctx, TaskQuery{Statuses: done, Limit: 1})
	if tasks[0].FinishedAt != "2026-10-04T12:00:00Z" {
		t.Errorf("finished at = %q", tasks[0].FinishedAt)
	}
	all, err := s.Tasks(ctx, done, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 {
		t.Fatalf("done tasks = %+v", all)
	}
	wantFinished := map[string]string{
		"t1": "2026-10-01T12:00:00Z",
		"t2": "2026-10-02T12:00:00Z",
		"t3": "2026-10-03T12:00:00Z",
		"t4": "2026-10-04T12:00:00Z",
	}
	for _, task := range all {
		want, ok := wantFinished[TaskRef(task.ID)]
		if !ok {
			t.Fatalf("unexpected done task %s", TaskRef(task.ID))
		}
		if task.FinishedAt != want {
			t.Errorf("%s finished at = %q, want %q", TaskRef(task.ID), task.FinishedAt, want)
		}
		one, err := s.Task(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if one.FinishedAt != want {
			t.Errorf("Task(%s) finished at = %q, want %q", TaskRef(task.ID), one.FinishedAt, want)
		}
	}
	openTasks, err := s.Tasks(ctx, []string{StatusInbox}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(openTasks) != 1 {
		t.Fatalf("open tasks = %+v", openTasks)
	}
	if openTasks[0].FinishedAt != "" {
		t.Errorf("open task finished at = %q", openTasks[0].FinishedAt)
	}
	if found, _, err := s.SearchTasks(ctx, TaskQuery{Q: "Fix inbox", Limit: 1}); err != nil || len(found) != 1 || found[0].FinishedAt != "" {
		t.Errorf("search open task = %+v, %v", found, err)
	}
	for _, q := range []TaskQuery{{Limit: 0}, {Limit: 1, Statuses: []string{"later"}}, {Limit: 1, Since: "yesterday"}, {Limit: 1, Until: "2026-13-01"}} {
		if _, _, err := s.SearchTasks(ctx, q); !errors.Is(err, ErrInvalid) {
			t.Errorf("SearchTasks(%+v) err = %v, want ErrInvalid", q, err)
		}
	}
}

func TestStatusWords(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
		bad  bool
	}{
		{"inbox,active", []string{StatusInbox, StatusActive}, false},
		{"finished", []string{StatusDone, StatusAbandoned}, false},
		{" finished , inbox", []string{StatusDone, StatusAbandoned, StatusInbox}, false},
		{"all", nil, false},
		{" all ", nil, false},
		{"all,done", nil, true},
		{"done,all", nil, true},
	} {
		got, err := StatusWords(tc.in)
		if (err != nil) != tc.bad || (err != nil && !errors.Is(err, ErrInvalid)) || !slices.Equal(got, tc.want) {
			t.Errorf("StatusWords(%q) = %v, %v", tc.in, got, err)
		}
	}
}

func TestDeliverRecordsOnActiveAndDoneTasksOnly(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	ctx := context.Background()
	task, _ := s.AddTask(ctx, "hand", "One", "")
	if _, _, err := s.Deliver(ctx, task.ID, "/out/a.pdf"); !errors.Is(err, ErrConflict) {
		t.Fatalf("inbox err = %v", err)
	}
	if _, _, err := s.Deliver(ctx, 99, "/out/a.pdf"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err = %v", err)
	}
	_, _ = s.Transition(ctx, task.ID, StatusActive)
	got, added, err := s.Deliver(ctx, task.ID, "/out/a.pdf", "/out/a.pdf", "https://docs.example.com/b")
	if err != nil || got.Status != StatusActive || !slices.Equal(added, []string{"/out/a.pdf", "https://docs.example.com/b"}) {
		t.Fatalf("active = %+v, %v, %v", got, added, err)
	}
	_, _ = s.Transition(ctx, task.ID, StatusDone)
	before, _ := s.Task(ctx, task.ID)
	got, added, err = s.Deliver(ctx, task.ID, "/out/a.pdf", "/out/c.pdf")
	if err != nil || got.Status != StatusDone || !slices.Equal(added, []string{"/out/c.pdf"}) {
		t.Fatalf("done = %+v, %v, %v", got, added, err)
	}
	if after, _ := s.Task(ctx, task.ID); after != before {
		t.Fatalf("task changed: %+v -> %+v", before, after)
	}
	if events, _ := s.DeliveredEvents(ctx, task.ID); len(events) != 3 {
		t.Fatalf("events = %+v", events)
	}
	other, _ := s.AddTask(ctx, "hand", "Two", "")
	_, _ = s.Transition(ctx, other.ID, StatusActive)
	_, _ = s.Transition(ctx, other.ID, StatusAbandoned)
	if _, added, err := s.Deliver(ctx, other.ID, "/out/a.pdf"); !errors.Is(err, ErrConflict) || added != nil {
		t.Fatalf("abandoned = %v, %v", added, err)
	}
}

func TestDoneRequiresDeliveryWhenTheReportNamesAFile(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	ctx := context.Background()
	mk := func(body string) Task {
		task, _ := s.AddTask(ctx, "hand", "T", "")
		_, _ = s.Transition(ctx, task.ID, StatusActive)
		r, err := s.AddTaskReport(ctx, task.ID, ReportDone, body)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AckReport(ctx, r.ID, "supervisor"); err != nil {
			t.Fatal(err)
		}
		return task
	}
	named := mk("Final files:\n- /home/me/x/deliverables/a.pdf\n- `/home/me/x/reports/b.md`.\nSee https://example.com/reports/c and /home/me/x/reports/ and reports/rel.md too.")
	_, err := s.Transition(ctx, named.ID, StatusDone)
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "/home/me/x/deliverables/a.pdf, /home/me/x/reports/b.md;") || !strings.Contains(err.Error(), "hand task deliver t1 PATH...") || strings.Contains(err.Error(), "example.com") {
		t.Fatalf("done without delivery err = %v", err)
	}
	if got, _ := s.Task(ctx, named.ID); got.Status != StatusActive {
		t.Fatalf("status = %s", got.Status)
	}
	if _, err := s.Transition(ctx, named.ID, StatusDone, TransitionOpts{NoDelivery: true}); err != nil {
		t.Fatalf("--no-delivery err = %v", err)
	}

	registered := mk("Final: /home/me/x/deliverables/a.pdf")
	if _, _, err := s.Deliver(ctx, registered.ID, "/home/me/x/deliverables/a.pdf"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, registered.ID, StatusDone); err != nil {
		t.Fatalf("done with a delivered entry err = %v", err)
	}

	given := mk("Final: /home/me/x/deliverables/a.pdf")
	if _, err := s.Transition(ctx, given.ID, StatusDone, TransitionOpts{Delivered: []string{"/home/me/x/deliverables/a.pdf"}}); err != nil {
		t.Fatalf("done with --deliverable err = %v", err)
	}

	plain := mk("Merged https://github.com/o/r/pull/3, docs/reports.md updated")
	if _, err := s.Transition(ctx, plain.ID, StatusDone); err != nil {
		t.Fatalf("done without a path err = %v", err)
	}
}

func TestReportDeliverablePathsMatchesAbsolutePathSegments(t *testing.T) {
	cases := []struct {
		body string
		want []string
	}{
		{"**/home/a/fleet/reports/t1/review.md**", []string{"/home/a/fleet/reports/t1/review.md"}},
		{"*/a/reports/x.md* _/a/deliverables/out.pdf_", []string{"/a/reports/x.md", "/a/deliverables/out.pdf"}},
		{"{/a/reports/x.md} |/a/reports/y.md| /a/reports/z.md! /a/reports/w.md?", []string{"/a/reports/x.md", "/a/reports/y.md", "/a/reports/z.md", "/a/reports/w.md"}},
		{"path=/a/reports/x.md Delivered:/a/deliverables/y.pdf\u00a0", []string{"/a/reports/x.md", "/a/deliverables/y.pdf"}},
		{"`/a/Reports/x.md`, (/a/DELIVERABLES/y.pdf).", []string{"/a/Reports/x.md", "/a/DELIVERABLES/y.pdf"}},
		{`C:\Users\a\fleet\reports\t1\review.md and D:/x/deliverables/o.pdf`, []string{`C:\Users\a\fleet\reports\t1\review.md`, "D:/x/deliverables/o.pdf"}},
		{`\\srv\share\deliverables\o.pdf`, []string{`\\srv\share\deliverables\o.pdf`}},
		{"/a/reports/x.md /a/reports/x.md", []string{"/a/reports/x.md"}},
		{"reports/t1/x.md ./deliverables/o.pdf ~/reports/x.md internal/reports/handler.go docs/reports/x.md", nil},
		{"/a/mydeliverables/x /a/subreports/y /a/reports /a/reports/ /a/reports//x /a/xreports/y", nil},
		{"https://example.com/reports/x www.example.com/reports/x git@host:org/reports/x.git //host/reports/x", nil},
		{"/home/a/My Docs/deliverables/out.pdf", nil},
		{"\"/a/reports/final draft.pdf\" '/a/reports/other one.md' `/a/reports/third one.md`", nil},
		{"\"/a/reports/final.pdf\" `/a/reports/result_` `/a/reports/x.md.`", []string{"/a/reports/final.pdf", "/a/reports/result_", "/a/reports/x.md."}},
		{"", nil},
	}
	for _, c := range cases {
		if got := ReportDeliverablePaths(c.body); !slices.Equal(got, c.want) {
			t.Errorf("ReportDeliverablePaths(%q) = %q, want %q", c.body, got, c.want)
		}
	}
}

func TestDoneDeliveryGuardListsThreePathsAndCountsTheRest(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	ctx := context.Background()
	task, _ := s.AddTask(ctx, "hand", "T", "")
	_, _ = s.Transition(ctx, task.ID, StatusActive)
	r, _ := s.AddTaskReport(ctx, task.ID, ReportDone, "/a/reports/1 /a/reports/2 /a/reports/3 /a/reports/4 /a/reports/5")
	_, _ = s.AckReport(ctx, r.ID, "supervisor")
	_, err := s.Transition(ctx, task.ID, StatusDone)
	if err == nil || !strings.Contains(err.Error(), "names /a/reports/1, /a/reports/2, /a/reports/3 and 2 more;") {
		t.Fatalf("err = %v", err)
	}
	r, _ = s.AddTaskReport(ctx, task.ID, ReportDone, "/a/reports/1 /a/reports/2 /a/reports/3")
	_, _ = s.AckReport(ctx, r.ID, "supervisor")
	_, err = s.Transition(ctx, task.ID, StatusDone)
	if err == nil || !strings.Contains(err.Error(), "names /a/reports/1, /a/reports/2, /a/reports/3;") || strings.Contains(err.Error(), "more") {
		t.Fatalf("err = %v", err)
	}
}

func TestDoneDeliveryGuardReadsTheNewestReportOnly(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	ctx := context.Background()
	mk := func(bodies ...string) Task {
		task, _ := s.AddTask(ctx, "hand", "T", "")
		_, _ = s.Transition(ctx, task.ID, StatusActive)
		for _, b := range bodies {
			r, err := s.AddTaskReport(ctx, task.ID, ReportDone, b)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.AckReport(ctx, r.ID, "supervisor"); err != nil {
				t.Fatal(err)
			}
		}
		return task
	}
	oldNamed := mk("/a/reports/old.md", "No files, merged.")
	if _, err := s.Transition(ctx, oldNamed.ID, StatusDone); err != nil {
		t.Fatalf("older report named a path: %v", err)
	}
	newNamed := mk("No files yet.", "/a/reports/new.md")
	if _, err := s.Transition(ctx, newNamed.ID, StatusDone); !errors.Is(err, ErrConflict) {
		t.Fatalf("newest report named a path: %v", err)
	}
	if _, err := s.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	readOnly := mk()
	readerReport(t, s, readOnly.ID, "Delivered: /a/reports/read.md")
	if _, err := s.Transition(ctx, readOnly.ID, StatusDone); err != nil {
		t.Fatalf("a reader named a path: %v", err)
	}
	if ids, err := s.TasksOnBranch(ctx, ""); err != nil || len(ids) != 0 {
		t.Fatalf("tasks on an empty branch = %v, %v", ids, err)
	}
	covered := mk("/a/reports/worker.md")
	readerReport(t, s, covered.ID, "> No files.")
	if _, err := s.Transition(ctx, covered.ID, StatusDone); !errors.Is(err, ErrConflict) {
		t.Fatalf("a reader's report after a named path: %v", err)
	}
}

func TestDoneDeliveryGuardOrderAndScope(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	ctx := context.Background()
	mk := func(ack bool) Task {
		task, _ := s.AddTask(ctx, "hand", "T", "")
		_, _ = s.Transition(ctx, task.ID, StatusActive)
		r, _ := s.AddTaskReport(ctx, task.ID, ReportDone, "/a/reports/x.md")
		if ack {
			_, _ = s.AckReport(ctx, r.ID, "supervisor")
		}
		return task
	}
	unread := mk(false)
	if _, err := s.Transition(ctx, unread.ID, StatusDone); err == nil || !strings.Contains(err.Error(), "unread report") {
		t.Fatalf("unread report must be named first: %v", err)
	}
	abandoned := mk(true)
	if _, err := s.Transition(ctx, abandoned.ID, StatusAbandoned); err != nil {
		t.Fatalf("abandon: %v", err)
	}
	parked := mk(true)
	if _, err := s.Transition(ctx, parked.ID, StatusInbox); err != nil {
		t.Fatalf("park: %v", err)
	}
	both := mk(true)
	if _, err := s.Transition(ctx, both.ID, StatusDone, TransitionOpts{Delivered: []string{"/a/o.pdf"}, NoDelivery: true}); err != nil {
		t.Fatalf("--deliverable with --no-delivery: %v", err)
	}
	if ev, _ := s.DeliveredEvents(ctx, both.ID); len(ev) != 1 || ev[0].Detail != "/a/o.pdf" {
		t.Fatalf("delivered events = %v", ev)
	}
}
