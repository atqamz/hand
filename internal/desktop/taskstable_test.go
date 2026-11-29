package desktop_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/desktop"
)

func manyTaskRows(n int) []desktop.TaskRow {
	rows := make([]desktop.TaskRow, n)
	for i := range rows {
		rows[i] = desktop.TaskRow{
			Ref: fmt.Sprintf("t%d", 1000+i), Title: fmt.Sprintf("Row %d", i),
			Project: "web", Status: "active", State: "idle",
		}
	}
	return rows
}

func builtRows(tt interface{ Texts() []string }) int {
	n := 0
	for _, x := range tt.Texts() {
		if strings.HasPrefix(x, "Row ") {
			n++
		}
	}
	return n
}

func TestTheTasksTableBuildsOnlyTheRowsInView(t *testing.T) {
	var built []int
	for _, n := range []int{50, 500, 1500} {
		f := taskFixture(t)
		ts := f.tasks[fleetID]
		ts.Groups = []desktop.TaskGroup{{Name: "Active", Count: n, Tasks: manyTaskRows(n)}}
		f.tasks[fleetID] = ts
		tt := sized(t, newApp(t, f), windowWidth, windowHeight, false)
		got := builtRows(tt)
		built = append(built, got)
		if got < 10 || got > 40 {
			t.Errorf("%d tasks build %d rows, want only those in view", n, got)
		}
		if n > 50 {
			mustNotText(t, tt, fmt.Sprintf("Row %d", n-1))
		}
	}
	if built[0] != built[1] || built[1] != built[2] {
		t.Errorf("rows built for 50, 500 and 1500 tasks = %v, want the same count", built)
	}
}

func TestTheSearchTableBuildsOnlyTheRowsInView(t *testing.T) {
	f := subtaskSearchFixture(t)
	rows := manyTaskRows(500)
	group := make([]desktop.TaskSearchRow, len(rows))
	for i, r := range rows {
		group[i] = desktop.TaskSearchRow{TaskRow: r}
	}
	f.search[desktop.TaskSearchQuery{Page: 1}] = desktop.TaskSearch{
		Page: 1, PageSize: 500, Total: 500, Pages: 1,
		Groups: []desktop.TaskSearchGroup{{Name: "Sun 1 Nov UTC", Count: 500, Tasks: group}},
	}
	app, _ := searchApp(t, f)
	tt := sized(t, app, windowWidth, windowHeight, false)
	if got := builtRows(tt); got < 5 || got > 40 {
		t.Errorf("500 results build %d rows, want only those in view", got)
	}
	mustNotText(t, tt, "Row 499")
}

func searchGroupOf(name string, from, n int) desktop.TaskSearchGroup {
	g := desktop.TaskSearchGroup{Name: name, Count: n}
	for _, r := range manyTaskRows(from + n)[from:] {
		g.Tasks = append(g.Tasks, desktop.TaskSearchRow{TaskRow: r})
	}
	return g
}

func twoGroupSearch(t *testing.T, n int) *fixture {
	t.Helper()
	f := subtaskSearchFixture(t)
	f.search[desktop.TaskSearchQuery{Page: 1}] = desktop.TaskSearch{
		Page: 1, PageSize: 100, Total: 2 * n, Pages: 1,
		Groups: []desktop.TaskSearchGroup{searchGroupOf("Sun 1 Nov UTC", 0, n), searchGroupOf("Sat 31 Oct UTC", n, n)},
	}
	return f
}

func TestAGroupRowStaysAtTheTopWhileItsRowsScroll(t *testing.T) {
	for _, dark := range []bool{false, true} {
		app, _ := searchApp(t, twoGroupSearch(t, 40))
		tt := sized(t, app, windowWidth, windowHeight, dark)
		top, ok := tt.Find("group Sun 1 Nov UTC")
		if !ok {
			t.Fatalf("dark=%v: no group row", dark)
		}
		tt.Scroll(500, 500, 0, 500)
		tt.Frame()
		head, ok := tt.Find("group Sun 1 Nov UTC")
		if !ok {
			t.Fatalf("dark=%v: the group row scrolled away with its rows", dark)
		}
		if head.Y > top.Y+1 {
			t.Errorf("dark=%v: the group row moved from y=%.0f to y=%.0f", dark, top.Y, head.Y)
		}
		if _, ok := tt.Find("task t1000"); ok {
			t.Errorf("dark=%v: the first row is still in view: the table did not scroll", dark)
		}
	}
}

func TestTheNextGroupRowPushesTheStuckOneAway(t *testing.T) {
	app, _ := searchApp(t, twoGroupSearch(t, 20))
	tt := sized(t, app, windowWidth, windowHeight, false)
	tt.Scroll(500, 500, 0, 900)
	tt.Frame()
	if _, ok := tt.Find("group Sat 31 Oct UTC"); !ok {
		t.Errorf("past the first group its successor is not at the top, in %q", tt.Texts())
	}
	if _, ok := tt.Find("group Sun 1 Nov UTC"); ok {
		t.Errorf("the first group row is still pinned past its last row")
	}
}
