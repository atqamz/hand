package desktop_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

func chooseMenu(t *testing.T, tt *ui.Tester, target, item string) {
	t.Helper()
	if err := tt.RightClick(target); err != nil {
		t.Fatalf("right-click %q: %v", target, err)
	}
	if items := tt.Menu(); !slices.Contains(items, item) {
		t.Fatalf("menu of %q = %q, want %q", target, items, item)
	}
	if err := tt.ChooseMenuItem(item); err != nil {
		t.Fatalf("choose %q on %q: %v", item, target, err)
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

func TestRightClickOnARefInMarkdownCopiesAndOpens(t *testing.T) {
	f := goldenFixture(t)
	tl := f.timeline[fleetID]
	tl.Entries = []desktop.Entry{supervisor("See t77 now.")}
	f.timeline[fleetID] = tl
	tt := sized(t, newApp(t, f), 1100, 760, false)
	frames(tt)
	items := menuItems(t, tt, "t77")
	for _, want := range []string{"Open", "Copy t77", "Copy link"} {
		if !slices.Contains(items, want) {
			t.Fatalf("menu = %q, want %q", items, want)
		}
	}
	chooseMenu(t, tt, "t77", "Copy t77")
	if got := tt.Clipboard(); got != "t77" {
		t.Fatalf("clipboard = %q", got)
	}
	chooseMenu(t, tt, "t77", "Copy link")
	if got, want := tt.Clipboard(), "handboard://view/"+fleetID+"/task/t77"; got != want {
		t.Fatalf("clipboard = %q, want %q", got, want)
	}
	app := newApp(t, f)
	tt = sized(t, app, 1100, 760, false)
	frames(tt)
	chooseMenu(t, tt, "t77", "Open")
	if app.Screen != desktop.TaskScreen || app.Ref != "t77" {
		t.Fatalf("Open left %v %q", app.Screen, app.Ref)
	}
}

func TestRightClickOnPlainTextRefsAndURLs(t *testing.T) {
	f := goldenFixture(t)
	tl := f.timeline[fleetID]
	tl.Entries = []desktop.Entry{operator("See a88 and https://example.com/x now.")}
	f.timeline[fleetID] = tl
	tt := sized(t, newApp(t, f), 1100, 760, false)
	frames(tt)
	items := menuItems(t, tt, "a88")
	for _, want := range []string{"Open", "Copy a88", "Copy link"} {
		if !slices.Contains(items, want) {
			t.Fatalf("ref menu = %q, want %q", items, want)
		}
	}
	chooseMenu(t, tt, "a88", "Copy link")
	if got, want := tt.Clipboard(), "handboard://view/"+fleetID+"/attempt/a88"; got != want {
		t.Fatalf("clipboard = %q, want %q", got, want)
	}
	items = menuItems(t, tt, "https://example.com/x")
	for _, want := range []string{"Open", "Copy link"} {
		if !slices.Contains(items, want) {
			t.Fatalf("url menu = %q, want %q", items, want)
		}
	}
	chooseMenu(t, tt, "https://example.com/x", "Copy link")
	if got := tt.Clipboard(); got != "https://example.com/x" {
		t.Fatalf("clipboard = %q", got)
	}
}

func TestRightClickOnAURLAndAPathLink(t *testing.T) {
	linkText := "See https://example.com/x and `reports/t1/design.md` now."
	f := pathFixture(t, map[string]string{"reports/t1/design.md": "reports/t1/design.md"}, supervisor(linkText))
	app, tt := pathApp(t, f, pathSizes[0])
	frames(tt)
	items := menuItems(t, tt, "https://example.com/x")
	for _, want := range []string{"Open", "Copy link"} {
		if !slices.Contains(items, want) {
			t.Fatalf("url menu = %q, want %q", items, want)
		}
	}
	chooseMenu(t, tt, "https://example.com/x", "Copy link")
	if got := tt.Clipboard(); got != "https://example.com/x" {
		t.Fatalf("clipboard = %q", got)
	}
	items = menuItems(t, tt, "reports/t1/design.md")
	for _, want := range []string{"Open", "Copy path"} {
		if !slices.Contains(items, want) {
			t.Fatalf("path menu = %q, want %q", items, want)
		}
	}
	chooseMenu(t, tt, "reports/t1/design.md", "Copy path")
	if got, want := tt.Clipboard(), filepath.Join(f.fleets[0].Home, "reports", "t1", "design.md"); got != want {
		t.Fatalf("clipboard = %q, want %q", got, want)
	}
	chooseMenu(t, tt, "reports/t1/design.md", "Open")
	if desktop.DocShown(app) != "reports/t1/design.md" {
		t.Fatalf("doc = %q", desktop.DocShown(app))
	}
	app = newApp(t, pathFixture(t, map[string]string{"reports/t1/design.md": "reports/t1/design.md"}, supervisor(linkText)))
	tt = sized(t, app, 1100, 760, false)
	frames(tt)
	chooseMenu(t, tt, "https://example.com/x", "Open")
	if got := tt.OpenedURLs(); len(got) != 1 || got[0] != "https://example.com/x" {
		t.Fatalf("opened URL = %q", got)
	}
}

func TestRightClickOnATicketAndAListRow(t *testing.T) {
	f := withItems(t, reportAged("r1", 0))
	tt := sized(t, newApp(t, f), 1100, 760, false)
	tt.Frame()
	const ticket = "Report r1: Report r1"
	items := menuItems(t, tt, ticket)
	for _, want := range []string{"Open", "Copy r1", "Copy link"} {
		if !slices.Contains(items, want) {
			t.Fatalf("ticket menu = %q, want %q", items, want)
		}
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
	tt = sized(t, app, 1100, 760, false)
	tt.Frame()
	items = menuItems(t, tt, "task t1")
	for _, want := range []string{"Open", "Copy t1", "Copy link"} {
		if !slices.Contains(items, want) {
			t.Fatalf("task row menu = %q, want %q", items, want)
		}
	}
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
	att := sized(t, alerts, 1100, 760, false)
	att.Frame()
	items = menuItems(t, att, "a3")
	for _, want := range []string{"Open", "Copy a3", "Copy link"} {
		if !slices.Contains(items, want) {
			t.Fatalf("alert row menu = %q, want %q", items, want)
		}
	}
	chooseMenu(t, att, "a3", "Copy link")
	if got, want := att.Clipboard(), "handboard://view/"+fleetID+"/attempt/a3"; got != want {
		t.Fatalf("clipboard = %q, want %q", got, want)
	}
}

func TestRightClickOnADocLinkAndAFolderRow(t *testing.T) {
	f := docFixture(t)
	hand := installFakeHand(t)
	f.fleets[0].Home = hand.home
	app := newApp(t, f)
	tt := sized(t, app, 1100, 760, false)
	app.OpenDoc("reports/t1/design.md")
	frames(tt)
	items := menuItems(t, tt, "API notes")
	for _, want := range []string{"Open", "Copy path"} {
		if !slices.Contains(items, want) {
			t.Fatalf("doc link menu = %q, want %q", items, want)
		}
	}
	chooseMenu(t, tt, "API notes", "Copy path")
	if got, want := tt.Clipboard(), filepath.Join(hand.home, "reports", "t1", "notes.txt"); got != want {
		t.Fatalf("clipboard = %q, want %q", got, want)
	}
	chooseMenu(t, tt, "API notes", "Open")
	if desktop.DocShown(app) != "reports/t1/notes.txt" {
		t.Fatalf("doc = %q", desktop.DocShown(app))
	}
	app.OpenDoc("reports/t1")
	frames(tt)
	items = menuItems(t, tt, "design.md")
	for _, want := range []string{"Open", "Copy path"} {
		if !slices.Contains(items, want) {
			t.Fatalf("folder row menu = %q, want %q", items, want)
		}
	}
	chooseMenu(t, tt, "design.md", "Copy path")
	if got, want := tt.Clipboard(), filepath.Join(hand.home, "reports", "t1", "design.md"); got != want {
		t.Fatalf("clipboard = %q, want %q", got, want)
	}
}

func TestTheComposerKeyFocusesTheMessageBox(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := sized(t, app, 1100, 760, false)
	app.Show(desktop.TasksScreen)
	tt.Frame()
	tt.Key(0, ui.KeyM)
	tt.Frame()
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("M left %v", app.Screen)
	}
	if !tt.Focused("Message the supervisor") {
		t.Fatalf("M did not focus the composer: %q", tt.Texts())
	}
	click(t, tt, "Message the supervisor")
	tt.Type("m")
	tt.Type("m")
	tt.Frame()
	if app.Draft != "mm" {
		t.Fatalf("typing m in the composer made draft %q", app.Draft)
	}
	if !tt.Focused("Message the supervisor") {
		t.Fatal("typing m moved the focus")
	}
	found := false
	for _, row := range desktop.ShortcutRows() {
		if row.Does == "Focus the message box" && len(row.Caps) == 1 && slices.Equal(row.Caps[0], []string{"M"}) {
			found = true
		}
	}
	if !found {
		t.Fatal("the shortcut sheet lacks the composer key")
	}
}
