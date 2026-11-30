package desktop_test

import (
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/egoist/mygo/ui"
)

func TestAnOpenNeedFillsTheWorkPaneAndTheTasksWaitBehindShowTasks(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tt := sized(t, newApp(t, goldenFixture(t)), windowWidth, windowHeight, dark)
		mustText(t, tt, "Triage", "Ticket 1 of 4", "Show tasks", "View a2")
		mustNotText(t, tt, "Fix login")
		showTasks(t, tt)
		mustText(t, tt, "Fix login")
		mustNotText(t, tt, "Ticket 1 of 4")
		mustNotText(t, tt, "Show tasks")
	}
}

func TestEnterBringsTheTasksBackAndOpensTheNeedAgain(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	mustText(t, tt, "Fix login")
	mustNotText(t, tt, "Show tasks")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	mustText(t, tt, "Ticket 1 of 4")
	mustNotText(t, tt, "Fix login")
}

func TestNextAndPreviousStepTheNeedInThePaneAndTheRail(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	click(t, tt, "Next")
	tt.Frame()
	mustText(t, tt, "Ticket 2 of 4", "Send answer")
	mustNotText(t, tt, "View a2")
	click(t, tt, "Next")
	tt.Frame()
	mustText(t, tt, "Ticket 3 of 4", "Mark read")
	click(t, tt, "Previous")
	tt.Frame()
	mustText(t, tt, "Ticket 2 of 4", "Send answer")
	tt.Key(0, ui.KeyJ)
	tt.Frame()
	mustText(t, tt, "Ticket 3 of 4")
	click(t, tt, "Previous")
	click(t, tt, "Previous")
	tt.Frame()
	mustText(t, tt, "Ticket 1 of 4", "View a2")
}

func TestThePagerStopsAtBothEnds(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	_ = tt.Click("Previous")
	tt.Frame()
	mustText(t, tt, "Ticket 1 of 4")
	for range 3 {
		click(t, tt, "Next")
		tt.Frame()
	}
	mustText(t, tt, "Ticket 4 of 4")
	_ = tt.Click("Next")
	tt.Frame()
	mustText(t, tt, "Ticket 4 of 4")
}

func TestEnterOnAFocusedPagerButtonPressesItAndDoesNotAlsoToggleTheNeed(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	onButton := func() bool { return tt.Focused("Show tasks") && !tt.Focused("Triage") }
	for i := 0; !onButton() && i < 40; i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !onButton() {
		t.Fatal("Tab never reached the Show tasks button")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	mustText(t, tt, "Fix login")
	mustNotText(t, tt, "Ticket 1 of 4")
}

func TestPagingOntoATicketThatTakesNoBodyKeepsTheFocusThereForTheNextKey(t *testing.T) {
	inert := desktop.Need{Kind: "worker", Ref: "a9", Title: "Worker a9", Word: "WORKER", Tone: "fail"}
	tt := newTester(newApp(t, withItems(t, reportAged("r1", time.Hour), inert, reportAged("r2", 2*time.Hour))))
	mustText(t, tt, "Ticket 1 of 3", "Body of r1")
	click(t, tt, "Next")
	tt.Frame()
	mustNotText(t, tt, "Body of r1")
	mustNotText(t, tt, "Triage")
	tt.Key(0, ui.KeyJ)
	tt.Frame()
	mustText(t, tt, "Ticket 3 of 3", "Body of r2")
}

func TestTheNarrowNeedsTabPagesToo(t *testing.T) {
	tt := sized(t, newApp(t, goldenFixture(t)), 780, 760, false)
	mustText(t, tt, "Ticket 1 of 4")
	click(t, tt, "Next")
	tt.Frame()
	mustText(t, tt, "Ticket 2 of 4")
}

func TestATaskPageOpenedFromAnOpenNeedShowsItsTimelineAndTheTasksBesideIt(t *testing.T) {
	for _, dark := range []bool{false, true} {
		f := attemptsFixture(t)
		st := f.status[fleetID]
		st.Needs.Items = []desktop.Need{meetNeed("blocked")}
		st.Needs.Waiting = 1
		f.status[fleetID] = st
		tt := sized(t, newApp(t, f), 1440, 900, dark)
		mustText(t, tt, "Ticket 1 of 1")
		mustNotText(t, tt, "Fix login")
		showTasks(t, tt)
		click(t, tt, "Fix login")
		mustText(t, tt, "Attempts over time", "a1", "a2", "a3", "Fix login")
		mustNotText(t, tt, "Ticket 1 of 1")
		mustNotText(t, tt, "Show tasks")
	}
}
