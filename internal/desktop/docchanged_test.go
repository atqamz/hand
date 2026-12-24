package desktop_test

import (
	"errors"
	"slices"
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
	}{
		{"rewritten", designPath, "design.md", "Data flow", func(f *fixture) {
			setDoc(f, designPath, func(d *desktop.Doc) { d.At = at("2") })
			f.docBytes[designPath] = []byte("# Second draft\n")
		}, "Second draft"},
		{"rewritten within a second", designPath, "design.md", "Data flow", func(f *fixture) {
			setDoc(f, designPath, func(d *desktop.Doc) { d.Size++ })
			f.docBytes[designPath] = []byte("# Second draft\n")
		}, "Second draft"},
		{"removed", designPath, "design.md", "Data flow", func(f *fixture) {
			f.docErr[designPath] = &desktop.APIError{Status: 404, Code: "not_found", Message: "there is no file or folder at this path"}
		}, "there is no file or folder at this path"},
		{"a file in the folder rewritten", "reports/t1", "t1/", "120 B", func(f *fixture) {
			setDoc(f, "reports/t1", func(d *desktop.Doc) { d.Entries[2].Size = sz(300) })
		}, "300 B"},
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
			pressWithKeys(t, tt, changedButton, "Close the viewer")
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
		setDoc(f, liveLog, func(d *desktop.Doc) { d.At = at("2") })
		pollTicks(tt, clock, 2)
		mustText(t, tt, changedButton)
		click(t, tt, "Follow")
		f.grow(liveLog, "tick 0801")
		setDoc(f, liveLog, func(d *desktop.Doc) { d.At, d.Size = at("3"), 9010 })
		pollTicks(tt, clock, 2)
		tt.Advance(2500 * time.Millisecond)
		tt.Frame()
		mustText(t, tt, "tick 0801", "Following")
		mustNotText(t, tt, changedButton)
		click(t, tt, "Following")
		pollTicks(tt, clock, 2)
		mustNotText(t, tt, changedButton)

		f.grow(liveLog, "tick 0802")
		setDoc(f, liveLog, func(d *desktop.Doc) { d.At, d.Size = at("4"), 9020 })
		pollTicks(tt, clock, 2)
		mustText(t, tt, changedButton)
		click(t, tt, changedButton)
		mustText(t, tt, "tick 0802")
		mustNotText(t, tt, changedButton)
	})
}

func TestReloadingAChangedRecordingPlaysTheNewOne(t *testing.T) {
	f := kindsFixture(t)
	fa := &fakeAudio{dur: time.Minute}
	app, tt, clock := polledApp(t, f, windowWidth)
	app.OpenAudio = fa.open
	app.OpenDoc(voicePath)
	tt.Frame()
	click(t, tt, "Play")
	setDoc(f, voicePath, func(d *desktop.Doc) { d.At = at("2") })
	pollTicks(tt, clock, 2)
	if fa.opens() != 1 || !fa.made()[0].Playing() {
		t.Fatalf("a change stopped the recording: opens = %d", fa.opens())
	}
	click(t, tt, changedButton)
	if fa.opens() != 2 || fa.made()[0].closes() != 1 {
		t.Fatalf("the old recording was kept: opens = %d, closes = %d", fa.opens(), fa.made()[0].closes())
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
