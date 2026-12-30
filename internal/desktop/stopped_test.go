package desktop_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

var errStopped = errors.New("dial tcp 127.0.0.1:34285: connect: connection refused")

func polledApp(t *testing.T, f *fixture, width int) (*desktop.App, *ui.Tester, *fakeClock) {
	t.Helper()
	app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	draftDir(t, app)
	clock := newFakeClock()
	app.Clock, app.Now = clock, clock.Now
	app.Boot()
	app.StartRefresh()
	return app, newTesterAt(app, width, 900), clock
}

func inBothThemes(t *testing.T, name string, run func(t *testing.T, dark bool)) {
	t.Helper()
	for _, dark := range []bool{false, true} {
		theme := " light"
		if dark {
			theme = " dark"
		}
		t.Run(name+theme, func(t *testing.T) { run(t, dark) })
	}
}

func pressWithKeys(t *testing.T, tt *ui.Tester, label, around string) {
	t.Helper()
	for range 200 {
		tt.Key(0, ui.KeyTab)
		if tt.Focused(label) && !tt.Focused(around) {
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			return
		}
	}
	t.Fatalf("Tab never reached %q in %q", label, tt.Texts())
}

func TestAStoppedBoardKeepsItsTickets(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width int
		act   func(app *desktop.App)
	}{
		{"retry", 1400, (*desktop.App).Retry},
		{"refresh", 1400, (*desktop.App).Refresh},
		{"another section and back", 1400, func(app *desktop.App) {
			app.Show(desktop.SkillsScreen)
			app.Show(desktop.BoardScreen)
		}},
		{"a document closed", 1400, func(app *desktop.App) {
			app.OpenDoc("reports/t2/design.md")
			app.CloseViewer()
		}},
		{"retry, narrow", 400, (*desktop.App).Retry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := goldenFixture(t)
			app, tt, _ := polledApp(t, f, tc.width)
			title := app.Status.Needs.Items[0].Title
			wide, tabs := tc.width > 900, 0
			if !wide {
				click(t, tt, "Needs")
				tt.Frame()
				tabs = 2
			}
			mustText(t, tt, title)
			if wide {
				mustText(t, tt, "since the turn began")
			}
			f.fail = errStopped
			tc.act(app)
			tt.Frame()
			bothThemes(tt, func() {
				mustText(t, tt, "The board could not be read", "Retry", "Stale · retrying", title)
				mustNotText(t, tt, "Reading the board")
				mustNotText(t, tt, "since the turn began")
				if countExact(tt, "live") != 0 || countExact(tt, "Working") != tabs {
					t.Errorf("a stopped board still says the supervisor works: %q", tt.Texts())
				}
			})
			f.fail = nil
			pressWithKeys(t, tt, "Retry", "The board could not be read")
			mustText(t, tt, title)
			mustNotText(t, tt, "The board could not be read")
			mustNotText(t, tt, "Stale · retrying")
			if wide {
				mustText(t, tt, "since the turn began")
			}
			if countExact(tt, "Working") == tabs {
				t.Errorf("the working mark did not come back: %q", tt.Texts())
			}
		})
	}
}

func TestAStoppedBoardIsNeverAllClear(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width int
		act   func(app *desktop.App, clock *fakeClock)
	}{
		{"a poll", 1400, func(_ *desktop.App, clock *fakeClock) { clock.Advance(time.Minute) }},
		{"a poll, narrow", 400, func(_ *desktop.App, clock *fakeClock) { clock.Advance(time.Minute) }},
		{"a retry", 1400, func(app *desktop.App, _ *fakeClock) { app.Retry() }},
		{"a retry, narrow", 400, func(app *desktop.App, _ *fakeClock) { app.Retry() }},
	} {
		inBothThemes(t, tc.name, func(t *testing.T, dark bool) {
			f := emptyFixture()
			app, tt, clock := polledApp(t, f, tc.width)
			tt.SetDark(dark)
			app.Tab = "needs"
			tt.Frame()
			mustText(t, tt, "All clear")
			f.fail = errStopped
			tc.act(app, clock)
			tt.Frame()
			mustText(t, tt, "Stale · retrying", "The board could not be read", "Retry")
			mustNotText(t, tt, "All clear")
			mustNotText(t, tt, "Reading the board")
			if tc.width < 900 {
				app.Tab = "tasks"
				tt.Frame()
				mustText(t, tt, "The board could not be read")
			}
			mustNotText(t, tt, "No tasks")
			mustNotText(t, tt, "Reading the tasks")
			app.Tab = "needs"
			posted := queued(app)
			answer := unanswered(t, f, posted, app.Retry)
			tt.Frame()
			mustNotText(t, tt, "All clear")
			answer()
			f.fail = nil
			app.Retry()
			allClear := func() bool {
				tt.Frame()
				return tt.HasText("All clear")
			}
			pumpUntil(t, posted, allClear)
			mustText(t, tt, "All clear")
			f.statusErr = errStopped
			pumpUntil(t, posted, func() bool {
				clock.Advance(desktop.FocusedRefresh)
				return !allClear()
			})
			mustNotText(t, tt, "All clear")
		})
	}
}

func TestAPageWhoseFirstReadFailsOffersRetry(t *testing.T) {
	for _, tc := range []struct {
		name string
		ref  string
		fail func(f *fixture)
		heal func(f *fixture)
		want string
	}{
		{"task, no board", "t1", func(f *fixture) { f.fail = errStopped }, func(f *fixture) { f.fail = nil }, "The page could not be read"},
		{"attempt, no board", "a1", func(f *fixture) { f.fail = errStopped }, func(f *fixture) { f.fail = nil }, "The page could not be read"},
		{"decision, no board", "d1", func(f *fixture) { f.fail = errStopped }, func(f *fixture) { f.fail = nil }, "The page could not be read"},
		{"task, board back without the page", "t1",
			func(f *fixture) { f.fail, f.taskErr, f.screenErr = errStopped, errStopped, errStopped },
			func(f *fixture) { f.taskErr, f.screenErr = nil, nil }, "The page could not be read"},
		{"alerts, board back without them", "",
			func(f *fixture) { f.fail, f.alertsErr, f.screenErr = errStopped, errStopped, errStopped },
			func(f *fixture) { f.alertsErr, f.screenErr = nil, nil }, "The board could not be read"},
	} {
		inBothThemes(t, tc.name, func(t *testing.T, dark bool) {
			f := withAlerts(goldenFixture(t))
			app, tt, clock := polledApp(t, f, 1400)
			tt.SetDark(dark)
			tc.fail(f)
			if tc.ref == "" {
				app.Show(desktop.AlertsScreen)
			} else {
				app.OpenRef(tc.ref)
			}
			check := func() {
				tt.Frame()
				mustText(t, tt, tc.want, errStopped.Error(), "Retry")
				mustNotText(t, tt, fmt.Sprintf("Reading %s…", tc.ref))
				mustNotText(t, tt, "Reading the alerts")
			}
			check()
			if f.taskErr != nil || f.alertsErr != nil {
				f.fail = nil
				clock.Advance(time.Minute)
				check()
			}
			f.fail = nil
			tc.heal(f)
			pressWithKeys(t, tt, "Retry", tc.want)
			mustNotText(t, tt, tc.want)
		})
	}
}

func TestAReadDocumentStaysWhenTheBoardStops(t *testing.T) {
	retry := func(t *testing.T, app *desktop.App, tt *ui.Tester) { app.Retry() }
	later := func(t *testing.T, _ *desktop.App, tt *ui.Tester) { click(t, tt, "Later") }
	for _, tc := range []struct {
		name  string
		stop  error
		first func(t *testing.T, app *desktop.App, tt *ui.Tester)
	}{
		{"the board stops", errStopped, retry},
		{"only the document read fails", nil, retry},
		{"the next lines cannot be read", errStopped, later},
	} {
		inBothThemes(t, tc.name, func(t *testing.T, dark bool) {
			f := docFixture(t)
			app, tt, clock := polledApp(t, f, 1400)
			tt.SetDark(dark)
			const path = "reports/t1/notes.txt"
			app.OpenDoc(path)
			tt.Frame()
			const line = "line 2 of the export log"
			mustText(t, tt, line)
			f.fail, f.docErr[path] = tc.stop, errStopped
			kept := func() {
				t.Helper()
				tt.Frame()
				mustText(t, tt, line, "The page could not be read", errStopped.Error(), "Retry")
				mustNotText(t, tt, "Earlier")
			}
			tc.first(t, app, tt)
			kept()
			later(t, app, tt)
			kept()
			f.fail = nil
			delete(f.docErr, path)
			f.docLines[path] = []string{"line 1", "line 2 of the new log"}
			clock.Advance(time.Minute)
			tt.Frame()
			mustText(t, tt, "line 2 of the new log")
			mustNotText(t, tt, "The page could not be read")
			mustNotText(t, tt, "Stale · retrying")
			f.docErr[path] = &desktop.APIError{Status: 404, Code: "not_found", Message: "no such file"}
			app.Retry()
			tt.Frame()
			mustText(t, tt, "no such file")
			mustNotText(t, tt, "line 2 of the new log")
		})
	}
}

func TestAnAckThatReadsTheStatusEndsTheStaleMark(t *testing.T) {
	inBothThemes(t, "ack", func(t *testing.T, dark bool) {
		f := goldenFixture(t)
		app, tt, clock := polledApp(t, f, 1400)
		tt.SetDark(dark)
		f.statusErr = errStopped
		clock.Advance(desktop.FocusedRefresh)
		tt.Frame()
		mustText(t, tt, "Stale · retrying")
		f.statusErr = nil
		app.Ack("r1")
		tt.Frame()
		mustNotText(t, tt, "Stale · retrying")
		mustText(t, tt, "since the turn began")
	})
}

func TestTheTaskListStaysUnderItsError(t *testing.T) {
	inBothThemes(t, "tasks", func(t *testing.T, dark bool) {
		f := goldenFixture(t)
		app, tt, _ := polledApp(t, f, 1400)
		tt.SetDark(dark)
		app.Status.Needs.Items = nil
		title := app.Tasks.Groups[0].Tasks[0].Title
		f.tasksErr = errStopped
		st := f.status[fleetID]
		st.Needs = desktop.Needs{}
		f.status[fleetID] = st
		app.Retry()
		tt.Frame()
		mustText(t, tt, "The board could not be read", "Retry", title)
	})
}

func TestTheErrorCardCopiesTheStartCommand(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		ref   string
		card  string
		offer bool
	}{
		{"no board", desktop.ErrNoBoard, "", "The board could not be read", true},
		{"no board, an unread page", desktop.ErrNoBoard, "d1", "The page could not be read", true},
		{"a refused token", &desktop.APIError{Status: 401, Code: "unauthorized", Message: "no cookie"}, "", "", false},
		{"another failure", errStopped, "", "", false},
	} {
		inBothThemes(t, tc.name, func(t *testing.T, dark bool) {
			f := goldenFixture(t)
			app, tt, clock := polledApp(t, f, 1400)
			tt.SetDark(dark)
			f.fail = tc.err
			if tc.ref == "" {
				app.Retry()
			} else {
				app.OpenRef(tc.ref)
			}
			tt.Frame()
			if !tc.offer {
				mustNotText(t, tt, "Copy command")
				return
			}
			pressWithKeys(t, tt, "Copy command", tc.card)
			if got := tt.Clipboard(); got != "hand board start" {
				t.Errorf("copied %q", got)
			}
			mustText(t, tt, "Copied")
			tt.Advance(time.Minute)
			clock.Advance(time.Minute)
			tt.Frame()
			mustText(t, tt, "Copy command")
		})
	}
}

func TestScenesAStoppedBoard(t *testing.T) {
	stoppedScene(t, "217-board-stopped-1100x760", desktop.ErrNoBoard, (*desktop.App).Retry,
		"Stale · retrying", "The board could not be read", "Copy command", "Waiting on you")
}

func TestScenesAnUnreadPage(t *testing.T) {
	stoppedScene(t, "218-page-unread-1100x760", errStopped, func(app *desktop.App) { app.OpenRef("d1") },
		"The page could not be read", "Retry", "Close")
}

func stoppedScene(t *testing.T, name string, fail error, act func(*desktop.App), want ...string) {
	t.Helper()
	for _, dark := range []bool{false, true} {
		theme := "-light"
		if dark {
			theme = "-dark"
		}
		t.Run(name+theme, func(t *testing.T) {
			f := goldenFixture(t)
			app := newApp(t, f)
			f.fail = fail
			act(app)
			tt := sized(t, app, windowWidth, windowHeight, dark)
			mustText(t, tt, want...)
			shot(t, tt, name+theme)
		})
	}
}

func TestAFieldBeingWrittenKeepsTheKeys(t *testing.T) {
	const message, search = "Message the supervisor", "Search tasks"
	for _, tc := range []struct {
		name  string
		width int
		field string
		page  string
	}{
		{"ticket note, wide", 1100, "Note", ""},
		{"ticket note, narrow", 400, "Note", ""},
		{"decision page note", 1100, "Note", "d1"},
		{"chat message, wide", 1100, message, ""},
		{"chat message, narrow", 400, message, ""},
		{"task search", 1100, search, ""},
	} {
		inBothThemes(t, tc.name, func(t *testing.T, dark bool) {
			h := holding(t, tc.width, 760, decisionNeed("d1"), otherWorker("a7"))
			h.tt.SetDark(dark)
			h.app.Clock = h.clock
			h.app.StartRefresh()
			written := func() string { return h.app.AnswerNote }
			switch tc.field {
			case message:
				written = func() string { return h.app.Draft }
				if tc.width < 900 {
					click(t, h.tt, "Chat")
				}
				click(t, h.tt, message)
				h.tt.Type("keep it")
				h.wait()
			case search:
				written = func() string { return h.app.SearchQ }
				h.app.Show(desktop.TasksScreen)
				h.wait()
				click(t, h.tt, search)
				h.tt.Type("keep it")
				h.wait()
			default:
				if tc.page != "" {
					h.app.OpenRef(tc.page)
					h.wait()
				}
				h.pick("yes", "keep it")
			}
			want := "keep it"
			keeps := func(when, text string) {
				t.Helper()
				h.wait()
				h.tt.Type(text)
				want += text
				h.wait()
				if !h.tt.Focused(tc.field) || written() != want {
					t.Fatalf("%s: focused=%v text=%q, want %q", when, h.tt.Focused(tc.field), written(), want)
				}
			}
			h.f.fail = errStopped
			h.clock.Advance(time.Minute)
			keeps("after a failed poll", " until")
			h.app.Retry()
			h.wait()
			if tc.page == "" && tc.field != search {
				mustText(t, h.tt, "The board could not be read")
			}
			keeps("under the error card", " 1")
			h.f.fail = nil
			h.clock.Advance(time.Minute)
			h.wait()
			mustNotText(t, h.tt, "The board could not be read")
			keeps("with the board back", " May")
			h.app.ActionErr = "no"
			keeps("under a failed action", " or")
			h.app.OpenErr = "no"
			keeps("under a link that did not open", " June")
			if tc.field != search {
				h.tt.SetSize(1500-tc.width, 760)
				keeps("in a window of another width", " 2")
			}
			h.tt.Key(0, ui.Key1)
			h.wait()
			for call := range h.f.calls {
				if strings.HasPrefix(call, "answer:") || strings.HasPrefix(call, "akeys:") {
					t.Fatalf("sent %q while text was being written", call)
				}
			}
		})
	}
	inBothThemes(t, "wide, narrow with a page open, wide", func(t *testing.T, dark bool) {
		h := holding(t, splitWidth, 760, decisionNeed("d1"), otherWorker("a7"))
		h.tt.SetDark(dark)
		h.app.Clock = h.clock
		h.app.StartRefresh()
		h.app.OpenRef("t1")
		h.wait()
		click(t, h.tt, message)
		h.tt.Type("later: ")
		h.wait()
		h.tt.SetSize(400, 760)
		h.wait()
		h.app.CloseViewer()
		h.wait()
		click(t, h.tt, "Needs")
		h.wait()
		h.pick("yes", "yes from March")
		h.tt.SetSize(splitWidth, 760)
		h.wait()
		h.tt.Type(" on, 1 shop only")
		h.wait()
		if !h.tt.Focused("Note") || h.app.AnswerNote != "yes from March on, 1 shop only" || h.app.Draft != "later: " {
			t.Fatalf("note focused=%v note=%q message=%q", h.tt.Focused("Note"), h.app.AnswerNote, h.app.Draft)
		}
	})
}

func TestARefusedTextDoesNotComeBack(t *testing.T) {
	inBothThemes(t, "later", func(t *testing.T, dark bool) {
		f := docFixture(t)
		app, tt, _ := polledApp(t, f, 1400)
		tt.SetDark(dark)
		const path, line = "reports/t1/notes.txt", "line 2 of the export log"
		app.OpenDoc(path)
		tt.Frame()
		mustText(t, tt, line)
		f.docErr[path] = &desktop.APIError{Status: 403, Code: "forbidden", Message: "not yours to read"}
		click(t, tt, "Later")
		mustText(t, tt, "not yours to read")
		f.fail, f.docErr[path] = errStopped, errStopped
		app.Retry()
		tt.Frame()
		mustText(t, tt, "The page could not be read")
		mustNotText(t, tt, line)
	})
}

func TestEarlierKeepsItsPlaceAfterAFailedRead(t *testing.T) {
	inBothThemes(t, "third part", func(t *testing.T, dark bool) {
		f := docFixture(t)
		const path = "reports/t1/notes.txt"
		lines := make([]string, 12)
		for i := range lines {
			lines[i] = fmt.Sprintf("row %d.", i+1)
		}
		f.docLines[path] = lines
		app, tt, _ := polledApp(t, f, 1400)
		tt.SetDark(dark)
		app.OpenDoc(path)
		tt.Frame()
		click(t, tt, "Later")
		click(t, tt, "Later")
		mustText(t, tt, "row 7.")
		f.fail, f.docErr[path] = errStopped, errStopped
		click(t, tt, "Later")
		f.fail = nil
		delete(f.docErr, path)
		app.Retry()
		tt.Frame()
		mustText(t, tt, "row 7.")
		click(t, tt, "Earlier")
		mustText(t, tt, "row 4.")
		mustNotText(t, tt, "row 7.")
	})
}

func TestANewStatusStartsItsWaitAgain(t *testing.T) {
	inBothThemes(t, "ack", func(t *testing.T, dark bool) {
		f := goldenFixture(t)
		app, tt, clock := polledApp(t, f, 1400)
		tt.SetDark(dark)
		f.statusErr = errStopped
		for range 4 {
			clock.Advance(time.Minute)
			tt.Frame()
		}
		f.statusErr = nil
		app.Ack("r1")
		tt.Frame()
		f.statusErr = errStopped
		clock.Advance(desktop.FocusedRefresh)
		tt.Frame()
		mustText(t, tt, "Stale · retrying")
		f.statusErr = nil
		for range 3 {
			clock.Advance(desktop.FocusedRefresh)
			tt.Frame()
		}
		mustNotText(t, tt, "Stale · retrying")
	})
}

func TestANewStatusLeavesTheStaleMarkOfAnotherRead(t *testing.T) {
	inBothThemes(t, "ack", func(t *testing.T, dark bool) {
		f := goldenFixture(t)
		app, tt, clock := polledApp(t, f, 1400)
		tt.SetDark(dark)
		f.statusErr, f.screenErr = errStopped, errStopped
		clock.Advance(desktop.FocusedRefresh)
		tt.Frame()
		mustText(t, tt, "Stale · retrying")
		f.statusErr = nil
		app.Ack("r1")
		tt.Frame()
		mustText(t, tt, "Stale · retrying")
	})
}

func TestAFieldKeepsTheKeysWhenTheWindowChangesWidth(t *testing.T) {
	for _, tc := range []struct {
		field string
		app   func(t *testing.T) *desktop.App
		typed func(t *testing.T, app *desktop.App, tt *ui.Tester)
	}{
		{"Search tasks", func(t *testing.T) *desktop.App {
			app := newApp(t, goldenFixture(t))
			app.Show(desktop.TasksScreen)
			return app
		}, func(t *testing.T, app *desktop.App, tt *ui.Tester) {
			if app.SearchQ != "kiln" {
				t.Fatalf("the field reads %q", app.SearchQ)
			}
		}},
		{"Search the conversation", func(t *testing.T) *desktop.App { return historyApp(t, historyModel(t)) },
			func(t *testing.T, app *desktop.App, tt *ui.Tester) {
				tt.Key(0, ui.KeyEnter)
				tt.Frame()
				mustText(t, tt, "i7")
			}},
	} {
		inBothThemes(t, tc.field, func(t *testing.T, dark bool) {
			app := tc.app(t)
			tt := sized(t, app, 1400, 900, dark)
			click(t, tt, tc.field)
			tt.Type("ki")
			tt.SetSize(400, 900)
			tt.Type("l")
			tt.SetSize(1400, 900)
			tt.Type("n")
			tt.Frame()
			if !tt.Focused(tc.field) {
				t.Fatalf("the field lost the keys: %q", tt.Texts())
			}
			tc.typed(t, app, tt)
		})
	}
}
