package desktop_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	decisionTitle = "Keep the old cookie name?"
	reportTitle   = "Cookie fixed"
)

var sections = []desktop.Screen{desktop.TasksScreen, desktop.SkillsScreen, desktop.AlertsScreen, desktop.HistoryScreen, desktop.PhoneScreen}

func reportAged(ref string, ago time.Duration) desktop.Need {
	return desktop.Need{
		Kind: "report", Ref: ref, Title: "Report " + ref, Word: "REPORT", Tone: "neutral", Task: "t1", Report: ref,
		Status: "done", CreatedAt: sceneNow.Add(-ago).Format(time.RFC3339), Excerpt: "Body of " + ref,
	}
}

func withItems(t *testing.T, items ...desktop.Need) *fixture {
	t.Helper()
	return needsWith(t, func(st *desktop.Status) { st.Needs.Items = items })
}

func refreshWith(app *desktop.App, tt *ui.Tester, f *fixture, change func(*desktop.Status)) {
	f.mu.Lock()
	st := f.status[fleetID]
	change(&st)
	st.Needs.Waiting = len(st.Needs.Items)
	f.status[fleetID] = st
	f.mu.Unlock()
	app.Refresh()
	tt.Frame()
}

func without(ref string) func(*desktop.Status) {
	return func(st *desktop.Status) {
		st.Needs.Items = slices.DeleteFunc(slices.Clone(st.Needs.Items), func(n desktop.Need) bool { return n.Ref == ref })
	}
}

func TestATicketReadsItsAgeInTheBoardsUnits(t *testing.T) {
	f := withItems(t,
		reportAged("r0", time.Minute),
		reportAged("r1", 30*time.Second),
		reportAged("r2", 59*time.Minute),
		reportAged("r3", time.Hour),
		reportAged("r4", 23*time.Hour+59*time.Minute),
		reportAged("r5", 24*time.Hour),
		reportAged("r6", 50*time.Hour),
	)
	tt := sized(t, newApp(t, f), 1800, 900, false)
	tt.Frame()
	for _, age := range []string{"<1m", "1m", "59m", "1h", "23h", "1d", "2d"} {
		if n := countExact(tt, age); n != 1 {
			t.Errorf("age %q is shown %d times, want once in %q", age, n, tt.Texts())
		}
	}
}

func TestTheRailAndTheStripCountWhatClearedToday(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, tc := range []struct {
			name  string
			items bool
			n     int
			want  string
		}{
			{"with tickets", true, 3, "Cleared 3 today"},
			{"all clear", false, 5, "Cleared 5 today"},
			{"none cleared", true, 0, ""},
		} {
			t.Run(fmt.Sprintf("%s-%v", tc.name, dark), func(t *testing.T) {
				f := needsWith(t, func(st *desktop.Status) {
					if !tc.items {
						st.Needs = desktop.Needs{Cleared: "2026-11-01T04:40:00Z"}
					}
					st.Needs.ClearedToday = tc.n
				})
				app := newApp(t, f)
				tt := sized(t, app, windowWidth, windowHeight, dark)
				tt.Frame()
				check := func(where string) {
					shown := 0
					for _, s := range tt.Texts() {
						if len(s) >= 7 && s[:7] == "Cleared" {
							shown++
							if s != tc.want {
								t.Errorf("%s: shows %q, want %q", where, s, tc.want)
							}
						}
					}
					if (tc.want != "") != (shown > 0) {
						t.Errorf("%s: %d cleared counts for %q in %q", where, shown, tc.want, tt.Texts())
					}
				}
				check("rail")
				app.Show(desktop.TasksScreen)
				tt.Frame()
				check("strip")
			})
		}
	}
}

func TestTheBoardShowsTheRailAndEverySectionShowsTheStrip(t *testing.T) {
	for _, dark := range []bool{false, true} {
		app := newApp(t, goldenFixture(t))
		tt := sized(t, app, windowWidth, windowHeight, dark)
		tt.Frame()
		mustText(t, tt, "Enter")
		for _, s := range sections {
			app.Show(s)
			tt.Frame()
			if !hasTextNode(tt, "Waiting") {
				t.Errorf("screen %v: no strip in %q", s, tt.Texts())
			}
			for _, ref := range []string{"a2", "d1", "r1", "r2"} {
				if !hasTextNode(tt, ref) {
					t.Errorf("screen %v: no chip for %s", s, ref)
				}
			}
			mustNotText(t, tt, "Enter")
		}
	}
}

func TestAViewerOpenOverTheBoardShowsTheStrip(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	app.OpenRef("t1")
	tt.Frame()
	if !hasTextNode(tt, "Waiting") {
		t.Fatalf("a task page over the Board shows %q, want the strip", tt.Texts())
	}
}

func TestAStripChipOpensItsNeedOnTheBoard(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	app.Show(desktop.TasksScreen)
	tt.Frame()
	click(t, tt, "d1")
	tt.Frame()
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("the chip left the window on %v", app.Screen)
	}
	mustText(t, tt, "Send answer")
	mustNotText(t, tt, "View a2")
}

func TestAStripThatCannotHoldEveryChipCountsTheRest(t *testing.T) {
	items := make([]desktop.Need, 0, 12)
	for i := range 12 {
		items = append(items, reportAged(fmt.Sprintf("r%d", i+1), time.Duration(i+1)*time.Hour))
	}
	app := newApp(t, withItems(t, items...))
	tt := sized(t, app, windowWidth, windowHeight, false)
	app.Show(desktop.TasksScreen)
	tt.Frame()
	shown := 0
	for i := range 12 {
		if hasTextNode(tt, fmt.Sprintf("r%d", i+1)) {
			shown++
		}
	}
	if shown == 0 || shown == 12 {
		t.Fatalf("%d of 12 chips fit; want some but not all", shown)
	}
	if want := fmt.Sprintf("+%d", 12-shown); !hasTextNode(tt, want) {
		t.Errorf("no %q for the hidden chips in %q", want, tt.Texts())
	}
}

func TestAShortWindowKeepsTheStripWhereTheRailWouldEatTheBoard(t *testing.T) {
	for _, tc := range []struct {
		height int
		rail   bool
	}{{599, false}, {600, true}} {
		app := newApp(t, goldenFixture(t))
		tt := sized(t, app, windowWidth, tc.height, false)
		tt.Frame()
		if got := hasTextNode(tt, "Enter"); got != tc.rail {
			t.Errorf("at %d high: rail %v, want %v in %q", tc.height, got, tc.rail, tt.Texts())
		}
		if !tc.rail && !hasTextNode(tt, "Waiting") {
			t.Errorf("at %d high: no strip in %q", tc.height, tt.Texts())
		}
	}
}

func TestJAndKMoveTheFocusAndOpenTheTicketTheyLandOn(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	mustText(t, tt, "View a2")
	press := func(k ui.Key, want string) {
		t.Helper()
		tt.Key(0, k)
		tt.Frame()
		mustText(t, tt, want)
	}
	press(ui.KeyJ, "Send answer")
	mustNotText(t, tt, "View a2")
	press(ui.KeyJ, "Mark read")
	mustNotText(t, tt, "Send answer")
	press(ui.KeyK, "Send answer")
	press(ui.KeyK, "View a2")
	press(ui.KeyK, "View a2")
	for range 6 {
		tt.Key(0, ui.KeyJ)
	}
	tt.Frame()
	mustText(t, tt, "Mark read")
	if n := countText(t, tt, "Mark read"); n != 1 {
		t.Errorf("%d Mark read at the last ticket, want one", n)
	}
}

func TestEnterOpensAndClosesTheFocusedTicket(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	mustText(t, tt, "View a2")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	mustNotText(t, tt, "View a2")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	mustText(t, tt, "View a2")
}

func TestAMarksTheFocusedReportReadAndNothingElse(t *testing.T) {
	f := goldenFixture(t)
	tt := newTester(newApp(t, f))
	tt.Key(0, ui.KeyA)
	tt.Frame()
	if n := f.count("ack:r1") + f.count("ack:r2") + f.count("ack:"); n != 0 {
		t.Fatalf("A on a failure acknowledged %d reports", n)
	}
	tt.Key(0, ui.KeyJ)
	tt.Key(0, ui.KeyA)
	tt.Frame()
	if n := f.count("ack:r1") + f.count("ack:r2") + f.count("ack:"); n != 0 {
		t.Fatalf("A on a decision acknowledged %d reports", n)
	}
	tt.Key(0, ui.KeyJ)
	tt.Frame()
	mustText(t, tt, "Mark read")
	tt.Key(0, ui.KeyA)
	tt.Frame()
	if f.count("ack:r1") != 1 || f.count("ack:r2") != 0 {
		t.Fatalf("A sent ack r1 %d times and r2 %d times, want 1 and 0", f.count("ack:r1"), f.count("ack:r2"))
	}
}

func TestDigitsPressTheAnswerOfTheOpenBlockedTicketLikeItsButton(t *testing.T) {
	byClick := blockedScreen(t, true)
	click(t, newTester(newApp(t, byClick)), "1 Yes")
	byKey := blockedScreen(t, true)
	tt := newTester(newApp(t, byKey))
	tt.Key(0, ui.Key1)
	tt.Frame()
	byKey.mu.Lock()
	got := slices.Clone(byKey.keys)
	byKey.mu.Unlock()
	byClick.mu.Lock()
	want := slices.Clone(byClick.keys)
	byClick.mu.Unlock()
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Fatalf("1 sent %q, the 1 Yes button sends %q", got, want)
	}
}

func TestADigitPressesTheAnswerLabelledWithIt(t *testing.T) {
	f := blockedScreen(t, true)
	tt := newTester(newApp(t, f))
	tt.Key(0, ui.Key2)
	tt.Frame()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.keys, []string{"2"}) {
		t.Fatalf("2 sent %q, want the 2 No answer", f.keys)
	}
}

func TestADigitWithNoAnswerPressesNothing(t *testing.T) {
	f := blockedScreen(t, true)
	tt := newTester(newApp(t, f))
	tt.Key(0, ui.Key9)
	tt.Frame()
	if len(f.keys) != 0 {
		t.Fatalf("9 pressed %q", f.keys)
	}
}

func TestDigitsDoNothingOnATicketThatTakesNoAnswer(t *testing.T) {
	f := goldenFixture(t)
	tt := newTester(newApp(t, f))
	tt.Key(0, ui.Key1)
	tt.Frame()
	if len(f.keys) != 0 {
		t.Fatalf("1 on a failure pressed %q", f.keys)
	}
}

func TestTheRailKeysStayOutOfTheComposer(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	for _, k := range []struct {
		key  ui.Key
		text string
	}{{ui.KeyJ, "j"}, {ui.KeyK, "k"}, {ui.KeyA, "a"}, {ui.Key1, "1"}} {
		tt.TypeKey(0, k.key, k.text)
	}
	tt.Frame()
	if app.Draft != "jka1" {
		t.Fatalf("the composer holds %q, want jka1", app.Draft)
	}
	mustText(t, tt, "View a2")
	if f.count("ack:r1") != 0 || len(f.keys) != 0 {
		t.Fatalf("typing in the composer acted on a ticket")
	}
}

func TestClickingATicketFocusesAndOpensIt(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	click(t, tt, reportTitle)
	mustText(t, tt, "Mark read")
	tt.Key(0, ui.KeyK)
	tt.Frame()
	mustText(t, tt, "Send answer")
}

func TestAnAnsweredDecisionsTicketGoesInert(t *testing.T) {
	f := goldenFixture(t)
	f.keepNeeds = true
	tt := newTester(newApp(t, f))
	click(t, tt, decisionTitle)
	click(t, tt, "Yes, keep it")
	click(t, tt, "Send answer")
	tt.Frame()
	mustText(t, tt, "View a2")
	click(t, tt, "Decision d1: "+decisionTitle)
	tt.Frame()
	mustNotText(t, tt, "Send answer")
}

func TestARailThatOverflowsKeepsTheFocusedTicketInViewAndCountsTheRest(t *testing.T) {
	items := make([]desktop.Need, 0, 8)
	for i := range 8 {
		items = append(items, reportAged(fmt.Sprintf("r%d", i+1), time.Duration(i+1)*time.Hour))
	}
	tt := sized(t, newApp(t, withItems(t, items...)), windowWidth, windowHeight, false)
	tt.Frame()
	title := func(i int) string { return fmt.Sprintf("Report r%d", i) }
	if _, ok := tt.Find(title(1)); !ok {
		t.Fatal("the first ticket is not shown")
	}
	if _, ok := tt.Find(title(8)); ok {
		t.Fatal("the eighth ticket fits a 1100 wide window")
	}
	hidden := 0
	for i := 1; i <= 8; i++ {
		if _, ok := tt.Find(title(i)); !ok {
			hidden++
		}
	}
	mustText(t, tt, fmt.Sprintf("%d more waiting", hidden))
	for range 7 {
		tt.Key(0, ui.KeyJ)
	}
	tt.Frame()
	if _, ok := tt.Find(title(8)); !ok {
		t.Fatalf("the focused ticket scrolled out of the rail: %q", tt.Texts())
	}
	if _, ok := tt.Find(title(1)); ok {
		t.Error("the first ticket stayed beside the eighth")
	}
}

func TestTheNarrowNeedsTabHoldsTheRailAndOtherTabsTheStrip(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := sized(t, app, 780, 760, false)
	tt.Frame()
	mustText(t, tt, "View a2")
	if hasTextNode(tt, "Waiting") {
		t.Fatalf("the Needs tab shows the strip: %q", tt.Texts())
	}
	click(t, tt, "Tasks")
	if !hasTextNode(tt, "Waiting") {
		t.Fatalf("the Tasks tab shows %q, want the strip", tt.Texts())
	}
}

func TestATicketThatLeavesSpikesOutBeforeItIsGone(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	next := "Report r1: " + reportTitle
	x0 := ticketX(t, tt, next)
	settle := func() float32 { tt.Frame(); return ticketX(t, tt, next) }
	refreshWith(app, tt, f, without("d1"))
	if x := settle(); x != x0 {
		t.Fatalf("the next ticket moved to %v at once, want it to stay at %v while the cleared one spikes", x, x0)
	}
	tt.Advance(kit.SpikeFor / 2)
	mid := settle()
	if mid >= x0 || mid <= x0-kit.TicketWidth-kit.TicketGap {
		t.Fatalf("half way through the spike the next ticket is at %v, want between %v and %v", mid, x0-kit.TicketWidth-kit.TicketGap, x0)
	}
	tt.Advance(kit.SpikeFor)
	tt.Frame()
	if end := settle(); end != x0-kit.TicketWidth-kit.TicketGap {
		t.Fatalf("after the spike the next ticket is at %v, want %v", end, x0-kit.TicketWidth-kit.TicketGap)
	}
	if hasTextNode(tt, "d1") {
		t.Errorf("the cleared ticket is still on the rail: %q", tt.Texts())
	}
}

func ticketX(t *testing.T, tt *ui.Tester, label string) float32 {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("no %q in %q", label, tt.Texts())
	}
	return r.X
}

func TestAReducedMotionTicketLeavesWithoutAMotion(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	refreshWith(app, tt, f, without("d1"))
	tt.Frame()
	tt.Frame()
	if hasTextNode(tt, "d1") {
		t.Errorf("a reduced-motion ticket still lingers: %q", tt.Texts())
	}
}

func TestATicketClearedWhileAnotherSectionShowedLeavesNoGhost(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	app.Show(desktop.TasksScreen)
	tt.Frame()
	refreshWith(app, tt, f, without("d1"))
	app.Show(desktop.BoardScreen)
	tt.Frame()
	tt.Frame()
	if hasTextNode(tt, "d1") {
		t.Errorf("a ticket cleared out of sight came back as a ghost: %q", tt.Texts())
	}
}

func TestScenesTheRailAndTheStrip(t *testing.T) {
	many := make([]desktop.Need, 0, 9)
	for i := range 9 {
		many = append(many, reportAged(fmt.Sprintf("r%d", i+1), time.Duration(i+1)*40*time.Minute))
	}
	cleared := func(st *desktop.Status) {
		st.Needs = desktop.Needs{Cleared: "2026-11-01T04:40:00Z", Summary: "3 reports read, 1 decision answered", ClearedToday: 4}
	}
	scenes := []struct {
		name          string
		width, height int
		change        func(*desktop.Status)
		play          func(*desktop.App, *ui.Tester)
		want          []string
	}{
		{"rail-cleared-today", windowWidth, windowHeight, func(st *desktop.Status) { st.Needs.ClearedToday = 7 }, nil, []string{"Cleared 7 today", "Enter"}},
		{"rail-overflow", windowWidth, windowHeight, func(st *desktop.Status) { st.Needs.Items = many }, func(_ *desktop.App, tt *ui.Tester) {
			for range 6 {
				tt.Key(0, ui.KeyJ)
			}
			tt.Frame()
		}, []string{"Report r7"}},
		{"rail-all-clear", windowWidth, windowHeight, cleared, nil, []string{"All clear", "Cleared 4 today"}},
		{"strip-tasks", windowWidth, windowHeight, func(st *desktop.Status) { st.Needs.ClearedToday = 2 }, func(app *desktop.App, tt *ui.Tester) {
			app.Show(desktop.TasksScreen)
			tt.Frame()
		}, []string{"Waiting", "Cleared 2 today"}},
		{"strip-overflow", windowWidth, windowHeight, func(st *desktop.Status) { st.Needs.Items = many }, func(app *desktop.App, tt *ui.Tester) {
			app.Show(desktop.SkillsScreen)
			tt.Frame()
		}, []string{"Waiting"}},
		{"strip-all-clear", windowWidth, windowHeight, cleared, func(app *desktop.App, tt *ui.Tester) {
			app.Show(desktop.AlertsScreen)
			tt.Frame()
		}, []string{"All clear", "Cleared 4 today"}},
		{"strip-narrow-tasks", 780, 760, nil, func(_ *desktop.App, tt *ui.Tester) { click(t, tt, "Tasks") }, []string{"Waiting"}},
		{"rail-narrow", 780, 760, nil, nil, []string{"View a2"}},
		{"strip-short", windowWidth, 560, nil, nil, []string{"Waiting"}},
	}
	for _, sc := range scenes {
		for _, dark := range []bool{false, true} {
			mode := map[bool]string{false: "light", true: "dark"}[dark]
			t.Run(sc.name+"-"+mode, func(t *testing.T) {
				change := sc.change
				if change == nil {
					change = func(*desktop.Status) {}
				}
				app := newApp(t, needsWith(t, change))
				tt := sized(t, app, sc.width, sc.height, dark)
				tt.Frame()
				if sc.play != nil {
					sc.play(app, tt)
				}
				mustText(t, tt, sc.want...)
				shotSized(t, tt, "needs-"+sc.name+"-"+mode, sc.width, sc.height)
			})
		}
	}
}

func TestTheRailKeysAreInertBehindTheKeysSheet(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	pressHelp(tt)
	mustText(t, tt, sheetTitle)
	tt.Key(0, ui.KeyJ)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	mustText(t, tt, "View a2")
}

func TestAStripThatHoldsEveryListedChipStillCountsWhatTheBoardLeftOut(t *testing.T) {
	f := needsWith(t, func(st *desktop.Status) {
		st.Needs.Items = []desktop.Need{reportAged("r1", time.Hour), reportAged("r2", 2*time.Hour)}
		st.Needs.More = 5
	})
	app := newApp(t, f)
	tt := sized(t, app, windowWidth, windowHeight, false)
	app.Show(desktop.TasksScreen)
	tt.Frame()
	if !hasTextNode(tt, "r1") || !hasTextNode(tt, "r2") {
		t.Fatalf("both chips should fit: %q", tt.Texts())
	}
	if !hasTextNode(tt, "+5") {
		t.Errorf("no +5 for the needs the Board left out of the list: %q", tt.Texts())
	}
}

func TestAChipClickedOnTheFirstVisitFromAnotherSectionOpensThatNeedNotTheTop(t *testing.T) {
	f := withItems(t, reportAged("r1", time.Hour), reportAged("r2", 2*time.Hour))
	app := newApp(t, f)
	app.Show(desktop.TasksScreen)
	tt := sized(t, app, windowWidth, windowHeight, false)
	tt.Frame()
	click(t, tt, "r2")
	tt.Frame()
	tt.Frame()
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("the chip left the window on %v", app.Screen)
	}
	mustText(t, tt, "Body of r2")
	mustNotText(t, tt, "Body of r1")
}

func TestTicketsClearedOutOfViewLeaveNoGhostWhenTheRailSlidesBack(t *testing.T) {
	items := make([]desktop.Need, 0, 8)
	for i := range 8 {
		items = append(items, reportAged(fmt.Sprintf("r%d", i+1), time.Duration(i+1)*time.Hour))
	}
	f := withItems(t, items...)
	app := newApp(t, f)
	tt := sized(t, app, windowWidth, windowHeight, false)
	tt.Frame()
	for range 7 {
		tt.Key(0, ui.KeyJ)
	}
	tt.Frame()
	if hasTextNode(tt, "Report r2") {
		t.Fatal("the second ticket is still in view beside the eighth")
	}
	refreshWith(app, tt, f, without("r2"))
	tt.Frame()
	for range 7 {
		tt.Key(0, ui.KeyK)
	}
	tt.Frame()
	if hasTextNode(tt, "Report r2") {
		t.Errorf("a ticket cleared out of view came back as a ghost: %q", tt.Texts())
	}
}

func TestTwoTicketsLeavingInTheOtherOrderTheyWereClearedDoNotBreakTheRail(t *testing.T) {
	f := withItems(t, reportAged("r1", time.Hour), reportAged("r2", 2*time.Hour), reportAged("r3", 3*time.Hour))
	app := newApp(t, f)
	tt := sized(t, app, windowWidth, windowHeight, false)
	tt.Frame()
	refreshWith(app, tt, f, without("r2"))
	refreshWith(app, tt, f, without("r1"))
	tt.Advance(3 * kit.SpikeFor)
	tt.Frame()
	tt.Frame()
	if hasTextNode(tt, "Report r1") || hasTextNode(tt, "Report r2") {
		t.Errorf("a cleared ticket is still on the rail: %q", tt.Texts())
	}
	if !hasTextNode(tt, "Report r3") {
		t.Errorf("the live ticket is gone: %q", tt.Texts())
	}
}
