package desktop_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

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
		tt := tasksSized(t, newApp(t, f), windowWidth, windowHeight, false)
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
	f.search[desktop.TaskSearchQuery{Status: "open", Page: 1}] = desktop.TaskSearch{
		Page: 1, PageSize: 500, Total: 500, Pages: 1,
		Groups: []desktop.TaskSearchGroup{{Name: "Sun 1 Nov UTC", Count: 500, Tasks: group}},
	}
	app, _ := searchApp(t, f)
	tt := tasksSized(t, app, windowWidth, windowHeight, false)
	if got := builtRows(tt); got < 8 || got > 40 {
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
	f.search[desktop.TaskSearchQuery{Status: "open", Page: 1}] = desktop.TaskSearch{
		Page: 1, PageSize: 100, Total: 2 * n, Pages: 1,
		Groups: []desktop.TaskSearchGroup{searchGroupOf("Sun 1 Nov UTC", 0, n), searchGroupOf("Sat 31 Oct UTC", n, n)},
	}
	return f
}

func TestAGroupRowStaysAtTheTopWhileItsRowsScroll(t *testing.T) {
	for _, dark := range []bool{false, true} {
		app, _ := searchApp(t, twoGroupSearch(t, 40))
		tt := tasksSized(t, app, windowWidth, windowHeight, dark)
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
	tt := tasksSized(t, app, windowWidth, windowHeight, false)
	tt.Scroll(500, 500, 0, 900)
	tt.Frame()
	if _, ok := tt.Find("group Sat 31 Oct UTC"); !ok {
		t.Errorf("past the first group its successor is not at the top, in %q", tt.Texts())
	}
	if _, ok := tt.Find("group Sun 1 Nov UTC"); ok {
		t.Errorf("the first group row is still pinned past its last row")
	}
}

func TestTheTitleColumnKeepsItsRoomAtEverySize(t *testing.T) {
	for _, sz := range [][2]int{{windowWidth, windowHeight}, {windowWidth, desktop.MinWindowHeight}, {1440, 900}} {
		tt := tasksSized(t, newApp(t, taskFixture(t)), sz[0], sz[1], false)
		title, ok := tt.Find("task t1")
		if !ok {
			t.Fatalf("%v: no task t1", sz)
		}
		if title.W < 180 {
			t.Errorf("%v: the title is %.0f wide, want at least 180", sz, title.W)
		}
	}
}

func TestActivityGivesWayToTheTitleInANarrowTable(t *testing.T) {
	narrow := tasksSized(t, newApp(t, taskFixture(t)), windowWidth, windowHeight, false)
	mustNotText(t, narrow, "Activity")
	wide := tasksSized(t, newApp(t, taskFixture(t)), 1440, 900, false)
	mustText(t, wide, "Activity")
}

func TestACutTitleNamesItselfOnHover(t *testing.T) {
	const long = "Flaky test in the nightly pipeline on the arm64 macOS runner after the dependency bump"
	tt := tasksSized(t, newApp(t, taskFixture(t)), windowWidth, windowHeight, false)
	count := func() (n int) {
		for _, x := range tt.Texts() {
			if x == long {
				n++
			}
		}
		return n
	}
	before := count()
	if before == 0 {
		t.Fatalf("no row draws %q in %q", long, tt.Texts())
	}
	row, ok := tt.Find("task t2")
	if !ok {
		t.Fatal("no task t2")
	}
	tt.Move(row.X+20, row.Y+row.H/2)
	tt.Advance(time.Second)
	tt.Frame()
	if got := count(); got != before+1 {
		t.Errorf("resting on a cut title shows %d copies of it, want %d with its tooltip", got, before+1)
	}
}

func TestTheFinishedHeadIsNotCut(t *testing.T) {
	for _, projects := range []int{1, 2} {
		f := twoGroupSearch(t, 4)
		st := f.status[fleetID]
		st.Projects = projects
		f.status[fleetID] = st
		app, _ := searchApp(t, f)
		tt := tasksSized(t, app, 1250, windowHeight, false)
		head, ok := tt.Find("Finished")
		if !ok {
			t.Fatalf("%d projects: no Finished column head", projects)
		}
		if head.W < 54 {
			t.Errorf("%d projects: the Finished head is %.0f wide, want its whole word (54 or more)", projects, head.W)
		}
	}
}

func TestActivityAppearsWhenTheTableHoldsItAndTheTitle(t *testing.T) {
	for _, projects := range []int{1, 2} {
		f := taskFixture(t)
		st := f.status[fleetID]
		st.Projects = projects
		f.status[fleetID] = st
		tt := tasksSized(t, newApp(t, f), windowWidth, windowHeight, false)
		least := float32(56 + 68 + 260 + 104 + 132)
		if projects > 1 {
			least += 96
		}
		var shown, left int
		for w := 860; w <= 1700; w += 3 {
			tt.SetSize(w, windowHeight)
			for range 4 {
				tt.Frame()
			}
			state, ok1 := tt.Find("State")
			title, ok2 := tt.Find("Title")
			delivered, ok3 := tt.Find("Delivered")
			if !ok1 || !ok2 || !ok3 {
				continue
			}
			span := delivered.X - state.X + 104
			if activity, has := tt.Find("Activity"); has {
				shown++
				next := activity.X
				if project, ok := tt.Find("Project"); ok && projects > 1 {
					next = project.X
				}
				if got := next - title.X; got < 259 {
					t.Fatalf("%d projects, width %d: Activity leaves the title %.0f, want at least 260", projects, w, got)
				}
				if got := delivered.X - activity.X; got < 79 {
					t.Fatalf("%d projects, width %d: the Activity column is %.0f wide, want at least 80", projects, w, got)
				}
			} else {
				left++
				if span >= least+16 {
					t.Fatalf("%d projects, width %d: Activity is left out of a table %.0f wide, which holds it with the title (%.0f)", projects, w, span, least)
				}
			}
		}
		if shown == 0 || left == 0 {
			t.Errorf("%d projects: Activity was shown at %d widths and left out at %d, want both", projects, shown, left)
		}
	}
}

func TestAResizedTitleKeepsActivityOutUntilItIsWideEnough(t *testing.T) {
	has := func(titleW float32, width int) bool {
		app := newApp(t, taskFixture(t))
		view := tasksSized(t, app, width, windowHeight, false)
		desktop.SetTaskColumnWidth(app, "title", titleW)
		for range 4 {
			view.Frame()
		}
		_, ok := view.Find("Activity")
		return ok
	}
	for _, c := range []struct {
		title float32
		width int
		want  bool
	}{
		{200, 1700, false},
		{259, 1700, false},
		{300, 1700, true},
		{300, desktop.MinWindowWidth, true},
		{400, 1260, false},
		{400, 1440, true},
		{400, 1700, true},
	} {
		if got := has(c.title, c.width); got != c.want {
			t.Errorf("title dragged to %.0f px in a %d px window: Activity shown %v, want %v", c.title, c.width, got, c.want)
		}
	}
}

func TestThePagerIsReachableAtEverySize(t *testing.T) {
	for _, sz := range [][2]int{{windowWidth, windowHeight}, {desktop.MinWindowWidth, desktop.MinWindowHeight}, {windowWidth, desktop.MinWindowHeight}} {
		f := twoGroupSearch(t, 40)
		q := desktop.TaskSearchQuery{Status: "open", Page: 1}
		ts := f.search[q]
		ts.Pages, ts.Total = 2, 160
		f.search[q] = ts
		app, _ := searchApp(t, f)
		tt := tasksSized(t, app, sz[0], sz[1], false)
		for range 6 {
			tt.Scroll(float32(sz[0])/2, 120, 0, 600)
			tt.Frame()
		}
		next, ok := tt.Find("Next")
		if !ok || next.W == 0 || next.H == 0 || next.Y < 0 || next.Y+next.H > float32(sz[1]) {
			t.Errorf("%v: Next is at %v (found %v), want it inside the window", sz, next, ok)
		}
		if page, ok := tt.Find("Page 1 of 2"); !ok || page.W == 0 {
			t.Errorf("%v: no visible page count, at %v", sz, page)
		}
	}
}

func TestTheFleetTableHeightIsTheWindowLessSixRows(t *testing.T) {
	for _, h := range []int{desktop.MinWindowHeight, windowHeight} {
		f := taskFixture(t)
		ts := f.tasks[fleetID]
		ts.Groups = []desktop.TaskGroup{{Name: "Active", Count: 1500, Tasks: manyTaskRows(1500)}}
		f.tasks[fleetID] = ts
		tt := tasksSized(t, newApp(t, f), windowWidth, h, false)
		want := (h - 6*int(taskRowHeight)) / int(taskRowHeight)
		if got := builtRows(tt); got < want-1 || got > want+2 {
			t.Errorf("at %d high the table builds %d rows, want about %d (the window less six rows)", h, got, want)
		}
	}
}

func TestTheFleetTableStartsAtTheTopAgainOnAnotherFleet(t *testing.T) {
	f := taskFixture(t)
	ts := f.tasks[fleetID]
	ts.Groups = []desktop.TaskGroup{{Name: "Active", Count: 500, Tasks: manyTaskRows(500)}}
	f.tasks[fleetID] = ts
	app := newApp(t, f)
	tt := tasksSized(t, app, windowWidth, windowHeight, false)
	row, _ := tt.Find("task t1000")
	tt.Scroll(row.X+20, row.Y+row.H/2, 0, 2000)
	tt.Frame()
	mustNotText(t, tt, "Row 0")
	app.SelectFleet(secondID)
	app.SelectFleet(fleetID)
	app.Show(desktop.TasksScreen)
	tt.Frame()
	tt.Frame()
	mustText(t, tt, "Row 0")
}

func TestTheSearchTableStartsAtTheTopAgainOnEnteringTheTasksPage(t *testing.T) {
	app, _ := searchApp(t, twoGroupSearch(t, 40))
	tt := tasksSized(t, app, windowWidth, windowHeight, false)
	row, ok := tt.Find("task t1000")
	if !ok {
		t.Fatal("no first row")
	}
	tt.Scroll(row.X+20, row.Y+row.H/2, 0, 500)
	tt.Frame()
	if _, ok := tt.Find("task t1000"); ok {
		t.Fatal("the table did not scroll")
	}
	app.Show(desktop.TasksScreen)
	tt.Frame()
	if _, ok := tt.Find("task t1000"); !ok {
		t.Errorf("entering the Tasks page again leaves the table scrolled, in %q", tt.Texts())
	}
}

func TestAFleetGroupRowStaysAtTheTopWhileItsRowsScroll(t *testing.T) {
	f := taskFixture(t)
	ts := f.tasks[fleetID]
	ts.Groups = []desktop.TaskGroup{
		{Name: "Active", Count: 60, Tasks: manyTaskRows(60)},
		{Name: "Done", Count: 60, Tasks: manyTaskRows(120)[60:]},
	}
	f.tasks[fleetID] = ts
	tt := tasksSized(t, newApp(t, f), windowWidth, windowHeight, false)
	top, ok := tt.Find("group Active")
	if !ok {
		t.Fatal("no group row")
	}
	row, _ := tt.Find("task t1000")
	tt.Scroll(row.X+20, row.Y+row.H/2, 0, 500)
	tt.Frame()
	head, ok := tt.Find("group Active")
	if !ok || head.Y > top.Y+1 {
		t.Errorf("the group row left y=%.0f for %v with its rows", top.Y, head)
	}
	if _, ok := tt.Find("task t1000"); ok {
		t.Error("the first row is still in view: the table did not scroll")
	}
}

func TestARowThatIsItsOwnParentLinksUnderItself(t *testing.T) {
	f := taskFixture(t)
	ts := f.tasks[fleetID]
	ts.Groups[0].Tasks[2].Parent = "t3"
	f.tasks[fleetID] = ts
	tt := tasksSized(t, newApp(t, f), windowWidth, windowHeight, false)
	mustText(t, tt, "under t3")
}
