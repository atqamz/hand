package desktop_test

import (
	"fmt"
	"math"
	"slices"
	"strings"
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

func withoutRef(ref string) func(*desktop.Status) {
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
		n := 0
		for _, text := range tt.Texts() {
			if parts := strings.Split(text, " · "); strings.HasPrefix(text, "REPORT ") && slices.Contains(parts, age) {
				n++
			}
		}
		if n != 1 {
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

func TestEveryPageKeepsTheNeedsList(t *testing.T) {
	for _, dark := range []bool{false, true} {
		app := newApp(t, goldenFixture(t))
		tt := sized(t, app, windowWidth, windowHeight, dark)
		tt.Frame()
		check := func(where string) {
			for _, label := range []string{"Waiting on you", "Decision d1: " + decisionTitle, "Report r1: " + reportTitle} {
				if _, ok := tt.Find(label); !ok {
					t.Errorf("%s: no %q in %q", where, label, tt.Texts())
				}
			}
		}
		for _, s := range sections {
			app.Show(s)
			tt.Frame()
			check(fmt.Sprintf("screen %v", s))
		}
		app.Show(desktop.BoardScreen)
		app.OpenRef("t1")
		tt.Frame()
		check("a task page")
	}
}

func TestAListedNeedOpensFromAPageInTheChat(t *testing.T) {
	inBothThemes(t, "page", func(t *testing.T, dark bool) {
		app := newApp(t, goldenFixture(t))
		tt := newTester(app)
		tt.SetDark(dark)
		tt.Frame()
		app.Show(desktop.TasksScreen)
		tt.Frame()
		click(t, tt, "Decision d1: "+decisionTitle)
		tt.Frame()
		if app.Screen != desktop.BoardScreen {
			t.Fatalf("the row left the window on %v", app.Screen)
		}
		mustText(t, tt, "Send answer")
		mustNotText(t, tt, "View a2")
	})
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
	press(ui.KeyK, "Send answer")
	mustNotText(t, tt, "View a2")
	press(ui.KeyK, "Mark read")
	mustNotText(t, tt, "Send answer")
	press(ui.KeyJ, "Send answer")
	press(ui.KeyJ, "View a2")
	press(ui.KeyJ, "View a2")
	for range 6 {
		tt.Key(0, ui.KeyK)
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
	tt.Key(0, ui.KeyK)
	tt.Key(0, ui.KeyA)
	tt.Frame()
	if n := f.count("ack:r1") + f.count("ack:r2") + f.count("ack:"); n != 0 {
		t.Fatalf("A on a decision acknowledged %d reports", n)
	}
	tt.Key(0, ui.KeyK)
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

func rekeyed(t *testing.T, kind string, labels, keys []string) *fixture {
	t.Helper()
	var f *fixture
	if kind == "blocked" {
		f = blockedScreen(t, true)
	} else {
		f = workerScreen(t)
	}
	options := make([]desktop.AskOption, len(labels))
	for i := range labels {
		options[i] = desktop.AskOption{Label: labels[i], Keys: []string{keys[i]}}
	}
	st := f.status[fleetID]
	if kind == "blocked" {
		sup := *st.Supervisor
		sup.Ask = &desktop.Ask{Question: "Do you want to proceed?", Options: options}
		st.Supervisor = &sup
	}
	items := slices.Clone(st.Needs.Items)
	items[0].Options = options
	items[0].Keys = &desktop.NeedKeys{Options: options, Revision: items[0].Keys.Revision, Digest: items[0].Keys.Digest, Pressed: items[0].Keys.Pressed}
	st.Needs.Items = items
	f.status[fleetID] = st
	return f
}

func pressed(f *fixture) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.attemptKey != "" {
		return []string{f.attemptKey}
	}
	return slices.Clone(f.keys)
}

func TestADigitNoAnswerCarriesPressesNothingEvenWhenAnotherAnswerSitsAtThatPlace(t *testing.T) {
	for _, kind := range []string{"blocked", "worker"} {
		t.Run(kind, func(t *testing.T) {
			f := rekeyed(t, kind, []string{"3 Yes", "1 No"}, []string{"3", "1"})
			tt := newTester(newApp(t, f))
			tt.Key(0, ui.Key2)
			tt.Frame()
			if got := pressed(f); len(got) != 0 {
				t.Fatalf("2 pressed %q although no answer is labelled 2", got)
			}
			tt.Key(0, ui.Key1)
			tt.Frame()
			if got := pressed(f); !slices.Equal(got, []string{"1"}) {
				t.Fatalf("1 pressed %q, want the answer keyed 1", got)
			}
		})
	}
}

func TestADigitFallsBackToTheAnswerAtThatPlaceWhenNoAnswerIsKeyedWithDigits(t *testing.T) {
	f := rekeyed(t, "blocked", []string{"Up", "Down"}, []string{"up", "down"})
	tt := newTester(newApp(t, f))
	tt.Key(0, ui.Key2)
	tt.Frame()
	if got := pressed(f); !slices.Equal(got, []string{"down"}) {
		t.Fatalf("2 pressed %q, want the second answer", got)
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
	cases := []struct {
		name string
		f    func(t *testing.T) *fixture
		keys []ui.Key
		text string
	}{
		{"failure first", goldenFixture, []ui.Key{ui.KeyK, ui.KeyJ}, "kj"},
		{"report first", func(t *testing.T) *fixture {
			return withItems(t, reportAged("r1", time.Hour), reportAged("r2", 2*time.Hour))
		}, []ui.Key{ui.KeyK, ui.KeyJ, ui.KeyA}, "kja"},
		{"blocked first", func(t *testing.T) *fixture { return blockedScreen(t, true) }, []ui.Key{ui.KeyK, ui.KeyJ, ui.Key1, ui.Key2}, "kj12"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.f(t)
			app := newApp(t, f)
			tt := newTester(app)
			click(t, tt, "Message the supervisor")
			for i, k := range tc.keys {
				tt.TypeKey(0, k, tc.text[i:i+1])
			}
			tt.Frame()
			if app.Draft != tc.text {
				t.Fatalf("the composer holds %q, want %q", app.Draft, tc.text)
			}
			if n := f.count("ack:r1") + f.count("ack:r2"); n != 0 || len(pressed(f)) != 0 {
				t.Fatalf("typing in the composer acted on a ticket: %d acks, keys %q", n, pressed(f))
			}
		})
	}
}

func TestClickingATicketFocusesAndOpensIt(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	click(t, tt, reportTitle)
	mustText(t, tt, "Mark read")
	tt.Key(0, ui.KeyJ)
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
	mustText(t, tt, "Ticket 3 of 4")
	click(t, tt, "Decision d1: "+decisionTitle)
	tt.Frame()
	mustNotText(t, tt, "Send answer")
}

func TestAListThatOverflowsKeepsTheFocusedNeedInView(t *testing.T) {
	inBothThemes(t, "overflow", func(t *testing.T, dark bool) {
		items := make([]desktop.Need, 0, 16)
		for i := range 16 {
			items = append(items, reportAged(fmt.Sprintf("r%d", i+1), time.Duration(i+1)*time.Hour))
		}
		tt := sized(t, newApp(t, withItems(t, items...)), windowWidth, windowHeight, dark)
		tt.Frame()
		inView := func(i int) bool {
			r, ok := tt.Find(fmt.Sprintf("Report r%d: Report r%d", i, i))
			return ok && r.H > 0 && r.Y >= 0 && r.Y+r.H <= windowHeight
		}
		if !inView(1) || inView(16) {
			t.Fatalf("want the first need in view and the last one below the window: %q", tt.Texts())
		}
		for range 15 {
			tt.Key(0, ui.KeyK)
			tt.Frame()
		}
		if !inView(16) {
			t.Fatalf("the focused need is out of view: %q", tt.Texts())
		}
	})
}

func TestOnlyTheNarrowNeedsTabHoldsTheList(t *testing.T) {
	inBothThemes(t, "780", func(t *testing.T, dark bool) {
		app := newApp(t, goldenFixture(t))
		tt := sized(t, app, 780, 760, dark)
		click(t, tt, "Needs")
		mustText(t, tt, "View a2", "Waiting on you")
		clickWorkingTab(t, tt)
		mustNotText(t, tt, "View a2")
		mustNotText(t, tt, "Waiting on you")
	})
}

func TestANeedThatLeavesSpikesOutWhileTheRowsBelowCloseUp(t *testing.T) {
	inBothThemes(t, "spike", func(t *testing.T, dark bool) {
		f := goldenFixture(t)
		app := newApp(t, f)
		tt := newTester(app)
		tt.SetDark(dark)
		tt.Frame()
		next := "Report r1: " + reportTitle
		gone, ok := tt.Find("Decision d1: " + decisionTitle)
		if !ok {
			t.Fatalf("no decision row in %q", tt.Texts())
		}
		y0 := rowY(t, tt, next)
		step := y0 - gone.Y
		settle := func() float32 { tt.Frame(); return rowY(t, tt, next) }
		refreshWith(app, tt, f, withoutRef("d1"))
		if y := settle(); math.Abs(float64(y-y0)) > 1 {
			t.Fatalf("the next row moved to %v at once, want it to stay at %v while the cleared one spikes", y, y0)
		}
		tt.Advance(kit.SpikeFor / 2)
		if mid := settle(); mid >= y0-1 || mid <= y0-step+1 {
			t.Fatalf("half way through the spike the next row is at %v, want between %v and %v", mid, y0-step, y0)
		}
		tt.Advance(kit.SpikeFor)
		tt.Frame()
		if end := settle(); math.Abs(float64(end-(y0-step))) > 1 {
			t.Fatalf("after the spike the next row is at %v, want %v", end, y0-step)
		}
		if _, ok := tt.Find("Decision d1: " + decisionTitle); ok {
			t.Errorf("the cleared need is still listed: %q", tt.Texts())
		}
	})
}

func rowY(t *testing.T, tt *ui.Tester, label string) float32 {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("no %q in %q", label, tt.Texts())
	}
	return r.Y
}

func TestAReducedMotionTicketLeavesWithoutAMotion(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	refreshWith(app, tt, f, withoutRef("d1"))
	tt.Frame()
	tt.Frame()
	if tt.HasText(decisionTitle) {
		t.Errorf("a reduced-motion ticket still lingers: %q", tt.Texts())
	}
}

func TestScenesTheNeedsList(t *testing.T) {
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
		{"list-cleared-today", windowWidth, windowHeight, func(st *desktop.Status) { st.Needs.ClearedToday = 7 }, nil, []string{"Cleared 7 today", "Enter"}},
		{"list-overflow", windowWidth, windowHeight, func(st *desktop.Status) { st.Needs.Items = many }, func(_ *desktop.App, tt *ui.Tester) {
			for range 8 {
				tt.Key(0, ui.KeyK)
				tt.Frame()
			}
		}, []string{"Report r9"}},
		{"triage-next", windowWidth, windowHeight, nil, func(_ *desktop.App, tt *ui.Tester) { click(t, tt, "Next") }, []string{"Ticket 2 of", "Previous"}},
		{"triage-tasks", windowWidth, windowHeight, nil, func(_ *desktop.App, tt *ui.Tester) { closeNeed(t, tt) }, []string{"Fix login"}},
		{"list-all-clear", windowWidth, windowHeight, cleared, nil, []string{"All clear", "Cleared 4 today"}},
		{"list-tasks", windowWidth, windowHeight, func(st *desktop.Status) { st.Needs.ClearedToday = 2 }, func(app *desktop.App, tt *ui.Tester) {
			app.Show(desktop.TasksScreen)
			tt.Frame()
		}, []string{"Waiting on you", "Cleared 2 today"}},
		{"list-narrow", 860, 760, nil, nil, []string{"View a2"}},
		{"list-narrow-overflow", 880, 760, func(st *desktop.Status) { st.Needs.Items = many }, func(_ *desktop.App, tt *ui.Tester) {
			for range 5 {
				tt.Key(0, ui.KeyK)
			}
			tt.Frame()
		}, []string{"Report r6"}},
		{"list-narrow-short", 880, 600, func(st *desktop.Status) { st.Needs.Items = many }, nil, []string{"Report r1"}},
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
				if sc.width < kit.BoardWidth {
					click(t, tt, "Needs")
				}
				readFirstTicket(app, tt)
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
	tt.Key(0, ui.KeyK)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	mustText(t, tt, "View a2")
}

func TestTheListCountsWhatTheBoardLeftOut(t *testing.T) {
	inBothThemes(t, "more", func(t *testing.T, dark bool) {
		f := needsWith(t, func(st *desktop.Status) {
			st.Needs.Items = []desktop.Need{reportAged("r1", time.Hour), reportAged("r2", 2*time.Hour)}
			st.Needs.More = 5
		})
		app := newApp(t, f)
		tt := sized(t, app, windowWidth, windowHeight, dark)
		app.Show(desktop.TasksScreen)
		tt.Frame()
		mustText(t, tt, "Report r1", "Report r2", "+5 more")
	})
}

func TestANeedClickedOnTheFirstVisitFromAnotherPageOpensThatNeedNotTheTop(t *testing.T) {
	inBothThemes(t, "first visit", func(t *testing.T, dark bool) {
		f := withItems(t, reportAged("r1", time.Hour), reportAged("r2", 2*time.Hour))
		app := newApp(t, f)
		app.Show(desktop.TasksScreen)
		tt := sized(t, app, windowWidth, windowHeight, dark)
		tt.Frame()
		click(t, tt, "Report r2: Report r2")
		tt.Frame()
		tt.Frame()
		if app.Screen != desktop.BoardScreen {
			t.Fatalf("the row left the window on %v", app.Screen)
		}
		mustText(t, tt, "Body of r2")
		mustNotText(t, tt, "Body of r1")
	})
}

func TestTwoTicketsLeavingInTheOtherOrderTheyWereClearedDoNotBreakTheRail(t *testing.T) {
	f := withItems(t, reportAged("r1", time.Hour), reportAged("r2", 2*time.Hour), reportAged("r3", 3*time.Hour))
	app := newApp(t, f)
	tt := sized(t, app, windowWidth, windowHeight, false)
	tt.Frame()
	refreshWith(app, tt, f, withoutRef("r2"))
	refreshWith(app, tt, f, withoutRef("r1"))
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

func TestTheSpikeLastsOneHundredAndEightyMilliseconds(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	refreshWith(app, tt, f, withoutRef("d1"))
	elapsed := 0
	step := func(to int) {
		for ; elapsed < to; elapsed += 10 {
			tt.Advance(10 * time.Millisecond)
			tt.Frame()
		}
	}
	step(170)
	if !tt.HasText(decisionTitle) {
		t.Fatalf("the cleared ticket was gone after %dms: %q", elapsed, tt.Texts())
	}
	step(220)
	if tt.HasText(decisionTitle) {
		t.Fatalf("the cleared ticket was still there after %dms: %q", elapsed, tt.Texts())
	}
}

func TestAGhostKeepsThePlaceOfTheTicketThatLeft(t *testing.T) {
	labels := map[string]string{
		"a2": "Failure a2: Flaky test in the nightly pipeline on the arm64 macOS runner after the dependency bump",
		"d1": "Decision d1: " + decisionTitle,
		"r1": "Report r1: " + reportTitle,
		"r2": "Report r2: Halfway there",
	}
	for _, gone := range []string{"a2", "d1", "r1", "r2"} {
		t.Run(gone, func(t *testing.T) {
			f := goldenFixture(t)
			app := newApp(t, f)
			tt := newTester(app)
			before := map[string]float32{}
			for ref, label := range labels {
				before[ref] = rowY(t, tt, label)
			}
			refreshWith(app, tt, f, withoutRef(gone))
			for ref, label := range labels {
				if ref == gone {
					continue
				}
				if y := rowY(t, tt, label); math.Abs(float64(y-before[ref])) > 1 {
					t.Errorf("with %s leaving, %s moved from %v to %v", gone, ref, before[ref], y)
				}
			}
		})
	}
}

func busyDecision(t *testing.T, f *fixture) (*desktop.App, *ui.Tester, func()) {
	t.Helper()
	app := newApp(t, f)
	posted := make(chan func(), 32)
	app.Post = func(fn func()) { posted <- fn }
	tt := newTester(app)
	drain := func() {
		for {
			select {
			case fn := <-posted:
				fn()
			case <-time.After(100 * time.Millisecond):
				tt.Frame()
				return
			}
		}
	}
	tt.Key(0, ui.KeyK)
	tt.Frame()
	applyUntil(t, posted, "the decision's form", func() bool {
		tt.Frame()
		return tt.HasText("Send answer")
	})
	drain()
	f.actionBlock, f.actionEntered = make(chan struct{}), make(chan struct{}, 4)
	t.Cleanup(func() { close(f.actionBlock) })
	return app, tt, drain
}

func TestEnterDoesNotCloseTheTicketWhileItsAnswerIsOnItsWay(t *testing.T) {
	f := goldenFixture(t)
	app, tt, _ := busyDecision(t, f)
	click(t, tt, "Yes, keep it")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	waitActionEntered(t, f, app)
	if n := f.count("answer:d1"); n != 1 {
		t.Fatalf("Enter sent the answer %d times, want once", n)
	}
	mustText(t, tt, "Sending…")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	mustText(t, tt, "Sending…")
	mustText(t, tt, "Enter: send")
}

func TestJAndKStayWithAnOptionKeyedWithThemWhileItsAnswerIsOnItsWay(t *testing.T) {
	f := goldenFixture(t)
	d := f.decision[fleetID]
	d.Options = slices.Clone(d.Options)
	d.Options[0].Key, d.Options[1].Key = "J", "K"
	f.decision[fleetID] = d
	app, tt, drain := busyDecision(t, f)
	tt.Key(0, ui.KeyK)
	tt.Frame()
	if n := f.count("answer:d1"); n != 0 {
		t.Fatalf("K sent the answer %d times, want a pick only", n)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	waitActionEntered(t, f, app)
	if n := f.count("answer:d1"); n != 1 {
		t.Fatalf("Enter sent the answer %d times, want once", n)
	}
	for _, k := range []ui.Key{ui.KeyK, ui.KeyJ} {
		tt.Key(0, k)
		tt.Frame()
		drain()
		mustText(t, tt, "Sending…")
		mustText(t, tt, "Keys J, K: answer")
		mustNotText(t, tt, "1 to 9: answer")
		mustNotText(t, tt, "A: mark read")
		mustNotText(t, tt, "Mark read")
		mustNotText(t, tt, "View a2")
	}
}

func TestTheGoToShortcutOpensTheBoxAndLeavesTheTicketFocusAlone(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	tt.Key(0, ui.KeyK)
	tt.Frame()
	mustText(t, tt, "Send answer")
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	mustText(t, tt, "A ref like t12, a task title, or a document path.")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	mustText(t, tt, "Send answer")
	mustNotText(t, tt, "View a2")
}

func TestTheHeadHintsNameOnlyWhatTheFocusedTicketTakes(t *testing.T) {
	has := func(tt *ui.Tester, name string) bool { _, ok := tt.Find(name); return ok }
	tt := newTester(newApp(t, goldenFixture(t)))
	if !has(tt, "J and K: move") || !has(tt, "Enter: close") || has(tt, "Enter: expand") || has(tt, "A: mark read") || has(tt, "1 to 9: answer") {
		t.Fatalf("open failure ticket: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !has(tt, "Enter: expand") || has(tt, "Enter: close") {
		t.Fatalf("closed failure ticket: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyK)
	tt.Frame()
	if !has(tt, "1 to 9: answer") || !has(tt, "Enter: close") || has(tt, "Enter: expand") || has(tt, "A: mark read") {
		t.Fatalf("open decision: %q", tt.Texts())
	}
	click(t, tt, "Yes, keep it")
	if !has(tt, "Enter: send") || has(tt, "Enter: close") {
		t.Fatalf("decision with a pick: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyK)
	tt.Frame()
	if !has(tt, "A: mark read") || has(tt, "1 to 9: answer") {
		t.Fatalf("open report: %q", tt.Texts())
	}
	one := newTester(newApp(t, withItems(t, reportAged("r1", time.Hour))))
	if has(one, "J and K: move") {
		t.Fatalf("one ticket offers J and K: %q", one.Texts())
	}
}

func TestAGhostAsksForTheFramesOfItsExit(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	f.mu.Lock()
	st := f.status[fleetID]
	withoutRef("d1")(&st)
	st.Needs.Waiting = len(st.Needs.Items)
	f.status[fleetID] = st
	f.mu.Unlock()
	app.Refresh()
	tt.Frame()
	if !tt.FramePending() {
		t.Fatal("no frame is pending after a ticket became a ghost, so its exit would wait for an unrelated frame")
	}
}

func TestTheCountOfHiddenTicketsOpensThem(t *testing.T) {
	items := make([]desktop.Need, 0, 12)
	for i := range 12 {
		items = append(items, reportAged(fmt.Sprintf("r%d", i+1), time.Duration(i+1)*time.Hour))
	}
	for _, width := range []int{860, 500} {
		inBothThemes(t, fmt.Sprintf("narrow-%d", width), func(t *testing.T, dark bool) {
			f := withItems(t, items...)
			st := f.status[fleetID]
			st.Needs.More = 3
			f.status[fleetID] = st
			app := newApp(t, f)
			tt := sized(t, app, width, windowHeight, dark)
			click(t, tt, "Needs")
			var count string
			for _, text := range tt.Texts() {
				if strings.HasPrefix(text, "+") && strings.HasSuffix(text, " more") {
					count = text
				}
			}
			if count == "" {
				t.Fatalf("no count of hidden tickets: %q", tt.Texts())
			}
			label := strings.TrimPrefix(strings.TrimSuffix(count, " more"), "+") + " more tickets"
			for i := 0; !tt.Focused(label) || tt.Focused("Waiting on you"); i++ {
				if i == 200 {
					t.Fatalf("Tab never reached %q in %q", label, tt.Texts())
				}
				tt.Key(0, ui.KeyTab)
				tt.Frame()
			}
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			mustText(t, tt, "Report r12: Report r12", "+3 more")
			click(t, tt, "Report r12: Report r12")
			if app.Screen != desktop.BoardScreen {
				t.Fatalf("a chosen ticket left the window on %v", app.Screen)
			}
			mustText(t, tt, "Body of r12")
		})
	}
}

func TestTheWaitingListShowsKeysOnlyWhereTheyWork(t *testing.T) {
	for _, page := range []string{"Tasks", "Skills", "Alerts"} {
		inBothThemes(t, page, func(t *testing.T, dark bool) {
			tt := newTester(newApp(t, goldenFixture(t)))
			tt.SetDark(dark)
			tt.Frame()
			chosen := func() (rows int) {
				k := colorsFor(dark)
				for _, label := range tt.Texts() {
					if r, ok := tt.Find(label); ok && strings.Contains(label, ": ") && r.H >= kit.ListRow-pxRound {
						if sameInk(tt.Image().RGBAAt(int(r.X)+1, int(r.Y+r.H/2)), k.Accent) {
							rows++
						}
					}
				}
				return rows
			}
			if _, ok := tt.Find("J and K: move"); !ok || chosen() != 1 {
				t.Fatalf("the Chat page draws %d chosen rows, texts %q", chosen(), tt.Texts())
			}
			click(t, tt, page)
			for _, hint := range []string{"J and K: move", "Enter: close", "Enter: expand", "A: mark read", "1 to 9: answer"} {
				mustNotText(t, tt, hint)
			}
			if n := chosen(); n != 0 {
				t.Fatalf("%s draws %d chosen rows where no key acts on one", page, n)
			}
		})
	}
}
