package desktop_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

func chooseMenu(t *testing.T, tt *ui.Tester, target string, path ...string) {
	t.Helper()
	if err := tt.RightClick(target); err != nil {
		t.Fatalf("right-click %q: %v", target, err)
	}
	if items := tt.Menu(); len(path) == 0 || !slices.Contains(items, path[0]) {
		t.Fatalf("menu of %q = %q, want %q", target, items, path)
	}
	if err := tt.ChooseMenuItem(path...); err != nil {
		t.Fatalf("choose %q on %q: %v", path, target, err)
	}
	tt.Frame()
}

func menuItems(t *testing.T, tt *ui.Tester, target string) []string {
	t.Helper()
	if err := tt.RightClick(target); err != nil {
		t.Fatalf("right-click %q: %v", target, err)
	}
	items := tt.Menu()
	tt.CloseMenu()
	return items
}

func wanted(t *testing.T, label string, got []string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Fatalf("%s = %q, want %q", label, got, w)
		}
	}
}

func TestRightClickOnARefInMarkdownCopiesAndOpens(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		entry := func() *fixture {
			f := goldenFixture(t)
			tl := f.timeline[fleetID]
			tl.Entries = []desktop.Entry{supervisor("See t77 now.")}
			f.timeline[fleetID] = tl
			return f
		}
		tt := sized(t, newApp(t, entry()), 1100, 760, dark)
		frames(tt)
		items := menuItems(t, tt, "t77")
		wanted(t, "menu", items, "Open", "Copy t77", "Copy link", "Copy", "Select All")
		chooseMenu(t, tt, "t77", "Select All")
		chooseMenu(t, tt, "t77", "Copy")
		if got := tt.Clipboard(); !strings.Contains(got, "See t77 now.") {
			t.Fatalf("clipboard after Select All and Copy = %q", got)
		}
		chooseMenu(t, tt, "t77", "Copy t77")
		if got := tt.Clipboard(); got != "t77" {
			t.Fatalf("clipboard = %q", got)
		}
		chooseMenu(t, tt, "t77", "Copy link")
		if got, want := tt.Clipboard(), "handboard://view/"+fleetID+"/task/t77"; got != want {
			t.Fatalf("clipboard = %q, want %q", got, want)
		}
		app := newApp(t, entry())
		tt = sized(t, app, 1100, 760, dark)
		frames(tt)
		chooseMenu(t, tt, "t77", "Open")
		if app.Screen != desktop.TaskScreen || app.Ref != "t77" {
			t.Fatalf("Open left %v %q", app.Screen, app.Ref)
		}
	})
}

func TestRightClickOnPlainTextRefsAndURLs(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		entry := func(text string) *fixture {
			f := goldenFixture(t)
			tl := f.timeline[fleetID]
			tl.Entries = []desktop.Entry{operator(text)}
			f.timeline[fleetID] = tl
			return f
		}
		tt := sized(t, newApp(t, entry("See a88 now.")), 1100, 760, dark)
		frames(tt)
		wanted(t, "ref menu", menuItems(t, tt, "a88"), "Open", "Copy a88", "Copy link", "Copy", "Select All")
		chooseMenu(t, tt, "a88", "Copy link")
		if got, want := tt.Clipboard(), "handboard://view/"+fleetID+"/attempt/a88"; got != want {
			t.Fatalf("clipboard = %q, want %q", got, want)
		}
		app := newApp(t, entry("See a88 now."))
		tt = sized(t, app, 1100, 760, dark)
		frames(tt)
		chooseMenu(t, tt, "a88", "Open")
		if app.Ref != "a88" {
			t.Fatalf("Open left %q", app.Ref)
		}
		tt = sized(t, newApp(t, entry("See https://example.com/x now.")), 1100, 760, dark)
		frames(tt)
		wanted(t, "url menu", menuItems(t, tt, "https://example.com/x"), "Open", "Copy link", "Copy", "Select All")
		chooseMenu(t, tt, "https://example.com/x", "Copy link")
		if got := tt.Clipboard(); got != "https://example.com/x" {
			t.Fatalf("clipboard = %q", got)
		}
	})
}

func TestRightClickOnAURLAndAPathLink(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		links := map[string]string{"reports/t1/design.md": "reports/t1/design.md"}
		entry := func(text string) *fixture {
			return pathFixture(t, links, supervisor(text))
		}
		app := newApp(t, entry("See https://example.com/x now."))
		tt := sized(t, app, 1100, 760, dark)
		frames(tt)
		wanted(t, "url menu", menuItems(t, tt, "https://example.com/x"), "Open", "Copy link", "Copy", "Select All")
		chooseMenu(t, tt, "https://example.com/x", "Copy link")
		if got := tt.Clipboard(); got != "https://example.com/x" {
			t.Fatalf("clipboard = %q", got)
		}
		chooseMenu(t, tt, "https://example.com/x", "Open")
		if got := tt.OpenedURLs(); len(got) != 1 || got[0] != "https://example.com/x" {
			t.Fatalf("opened URL = %q", got)
		}

		f := entry("See `reports/t1/design.md` now.")
		app = newApp(t, f)
		tt = sized(t, app, 1100, 760, dark)
		frames(tt)
		wanted(t, "path menu", menuItems(t, tt, "reports/t1/design.md"), "Open", "Copy path", "Copy", "Select All")
		chooseMenu(t, tt, "reports/t1/design.md", "Copy path")
		if got, want := tt.Clipboard(), filepath.Join(f.fleets[0].Home, "reports", "t1", "design.md"); got != want {
			t.Fatalf("clipboard = %q, want %q", got, want)
		}
		chooseMenu(t, tt, "reports/t1/design.md", "Open")
		if desktop.DocShown(app) != "reports/t1/design.md" {
			t.Fatalf("doc = %q", desktop.DocShown(app))
		}
	})
}

func TestRightClickOnATicketAndAListRow(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		f := withItems(t, reportAged("r1", 0))
		tt := sized(t, newApp(t, f), 1100, 760, dark)
		tt.Frame()
		const ticket = "Report r1: Report r1"
		items := menuItems(t, tt, ticket)
		wanted(t, "ticket menu", items, "Open", "Copy r1", "Copy link")
		if slices.Contains(items, "Select All") {
			t.Fatalf("a ticket button menu has Select All: %q", items)
		}
		chooseMenu(t, tt, ticket, "Copy r1")
		if got := tt.Clipboard(); got != "r1" {
			t.Fatalf("clipboard = %q", got)
		}
		chooseMenu(t, tt, ticket, "Copy link")
		if got, want := tt.Clipboard(), "handboard://view/"+fleetID+"/task/t1#r1"; got != want {
			t.Fatalf("clipboard = %q, want %q", got, want)
		}

		app := newApp(t, taskFixture(t))
		tt = sized(t, app, 1100, 760, dark)
		openTasks(t, tt, 1100)
		wanted(t, "task row menu", menuItems(t, tt, "task t1"), "Open", "Copy t1", "Copy link")
		chooseMenu(t, tt, "task t1", "Copy t1")
		if got := tt.Clipboard(); got != "t1" {
			t.Fatalf("clipboard = %q", got)
		}
		chooseMenu(t, tt, "task t1", "Copy link")
		if got, want := tt.Clipboard(), "handboard://view/"+fleetID+"/task/t1"; got != want {
			t.Fatalf("clipboard = %q, want %q", got, want)
		}
		chooseMenu(t, tt, "task t1", "Open")
		if app.Screen != desktop.TaskScreen || app.Ref != "t1" {
			t.Fatalf("Open left %v %q", app.Screen, app.Ref)
		}

		alerts := alertsApp(t, withAlerts(goldenFixture(t)))
		att := sized(t, alerts, 1100, 760, dark)
		att.Frame()
		wanted(t, "alert row menu", menuItems(t, att, "a3"), "Open", "Copy a3", "Copy link")
		chooseMenu(t, att, "a3", "Copy link")
		if got, want := att.Clipboard(), "handboard://view/"+fleetID+"/attempt/a3"; got != want {
			t.Fatalf("clipboard = %q, want %q", got, want)
		}
		wanted(t, "alert text menu", menuItems(t, att, "a3 failed"), "Open", "Copy a3", "Copy link", "Copy", "Select All")
	})
}

func TestSelectableTextMenusKeepCopyAndSelectAll(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		tt := sized(t, newApp(t, taskFixture(t)), 1100, 760, dark)
		openTasks(t, tt, 1100)
		items := menuItems(t, tt, "t1")
		wanted(t, "task cell menu", items, "Open", "Copy t1", "Copy link")
		if slices.Contains(items, "-") {
			t.Fatalf("a non-selectable task cell menu has a trailing separator: %q", items)
		}

		att := sized(t, alertsApp(t, withAlerts(goldenFixture(t))), 1100, 760, dark)
		att.Frame()
		wanted(t, "alert kind menu", menuItems(t, att, "attempt.failed"), "Open", "Copy a3", "Copy link", "Copy", "Select All")

		f := goldenFixture(t)
		td := f.task[fleetID]
		td.Unread = nil
		f.task[fleetID] = td
		app := newApp(t, f)
		mt := sized(t, app, 1100, 1300, dark)
		app.OpenRef("t1")
		mt.Frame()
		wanted(t, "decision headline menu", menuItems(t, mt, "Rename the helper?"), "Open", "Copy d0", "Copy", "Select All")
		wanted(t, "report summary menu", menuItems(t, mt, "Cookie fixed"), "Open", "Copy r1", "Copy link", "Copy", "Select All")
	})
}

func TestRightClickOnADocLinkAndAFolderRow(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		f := docFixture(t)
		hand := installFakeHand(t)
		f.fleets[0].Home = hand.home
		app := newApp(t, f)
		tt := sized(t, app, 1100, 760, dark)
		app.OpenDoc("reports/t1/design.md")
		frames(tt)
		items := menuItems(t, tt, "API notes")
		wanted(t, "doc link menu", items, "API notes", "export notes", "Copy", "Select All")
		chooseMenu(t, tt, "API notes", "API notes", "Copy path")
		if got, want := tt.Clipboard(), filepath.Join(hand.home, "reports", "t1", "notes.txt"); got != want {
			t.Fatalf("clipboard = %q, want %q", got, want)
		}
		chooseMenu(t, tt, "API notes", "API notes", "Open")
		if desktop.DocShown(app) != "reports/t1/notes.txt" {
			t.Fatalf("doc = %q", desktop.DocShown(app))
		}
		app.OpenDoc("reports/t1")
		frames(tt)
		wanted(t, "folder row menu", menuItems(t, tt, "design.md"), "Open", "Copy path")
		chooseMenu(t, tt, "design.md", "Copy path")
		if got, want := tt.Clipboard(), filepath.Join(hand.home, "reports", "t1", "design.md"); got != want {
			t.Fatalf("clipboard = %q, want %q", got, want)
		}
	})
}

func TestRightClickOnAReferenceStyleLink(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		f := goldenFixture(t)
		tl := f.timeline[fleetID]
		tl.Entries = []desktop.Entry{supervisor("See [notes][n].\n\n[n]: https://example.com/notes")}
		f.timeline[fleetID] = tl
		tt := sized(t, newApp(t, f), 1100, 760, dark)
		frames(tt)
		wanted(t, "reference link menu", menuItems(t, tt, "notes"), "Open", "Copy link", "Copy", "Select All")
		chooseMenu(t, tt, "notes", "Copy link")
		if got := tt.Clipboard(); got != "https://example.com/notes" {
			t.Fatalf("clipboard = %q", got)
		}
	})
}

func TestRightClickOnARejectedSchemeDoesNotOfferOpen(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		f := goldenFixture(t)
		tl := f.timeline[fleetID]
		tl.Entries = []desktop.Entry{supervisor("See [bad](javascript:alert(1)) now.")}
		f.timeline[fleetID] = tl
		tt := sized(t, newApp(t, f), 1100, 760, dark)
		frames(tt)
		items := menuItems(t, tt, "bad")
		wanted(t, "rejected scheme menu", items, "Copy link", "Copy", "Select All")
		if slices.Contains(items, "Open") {
			t.Fatalf("a rejected scheme offers Open: %q", items)
		}
		chooseMenu(t, tt, "bad", "Copy link")
		if got := tt.Clipboard(); got != "javascript:alert(1)" {
			t.Fatalf("clipboard = %q", got)
		}
	})
}

func TestRightClickReportRefsInMarkdownAndAlertsCopyLink(t *testing.T) {
	themes(t, func(t *testing.T, dark bool, _ string) {
		f := goldenFixture(t)
		tl := f.timeline[fleetID]
		tl.Entries = []desktop.Entry{supervisor("See r1 now.")}
		f.timeline[fleetID] = tl
		tt := sized(t, newApp(t, f), 1100, 760, dark)
		frames(tt)
		wanted(t, "report link menu", menuItems(t, tt, "See r1 now."), "Open", "Copy r1", "Copy link", "Copy", "Select All")
		chooseMenu(t, tt, "See r1 now.", "Copy link")
		if got, want := tt.Clipboard(), "handboard://view/"+fleetID+"/task/t1#r1"; got != want {
			t.Fatalf("clipboard = %q, want %q", got, want)
		}

		af := withAlerts(goldenFixture(t))
		data := af.alerts
		for i := range data.Alerts {
			if data.Alerts[i].Ref == "r2" {
				data.Alerts[i].Ref = "r1"
				data.Alerts[i].Text = "r1 filed"
			}
		}
		af.alerts = data
		att := sized(t, alertsApp(t, af), 1100, 760, dark)
		att.Frame()
		wanted(t, "report alert menu", menuItems(t, att, "r1"), "Open", "Copy r1", "Copy link")
		chooseMenu(t, att, "r1", "Copy link")
		if got, want := att.Clipboard(), "handboard://view/"+fleetID+"/task/t1#r1"; got != want {
			t.Fatalf("clipboard = %q, want %q", got, want)
		}
	})
}
