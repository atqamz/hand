package desktop_test

import (
	"slices"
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
	tt.Key(0, ui.KeyK)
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
	tt.Key(0, ui.KeyK)
	tt.Frame()
	mustText(t, tt, "Ticket 3 of 3", "Body of r2")
}

func TestTheNarrowNeedsTabPagesToo(t *testing.T) {
	tt := sized(t, newApp(t, goldenFixture(t)), 780, 760, false)
	click(t, tt, "Needs")
	mustText(t, tt, "Ticket 1 of 4")
	click(t, tt, "Next")
	tt.Frame()
	mustText(t, tt, "Ticket 2 of 4")
}

func needOverTaskPage(t *testing.T, dark bool) (*desktop.App, *ui.Tester) {
	t.Helper()
	f := attemptsFixture(t)
	st := f.status[fleetID]
	st.Needs.Items = []desktop.Need{meetNeed("blocked")}
	st.Needs.Waiting = 1
	f.status[fleetID] = st
	app := newApp(t, f)
	tt := sized(t, app, 1440, 900, dark)
	mustText(t, tt, "Ticket 1 of 1", "Waiting on you")
	app.OpenRef("t1")
	tt.Frame()
	return app, tt
}

func TestATaskPageOpenedOverAnOpenNeedHoldsOnlyThePageAndBackBringsTheNeedBack(t *testing.T) {
	for _, dark := range []bool{false, true} {
		_, tt := needOverTaskPage(t, dark)
		mustText(t, tt, "Attempts over time", "a1", "a2", "a3", "Waiting")
		for _, gone := range []string{"Ticket 1 of 1", "Show tasks", "Waiting on you", "Search tasks", "Write docs"} {
			mustNotText(t, tt, gone)
		}
		click(t, tt, "Back")
		tt.Frame()
		mustText(t, tt, "Ticket 1 of 1", "Waiting on you")
		mustNotText(t, tt, "Attempts over time")
	}
}

func TestKOverATaskPageLeavesTheNeedAndThePageAlone(t *testing.T) {
	for _, dark := range []bool{false, true} {
		_, tt := needOverTaskPage(t, dark)
		tt.Key(0, ui.KeyK)
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		mustText(t, tt, "Attempts over time", "Waiting")
		mustNotText(t, tt, "Ticket 1 of 1")
		mustNotText(t, tt, "Waiting on you")
		click(t, tt, "Back")
		tt.Frame()
		mustText(t, tt, "Ticket 1 of 1")
	}
}

func tabTo(tt *ui.Tester, label string) bool {
	for range 80 {
		if tt.Focused(label) && !tt.Focused("Triage") {
			return true
		}
		tt.Key(0, ui.KeyTab)
		tt.Frame()
	}
	return false
}

func TestEnterOnTheDisabledNextAtTheLastTicketDoesNothing(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	if !tabTo(tt, "Next") {
		t.Fatal("Tab never reached Next")
	}
	for range 3 {
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
	}
	mustText(t, tt, "Ticket 4 of 4")
	for range 5 {
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		mustText(t, tt, "Ticket 4 of 4", "Show tasks")
	}
}

func TestEnterOnThePreviousWhoseTicketIsTheFirstDoesNothing(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	click(t, tt, "Next")
	tt.Frame()
	mustText(t, tt, "Ticket 2 of 4")
	if !tabTo(tt, "Previous") {
		t.Fatal("Tab never reached Previous")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	mustText(t, tt, "Ticket 1 of 4")
	for range 5 {
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		mustText(t, tt, "Ticket 1 of 4", "Show tasks")
	}
}

func pagerOff(t *testing.T, tt *ui.Tester, label string) bool {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("no %q button", label)
	}
	return disabledAt(hitsOf(tt), r)
}

func TestThePagerButtonThatHasNowhereToGoIsDisabledAndTheOtherIsNot(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tt := sized(t, newApp(t, goldenFixture(t)), windowWidth, windowHeight, dark)
		mustText(t, tt, "Ticket 1 of 4")
		if !pagerOff(t, tt, "Previous") || pagerOff(t, tt, "Next") {
			t.Fatalf("dark=%v ticket 1: Previous off %v, Next off %v", dark, pagerOff(t, tt, "Previous"), pagerOff(t, tt, "Next"))
		}
		click(t, tt, "Next")
		tt.Frame()
		if pagerOff(t, tt, "Previous") || pagerOff(t, tt, "Next") {
			t.Fatalf("dark=%v ticket 2: a button is off", dark)
		}
		for range 2 {
			click(t, tt, "Next")
			tt.Frame()
		}
		mustText(t, tt, "Ticket 4 of 4")
		if pagerOff(t, tt, "Previous") || !pagerOff(t, tt, "Next") {
			t.Fatalf("dark=%v ticket 4: Previous off %v, Next off %v", dark, pagerOff(t, tt, "Previous"), pagerOff(t, tt, "Next"))
		}
	}
}

func TestTriageButtonsShowKForNextAndJForPrevious(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	tt.Frame()
	texts := tt.Texts()
	pi, ni := slices.Index(texts, "Previous"), slices.Index(texts, "Next")
	if pi < 0 || ni < 0 || texts[pi+2] != "J" || texts[ni+2] != "K" {
		t.Fatalf("buttons do not show Previous J and Next K: %q", texts)
	}
}
