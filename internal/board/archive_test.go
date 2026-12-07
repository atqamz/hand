package board_test

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

type archive struct {
	st  *state.Store
	now time.Time
}

func newArchive(t *testing.T) *archive {
	t.Helper()
	a := &archive{now: time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC)}
	st, err := state.Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time { return a.now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.CreateFleet(context.Background(), "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddProject(context.Background(), "hand", handRepo, ""); err != nil {
		t.Fatal(err)
	}
	a.st = st
	return a
}

func (a *archive) finish(t *testing.T, project, title, to string, at time.Time) {
	t.Helper()
	ctx := context.Background()
	task, err := a.st.AddTask(ctx, project, title, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	a.now = at
	if _, err := a.st.Transition(ctx, task.ID, to); err != nil {
		t.Fatal(err)
	}
}

func (a *archive) handler() http.Handler { return a.handlerIn(time.UTC) }

func (a *archive) handlerIn(zone *time.Location) http.Handler {
	return board.New(a.st, token, board.Options{Controls: true, Zone: zone})
}

var rowTitle = regexp.MustCompile(`<span class="check-title"[^>]*>([^<]*)</span>`)

func titles(body string) []string {
	var out []string
	for _, m := range rowTitle.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

func TestTheTaskRailDatesAFinishedTaskInUTC(t *testing.T) {
	a := newArchive(t)
	a.finish(t, "hand", "Fix login", state.StatusDone, time.Date(2026, 10, 6, 23, 0, 0, 0, time.UTC))
	rail := region(get(t, a.handler(), "/"), "tasks")
	contains(t, "task rail", rail, `<time class="when" datetime="2026-10-06T23:00:00Z">Oct 6 23:00 UTC</time>`)
	if strings.Contains(rail, `data-clock`) {
		t.Fatalf("the task rail leaves its finish time to script: %s", rail)
	}
}

func TestArchiveRegroupsInTheBrowserZone(t *testing.T) {
	js := asset(t, "app.js")
	contains(t, "app.js", js, "[data-days]", "li.task-row", "dayName(d)")
	if n := strings.Count(js, "toLocaleDateString"); n != 1 {
		t.Fatalf("day labels are built in %d places; the timeline and the archive share one", n)
	}
}

func TestRailShowsFiveFinishedTasksAndLinksToTheArchive(t *testing.T) {
	a := newArchive(t)
	a.finish(t, "hand", "Old one", state.StatusDone, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))
	for i := range 6 {
		a.finish(t, "hand", fmt.Sprintf("Recent %d", i), state.StatusDone, time.Date(2026, 10, 2, i, 0, 0, 0, time.UTC))
	}
	live := active(t, a.st, "Live work")
	_ = live
	h := a.handler()
	rail := region(get(t, h, "/"), "tasks")
	if got := strings.Join(titles(rail), "|"); got != "Live work|Recent 5|Recent 4|Recent 3|Recent 2|Recent 1" {
		t.Fatalf("rail rows = %s", got)
	}
	contains(t, "rail", rail, `<h3 class="group">Finished <span class="badge">7</span></h3>`, `<p class="finished">7 finished: <code>hand task list --status done,abandoned</code>.</p>`)
	if strings.Contains(rail, "Show finished tasks") || strings.Contains(rail, "more tasks are not shown") {
		t.Fatalf("rail:\n%s", rail)
	}
	all := region(get(t, h, "/?all=1"), "tasks")
	if n := len(titles(all)); n != 8 {
		t.Fatalf("?all=1 lists %d tasks, want every task", n)
	}
	contains(t, "all", all, `<a href="/#tasks">Hide finished tasks</a>`)
}

func TestRailHasNoArchiveLinkWithoutFinishedTasks(t *testing.T) {
	st := open(t)
	_ = active(t, st, "Live work")
	if rail := region(get(t, board.New(st, token, board.Options{}), "/"), "tasks"); strings.Contains(rail, "Browse finished") || strings.Contains(rail, `class="finished"`) {
		t.Fatalf("rail:\n%s", rail)
	}
}

func TestTheArchiveStyles(t *testing.T) {
	css := asset(t, "board.css")
	contains(t, "board.css", css,
		".filters{display:grid;gap:var(--space-8);padding:var(--space-12);border:1px solid var(--line);border-radius:var(--r-lg);background:var(--panel)}",
		".filters .find{display:grid;grid-template-columns:minmax(0,1fr) auto;gap:var(--space-8)}",
		".filters .refine{display:flex;flex-wrap:wrap;gap:var(--space-8)}",
		".filters .field:focus-within{outline:2px solid var(--accent);outline-offset:-1px;border-color:transparent}",
		".filters .field :is(input,select){flex:1;align-self:stretch;height:auto;padding:0;border:0;border-radius:0;outline:0}",
		".filters .range{display:flex;flex:2 1 340px;align-items:center;min-width:0;height:var(--control);overflow:hidden;",
		".task-search label,.filters .search{position:relative;display:block}",
		".summary{display:flex;flex-wrap:wrap;align-items:center;gap:var(--space-4) var(--space-12)}",
		".applied{display:flex;flex-wrap:wrap;align-items:center;gap:var(--space-6) var(--space-8);min-width:0;margin:0;padding:0;list-style:none;flex:1}",
		".found{margin:0;color:var(--muted);font-size:12px}",
		".tally{display:flex;align-items:center;gap:var(--space-12);line-height:24px}",
		".applied+.tally{align-self:flex-start}",
		".filters .field select{appearance:none;padding-right:var(--space-20)}",
		".when{white-space:nowrap}",
		".finished{margin:0;padding:var(--space-8) 0;font-size:12px}",
		".pager a[rel=next]{margin-left:auto}",
		"@media (pointer:coarse){.pager a{display:inline-flex;align-items:center;min-height:var(--tap)}}",
		"@media (pointer:coarse){.tally a{display:inline-flex;align-items:center;min-height:var(--control);margin-block:-10px}}",
	)
	contains(t, "phone", block(t, css, "@media (max-width:599px){"),
		".filters .find{grid-template-columns:minmax(0,1fr)}",
		".filters .refine{display:grid}",
		".filters :is(.field,.range){flex:none}",
		".filters .range{display:grid;gap:var(--space-8);height:auto;overflow:visible;border:0;background:none}",
	)
	if strings.Index(css, ".filters .field{position:relative") > strings.Index(css, "@media (max-width:599px){") {
		t.Fatal("the desk field rules come after the phone block and win on a phone")
	}
}

func finishedTitles(t *testing.T, tasks board.APITasks, group string) []string {
	t.Helper()
	for _, g := range tasks.Groups {
		if g.Name == group {
			var out []string
			for _, r := range g.Tasks {
				out = append(out, r.Title)
			}
			return out
		}
	}
	return nil
}

func TestAllTasksListsDoneAndAbandonedNewestFirstByFinishTime(t *testing.T) {
	a := newArchive(t)
	day := func(d int) time.Time { return time.Date(2026, 10, d, 12, 0, 0, 0, time.UTC) }
	a.finish(t, "hand", "Done a", state.StatusDone, day(3))
	a.finish(t, "hand", "Done b", state.StatusDone, day(1))
	a.finish(t, "hand", "Done c", state.StatusDone, day(2))
	a.finish(t, "hand", "Dropped d", state.StatusAbandoned, day(4))
	a.finish(t, "hand", "Dropped e", state.StatusAbandoned, day(5))
	a.finish(t, "hand", "Dropped f", state.StatusAbandoned, day(2))
	a.now = day(6)
	active(t, a.st, "Live one")
	active(t, a.st, "Live two")
	h := a.handler()

	_, tasks := apiInto[board.APITasks](t, h, "/api/v1/tasks?all=1")
	for group, want := range map[string]string{
		"Active":    "Live one|Live two",
		"Done":      "Done a|Done c|Done b",
		"Abandoned": "Dropped e|Dropped d|Dropped f",
	} {
		if got := strings.Join(finishedTitles(t, tasks, group), "|"); got != want {
			t.Fatalf("%s = %s, want %s", group, got, want)
		}
	}
	if got := strings.Join(titles(region(get(t, h, "/?all=1"), "tasks")), "|"); got != "Live one|Live two|Done a|Done c|Done b|Dropped e|Dropped d|Dropped f" {
		t.Fatalf("?all=1 rows = %s", got)
	}
}

func TestAllTasksCapKeepsTheNewestFinishedRows(t *testing.T) {
	a := newArchive(t)
	start := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	for i := range 502 {
		a.finish(t, "hand", fmt.Sprintf("Done %d", i), state.StatusDone, start.Add(time.Duration(i)*time.Minute))
	}
	a.now = start.Add(24 * time.Hour)
	active(t, a.st, "Live")

	_, tasks := apiInto[board.APITasks](t, a.handler(), "/api/v1/tasks?all=1")
	done := finishedTitles(t, tasks, "Done")
	if len(done) != 499 || done[0] != "Done 501" || done[len(done)-1] != "Done 3" {
		t.Fatalf("Done has %d rows, first %q, last %q; want 499 rows from Done 501 down to Done 3", len(done), done[0], done[len(done)-1])
	}
	if tasks.Hidden != 3 || tasks.FinishedCount != 502 {
		t.Fatalf("hidden = %d, finished_count = %d, want 3 and 502", tasks.Hidden, tasks.FinishedCount)
	}
}
