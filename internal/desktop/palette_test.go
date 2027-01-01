package desktop_test

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

func openGoTo(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if !tt.HasText("A ref like t12, a task title, or a document path.") {
		t.Fatalf("Ctrl K did not open the go-to box: %q", tt.Texts())
	}
}

func goTo(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	openGoTo(t, tt)
	tt.Type(text)
	tt.Frame()
}

func goldenApp(t *testing.T) (*desktop.App, *ui.Tester) {
	t.Helper()
	app := newApp(t, withDocs(t, goldenFixture(t)))
	tt := newTester(app)
	tt.Frame()
	return app, tt
}

func TestCtrlKTogglesTheGoToBoxAndEscapeClosesIt(t *testing.T) {
	_, tt := goldenApp(t)
	openGoTo(t, tt)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	mustNotText(t, tt, "A ref like t12, a task title, or a document path.")
	openGoTo(t, tt)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	mustNotText(t, tt, "A ref like t12, a task title, or a document path.")
}

func TestCtrlKDoesNothingWithoutABoard(t *testing.T) {
	app := newApp(t, noFleetsFixture())
	tt := newTester(app)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	mustNotText(t, tt, "A ref like t12, a task title, or a document path.")
	if tt.HasText(commandHintText) {
		t.Fatal("the go-to field shows with no fleet")
	}
}

func TestTheHeaderFieldOpensTheGoToBox(t *testing.T) {
	_, tt := goldenApp(t)
	click(t, tt, commandHintText)
	tt.Frame()
	mustText(t, tt, "A ref like t12, a task title, or a document path.")
}

func TestAnExactRefOpensItsPage(t *testing.T) {
	cases := []struct {
		typed string
		want  desktop.Screen
		ref   string
	}{
		{"t1", desktop.TaskScreen, "t1"},
		{"a2", desktop.AttemptScreen, "a2"},
		{"d1", desktop.DecisionScreen, "d1"},
	}
	for _, c := range cases {
		t.Run(c.typed, func(t *testing.T) {
			app, tt := goldenApp(t)
			goTo(t, tt, c.typed)
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if app.Screen != c.want || app.Ref != c.ref {
				t.Fatalf("screen %v ref %q", app.Screen, app.Ref)
			}
			if _, open := tt.Find("Go to"); open {
				t.Fatal("the go-to box stayed open after Enter")
			}
		})
	}
}

func TestARefThatIsNotListedStillOpens(t *testing.T) {
	app, tt := goldenApp(t)
	goTo(t, tt, "t77")
	mustText(t, tt, "Task t77")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Screen != desktop.TaskScreen || app.Ref != "t77" {
		t.Fatalf("screen %v ref %q", app.Screen, app.Ref)
	}
}

func TestCtrlKClosesTheBoxWhileARowHasFocus(t *testing.T) {
	_, tt := goldenApp(t)
	goTo(t, tt, "zzz")
	tt.Key(0, ui.KeyTab)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if _, open := tt.Find("Go to"); open {
		t.Fatal("Ctrl K left the box open with a row focused")
	}
}

func TestEnterRightAfterDownRunsTheLastRow(t *testing.T) {
	app, tt := goldenApp(t)
	goTo(t, tt, "zzz")
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	if app.Screen != desktop.TasksScreen || app.SearchQ != "zzz" {
		t.Fatalf("screen %v query %q", app.Screen, app.SearchQ)
	}
}

func TestATitleFragmentListsItsTaskAndOpensIt(t *testing.T) {
	app, tt := goldenApp(t)
	goTo(t, tt, "dark mode")
	mustText(t, tt, "Add dark mode toggle", "Search tasks for “dark mode”")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Screen != desktop.TaskScreen || app.Ref != "t5" {
		t.Fatalf("screen %v ref %q", app.Screen, app.Ref)
	}
}

func TestAPartialRefListsEveryRefThatStartsWithIt(t *testing.T) {
	_, tt := goldenApp(t)
	goTo(t, tt, "t")
	mustText(t, tt, "Fix login", "Write docs", "Rename the cookie")
}

func TestADocumentPathOpensTheDocument(t *testing.T) {
	app, tt := goldenApp(t)
	goTo(t, tt, "reports/t1/design.md")
	mustText(t, tt, "Document")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Screen != desktop.DocScreen {
		t.Fatalf("screen %v", app.Screen)
	}
}

func TestAPathThatLeavesTheFolderIsNotADocument(t *testing.T) {
	_, tt := goldenApp(t)
	goTo(t, tt, "../secret.md")
	mustNotText(t, tt, "Document")
}

func TestAPathWithASpaceIsNotADocument(t *testing.T) {
	_, tt := goldenApp(t)
	goTo(t, tt, "/some file")
	mustNotText(t, tt, "Document")
}

func TestPlainWordsAreNotADocument(t *testing.T) {
	_, tt := goldenApp(t)
	goTo(t, tt, "fix login")
	mustNotText(t, tt, "Document")
}

func TestTheLastRowSearchesTasks(t *testing.T) {
	app, tt := goldenApp(t)
	goTo(t, tt, "nothing like this")
	mustText(t, tt, "Search tasks for “nothing like this”")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Screen != desktop.TasksScreen || app.SearchQ != "nothing like this" {
		t.Fatalf("screen %v query %q", app.Screen, app.SearchQ)
	}
}

func TestArrowKeysMoveTheSelectionAndEnterRunsIt(t *testing.T) {
	app, tt := goldenApp(t)
	goTo(t, tt, "t")
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyUp)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Screen != desktop.TaskScreen || app.Ref != "t2" {
		t.Fatalf("Down, Down, Up, Enter opened screen %v ref %q, want t2", app.Screen, app.Ref)
	}
}

func TestDownPastTheLastRowStopsThere(t *testing.T) {
	app, tt := goldenApp(t)
	goTo(t, tt, "zzz")
	for range 5 {
		tt.Key(0, ui.KeyDown)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Screen != desktop.TasksScreen || app.SearchQ != "zzz" {
		t.Fatalf("screen %v query %q", app.Screen, app.SearchQ)
	}
}

func TestUpAtTheFirstRowStaysOnIt(t *testing.T) {
	app, tt := goldenApp(t)
	goTo(t, tt, "t5")
	tt.Key(0, ui.KeyUp)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Screen != desktop.TaskScreen || app.Ref != "t5" {
		t.Fatalf("screen %v ref %q", app.Screen, app.Ref)
	}
}

func TestClickingARowRunsIt(t *testing.T) {
	app, tt := goldenApp(t)
	goTo(t, tt, "t")
	click(t, tt, "Task t3 Docs")
	tt.Frame()
	if app.Screen != desktop.TaskScreen || app.Ref != "t3" {
		t.Fatalf("screen %v ref %q", app.Screen, app.Ref)
	}
}

func TestPageKeysDoNothingWhileTheBoxIsOpen(t *testing.T) {
	app, tt := goldenApp(t)
	openGoTo(t, tt)
	tt.Key(ui.Ctrl, ui.Key2)
	tt.Frame()
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("a page key under the box went to screen %v", app.Screen)
	}
}

func TestEnterWithNothingTypedRunsTheFirstEntry(t *testing.T) {
	app, tt := goldenApp(t)
	openGoTo(t, tt)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	mustNotText(t, tt, "A ref like t12, a task title, or a document path.")
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("screen %v", app.Screen)
	}
}

func TestAnEmptyBoxOffersPagesAndActions(t *testing.T) {
	app, tt := goldenApp(t)
	openGoTo(t, tt)
	mustText(t, tt, "Page Chat", "Page Tasks", "Page Skills", "Page Alerts", "Page Conversation",
		"Action Refresh now", "Action Refresh models", "Action Keyboard shortcuts", "Action New fleet")
	click(t, tt, "Page Tasks")
	tt.Frame()
	if app.Screen != desktop.TasksScreen {
		t.Fatalf("screen %v, want the tasks page", app.Screen)
	}
	if _, open := tt.Find("Go to"); open {
		t.Fatal("the go-to box stayed open after a row ran")
	}
}

func TestTheEmptyBoxFitsTheMinimumWindow(t *testing.T) {
	app, _, _ := osApp(t, withDocs(t, goldenFixture(t)), func(a *desktop.App) {
		a.Notify = true
		a.NotifyOK = func() bool { return true }
		a.RemoteOff = "Remote fleets are not supported here."
	})
	tt := sized(t, app, 1100, 480, false)
	openGoTo(t, tt)
	panel, ok := tt.Find("Go to")
	if !ok {
		t.Fatal("no go-to panel")
	}
	if panel.X < 0 || panel.Y < 0 || panel.X+panel.W > 1100 || panel.Y+panel.H > 480 {
		t.Fatalf("go-to panel %v is outside the 1100x480 window", panel)
	}
	labels := []string{
		"Page Chat", "Page Tasks", "Page Skills", "Page Alerts", "Page Conversation", "Page Accounts", "Page Companion",
		"Action Refresh now", "Action Refresh models", "Action Notify when a screen is blocked (on)",
		"Action Keyboard shortcuts", "Action New fleet", "Action Connect remote fleet",
	}
	seen := map[string]bool{}
	x, y := panel.X+panel.W/2, panel.Y+panel.H/2
	for range 12 {
		for _, label := range labels {
			if seen[label] {
				continue
			}
			r, ok := tt.Find(label)
			if ok && r.H >= kit.RowSM-0.5 && r.X >= 0 && r.Y >= 0 && r.X+r.W <= 1100 && r.Y+r.H <= 480 {
				seen[label] = true
			}
		}
		if len(seen) == len(labels) {
			break
		}
		tt.Scroll(x, y, 0, kit.RowSM)
		tt.Frame()
	}
	for _, label := range labels {
		if !seen[label] {
			t.Errorf("%q never showed at full height inside the 1100x480 window; texts %q", label, tt.Texts())
		}
	}
}

func TestAPageNameInTheBoxOpensThatPage(t *testing.T) {
	app, tt := goldenApp(t)
	goTo(t, tt, "tasks")
	mustText(t, tt, "Page Tasks")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Screen != desktop.TasksScreen {
		t.Fatalf("screen %v, want the tasks page", app.Screen)
	}
}

func TestAnActionNameInTheBoxRunsThatAction(t *testing.T) {
	app, tt := goldenApp(t)
	goTo(t, tt, "keyboard")
	mustText(t, tt, "Action Keyboard shortcuts")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	mustText(t, tt, "Go to a ref, a title or a document", "In the go-to box")
	if _, open := tt.Find("Go to"); open {
		t.Fatal("the go-to box stayed open after the action ran")
	}
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("screen %v after opening the shortcuts", app.Screen)
	}
}

func withReportDoc(t *testing.T) *fixture {
	t.Helper()
	f := withDocs(t, goldenFixture(t))
	d := f.docs["reports/t1/design.md"]
	d.Path, d.Name = "reports/t1/report.md", "report.md"
	f.docs["reports/t1/report.md"] = d
	f.docBytes["reports/t1/report.md"] = f.docBytes["reports/t1/design.md"]
	return f
}

func TestTheBoxFindsARecentDocumentByFileName(t *testing.T) {
	f := withReportDoc(t)
	app := newApp(t, f)
	tt := newTester(app)
	tt.Frame()
	app.OpenDoc("reports/t1/report.md")
	tt.Frame()
	app.Show(desktop.BoardScreen)
	tt.Frame()
	goTo(t, tt, "report.md")
	mustText(t, tt, "Document doc reports/t1/report.md")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Screen != desktop.DocScreen || app.Ref != "reports/t1/report.md" {
		t.Fatalf("screen %v ref %q after opening the recent document", app.Screen, app.Ref)
	}
}

func TestAPartialRecentPathOpensTheRecentDocument(t *testing.T) {
	f := withReportDoc(t)
	app := newApp(t, f)
	tt := newTester(app)
	tt.Frame()
	app.OpenDoc("reports/t1/report.md")
	tt.Frame()
	app.Show(desktop.BoardScreen)
	tt.Frame()
	goTo(t, tt, "reports/t1/rep")
	mustText(t, tt, "Document doc reports/t1/report.md")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Screen != desktop.DocScreen || app.Ref != "reports/t1/report.md" {
		t.Fatalf("screen %v ref %q after opening the partial recent path", app.Screen, app.Ref)
	}
}

func TestAFailedDocumentOpenIsNotRemembered(t *testing.T) {
	f := withDocs(t, goldenFixture(t))
	f.docErr["reports/t1/nope.md"] = &desktop.APIError{Status: 404, Code: "not_found", Message: "there is no file or folder at this path"}
	f.docErr["reports/t1/private.md"] = &desktop.APIError{Status: 403, Code: "forbidden", Message: "the Board does not show this file"}
	app := newApp(t, f)
	tt := newTester(app)
	tt.Frame()
	for _, rel := range []string{"reports/t1/nope.md", "reports/t1/private.md"} {
		app.OpenDoc(rel)
		tt.Frame()
		app.Show(desktop.BoardScreen)
		tt.Frame()
	}
	for _, name := range []string{"nope.md", "private.md"} {
		goTo(t, tt, name)
		mustNotText(t, tt, "Document doc reports/t1/"+name)
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
	}
}

func TestADeletedRecentDocumentIsDroppedOnAFailedLoad(t *testing.T) {
	f := withDocs(t, goldenFixture(t))
	app := newApp(t, f)
	tt := newTester(app)
	tt.Frame()
	app.OpenDoc("reports/t1/design.md")
	tt.Frame()
	f.docErr["reports/t1/design.md"] = &desktop.APIError{Status: 404, Code: "not_found", Message: "there is no file or folder at this path"}
	app.Show(desktop.BoardScreen)
	tt.Frame()
	app.OpenDoc("reports/t1/design.md")
	tt.Frame()
	app.Show(desktop.BoardScreen)
	tt.Frame()
	goTo(t, tt, "design.md")
	mustNotText(t, tt, "Document doc reports/t1/design.md")
}

func TestTheEmptyBoxScrollsTheSelectedRowIntoView(t *testing.T) {
	app, _, _ := osApp(t, withDocs(t, goldenFixture(t)), func(a *desktop.App) {
		a.Notify = true
		a.NotifyOK = func() bool { return true }
		a.RemoteOff = "Remote fleets are not supported here."
	})
	tt := sized(t, app, 1100, 480, false)
	openGoTo(t, tt)
	for range 12 {
		tt.Key(0, ui.KeyDown)
		tt.Frame()
	}
	r, ok := tt.Find("Action Connect remote fleet")
	if !ok || r.H < kit.RowSM-0.5 || r.Y < 0 || r.Y+r.H > 480 {
		t.Fatalf("the selected last row is at %v, want full height inside the 1100x480 window", r)
	}
}

func TestAStaleDocumentLoadDoesNotRememberTheNextRef(t *testing.T) {
	f := withDocs(t, goldenFixture(t))
	app := newApp(t, f)
	posted := make(chan func(), 16)
	app.Post = func(fn func()) { posted <- fn }
	tt := newTester(app)
	app.OpenDoc("reports/t1/design.md")
	docApply := <-posted
	app.OpenRef("t1")
	docApply()
	tt.Frame()
	goTo(t, tt, "t1")
	mustText(t, tt, "Task t1 Fix login")
	mustNotText(t, tt, "Document doc t1")
}

func TestTheNotifyActionShowsItsState(t *testing.T) {
	app, _, _ := osApp(t, withDocs(t, goldenFixture(t)), func(a *desktop.App) {
		a.Notify = true
		a.NotifyOK = func() bool { return true }
	})
	tt := newTester(app)
	openGoTo(t, tt)
	mustText(t, tt, "Action Notify when a screen is blocked (on)")
	click(t, tt, "Action Notify when a screen is blocked (on)")
	tt.Frame()
	openGoTo(t, tt)
	mustText(t, tt, "Action Notify when a screen is blocked (off)")
}

func TestTheShortcutSheetListsTheGoToKeys(t *testing.T) {
	_, tt := goldenApp(t)
	tt.TypeKey(ui.Shift, ui.KeySlash, "?")
	tt.Frame()
	mustText(t, tt, "Go to a ref, a title or a document", "In the go-to box")
}

func TestEachHeaderTabOpensItsPage(t *testing.T) {
	tabs := []struct {
		label string
		want  desktop.Screen
	}{
		{"Tasks", desktop.TasksScreen},
		{"Skills", desktop.SkillsScreen},
		{"Alerts", desktop.AlertsScreen},
		{"Conversation", desktop.HistoryScreen},
		{"Accounts", desktop.AccountsScreen},
		{"Companion", desktop.PhoneScreen},
		{"Chat", desktop.BoardScreen},
	}
	app, tt := goldenApp(t)
	for _, c := range tabs {
		click(t, tt, c.label)
		tt.Frame()
		if app.Screen != c.want {
			t.Fatalf("%s: screen %v", c.label, app.Screen)
		}
	}
}

func TestTheCompanionTabIsNotOnARemoteFleet(t *testing.T) {
	_, tt := remoteGolden(t)
	tt.Frame()
	if hasMark(tt, "Companion") {
		t.Fatal("a remote fleet has a Companion tab")
	}
	if !hasMark(tt, "Tasks") {
		t.Fatalf("no Tasks tab: %q", tt.Texts())
	}
}

func TestTheSidebarHoldsTheFleetsAndThePagesAtItsOwnWidth(t *testing.T) {
	inBothThemes(t, "1100", func(t *testing.T, dark bool) {
		app, _ := goldenApp(t)
		tt := sized(t, app, 1100, 760, dark)
		tt.Frame()
		side, ok := tt.Find("Sidebar")
		if !ok {
			t.Fatalf("no sidebar in %q", tt.Texts())
		}
		if side.W != kit.SidebarWidth || side.X != 0 {
			t.Fatalf("the sidebar is %v", side)
		}
		mustText(t, tt, "Go to", "Fleets", "golden", "Chat", "Tasks", "Skills", "Alerts", "This computer", "Companion")
		for _, name := range []string{"Tasks", "Skills", "Alerts", "Conversation", "Companion", "New fleet"} {
			el, ok := tt.Find(name)
			if !ok {
				t.Fatalf("no %s", name)
			}
			if el.X+el.W > side.W {
				t.Fatalf("%s is at %v, outside the sidebar", name, el)
			}
		}
	})
}

func TestScenesGoToEmpty(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			app := newApp(t, withDocs(t, goldenFixture(t)))
			tt := sized(t, app, windowWidth, windowHeight, dark)
			tt.Frame()
			tt.Key(ui.Cmd, ui.KeyK)
			tt.Frame()
			mustText(t, tt, "Page Chat", "Action Keyboard shortcuts")
			shot(t, tt, "158-go-to-empty-1100x760-"+theme(dark))
		})
	}
}

func TestScenesGoToFileName(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			f := withDocs(t, goldenFixture(t))
			d := f.docs["reports/t1/design.md"]
			d.Path, d.Name = "reports/t1/report.md", "report.md"
			f.docs["reports/t1/report.md"] = d
			f.docBytes["reports/t1/report.md"] = f.docBytes["reports/t1/design.md"]
			app := newApp(t, f)
			tt := sized(t, app, windowWidth, windowHeight, dark)
			tt.Frame()
			app.OpenDoc("reports/t1/report.md")
			tt.Frame()
			app.Show(desktop.BoardScreen)
			tt.Frame()
			tt.Key(ui.Cmd, ui.KeyK)
			tt.Type("report.md")
			tt.Frame()
			mustText(t, tt, "Document doc reports/t1/report.md")
			shot(t, tt, "159-go-to-file-1100x760-"+theme(dark))
		})
	}
}

func TestScenesGoTo(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			app := newApp(t, withDocs(t, goldenFixture(t)))
			tt := sized(t, app, windowWidth, windowHeight, dark)
			tt.Frame()
			tt.Key(ui.Cmd, ui.KeyK)
			tt.Type("t")
			tt.Key(0, ui.KeyDown)
			tt.Frame()
			mustText(t, tt, "Fix login", "Search tasks for “t”")
			shot(t, tt, "156-go-to-1100x760-"+theme(dark))
		})
	}
}

func TestScenesColumnsAtTheBreakpoint(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			app := newApp(t, withDocs(t, goldenFixture(t)))
			tt := sized(t, app, kit.BoardWidth, windowHeight, dark)
			tt.Frame()
			side, ok := tt.Find("Sidebar")
			message, sent := tt.Find("Message the supervisor")
			first, listed := tt.Find("Decision d1: " + decisionTitle)
			if !ok || !sent || !listed || message.X < side.X+side.W || message.X+message.W > kit.BoardWidth-kit.ListWidth || first.X < kit.BoardWidth-kit.ListWidth {
				t.Fatalf("the columns cross: sidebar %v, message %v, first need %v", side, message, first)
			}
			shotSized(t, tt, "157-columns-900x760-"+theme(dark), kit.BoardWidth, windowHeight)
		})
	}
}

func bulkApp(t *testing.T) (*desktop.App, *ui.Tester) {
	t.Helper()
	f := withDocs(t, goldenFixture(t))
	ts := f.tasks[fleetID]
	for i := 101; i <= 110; i++ {
		ts.Groups[0].Tasks = append(ts.Groups[0].Tasks, desktop.TaskRow{Ref: fmt.Sprintf("t%d", i), Title: fmt.Sprintf("Bulk %d", i)})
	}
	f.tasks[fleetID] = ts
	app := newApp(t, f)
	tt := newTester(app)
	tt.Frame()
	return app, tt
}

const commandHintText = "Go to…"

func matchRows(tt *ui.Tester) []string {
	texts := tt.Texts()
	for i, s := range texts {
		if s == "Matches" {
			var rows []string
			for j := i + 1; j+3 < len(texts); j++ {
				if texts[j] == texts[j+3]+" "+texts[j+1]+" "+texts[j+2] {
					rows = append(rows, texts[j])
					j += 3
				}
			}
			return rows
		}
	}
	return nil
}

func TestARefListsItsTaskOnce(t *testing.T) {
	_, tt := goldenApp(t)
	goTo(t, tt, "t5")
	mustText(t, tt, "Task t5 Add dark mode toggle")
	if rows := matchRows(tt); len(rows) != 2 {
		t.Fatalf("t5 lists %q", rows)
	}
}

func TestMoreMatchesThanRowsAreCappedAndSearchStaysLast(t *testing.T) {
	_, tt := bulkApp(t)
	goTo(t, tt, "t1")
	rows := matchRows(tt)
	if len(rows) != 8 || rows[7] != "Tasks find Search tasks for “t1”" {
		t.Fatalf("t1 lists %q", rows)
	}
}

func TestTheQueryIsTrimmedAndFoldedToLowerCase(t *testing.T) {
	for _, q := range []string{" t5", "T5", "t5 "} {
		_, tt := goldenApp(t)
		goTo(t, tt, q)
		mustText(t, tt, "Task t5 Add dark mode toggle")
	}
}

func TestEnterInTheSameFrameAsTheTypingRunsTheTypedQuery(t *testing.T) {
	app, tt := goldenApp(t)
	openGoTo(t, tt)
	tt.Type("t5")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Screen != desktop.TaskScreen || app.Ref != "t5" {
		t.Fatalf("screen %v ref %q", app.Screen, app.Ref)
	}
}

func TestTheGoToFieldIsHiddenWhileAFormIsOpen(t *testing.T) {
	spy, p := &newFleetSpy{}, &folderPicker{}
	_, tt := railApp(t, spy, p)
	if !tt.HasText(commandHintText) {
		t.Fatal("no go-to field before the form")
	}
	click(t, tt, "New fleet")
	tt.Frame()
	if tt.HasText(commandHintText) {
		t.Fatal("the go-to field shows under the New fleet form")
	}
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	mustNotText(t, tt, "A ref like t12, a task title, or a document path.")
}

func TestCtrlKOpensNothingOnTheNarrowLayout(t *testing.T) {
	_, tt := goldenApp(t)
	tt.SetSize(899, 760)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	mustNotText(t, tt, "A ref like t12, a task title, or a document path.")
	if tt.HasText(commandHintText) {
		t.Fatal("the go-to field shows on the narrow layout")
	}
}
