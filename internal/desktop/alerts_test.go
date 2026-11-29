package desktop_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

func TestTheAlertsPageShowsStatsAndReceiptsNewestFirst(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			app := alertsApp(t, withAlerts(goldenFixture(t)))
			tt := sized(t, app, windowWidth, windowHeight, dark)
			mustText(t, tt, "Fleets / golden / alerts", "Alerts", "alerts", "not acknowledged", "slow",
				"median delay", "95th percentile delay", "longest delay", "1m0s", "1m35s", "Sent", "Kind", "Ref", "Alert", "Delay", "Read",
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
		if r.H != 32 {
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
			if tt.Focused(ref) && !slices.Contains(order, ref) {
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
