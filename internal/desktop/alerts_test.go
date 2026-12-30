package desktop_test

import (
	"errors"
	"image"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

func TestTheAlertsPageShowsStatsAndReceiptsNewestFirst(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			app := alertsApp(t, withAlerts(goldenFixture(t)))
			tt := sized(t, app, windowWidth, windowHeight, dark)
			mustText(t, tt, "Fleets / golden / alerts", "Alerts", "alerts", "not acknowledged", "slow",
				"median delay", "95th percentile delay", "longest delay", "1m0s", "1m35s", "Sent", "Kind", "Ref", "Alert", "Delay", "Fetched", "Read",
				"decision.asked", "attempt.failed", "report.new", "supervisor.stopped",
				"d4 asks: which build?", "a3 failed", "slow", "unread", "delay per alert", "1m slow")
			var seen []string
			for _, s := range tt.Texts() {
				for _, k := range []string{"worker.stuck", "worker.idle", "decision.asked", "attempt.failed", "report.new", "supervisor.stopped"} {
					if s == k {
						seen = append(seen, k)
					}
				}
			}
			want := []string{"worker.stuck", "worker.idle", "decision.asked", "attempt.failed", "report.new", "supervisor.stopped"}
			if !slices.Equal(seen, want) {
				t.Fatalf("order = %v, want %v", seen, want)
			}
		})
	}
}

func TestTheAlertsPageStatsLabelEachValue(t *testing.T) {
	app := alertsApp(t, withAlerts(goldenFixture(t)))
	tt := sized(t, app, windowWidth, windowHeight, false)
	for _, label := range []string{"alerts 6", "not acknowledged 2", "slow 1", "median delay 11s", "95th percentile delay 1m35s", "longest delay 1m35s"} {
		if _, ok := tt.Find(label); !ok {
			t.Errorf("no stat %q in %q", label, tt.Texts())
		}
	}
}

func TestTheAlertsPageMarksOnlyTheSlowReceipt(t *testing.T) {
	app := alertsApp(t, withAlerts(goldenFixture(t)))
	tt := sized(t, app, windowWidth, windowHeight, false)
	if n := exactTexts(tt, "slow"); n != 2 {
		t.Fatalf("%d \"slow\" texts, want the figure label and one row marker", n)
	}
	mustText(t, tt, "1m0s", "10s", "11s", "1m35s")
	if n := exactTexts(tt, "unread"); n != 2 {
		t.Fatalf("%d unacknowledged receipts shown, want 2", n)
	}
}

func TestTheAlertsPageRowsAreThirtyTwoHigh(t *testing.T) {
	app := alertsApp(t, withAlerts(goldenFixture(t)))
	tt := sized(t, app, windowWidth, windowHeight, false)
	for _, label := range []string{"alert 6", "alert 4", "alert 1"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no row %q", label)
		}
		if !samePx(r.H, 32) {
			t.Errorf("%s is %v high, want 32", label, r.H)
		}
	}
}

func TestTheAlertsChartPlacesEachAlertByTimeAndSizesItByDelay(t *testing.T) {
	d := withAlerts(goldenFixture(t)).alerts
	bars := desktop.AlertBars(d.Alerts, 60, 72)
	if len(bars) != 6 {
		t.Fatalf("%d bars, want 6", len(bars))
	}
	newest, oldest := bars[0], bars[5]
	if newest.Frac != 1 || oldest.Frac != 0 {
		t.Fatalf("frac newest %v oldest %v, want 1 and 0", newest.Frac, oldest.Frac)
	}
	if !(bars[3].Frac > bars[4].Frac && bars[3].Frac < bars[2].Frac) {
		t.Fatalf("a3 is not between r2 and d4 in time: %v", bars)
	}
	if !bars[3].Slow || bars[2].Slow || bars[1].Slow {
		t.Fatalf("slow flags wrong: %v", bars)
	}
	if bars[3].Height <= bars[0].Height {
		t.Fatalf("95s bar %v not taller than 11s bar %v", bars[3].Height, bars[0].Height)
	}
	if got := bars[5].Height; got != 72*60.0/120 {
		t.Fatalf("a 60s delay is %v high, want the slow line at 36", got)
	}
	if !bars[2].Unacked || !bars[4].Unacked || bars[0].Unacked {
		t.Fatalf("unacknowledged flags wrong: %v", bars)
	}
}

func TestTheAlertsChartKeepsAFloorUnderTheSlowestDelay(t *testing.T) {
	rs := []desktop.AlertReceipt{{At: "2026-11-24T10:00:00Z", Delay: secs(1)}, {At: "2026-11-24T11:00:00Z", Delay: secs(600)}}
	bars := desktop.AlertBars(rs, 60, 72)
	if bars[0].Height < 2 {
		t.Fatalf("1s bar is %v high, want at least 2", bars[0].Height)
	}
	if bars[1].Height != 72 {
		t.Fatalf("the longest delay is %v high, want the full 72", bars[1].Height)
	}
}

func TestTheAlertsChartCentresASingleAlert(t *testing.T) {
	bars := desktop.AlertBars([]desktop.AlertReceipt{{At: "2026-11-24T10:00:00Z", Delay: secs(5)}}, 60, 72)
	if len(bars) != 1 || bars[0].Frac != 0.5 {
		t.Fatalf("bars = %v", bars)
	}
}

func TestTheAlertsPageShowsOtherRefsAsPlainText(t *testing.T) {
	app := alertsApp(t, withAlerts(goldenFixture(t)))
	tt := sized(t, app, windowWidth, windowHeight, false)
	hover := func(ref string) ui.Cursor {
		r, ok := tt.Find(ref)
		if !ok {
			t.Fatalf("no %q in %q", ref, tt.Texts())
		}
		tt.Move(r.X+r.W/2, r.Y+r.H/2)
		return tt.Cursor()
	}
	if hover("d4") != ui.CursorPointer {
		t.Fatal("a d ref is not a link")
	}
	for _, ref := range []string{"s1", "tx"} {
		if hover(ref) == ui.CursorPointer {
			t.Errorf("%q is a link, want plain text", ref)
		}
	}
}

func TestTheAlertsPageWithoutReceiptsSaysSo(t *testing.T) {
	f := goldenFixture(t)
	f.features = append(f.features, "alerts")
	f.alerts = desktop.AlertsData{Days: 7, SlowAfter: 60, Alerts: []desktop.AlertReceipt{}}
	app := alertsApp(t, f)
	tt := sized(t, app, windowWidth, windowHeight, true)
	mustText(t, tt, "No alerts", "No alerts in the last 7 days.")
	mustNotText(t, tt, "median delay")
}

func TestTheAlertsPageErrorOffersRetry(t *testing.T) {
	f := withAlerts(goldenFixture(t))
	f.alertsErr = errors.New("boom")
	app := alertsApp(t, f)
	tt := sized(t, app, windowWidth, windowHeight, false)
	mustText(t, tt, "The board could not be read", "boom", "Retry")
	f.mu.Lock()
	f.alertsErr = nil
	f.mu.Unlock()
	click(t, tt, "Retry")
	mustText(t, tt, "decision.asked")
	mustNotText(t, tt, "The board could not be read")
}

func TestTheAlertsPageOnAnOldHostSaysSoWithoutAnError(t *testing.T) {
	f := goldenFixture(t)
	f.features = []string{"fleets"}
	app := alertsApp(t, f)
	tt := sized(t, app, windowWidth, windowHeight, true)
	mustText(t, tt, "This host is too old for Alerts")
	mustNotText(t, tt, "The board could not be read")
	if f.alertsReads != 0 {
		t.Fatalf("an old host was asked for alerts %d times", f.alertsReads)
	}
}

func TestTheAlertsPageKeepsReceiptsAndMarksStaleWhenTheBoardGoesAway(t *testing.T) {
	f := withAlerts(goldenFixture(t))
	app := alertsApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	app.StartRefresh()
	tt := sized(t, app, windowWidth, windowHeight, false)
	f.mu.Lock()
	f.pollErr = errors.New("connection refused")
	f.mu.Unlock()
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	mustText(t, tt, "Stale · retrying", "decision.asked")
}

func TestTheAlertsPageTakesItsFirstReceiptsFromAPollAfterAFailedRead(t *testing.T) {
	f := withAlerts(goldenFixture(t))
	f.alertsErr = errors.New("connection refused")
	app := alertsApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	app.StartRefresh()
	tt := sized(t, app, windowWidth, windowHeight, false)
	f.mu.Lock()
	f.alertsErr = nil
	f.mu.Unlock()
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	mustText(t, tt, "decision.asked")
	mustNotText(t, tt, "Reading the alerts")
}

func TestTheAlertsPageFollowsThePoll(t *testing.T) {
	f := withAlerts(goldenFixture(t))
	app := alertsApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	app.StartRefresh()
	tt := sized(t, app, windowWidth, windowHeight, false)
	f.mu.Lock()
	f.alerts.Alerts = append([]desktop.AlertReceipt{{Seq: 5, At: "2026-11-24T10:00:00Z", Kind: "attempt.failed", Ref: "a9", Text: "a9 failed"}}, f.alerts.Alerts...)
	f.alerts.Stats.Total, f.alerts.Stats.Unacked = 5, 2
	f.mu.Unlock()
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	mustText(t, tt, "a9 failed")
}

func TestAnAlertRefOpensItsPage(t *testing.T) {
	f := withAlerts(goldenFixture(t))
	app := alertsApp(t, f)
	tt := sized(t, app, windowWidth, windowHeight, false)
	click(t, tt, "a3")
	if app.Screen != desktop.AttemptScreen || app.Ref != "a3" {
		t.Fatalf("screen %v ref %q", app.Screen, app.Ref)
	}
	app.CloseViewer()
	if app.Screen != desktop.AlertsScreen {
		t.Fatalf("close left %v", app.Screen)
	}
}

func TestTheAlertsPageTabOrderFollowsTheRows(t *testing.T) {
	app := alertsApp(t, withAlerts(goldenFixture(t)))
	tt := sized(t, app, windowWidth, windowHeight, false)
	var order []string
	for range 60 {
		tt.Key(0, ui.KeyTab)
		for _, ref := range []string{"d4", "a3", "r2"} {
			if tt.Focused(ref) && (ref == "d4" || len(order) > 0) && !slices.Contains(order, ref) {
				order = append(order, ref)
			}
		}
	}
	if !slices.Equal(order, []string{"d4", "a3", "r2"}) {
		t.Fatalf("tab order = %v", order)
	}
}

func TestTheAlertsRailItemIsCurrentOnlyOnThePage(t *testing.T) {
	app := alertsApp(t, withAlerts(goldenFixture(t)))
	tt := sized(t, app, windowWidth, windowHeight, false)
	mustText(t, tt, "Alerts")
	click(t, tt, "Tasks")
	if app.Screen != desktop.TasksScreen {
		t.Fatalf("screen %v", app.Screen)
	}
	click(t, tt, "Alerts")
	if app.Screen != desktop.AlertsScreen {
		t.Fatalf("screen %v", app.Screen)
	}
}

func TestTheAlertsPageShowsWhenEachAlertWasFetched(t *testing.T) {
	f := withAlerts(goldenFixture(t))
	f.alerts.Alerts[0].FetchedAt = "2026-11-24T10:07:30Z"
	f.alerts.Alerts[2].FetchedAt = ""
	app := alertsApp(t, f)
	tt := sized(t, app, windowWidth, windowHeight, false)
	mustText(t, tt, "Fetched", "Nov 24, 10:07")
	if n := exactTexts(tt, "–"); n != 3 {
		t.Fatalf("%d dashes, want 2 empty Read cells and 1 empty Fetched cell: %q", n, tt.Texts())
	}
}

func TestTheAlertsPageGivesTheWholeTextOfALongAlertOnHover(t *testing.T) {
	long := "tx is stuck and has been stuck for forty minutes with no output after the last tool call, so the supervisor asked it to stop"
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			f := withAlerts(goldenFixture(t))
			f.alerts.Alerts[0].Text = long
			tt := sized(t, alertsApp(t, f), 700, 600, dark)
			cell, ok := tt.Find(long)
			if !ok {
				t.Fatalf("no alert text in %q", tt.Texts())
			}
			if n := exactTexts(tt, long); n != 1 {
				t.Fatalf("%d copies of the text before hover, want 1", n)
			}
			tt.Move(cell.X+4, cell.Y+cell.H/2)
			tt.Advance(time.Second)
			tt.Frame()
			if n := exactTexts(tt, long); n != 2 {
				t.Fatalf("%d copies of the text on hover, want the cell and a tooltip with the whole text", n)
			}
		})
	}
}

func TestTheAlertsChartLabelsItsEndsWithTheOldestAndNewestTimeItDraws(t *testing.T) {
	d := withAlerts(goldenFixture(t)).alerts
	rs := slices.Clone(d.Alerts)
	slices.Reverse(rs)
	rs = append([]desktop.AlertReceipt{{Seq: 9, At: "garbled", Kind: "x"}}, rs...)
	oldest, newest := desktop.AlertSpan(rs)
	if oldest != "2026-11-22T08:00:00Z" || newest != "2026-11-24T10:06:00Z" {
		t.Fatalf("span = %q to %q", oldest, newest)
	}
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			tt := sized(t, alertsApp(t, withAlerts(goldenFixture(t))), windowWidth, windowHeight, dark)
			o, ok1 := tt.Find("oldest Nov 22, 08:00")
			n, ok2 := tt.Find("newest Nov 24, 10:06")
			if !ok1 || !ok2 {
				t.Fatalf("chart ends are not oldest Nov 22 and newest Nov 24, in %q", tt.Texts())
			}
			if o.X >= n.X {
				t.Fatalf("oldest at x=%v, newest at x=%v: the oldest goes on the left", o.X, n.X)
			}
		})
	}
}

func TestTheAlertsChartLaysABurstOutOneBarEach(t *testing.T) {
	var rs []desktop.AlertReceipt
	for i := 11; i >= 0; i-- {
		rs = append(rs, desktop.AlertReceipt{At: time.Date(2026, 11, 24, 10, 0, i, 0, time.UTC).Format(time.RFC3339), Delay: secs(5)})
	}
	rs = append(rs, desktop.AlertReceipt{At: "2026-11-20T10:00:00Z", Delay: secs(5)})
	bars := desktop.AlertBars(rs, 60, 72)
	pos := make([]float32, len(bars))
	for i, b := range bars {
		pos[i] = b.Pos
	}
	if bars[0].Pos != 1 || bars[len(bars)-1].Pos != 0 {
		t.Fatalf("the newest and oldest bars are not at the ends: %v", pos)
	}
	slices.Sort(pos)
	for i := 1; i < len(pos); i++ {
		if pos[i]-pos[i-1] < 0.015 {
			t.Fatalf("bars %d and %d are %v apart, want a slot each: %v", i-1, i, pos[i]-pos[i-1], pos)
		}
	}
	for i := 1; i < len(bars); i++ {
		if bars[i].Pos > bars[i-1].Pos {
			t.Fatalf("a later bar sits right of an earlier one: %v", pos)
		}
	}
}

func TestTheAlertsChartBarsDoNotOverlapOnScreen(t *testing.T) {
	f := withAlerts(goldenFixture(t))
	f.alerts.Alerts = append([]desktop.AlertReceipt{
		{Seq: 8, At: "2026-11-24T10:06:20Z", Kind: "worker.stuck", Ref: "t8", Text: "t8", Delay: secs(8)},
		{Seq: 7, At: "2026-11-24T10:06:10Z", Kind: "worker.stuck", Ref: "t7", Text: "t7", Delay: secs(9)},
	}, f.alerts.Alerts...)
	tt := sized(t, alertsApp(t, f), windowWidth, windowHeight, false)
	var rects []image.Rectangle
	for _, l := range []string{"worker.stuck t8 8s", "worker.stuck t7 9s", "worker.stuck tx 11s", "worker.idle s1 10s", "decision.asked d4 not acknowledged"} {
		r, ok := tt.Find(l)
		if !ok {
			t.Fatalf("no bar %q in %q", l, tt.Texts())
		}
		rects = append(rects, image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H)))
	}
	for i := range rects {
		for j := i + 1; j < len(rects); j++ {
			if rects[i].Overlaps(rects[j]) {
				t.Errorf("bars %d and %d overlap: %v %v", i, j, rects[i], rects[j])
			}
		}
	}
}

func TestTheAlertsChartDrawsAnUnacknowledgedBarHollowAndASlowBarAmber(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			p := kit.ColorsFor(dark)
			tt := sized(t, alertsApp(t, withAlerts(goldenFixture(t))), windowWidth, windowHeight, dark)
			img := tt.Image()
			px := func(label string, fx, fy float32) bool {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("no bar %q in %q", label, tt.Texts())
				}
				return rgbIs(img.RGBAAt(int(r.X+r.W*fx), int(r.Y+r.H*fy)), p.Neutral)
			}
			amber := func(label string) bool {
				r, _ := tt.Find(label)
				return rgbIs(img.RGBAAt(int(r.X+r.W/2), int(r.Y+r.H/2)), p.Wait)
			}
			if px("decision.asked d4 not acknowledged", 0.5, 0.5) {
				t.Error("the unacknowledged bar is filled, want an outline")
			}
			if !px("decision.asked d4 not acknowledged", 0.5, 0.95) {
				t.Error("the unacknowledged bar has no outline")
			}
			if !amber("attempt.failed a3 1m35s") {
				t.Error("the slow bar is not amber")
			}
			if amber("worker.stuck tx 11s") || !px("worker.stuck tx 11s", 0.5, 0.5) {
				t.Error("a bar under the slow line is not neutral")
			}
		})
	}
}

func TestTheAlertsFiguresAreAmberOnlyWhenNotZero(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			p := kit.ColorsFor(dark)
			amberIn := func(tt *ui.Tester, label string) int {
				return countNear(tt.Image(), bandRect(t, tt, label), p.Wait, 12)
			}
			tt := sized(t, alertsApp(t, withAlerts(goldenFixture(t))), windowWidth, windowHeight, dark)
			for _, l := range []string{"not acknowledged 2", "slow 1"} {
				if n := amberIn(tt, l); n < 5 {
					t.Errorf("%q has %d amber pixels, want its figure amber", l, n)
				}
			}
			for _, l := range []string{"alerts 6", "median delay 11s"} {
				if n := amberIn(tt, l); n != 0 {
					t.Errorf("%q has %d amber pixels, want neutral", l, n)
				}
			}
			f := withAlerts(goldenFixture(t))
			f.alerts.Stats.Unacked, f.alerts.Stats.Slow = 0, 0
			tt = sized(t, alertsApp(t, f), windowWidth, windowHeight, dark)
			for _, l := range []string{"not acknowledged 0", "slow 0"} {
				if n := amberIn(tt, l); n != 0 {
					t.Errorf("%q has %d amber pixels at zero, want neutral", l, n)
				}
			}
		})
	}
}

func TestTheAlertsRowDrawsOnlyASlowDelayInAmber(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			p := kit.ColorsFor(dark)
			tt := sized(t, alertsApp(t, withAlerts(goldenFixture(t))), windowWidth, windowHeight, dark)
			slowRow := countNear(tt.Image(), bandRect(t, tt, "alert 3"), p.Wait, 12)
			plainRow := countNear(tt.Image(), bandRect(t, tt, "alert 1"), p.Wait, 12)
			if plainRow != 0 {
				t.Errorf("a 60s row has %d amber pixels, want none", plainRow)
			}
			if slowRow < 150 {
				t.Errorf("the slow row has %d amber pixels, want its bar, time and word amber", slowRow)
			}
		})
	}
}

func TestScenesTheAlertsPage(t *testing.T) {
	cases := map[string]func(*fixture){
		"96-alerts-rows": func(f *fixture) { withAlerts(f) },
		"97-alerts-empty": func(f *fixture) {
			withAlerts(f)
			f.alerts = desktop.AlertsData{Days: 7, SlowAfter: 60, Alerts: []desktop.AlertReceipt{}}
		},
		"98-alerts-error": func(f *fixture) { withAlerts(f); f.alertsErr = errors.New("the board did not answer in time") },
		"99-alerts-old":   func(f *fixture) { f.features = []string{"fleets"} },
	}
	for base, setup := range cases {
		for _, dark := range []bool{false, true} {
			name := base + "-1100x760-" + theme(dark)
			t.Run(name, func(t *testing.T) {
				f := goldenFixture(t)
				setup(f)
				app := alertsApp(t, f)
				tt := sized(t, app, windowWidth, windowHeight, dark)
				shotSized(t, tt, name, windowWidth, windowHeight)
			})
		}
	}
}

func exactTexts(tt *ui.Tester, want string) int {
	n := 0
	for _, s := range tt.Texts() {
		if s == want {
			n++
		}
	}
	return n
}

func TestANarrowAlertTableShowsItsScrollBarAndTheBarScrollsIt(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			tt := sized(t, alertsApp(t, withAlerts(goldenFixture(t))), windowWidth, windowHeight, dark)
			head, ok := tt.Find("alert columns")
			if !ok {
				t.Fatalf("no table head in %q", tt.Texts())
			}
			tt.Move(2, 2)
			tt.Frame()
			img := tt.Image()
			x, y := int(head.X)+20, int(head.Y)-kit.Space12/2
			if img.RGBAAt(x, y) == img.RGBAAt(x, int(head.Y)-1) {
				t.Errorf("no scroll bar above the table head at %d,%d", x, y)
			}
			shown := func() bool {
				r, ok := tt.Find("Fetched")
				return ok && r.W > 0
			}
			if shown() {
				t.Fatalf("Fetched is in view before the table scrolls: %q", tt.Texts())
			}
			tt.Move(float32(x), float32(y))
			tt.Frame()
			tt.Press(float32(x), float32(y))
			tt.Move(float32(x)+600, float32(y))
			tt.Release(float32(x)+600, float32(y))
			tt.Frame()
			if !shown() {
				t.Errorf("dragging the bar did not bring Fetched into view: %q", tt.Texts())
			}
		})
	}
}
