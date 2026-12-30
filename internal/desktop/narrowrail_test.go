package desktop_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

func manyReports(n int) []desktop.Need {
	items := make([]desktop.Need, 0, n)
	for i := range n {
		items = append(items, reportAged(fmt.Sprintf("r%d", i+1), time.Duration(i+1)*time.Hour))
	}
	return items
}

func TestNeedsTakeTheNarrowWindowAndTheRightColumnOfAWideOne(t *testing.T) {
	inBothThemes(t, "880 and 900", func(t *testing.T, dark bool) {
		tt := sized(t, newApp(t, goldenFixture(t)), 880, 760, dark)
		click(t, tt, "Needs")
		tt.Frame()
		labels := []string{"Decision d1: " + decisionTitle, "Report r1: " + reportTitle}
		first, ok := tt.Find(labels[0])
		if !ok {
			t.Fatalf("no ticket %q in %q", labels[0], tt.Texts())
		}
		second, ok := tt.Find(labels[1])
		if !ok {
			t.Fatalf("no ticket %q in %q", labels[1], tt.Texts())
		}
		if second.Y <= first.Y || second.X != first.X {
			t.Fatalf("the tickets sit at %v and %v, want one under the other", first, second)
		}
		if first.W < 600 {
			t.Errorf("a ticket is %v px wide, want a row across the window", first.W)
		}
		if first.H < kit.ListRow-pxRound || second.H < kit.ListRow-pxRound || kit.ListRow < 40 {
			t.Errorf("a ticket is %v and %v px high, want at least %v and never under 40", first.H, second.H, kit.ListRow)
		}
		wide := sized(t, newApp(t, goldenFixture(t)), 900, 760, dark)
		wide.Frame()
		a, _ := wide.Find(labels[0])
		b, _ := wide.Find(labels[1])
		if b.Y <= a.Y || a.X < 900-kit.ListWidth || a.X+a.W > 900 {
			t.Errorf("at 900 the tickets sit at %v and %v, want them one under the other in the right column", a, b)
		}
	})
}

func TestANarrowTicketClickOpensItAndJKMoveTheOpenOne(t *testing.T) {
	tt := sized(t, newApp(t, goldenFixture(t)), 880, 760, false)
	click(t, tt, "Needs")
	click(t, tt, "Decision d1: "+decisionTitle)
	mustText(t, tt, "Ticket 2 of 4", "Send answer")
	tt.Key(0, ui.KeyK)
	tt.Frame()
	mustText(t, tt, "Ticket 3 of 4", "Mark read")
	tt.Key(0, ui.KeyJ)
	tt.Key(0, ui.KeyJ)
	tt.Frame()
	mustText(t, tt, "Ticket 1 of 4")
	click(t, tt, "Next")
	mustText(t, tt, "Ticket 2 of 4")
	click(t, tt, "Close")
	tt.Frame()
	mustNotText(t, tt, "Ticket 2 of 4")
}

func TestANarrowRailKeepsTheFocusedTicketInViewAndCountsTheRest(t *testing.T) {
	f := withItems(t, manyReports(9)...)
	app := newApp(t, f)
	tt := sized(t, app, 880, 760, false)
	click(t, tt, "Needs")
	readFirstTicket(app, tt)
	shown := func() (n int) {
		for i := 1; i <= 9; i++ {
			if _, ok := tt.Find(fmt.Sprintf("Report r%d: Report r%d", i, i)); ok {
				n++
			}
		}
		return n
	}
	if got := shown(); got != 4 {
		t.Fatalf("a 760 high window lists %d tickets, want 4", got)
	}
	mustText(t, tt, "+5 more")
	for range 6 {
		tt.Key(0, ui.KeyK)
	}
	tt.Frame()
	if _, ok := tt.Find("Report r7: Report r7"); !ok {
		t.Fatalf("the focused ticket left the list: %q", tt.Texts())
	}
	if _, ok := tt.Find("Report r1: Report r1"); ok {
		t.Error("the first ticket stayed beside the seventh")
	}
	mustText(t, tt, "+5 more")
	refreshWith(app, tt, f, func(st *desktop.Status) { st.Needs.More = 3 })
	mustText(t, tt, "+8 more")
	tt.SetSize(880, 620)
	tt.Frame()
	if got := shown(); got != 2 {
		t.Fatalf("a 620 high window lists %d tickets, want 2", got)
	}
}

func TestANarrowTicketThatClearsLeavesAtOnce(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := sized(t, app, 880, 760, false)
	click(t, tt, "Needs")
	tt.Frame()
	mustText(t, tt, "Decision d1: "+decisionTitle)
	refreshWith(app, tt, f, withoutRef("d1"))
	tt.Frame()
	if _, ok := tt.Find("Decision d1: " + decisionTitle); ok {
		t.Errorf("a cleared ticket lingers as a ghost in the narrow list: %q", tt.Texts())
	}
	tt.SetSize(1100, 760)
	tt.Frame()
	if hasTextNode(tt, "d1") {
		t.Errorf("the cleared ticket came back after the window widened: %q", tt.Texts())
	}
}

func TestANarrowTicketIsATabStopThatEnterOpens(t *testing.T) {
	tt := sized(t, newApp(t, goldenFixture(t)), 880, 760, false)
	click(t, tt, "Needs")
	tt.Frame()
	label := "Decision d1: " + decisionTitle
	onRow := func() bool { return tt.Focused(label) && !tt.Focused("Waiting on you") }
	for range 30 {
		if onRow() {
			break
		}
		tt.Key(0, ui.KeyTab)
	}
	if !onRow() {
		t.Fatalf("Tab never reached the ticket %q", label)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	mustText(t, tt, "Ticket 2 of 4", "Send answer")
}

func TestTheNarrowListHoldsOneToFourRowsByHeight(t *testing.T) {
	for _, tc := range []struct{ height, rows int }{{600, 1}, {619, 1}, {620, 2}, {679, 2}, {680, 3}, {739, 3}, {740, 4}, {900, 4}} {
		inBothThemes(t, fmt.Sprint(tc.height), func(t *testing.T, dark bool) {
			tt := sized(t, newApp(t, withItems(t, manyReports(9)...)), 880, tc.height, dark)
			click(t, tt, "Needs")
			tt.Frame()
			got := 0
			for i := 1; i <= 9; i++ {
				if _, ok := tt.Find(fmt.Sprintf("Report r%d: Report r%d", i, i)); ok {
					got++
				}
			}
			if got != tc.rows {
				t.Fatalf("a %d high window lists %d tickets, want %d", tc.height, got, tc.rows)
			}
		})
	}
}

func TestAnAnsweredNarrowTicketStaysInertOnAClick(t *testing.T) {
	f := goldenFixture(t)
	f.keepNeeds = true
	tt := sized(t, newApp(t, f), 880, 760, false)
	click(t, tt, "Needs")
	label := "Decision d1: " + decisionTitle
	click(t, tt, label)
	click(t, tt, "Yes, keep it")
	click(t, tt, "Send answer")
	tt.Frame()
	mustNotText(t, tt, "Send answer")
	click(t, tt, label)
	tt.Frame()
	mustText(t, tt, "Ticket 3 of 4")
}

func TestAClickOnTheOpenNarrowTicketClosesItAndKeepsTheFocusThere(t *testing.T) {
	tt := sized(t, newApp(t, goldenFixture(t)), 880, 760, false)
	click(t, tt, "Needs")
	label := "Report r1: " + reportTitle
	click(t, tt, label)
	mustText(t, tt, "Ticket 3 of 4")
	click(t, tt, label)
	tt.Frame()
	mustNotText(t, tt, "Ticket 3 of 4")
	if tt.HasText("Triage") || tt.HasText("Mark read") {
		t.Fatalf("a second click left the ticket open: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyK)
	tt.Frame()
	mustText(t, tt, "Ticket 4 of 4")
}
