package desktop_test

import (
	"fmt"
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

func TestPagingSkipsATicketThatTakesNoBodyAndKeepsTheTriageOpen(t *testing.T) {
	inert := desktop.Need{Kind: "worker", Ref: "a9", Title: "Worker a9", Word: "WORKER", Tone: "fail"}
	tt := newTester(newApp(t, withItems(t, reportAged("r1", time.Hour), inert, reportAged("r2", 2*time.Hour))))
	mustText(t, tt, "Ticket 1 of 3", "Body of r1")
	click(t, tt, "Next")
	tt.Frame()
	mustText(t, tt, "Ticket 3 of 3", "Body of r2")
	tt.Key(0, ui.KeyJ)
	tt.Frame()
	mustText(t, tt, "Ticket 1 of 3", "Body of r1")
}

var supervisorKinds = []struct {
	need     desktop.Need
	label    string
	controls []string
}{
	{desktop.Need{Kind: "nosup", Title: "Work is waiting for a supervisor", Word: "NO SUPERVISOR", Tone: "wait"},
		"Work is waiting for a supervisor", []string{"New session"}},
	{desktop.Need{Kind: "stalled", Ref: "s1", Title: "Supervisor idle 1h with 2 active tasks and no running attempt", Word: "STALLED", Tone: "wait"},
		"Supervisor idle 1h with 2 active tasks and no running attempt", []string{"Message the supervisor", "Interrupt"}},
	{desktop.Need{Kind: "limited", Ref: "s1", Word: "LIMITED", Tone: "wait"},
		"Limited · s1", []string{"The supervisor hit its usage limit.", "claude sonnet", "Switch model"}},
	{desktop.Need{Kind: "artifacts", Title: "reports/ and shots/ hold 2.1 GB, over the 1 GB limit", Word: "OLD FILES", Tone: "neutral"},
		"reports/ and shots/ hold 2.1 GB, over the 1 GB limit", []string{"hand gc --older-than 30d"}},
}

func TestEverySupervisorKindOpensATriageWithItsActions(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, tc := range supervisorKinds {
			t.Run(tc.need.Kind, func(t *testing.T) {
				tt := sized(t, newApp(t, withItems(t, reportAged("r1", time.Hour), tc.need)), windowWidth, windowHeight, dark)
				mustText(t, tt, "Ticket 1 of 2", "Body of r1")
				click(t, tt, tc.label)
				tt.Frame()
				mustText(t, tt, append([]string{"Ticket 2 of 2"}, tc.controls...)...)
				mustNotText(t, tt, "Body of r1")
			})
		}
	}
}

func TestKWalksOneTicketPerPressOverEverySupervisorKind(t *testing.T) {
	items := []desktop.Need{reportAged("r1", time.Hour)}
	for _, tc := range supervisorKinds {
		items = append(items, tc.need)
	}
	tt := newTester(newApp(t, withItems(t, items...)))
	for i := 1; i < len(items); i++ {
		tt.Key(0, ui.KeyK)
		tt.Frame()
		mustText(t, tt, fmt.Sprintf("Ticket %d of %d", i+1, len(items)))
	}
	tt.Key(0, ui.KeyK)
	tt.Frame()
	mustText(t, tt, fmt.Sprintf("Ticket %d of %d", len(items), len(items)))
	for i := len(items) - 1; i > 0; i-- {
		tt.Key(0, ui.KeyJ)
		tt.Frame()
		mustText(t, tt, fmt.Sprintf("Ticket %d of %d", i, len(items)))
	}
}

func TestAStalledTicketInterruptsAndFocusesTheComposer(t *testing.T) {
	f := withItems(t, supervisorKinds[1].need)
	tt := newTester(newApp(t, f))
	click(t, tt, "Interrupt")
	if f.count("control:interrupt") != 1 {
		t.Fatalf("interrupt ran %d times", f.count("control:interrupt"))
	}
	click(t, tt, "Message the supervisor")
	tt.Frame()
	tt.Type("hello")
	tt.Key(ui.Ctrl, ui.KeyEnter)
	tt.Frame()
	if f.count("send:"+fleetID) != 1 {
		t.Fatalf("the composer sent %d messages, want one", f.count("send:"+fleetID))
	}
}

func TestASupervisorLimitTicketOpensTheModelMenu(t *testing.T) {
	tt := newTester(newApp(t, withItems(t, supervisorKinds[2].need)))
	click(t, tt, "Switch model")
	tt.Frame()
	mustText(t, tt, "Running now")
}

func TestANoSupervisorTicketWithoutAnySupervisorOffersEachHarness(t *testing.T) {
	f := needsWith(t, func(st *desktop.Status) {
		st.Supervisor = nil
		st.Needs.Items = []desktop.Need{supervisorKinds[0].need}
	})
	f.models[fleetID] = fullModels()
	tt := newTester(newApp(t, f))
	mustText(t, tt, "No supervisor has run in this fleet. Start one:", "Start claude")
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
