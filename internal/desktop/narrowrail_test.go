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

func TestTheNarrowListHoldsEveryTicketAndKeepsTheFocusedOneInView(t *testing.T) {
	for _, size := range [][2]int{{860, 760}, {880, 600}, {500, 520}} {
		inBothThemes(t, fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T, dark bool) {
			f := withItems(t, manyReports(16)...)
			setStatus(f, func(st *desktop.Status) { st.Needs.More = 3 })
			app := newApp(t, f)
			tt := sized(t, app, size[0], size[1], dark)
			click(t, tt, "Needs")
			readFirstTicket(app, tt)
			label := func(i int) string { return fmt.Sprintf("Report r%d: Report r%d", i, i) }
			for i := 1; i <= 16; i++ {
				if !tt.HasText(label(i)) {
					t.Fatalf("the list has no %q: %q", label(i), tt.Texts())
				}
			}
			mustText(t, tt, "+3 more")
			page, ok := tt.Find("Needs and workers")
			if !ok {
				t.Fatalf("no list in %q", tt.Texts())
			}
			inView := func(i int) bool {
				r, ok := tt.Find(label(i))
				return ok && r.H > 0 && r.Y >= page.Y && r.Y+r.H <= page.Y+page.H+pxRound
			}
			if inView(16) {
				t.Fatal("the last ticket is in view at once, so the window proves nothing")
			}
			for range 15 {
				tt.Key(0, ui.KeyK)
				tt.Frame()
			}
			if !inView(16) {
				t.Fatalf("the focused ticket is out of view: %q", tt.Texts())
			}
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			tt.Frame()
			mustText(t, tt, "Body of r16", "Message the supervisor")
		})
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
	click(t, tt, "Needs")
	click(t, tt, label)
	tt.Frame()
	click(t, tt, "Chat")
	mustText(t, tt, "Ticket 3 of 4")
}

func TestAClickOnTheOpenNarrowTicketShowsItInTheChatAgain(t *testing.T) {
	inBothThemes(t, "880", func(t *testing.T, dark bool) {
		tt := sized(t, newApp(t, goldenFixture(t)), 880, 760, dark)
		label := "Report r1: " + reportTitle
		for range 2 {
			click(t, tt, "Needs")
			mustNotText(t, tt, "Mark read")
			click(t, tt, label)
			tt.Frame()
			mustText(t, tt, "Ticket 3 of 4", "Mark read", "Message the supervisor")
		}
		tt.Key(0, ui.KeyK)
		tt.Frame()
		mustText(t, tt, "Ticket 4 of 4")
	})
}
