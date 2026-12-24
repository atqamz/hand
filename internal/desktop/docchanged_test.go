package desktop_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

const changedButton = "Changed, reload"

func pollTicks(tt *ui.Tester, clock *fakeClock, n int) {
	for range n {
		clock.Advance(desktop.FocusedRefresh)
		tt.Frame()
	}
}

func setDoc(f *fixture, path string, change func(d *desktop.Doc)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.docs[path]
	d.Entries = slices.Clone(d.Entries)
	change(&d)
	f.docs[path] = d
}

func TestAnOpenDocumentSaysThatItChanged(t *testing.T) {
	for _, tc := range []struct {
		name, path, title, before string
		change                    func(f *fixture)
		after                     string
		reread                    func(app *desktop.App)
	}{
		{"rewritten", designPath, "design.md", "Data flow", func(f *fixture) {
			setDoc(f, designPath, func(d *desktop.Doc) { d.At = at("2") })
			f.docBytes[designPath] = []byte("# Second draft\n")
		}, "Second draft", nil},
		{"read again by Retry", designPath, "design.md", "Data flow", func(f *fixture) {
			setDoc(f, designPath, func(d *desktop.Doc) { d.At = at("2") })
			f.docBytes[designPath] = []byte("# Second draft\n")
		}, "Second draft", (*desktop.App).Retry},
		{"rewritten within a second", designPath, "design.md", "Data flow", func(f *fixture) {
			setDoc(f, designPath, func(d *desktop.Doc) { d.Size++ })
			f.docBytes[designPath] = []byte("# Second draft\n")
		}, "Second draft", nil},
		{"removed", designPath, "design.md", "Data flow", func(f *fixture) {
			f.docErr[designPath] = &desktop.APIError{Status: 404, Code: "not_found", Message: "there is no file or folder at this path"}
		}, "there is no file or folder at this path", nil},
		{"a file in the folder rewritten", "reports/t1", "t1/", "120 B", func(f *fixture) {
			setDoc(f, "reports/t1", func(d *desktop.Doc) { d.Entries[2].Size = sz(300) })
		}, "300 B", nil},
	} {
		both(t, func(t *testing.T, dark bool) {
			f := docFixture(t)
			app, tt, clock := polledApp(t, f, windowWidth)
			tt.SetDark(dark)
			app.OpenDoc(tc.path)
			tt.Frame()
			pollTicks(tt, clock, 3)
			mustText(t, tt, tc.title, tc.before)
			mustNotText(t, tt, changedButton)
			f.fail = errors.New("the board stopped")
			pollTicks(tt, clock, 1)
			f.fail = nil
			f.docErr[tc.path] = errors.New("the connection was reset")
			pollTicks(tt, clock, 5)
			delete(f.docErr, tc.path)
			mustNotText(t, tt, changedButton)

			tc.change(f)
			pollTicks(tt, clock, 10)
			mustText(t, tt, changedButton, tc.before)
			said := 0
			for _, a := range tt.Announcements() {
				if a == tc.title+" changed" {
					said++
				}
			}
			if said != 1 {
				t.Errorf("%s: the change was announced %d times in %q", tc.name, said, tt.Announcements())
			}
			if tc.reread != nil {
				tc.reread(app)
				tt.Frame()
			} else {
				pressWithKeys(t, tt, changedButton, "Close the viewer")
				if !tt.Focused("The page") {
					t.Errorf("%s: the page lost the keyboard after the reload", tc.name)
				}
			}
			mustText(t, tt, tc.after)
			pollTicks(tt, clock, 3)
			mustNotText(t, tt, changedButton)
		})
	}
}

func TestAFollowedFileDoesNotSayThatItChanged(t *testing.T) {
	both(t, func(t *testing.T, dark bool) {
		f := findFixture(t)
		app, tt, clock := polledApp(t, f, windowWidth)
		tt.SetDark(dark)
		app.OpenDoc(liveLog)
		tt.Frame()
		click(t, tt, "Follow")
		f.grow(liveLog, "tick 0801")
		setDoc(f, liveLog, func(d *desktop.Doc) { d.At, d.Size = at("3"), 9010 })
		pollTicks(tt, clock, 2)
		tt.Advance(2500 * time.Millisecond)
		tt.Frame()
		mustText(t, tt, "tick 0801", "Following", "Nov 3, 04:40")
		mustNotText(t, tt, changedButton)
		click(t, tt, "Following")
		pollTicks(tt, clock, 2)
		mustNotText(t, tt, changedButton)

		click(t, tt, "Follow")
		f.grow(liveLog, "tick 0802")
		tt.Advance(2500 * time.Millisecond)
		tt.Frame()
		mustText(t, tt, "tick 0802")
		setDoc(f, liveLog, func(d *desktop.Doc) { d.At, d.Size = at("4"), 9020 })
		click(t, tt, "Following")
		pollTicks(tt, clock, 3)
		mustNotText(t, tt, changedButton)

		f.grow(liveLog, "tick 0803")
		setDoc(f, liveLog, func(d *desktop.Doc) { d.At, d.Size = at("5"), 9030 })
		pollTicks(tt, clock, 2)
		mustText(t, tt, changedButton)
		click(t, tt, changedButton)
		mustText(t, tt, "tick 0803")
		mustNotText(t, tt, changedButton)
	})
}

func TestACheckStartedWhileFollowingSaysNothingOnceItStopped(t *testing.T) {
	both(t, func(t *testing.T, dark bool) {
		m, _, tt, clock, posted := heldApp(t)
		tt.SetDark(dark)
		click(t, tt, "Follow")
		drain(posted)
		tt.Frame()
		m.grow(liveLog, "tick 0801")
		tt.Advance(2500 * time.Millisecond)
		tt.Frame()
		drain(posted)
		tt.Frame()
		mustText(t, tt, "tick 0801")
		setDoc(m.fixture, liveLog, func(d *desktop.Doc) { d.At = at("3") })
		m.hold.Store(true)
		clock.Advance(desktop.FocusedRefresh)
		tt.Frame()
		m.held(t, posted)
		click(t, tt, "Following")
		drain(posted)
		m.gate <- struct{}{}
		drain(posted)
		tt.Frame()
		mustNotText(t, tt, changedButton)
	})
}

func TestFollowReadsAChangedFileAgain(t *testing.T) {
	const notes = "reports/t1/notes.txt"
	for _, down := range []bool{false, true} {
		name := "read at once"
		if down {
			name = "read when the board is back"
		}
		both(t, func(t *testing.T, dark bool) {
			f := docFixture(t)
			f.docLines[notes] = []string{"{", `"result": "failed"`, "}"}
			app, tt, clock := polledApp(t, f, windowWidth)
			tt.SetDark(dark)
			app.OpenDoc(notes)
			tt.Frame()
			f.docLines[notes] = []string{"{", `"result": "passed"`, "}"}
			setDoc(f, notes, func(d *desktop.Doc) { d.At = at("2") })
			pollTicks(tt, clock, 2)
			mustText(t, tt, changedButton)
			if down {
				f.docErr[notes] = errors.New("the connection was reset")
			}
			click(t, tt, "Follow")
			mustText(t, tt, "Following")
			mustNotText(t, tt, changedButton)
			if down {
				tt.Advance(2500 * time.Millisecond)
				tt.Frame()
				delete(f.docErr, notes)
				pollTicks(tt, clock, 30)
			}
			mustText(t, tt, "{\n\"result\": \"passed\"\n}")
			f.grow(notes, "added later")
			tt.Advance(2500 * time.Millisecond)
			tt.Frame()
			mustText(t, tt, "{\n\"result\": \"passed\"\n}\nadded later", "Following")
			t.Log(name)
		})
	}
}

func TestFollowStopsWhenTheChangedFileCannotBeRead(t *testing.T) {
	const notes = "reports/t1/notes.txt"
	both(t, func(t *testing.T, dark bool) {
		f := docFixture(t)
		f.docLines[notes] = []string{"first", "second"}
		app, tt, clock := polledApp(t, f, windowWidth)
		tt.SetDark(dark)
		app.OpenDoc(notes)
		tt.Frame()
		setDoc(f, notes, func(d *desktop.Doc) { d.At = at("2") })
		pollTicks(tt, clock, 2)
		f.docErr[notes] = &desktop.APIError{Status: 404, Code: "not_found", Message: "there is no file or folder at this path"}
		click(t, tt, "Follow")
		mustText(t, tt, "there is no file or folder at this path")
		delete(f.docErr, notes)
		app.Retry()
		tt.Frame()
		mustText(t, tt, "first\nsecond", "Follow")
		mustNotText(t, tt, "Following")
	})
}

func TestFollowStopsWhenTheNewFileCannotBeFollowed(t *testing.T) {
	const notes = "reports/t1/notes.txt"
	both(t, func(t *testing.T, dark bool) {
		f := docFixture(t)
		app, tt, clock := polledApp(t, f, windowWidth)
		tt.SetDark(dark)
		app.OpenDoc(notes)
		tt.Frame()
		click(t, tt, "Follow")
		setDoc(f, notes, func(d *desktop.Doc) { d.Kind, d.Text, d.At = "binary", false, at("2") })
		app.Reload()
		tt.Frame()
		setDoc(f, notes, func(d *desktop.Doc) { d.At = at("3") })
		pollTicks(tt, clock, 3)
		mustText(t, tt, changedButton)
	})
}

func TestAReloadCountsTheFindAgain(t *testing.T) {
	const notes = "reports/t1/notes.txt"
	long := func(n int, hits ...int) []string {
		lines := make([]string, n)
		for i := range lines {
			lines[i] = "line " + strconv.Itoa(i+1)
		}
		for _, h := range hits {
			lines[h-1] = "zebra " + strconv.Itoa(h)
		}
		return lines
	}
	for _, tc := range []struct {
		name, path, needle string
		window, next       int
		refused            bool
		before, after      []string
		was, now, then     string
	}{
		{"new hits, the page stays", notes, "zebra", 500, 0, false, long(1500), long(1500, 1200, 1400),
			"not in this file", "0 of 2", "1 of 2"},
		{"the same place in the hits", notes, "zebra", 2, 2, false, long(5, 1, 3, 5), long(6, 1, 3, 5, 6),
			"3 of 3", "3 of 4", "4 of 4"},
		{"fewer hits", notes, "zebra", 500, 1, false, long(5, 1, 3, 5), long(5, 2), "2 of 3", "1 of 1", "1 of 1"},
		{"Retry after a refused reload", notes, "zebra", 500, 1, true, long(5, 1, 3, 5), long(5, 2),
			"2 of 3", "1 of 1", "1 of 1"},
		{"markdown source", designPath, "manifest", 0, 0, false, nil, nil, "", "not in this file", "not in this file"},
	} {
		both(t, func(t *testing.T, dark bool) {
			f := docFixture(t)
			f.docWindowSize = tc.window
			if tc.before != nil {
				f.docLines[tc.path] = tc.before
			}
			app, tt, clock := polledApp(t, f, windowWidth)
			tt.SetDark(dark)
			app.OpenDoc(tc.path)
			tt.Frame()
			if tc.path == designPath {
				click(t, tt, "Source")
			}
			click(t, tt, "Find in file")
			tt.Type(tc.needle)
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
			for range tc.next {
				click(t, tt, "Next match")
			}
			if tc.was != "" {
				mustText(t, tt, tc.was)
			} else {
				mustNotText(t, tt, "not in this file")
			}
			if tc.after != nil {
				f.docLines[tc.path] = tc.after
			} else {
				f.docBytes[tc.path] = []byte("# Second\n\nnothing here\n")
			}
			setDoc(f, tc.path, func(d *desktop.Doc) { d.At = at("2") })
			pollTicks(tt, clock, 2)
			if tc.refused {
				f.docErr[tc.path] = &desktop.APIError{Status: 404, Code: "not_found", Message: "there is no file or folder at this path"}
			}
			click(t, tt, changedButton)
			if tc.refused {
				mustText(t, tt, "there is no file or folder at this path")
				delete(f.docErr, tc.path)
				app.Retry()
				tt.Frame()
			}
			mustText(t, tt, tc.now)
			if len(tc.after) > 1000 && !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.HasPrefix(s, "From line 1 of ") }) {
				t.Errorf("%s: the reload moved the page: %q", tc.name, tt.Texts())
			}
			if tc.after != nil {
				click(t, tt, "Next match")
			}
			mustText(t, tt, tc.then)
		})
	}
}

func TestAReloadDropsTheNotesOnTheOldText(t *testing.T) {
	const notes = "reports/t1/notes.txt"
	for _, tc := range []struct {
		name, note string
		say        func(t *testing.T, tt *ui.Tester)
		lines      []string
	}{
		{"follow", "The file was replaced or shortened; reload to read it again.", func(t *testing.T, tt *ui.Tester) {
			click(t, tt, "Follow")
		}, []string{"new"}},
		{"go to line", "This file has no line 5; it ends at line 2.", func(t *testing.T, tt *ui.Tester) {
			click(t, tt, "Go to line")
			tt.Type("5")
			click(t, tt, "Go")
		}, []string{"a", "b", "c", "d", "e", "f"}},
	} {
		both(t, func(t *testing.T, dark bool) {
			f := docFixture(t)
			f.docWindowSize = 500
			f.docLines[notes] = []string{"a", "b"}
			app, tt, clock := polledApp(t, f, windowWidth)
			tt.SetDark(dark)
			app.OpenDoc(notes)
			tt.Frame()
			tc.say(t, tt)
			f.docLines[notes] = tc.lines
			setDoc(f, notes, func(d *desktop.Doc) { d.At = at("2") })
			tt.Advance(2500 * time.Millisecond)
			tt.Frame()
			pollTicks(tt, clock, 2)
			mustText(t, tt, tc.note, changedButton)
			click(t, tt, changedButton)
			mustText(t, tt, strings.Join(tc.lines, "\n"))
			mustNotText(t, tt, tc.note)
		})
	}
}

func TestReloadingAShortenedFileStartsAtTheFirstLine(t *testing.T) {
	both(t, func(t *testing.T, dark bool) {
		f := findFixture(t)
		f.docWindowSize = 3
		app, tt, clock := polledApp(t, f, windowWidth)
		tt.SetDark(dark)
		app.OpenDoc(liveLog)
		tt.Frame()
		click(t, tt, "Later")
		click(t, tt, "Later")
		f.docLines[liveLog] = []string{"new 1", "new 2", "new 3", "new 4", "new 5"}
		setDoc(f, liveLog, func(d *desktop.Doc) { d.At = at("2") })
		pollTicks(tt, clock, 2)
		click(t, tt, changedButton)
		mustText(t, tt, "new 1\nnew 2\nnew 3", "Later")
		mustNotText(t, tt, "this file has no such line")
		mustNotText(t, tt, "Earlier")
		mustNotText(t, tt, "Reading…")
	})
}

func TestAChangedRecordingOrPDFStaysUntilTheNewOneArrives(t *testing.T) {
	for _, path := range []string{voicePath, planPath} {
		both(t, func(t *testing.T, dark bool) {
			f := kindsFixture(t)
			fa, w := &fakeAudio{dur: time.Minute}, &fakeWeb{}
			app := newDesktop(func() (desktop.ReadModel, error) { return &framedModel{fixture: f}, nil })
			app.DraftDir = t.TempDir()
			clock := newFakeClock()
			app.Clock, app.Now = clock, clock.Now
			app.OpenAudio, app.OpenWeb = fa.open, w.open
			app.Boot()
			app.StartRefresh()
			tt := newTesterAt(app, windowWidth, 900)
			tt.SetDark(dark)
			opened := func() (int, int) {
				if path == voicePath {
					closed := 0
					for _, p := range fa.made() {
						closed += p.closes()
					}
					return fa.opens(), closed
				}
				return w.opens(), w.closes()
			}
			app.OpenDoc(path)
			tt.Frame()
			setDoc(f, path, func(d *desktop.Doc) { d.At = at("2") })
			pollTicks(tt, clock, 2)
			if n, closed := opened(); n != 1 || closed != 0 {
				t.Fatalf("a change alone: opened %d, closed %d", n, closed)
			}
			f.docErr[path] = errors.New("the connection was reset")
			click(t, tt, changedButton)
			if n, closed := opened(); n != 1 || closed != 0 {
				t.Fatalf("with the board gone the page was thrown away: opened %d, closed %d", n, closed)
			}
			mustText(t, tt, changedButton)
			delete(f.docErr, path)
			pollTicks(tt, clock, 30)
			if n, closed := opened(); n != 2 || closed != 1 {
				t.Fatalf("the old one was kept: opened %d, closed %d", n, closed)
			}
			mustNotText(t, tt, changedButton)
		})
	}
}

func TestAReloadedTableKeepsItsPlace(t *testing.T) {
	both(t, func(t *testing.T, dark bool) {
		f := kindsFixture(t)
		app, tt, clock := polledApp(t, f, windowWidth)
		tt.SetDark(dark)
		app.OpenDoc(bigCSV)
		tt.Frame()
		tt.Frame()
		for range 100 {
			tt.Key(0, ui.KeyDown)
		}
		tt.Frame()
		r, ok := tt.Find("row 90")
		if !ok {
			t.Fatalf("no row 90 in %q", tt.Texts())
		}
		tt.Scroll(r.X, r.Y, 0, 1e6)
		tt.Frame()
		tt.Frame()
		row := func(n int, shown bool) {
			t.Helper()
			if slices.Contains(tt.Texts(), "row "+strconv.Itoa(n)) != shown {
				t.Errorf("row %d shown = %v, want %v", n, !shown, shown)
			}
		}
		row(2000, true)
		setDoc(f, bigCSV, func(d *desktop.Doc) { d.Size++ })
		pollTicks(tt, clock, 2)
		click(t, tt, changedButton)
		tt.Frame()
		row(2000, true)
		row(1, false)
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		tt.Frame()
		row(101, true)
		row(1, false)
	})
}

type heldDoc struct {
	*fixture
	hold, holdWindow          atomic.Bool
	calls                     atomic.Int32
	entered, gate, windowGate chan struct{}
}

func (h *heldDoc) DocWindow(ctx context.Context, id, path string, from int) (desktop.DocWindow, error) {
	w, err := h.fixture.DocWindow(ctx, id, path, from)
	if h.holdWindow.CompareAndSwap(true, false) {
		h.entered <- struct{}{}
		<-h.windowGate
	}
	return w, err
}

func (h *heldDoc) Doc(ctx context.Context, id, path string, page int) (desktop.Doc, error) {
	d, err := h.fixture.Doc(ctx, id, path, page)
	held := h.hold.CompareAndSwap(true, false)
	h.calls.Add(1)
	if held {
		h.entered <- struct{}{}
		<-h.gate
	}
	return d, err
}

func (h *heldDoc) held(t *testing.T, posted <-chan func()) {
	t.Helper()
	deadline := time.After(time.Minute)
	for {
		select {
		case fn := <-posted:
			fn()
		case <-h.entered:
			return
		case <-deadline:
			t.Fatal("no read was held")
		}
	}
}

func heldApp(t *testing.T) (*heldDoc, *desktop.App, *ui.Tester, *fakeClock, chan func()) {
	t.Helper()
	m := &heldDoc{fixture: findFixture(t), entered: make(chan struct{}, 1), gate: make(chan struct{}), windowGate: make(chan struct{})}
	app := newDesktop(func() (desktop.ReadModel, error) { return m, nil })
	app.DraftDir = t.TempDir()
	clock := newFakeClock()
	app.Clock, app.Now = clock, clock.Now
	app.Boot()
	app.StartRefresh()
	tt := newTesterAt(app, windowWidth, 900)
	posted := make(chan func(), 100)
	app.Post = func(fn func()) { posted <- fn }
	app.OpenDoc(liveLog)
	drain(posted)
	tt.Frame()
	return m, app, tt, clock, posted
}

func TestACheckAnswersOnlyForTheReadItStartedFrom(t *testing.T) {
	for _, tc := range []struct {
		name  string
		leave func(app *desktop.App)
	}{
		{"another document", func(app *desktop.App) { app.OpenDoc("reports/t1") }},
		{"a reload during the check", (*desktop.App).Reload},
	} {
		both(t, func(t *testing.T, dark bool) {
			m, app, tt, clock, posted := heldApp(t)
			tt.SetDark(dark)
			poll := func(n int) {
				for range n {
					clock.Advance(desktop.FocusedRefresh)
					tt.Frame()
					drain(posted)
					tt.Frame()
				}
			}
			setDoc(m.fixture, liveLog, func(d *desktop.Doc) { d.At = at("2") })
			before := m.calls.Load()
			m.hold.Store(true)
			clock.Advance(desktop.FocusedRefresh)
			tt.Frame()
			m.held(t, posted)
			poll(3)
			if n := m.calls.Load() - before; n != 1 {
				t.Errorf("%s: %d checks were started while one was on its way", tc.name, n)
			}
			setDoc(m.fixture, liveLog, func(d *desktop.Doc) { d.At = at("3") })
			tc.leave(app)
			drain(posted)
			m.gate <- struct{}{}
			drain(posted)
			tt.Frame()
			mustNotText(t, tt, changedButton)
			setDoc(m.fixture, app.Ref, func(d *desktop.Doc) { d.At = at("4") })
			poll(3)
			mustText(t, tt, changedButton)
		})
	}
}

func TestPagingDuringAReloadStillReloads(t *testing.T) {
	both(t, func(t *testing.T, dark bool) {
		m, _, tt, clock, posted := heldApp(t)
		tt.SetDark(dark)
		setDoc(m.fixture, liveLog, func(d *desktop.Doc) { d.At = at("2") })
		clock.Advance(desktop.FocusedRefresh)
		tt.Frame()
		await(t, posted, "the button", func() bool { tt.Frame(); return tt.HasText(changedButton) })
		m.hold.Store(true)
		click(t, tt, changedButton)
		m.held(t, posted)
		reading := m.calls.Load()
		click(t, tt, changedButton)
		drain(posted)
		if m.calls.Load() != reading {
			t.Errorf("a second press started the read again")
		}
		click(t, tt, "Later")
		drain(posted)
		m.gate <- struct{}{}
		drain(posted)
		tt.Frame()
		mustNotText(t, tt, changedButton)
		setDoc(m.fixture, liveLog, func(d *desktop.Doc) { d.At = at("3") })
		clock.Advance(desktop.FocusedRefresh)
		tt.Frame()
		await(t, posted, "the button", func() bool { tt.Frame(); return tt.HasText(changedButton) })
		click(t, tt, "Earlier")
		drain(posted)
		tt.Frame()
		mustText(t, tt, changedButton)
	})
}

func TestAReloadSettlesWhichReadMayWrite(t *testing.T) {
	goTo := func(t *testing.T, tt *ui.Tester) {
		click(t, tt, "Go to line")
		tt.Type("700")
		click(t, tt, "Go")
	}
	for _, tc := range []struct {
		name       string
		run        func(t *testing.T, m *heldDoc, tt *ui.Tester, change func(), posted chan func())
		want, gone string
	}{
		{"a jump read before the reload arrives after it",
			func(t *testing.T, m *heldDoc, tt *ui.Tester, change func(), posted chan func()) {
				m.holdWindow.Store(true)
				goTo(t, tt)
				m.held(t, posted)
				change()
				click(t, tt, changedButton)
				drain(posted)
				m.windowGate <- struct{}{}
			}, "tock 0700", "tick 0700"},
		{"a jump made while the reload reads",
			func(t *testing.T, m *heldDoc, tt *ui.Tester, change func(), posted chan func()) {
				change()
				m.hold.Store(true)
				click(t, tt, changedButton)
				m.held(t, posted)
				goTo(t, tt)
				drain(posted)
				m.gate <- struct{}{}
			}, "tock 0700", "tock 0001"},
		{"a search still running when the reload lands",
			func(t *testing.T, m *heldDoc, tt *ui.Tester, change func(), posted chan func()) {
				change()
				m.hold.Store(true)
				click(t, tt, changedButton)
				m.held(t, posted)
				m.holdWindow.Store(true)
				click(t, tt, "Find in file")
				tt.Type("zebra")
				tt.Frame()
				tt.Advance(time.Second)
				tt.Frame()
				m.held(t, posted)
				m.gate <- struct{}{}
				drain(posted)
				m.windowGate <- struct{}{}
			}, "1 of 1", "0 of 1"},
		{"a page turned after a jump still on its way",
			func(t *testing.T, m *heldDoc, tt *ui.Tester, change func(), posted chan func()) {
				m.holdWindow.Store(true)
				goTo(t, tt)
				m.held(t, posted)
				change()
				click(t, tt, "Later")
				drain(posted)
				click(t, tt, changedButton)
				drain(posted)
				m.windowGate <- struct{}{}
			}, "tock 0501", "From line 680 "},
	} {
		both(t, func(t *testing.T, dark bool) {
			m, _, tt, clock, posted := heldApp(t)
			tt.SetDark(dark)
			change := func() {
				lines := make([]string, 800)
				for i := range lines {
					lines[i] = fmt.Sprintf("tock %04d", i+1)
				}
				lines[699] += " zebra"
				m.mu.Lock()
				m.docLines[liveLog] = lines
				m.mu.Unlock()
				setDoc(m.fixture, liveLog, func(d *desktop.Doc) { d.At = at("2") })
				clock.Advance(desktop.FocusedRefresh)
				tt.Frame()
				await(t, posted, "the button", func() bool { tt.Frame(); return tt.HasText(changedButton) })
			}
			tc.run(t, m, tt, change, posted)
			drain(posted)
			tt.Frame()
			tt.Frame()
			shown := strings.Join(tt.Texts(), "\n") + "\n"
			if !strings.Contains(shown, tc.want) || strings.Contains(shown, tc.gone) {
				t.Errorf("%s: want %q and not %q in %q", tc.name, tc.want, tc.gone, brief(tt))
			}
		})
	}
}

func TestScenesAChangedDocument(t *testing.T) {
	pinZone(t)
	for _, dark := range []bool{false, true} {
		name := "222-doc-changed-1100x760-light"
		if dark {
			name = "222-doc-changed-1100x760-dark"
		}
		t.Run(name, func(t *testing.T) {
			f := docFixture(t)
			app := newApp(t, f)
			clock := newFakeClock()
			app.Clock = clock
			app.StartRefresh()
			tt := sized(t, app, windowWidth, windowHeight, dark)
			app.OpenDoc("reports/t1/design.md")
			tt.Frame()
			setDoc(f, "reports/t1/design.md", func(d *desktop.Doc) { d.At = at("2") })
			pollTicks(tt, clock, 2)
			mustText(t, tt, changedButton, "Data flow")
			shotSized(t, tt, name, windowWidth, windowHeight)
		})
	}
}
