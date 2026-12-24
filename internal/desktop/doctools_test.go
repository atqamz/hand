package desktop_test

import (
	"bytes"
	"context"
	"image"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

const (
	designPath = "reports/t1/design.md"
	notesPath  = "reports/t1/notes.txt"
	blobPath   = "reports/t1/blob.bin"
)

func has(tt *ui.Tester, name string) bool {
	_, ok := tt.Find(name)
	return ok
}

func toolsApp(t *testing.T, rel string) (*desktop.App, *fixture) {
	t.Helper()
	f := docFixture(t)
	app := newApp(t, f)
	app.OpenDoc(rel)
	return app, f
}

func TestSourceShowsTheRawMarkdownAndRenderedTheRendering(t *testing.T) {
	for _, dark := range []bool{false, true} {
		app, _ := toolsApp(t, designPath)
		tt := sized(t, app, windowWidth, windowHeight, dark)
		mustText(t, tt, "Rendered", "Source", "Goals")
		mustNotText(t, tt, "## Goals")
		click(t, tt, "Source")
		tt.Frame()
		mustText(t, tt, "## Goals", "**Shipped**", "- One job per night that is safe to retry")
		if !app.DocSource || app.DocWrap || app.DocWide {
			t.Fatalf("Source set source %v wrap %v wide %v", app.DocSource, app.DocWrap, app.DocWide)
		}
		click(t, tt, "Source")
		tt.Frame()
		if !app.DocSource {
			t.Fatal("Source toggled itself off")
		}
		click(t, tt, "Rendered")
		tt.Frame()
		mustNotText(t, tt, "## Goals")
		if app.DocSource {
			t.Fatal("Rendered did not turn Source off")
		}
	}
}

func TestToolbarKindsShowOnlyWhatTheyDo(t *testing.T) {
	app, _ := toolsApp(t, notesPath)
	tt := newTester(app)
	mustText(t, tt, "Copy contents", "Download", "Wide", "Wrap")
	mustNotText(t, tt, "Source")
	app.OpenDoc(designPath)
	tt.Frame()
	mustText(t, tt, "Source", "Wide")
	mustNotText(t, tt, "Wrap")
	click(t, tt, "Source")
	tt.Frame()
	mustText(t, tt, "Wrap")
	app.OpenDoc("reports/t1")
	tt.Frame()
	mustNotText(t, tt, "Download")
}

func TestCopyContentsCopiesTheRawTextNotTheRendering(t *testing.T) {
	app, f := toolsApp(t, designPath)
	tt := newTester(app)
	click(t, tt, "Copy contents")
	if got := tt.Clipboard(); got != designMD {
		t.Fatalf("clipboard = %q, want the file as written", got)
	}
	if got := tt.Clipboard(); strings.Contains(got, "Goals\n\nGoals") || !strings.Contains(got, "## Goals") {
		t.Fatalf("clipboard holds rendered text: %q", got)
	}
	tt.Frame()
	mustText(t, tt, "Copied")
	app.OpenDoc(notesPath)
	tt.Frame()
	click(t, tt, "Copy contents")
	if got, want := tt.Clipboard(), string(f.docBytes[notesPath]); got != want {
		t.Fatalf("clipboard = %q, want %q", got, want)
	}
}

func TestCopyContentsIsNotOfferedForAFileThatIsNotText(t *testing.T) {
	for _, rel := range []string{blobPath, "reports/t1/shot-1.png"} {
		app, _ := toolsApp(t, rel)
		tt := newTester(app)
		if err := tt.Click("More document actions"); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if tt.HasText("Copy contents") {
			t.Fatalf("%s: the menu offers to copy a file that is not text: %q", rel, tt.Texts())
		}
	}
}

func TestDownloadWritesTheExactBytesOfEveryKind(t *testing.T) {
	for _, rel := range []string{blobPath, designPath, notesPath, "reports/t1/shot-1.png"} {
		app, f := toolsApp(t, rel)
		dest := filepath.Join(t.TempDir(), "saved.out")
		var asked string
		app.SaveAs = func(name string) string { asked = name; return dest }
		tt := newTester(app)
		click(t, tt, "Download")
		tt.Frame()
		got, err := os.ReadFile(dest)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if !bytes.Equal(got, f.docBytes[rel]) {
			t.Fatalf("%s: wrote % x, want % x", rel, got, f.docBytes[rel])
		}
		if asked != filepath.Base(rel) {
			t.Fatalf("%s: the dialog was offered %q", rel, asked)
		}
		mustText(t, tt, "Saved")
		if left, _ := filepath.Glob(filepath.Join(filepath.Dir(dest), ".*.tmp")); len(left) > 0 {
			t.Fatalf("temporary files left: %v", left)
		}
	}
}

func TestDownloadCancelledWritesNothingAndSaysNothing(t *testing.T) {
	app, f := toolsApp(t, blobPath)
	app.SaveAs = func(string) string { return "" }
	tt := newTester(app)
	click(t, tt, "Download")
	tt.Frame()
	if n := f.count("stream:" + blobPath); n != 0 {
		t.Fatalf("streamed %d times after Cancel", n)
	}
	mustNotText(t, tt, "Not saved")
	mustNotText(t, tt, "Saved")
}

func TestDownloadFailureKeepsTheExistingFile(t *testing.T) {
	app, f := toolsApp(t, designPath)
	dest := filepath.Join(t.TempDir(), "keep.md")
	if err := os.WriteFile(dest, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.SaveAs = func(string) string { return dest }
	f.docErr[designPath] = &desktop.APIError{Status: 500, Code: "failed", Message: "the file could not be read"}
	tt := newTester(app)
	click(t, tt, "Download")
	tt.Frame()
	if b, _ := os.ReadFile(dest); string(b) != "old" {
		t.Fatalf("the file was replaced by %q", b)
	}
	mustText(t, tt, "Not saved")
}

func TestDownloadIsOffWhereThereIsNoSaveDialog(t *testing.T) {
	app, f := toolsApp(t, blobPath)
	tt := newTester(app)
	click(t, tt, "Download")
	tt.Frame()
	if n := f.count("stream:" + blobPath); n != 0 {
		t.Fatalf("streamed %d times", n)
	}
}

func TestWideAndWrapToggleAndAreRemembered(t *testing.T) {
	app, _ := toolsApp(t, notesPath)
	tt := newTester(app)
	if app.DocWide || app.DocWrap {
		t.Fatal("on at the start")
	}
	click(t, tt, "Wide")
	tt.Frame()
	click(t, tt, "Wrap")
	tt.Frame()
	if !app.DocWide || !app.DocWrap {
		t.Fatalf("wide %v wrap %v", app.DocWide, app.DocWrap)
	}
	mustText(t, tt, "Wide", "Wrap")
	app.Close()

	again := newApp(t, docFixture(t))
	again.DraftDir = app.DraftDir
	again.Boot()
	if !again.DocWide || !again.DocWrap {
		t.Fatalf("not remembered: wide %v wrap %v", again.DocWide, again.DocWrap)
	}
	click(t, tt, "Wide")
	tt.Frame()
	if app.DocWide {
		t.Fatal("Wide did not turn off")
	}
}

func TestWideWidensTheViewerBoxAndWrapBreaksLongLines(t *testing.T) {
	long := strings.Repeat("abcdefghij ", 60)
	app, f := toolsApp(t, notesPath)
	f.docLines[notesPath][0] = long
	tt := sized(t, app, 2600, 800, false)
	narrow, _ := tt.Find("Close the viewer")
	click(t, tt, "Wide")
	tt.Frame()
	wide, _ := tt.Find("Close the viewer")
	if wide.X <= narrow.X {
		t.Fatalf("Wide left the box as it was: close at %v then %v", narrow.X, wide.X)
	}
	click(t, tt, "Wrap")
	tt.Frame()
	if !has(tt, "Text, wrapped") {
		t.Fatal("Wrap did not wrap")
	}
}

func TestToolbarHasAKeyboardPath(t *testing.T) {
	app, _ := toolsApp(t, notesPath)
	dest := filepath.Join(t.TempDir(), "k.txt")
	app.SaveAs = func(string) string { return dest }
	tt := newTester(app)
	order := []string{"Find", "More document actions"}
	var seen []string
	for range 40 {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		for _, name := range order {
			if tt.Focused(name) {
				seen = append(seen, name)
			}
		}
		if len(seen) == len(order) {
			break
		}
	}
	if strings.Join(seen, "|") != strings.Join(order, "|") {
		t.Fatalf("Tab reached %v, want %v in that order", seen, order)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	mustText(t, tt, "Copy contents", "Download", "Wide", "Wrap")
	click(t, tt, "Download")
	tt.Frame()
	if b, err := os.ReadFile(dest); err != nil || !strings.Contains(string(b), "line 1") {
		t.Fatalf("Download wrote %q, %v", b, err)
	}
}

func TestScenesDocToolbar(t *testing.T) {
	cases := []struct {
		name  string
		rel   string
		w, h  int
		setup func(*desktop.App)
		want  []string
	}{
		{"91-doc-tools-rendered-1100x760", designPath, windowWidth, windowHeight, func(*desktop.App) {}, []string{"Rendered", "Source", "Copy contents", "Download", "Wide"}},
		{"92-doc-tools-source-1100x760", designPath, windowWidth, windowHeight, func(a *desktop.App) { a.DocSource = true }, []string{"## Goals", "Wrap"}},
		{"94-doc-tools-wide-1440x900", designPath, 1440, 900, func(a *desktop.App) { a.DocWide = true }, []string{"Wide"}},
		{"95-doc-tools-binary-1100x760", blobPath, windowWidth, windowHeight, func(*desktop.App) {}, []string{"Download"}},
	}
	for _, tc := range cases {
		docShots(t, tc.name, tc.w, tc.h, func(app *desktop.App) {
			app.SaveAs = func(string) string { return "" }
			tc.setup(app)
			app.OpenDoc(tc.rel)
		}, func(t *testing.T, tt *ui.Tester, dark bool) {
			mustText(t, tt, tc.want...)
		})
	}
	for _, oc := range []struct {
		name   string
		source bool
		want   []string
	}{
		{"91-doc-tools-overflow-rendered-1100x760", false, []string{"Copy contents", "Download", "Wide"}},
		{"92-doc-tools-overflow-source-1100x760", true, []string{"Copy contents", "Download", "Wide", "Wrap"}},
	} {
		docShots(t, oc.name, windowWidth, windowHeight, func(app *desktop.App) {
			app.DocSource = oc.source
			app.OpenDoc(designPath)
		}, func(t *testing.T, tt *ui.Tester, dark bool) {
			if err := tt.Click("More document actions"); err != nil {
				t.Fatal(err)
			}
			mustText(t, tt, oc.want...)
		})
	}
	for _, dark := range []bool{false, true} {
		name := "93-doc-tools-wrap-1100x760-light"
		if dark {
			name = "93-doc-tools-wrap-1100x760-dark"
		}
		t.Run(name, func(t *testing.T) {
			f := docFixture(t)
			f.docLines[notesPath][1] = strings.Repeat("a long line that has to wrap inside the box ", 8)
			app := newApp(t, f)
			app.SaveAs = func(string) string { return "" }
			app.DocWrap = true
			app.OpenDoc(notesPath)
			tt := sized(t, app, windowWidth, windowHeight, dark)
			mustText(t, tt, "Wrap")
			if !has(tt, "Text, wrapped") {
				t.Fatal("the lines are not wrapped")
			}
			shotSized(t, tt, name, windowWidth, windowHeight)
		})
	}
}

func TestToolbarOutcomesAreAnnounced(t *testing.T) {
	app, _ := toolsApp(t, blobPath)
	dir := t.TempDir()
	app.SaveAs = func(string) string { return dir }
	tt := newTester(app)
	click(t, tt, "Download")
	tt.Frame()
	for _, said := range tt.Announcements() {
		if strings.Contains(said, "Not saved") {
			return
		}
	}
	t.Fatalf("the failure was not announced: %q", tt.Announcements())
}

func TestCopyWindowCopiesTheLinesShownOfATextFileOverTenMiB(t *testing.T) {
	app, f := toolsApp(t, "reports/t1/huge.log")
	tt := newTester(app)
	mustText(t, tt, "Copy window")
	mustNotText(t, tt, "Copy contents")
	click(t, tt, "Copy window")
	if got := tt.Clipboard(); got != "alpha\nbeta\ngamma" {
		t.Fatalf("clipboard = %q", got)
	}
	if n := f.count("raw:reports/t1/huge.log"); n != 0 {
		t.Fatalf("read the whole file %d times", n)
	}
}

func TestCopyContentsIsAbsentWhereNothingCanBeCopied(t *testing.T) {
	for _, rel := range []string{"reports/t1/plan.pdf", voicePath, clipPath} {
		app := newApp(t, kindsFixture(t))
		app.OpenDoc(rel)
		tt := newTester(app)
		mustText(t, tt, "Download")
		mustNotText(t, tt, "Copy contents")
	}
}

func TestSourceIsRememberedBetweenRuns(t *testing.T) {
	app, _ := toolsApp(t, designPath)
	tt := newTester(app)
	click(t, tt, "Source")
	tt.Frame()
	app.Close()
	again := newApp(t, docFixture(t))
	again.DraftDir = app.DraftDir
	again.Boot()
	if !again.DocSource {
		t.Fatal("Source was not remembered")
	}
}

func TestDownloadedFileIsReadableAndTheButtonWaitsForTheFirstSave(t *testing.T) {
	f := docFixture(t)
	app := newApp(t, f)
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	app.OpenDoc(blobPath)
	dest := filepath.Join(t.TempDir(), "saved.bin")
	var calls atomic.Int32
	entered, release := make(chan struct{}, 4), make(chan struct{})
	app.SaveAs = func(string) string {
		calls.Add(1)
		entered <- struct{}{}
		<-release
		return dest
	}
	tt := newTester(app)
	awaitDoc(t, posted, app, blobPath)
	tt.Frame()
	click(t, tt, "Download")
	<-entered
	tt.Frame()
	click(t, tt, "Download")
	tt.Frame()
	close(release)
	awaitText(t, posted, tt, "Saved")
	if n := calls.Load(); n != 1 {
		t.Fatalf("the save dialog opened %d times", n)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %v, want 0644", info.Mode().Perm())
	}
}

func TestARepeatedFailureIsAnnouncedAgain(t *testing.T) {
	app, _ := toolsApp(t, blobPath)
	dir := t.TempDir()
	app.SaveAs = func(string) string { return dir }
	tt := newTester(app)
	count := func() int {
		n := 0
		for _, said := range tt.Announcements() {
			if strings.Contains(said, "Not saved") {
				n++
			}
		}
		return n
	}
	click(t, tt, "Download")
	tt.Frame()
	click(t, tt, "Download")
	tt.Frame()
	if n := count(); n != 2 {
		t.Fatalf("the failure was announced %d times, want 2: %q", n, tt.Announcements())
	}
}

type gatedCopy struct {
	*fixture
	entered  chan struct{}
	release  chan struct{}
	streamed chan struct{}
	streamGo chan struct{}
}

func (g *gatedCopy) DocBytes(ctx context.Context, id, path string) ([]byte, error) {
	b, err := g.fixture.DocBytes(ctx, id, path)
	if g.release != nil {
		g.entered <- struct{}{}
		<-g.release
	}
	return b, err
}

func (g *gatedCopy) DocStream(ctx context.Context, id, path string, dst io.Writer) (int64, error) {
	if g.streamGo != nil {
		g.streamed <- struct{}{}
		<-g.streamGo
	}
	return g.fixture.DocStream(ctx, id, path, dst)
}

func gatedApp(t *testing.T, g *gatedCopy) (*desktop.App, chan func()) {
	t.Helper()
	app := newDesktop(func() (desktop.ReadModel, error) { return g, nil })
	app.DraftDir = t.TempDir()
	posted := make(chan func(), 16)
	app.Post = func(fn func()) { posted <- fn }
	app.Boot()
	drain(posted)
	return app, posted
}

func TestCopyThenDownloadOverlapLeavesBothButtonsWorking(t *testing.T) {
	g := &gatedCopy{fixture: docFixture(t), entered: make(chan struct{}, 4), release: make(chan struct{})}
	app, posted := gatedApp(t, g)
	var saves atomic.Int32
	dest := filepath.Join(t.TempDir(), "n.txt")
	app.SaveAs = func(string) string { saves.Add(1); return dest }
	app.OpenDoc(notesPath)
	tt := newTester(app)
	awaitDoc(t, posted, app, notesPath)
	tt.Frame()
	click(t, tt, "Copy contents")
	<-g.entered
	click(t, tt, "Download")
	awaitText(t, posted, tt, "Saved")
	close(g.release)
	await(t, posted, "the copy", func() bool {
		tt.Frame()
		return tt.Clipboard() != ""
	})
	click(t, tt, "Download")
	awaitText(t, posted, tt, "Saved")
	if n := saves.Load(); n != 2 {
		t.Fatalf("Download opened the dialog %d times, want 2", n)
	}
	tt.Frame()
	click(t, tt, "Copied")
	select {
	case <-g.entered:
	case <-time.After(time.Minute):
		t.Fatal("the second copy never started")
	}
	drain(posted)
}

func TestDownloadThenCopyOverlapLeavesBothButtonsWorking(t *testing.T) {
	g := &gatedCopy{fixture: docFixture(t), streamed: make(chan struct{}, 4), streamGo: make(chan struct{})}
	app, posted := gatedApp(t, g)
	var saves atomic.Int32
	dest := filepath.Join(t.TempDir(), "n.txt")
	app.SaveAs = func(string) string { saves.Add(1); return dest }
	app.OpenDoc(notesPath)
	tt := newTester(app)
	awaitDoc(t, posted, app, notesPath)
	tt.Frame()
	click(t, tt, "Download")
	<-g.streamed
	click(t, tt, "Copy contents")
	await(t, posted, "the copy", func() bool {
		tt.Frame()
		return tt.Clipboard() != ""
	})
	close(g.streamGo)
	awaitText(t, posted, tt, "Saved")
	click(t, tt, "Download")
	awaitText(t, posted, tt, "Saved")
	if n := saves.Load(); n != 2 {
		t.Fatalf("Download opened the dialog %d times, want 2", n)
	}
}

func TestADownloadFromAnEarlierVisitDoesNotLandOnTheNewVisit(t *testing.T) {
	g := &gatedCopy{fixture: docFixture(t), streamed: make(chan struct{}, 4), streamGo: make(chan struct{})}
	app, posted := gatedApp(t, g)
	app.SaveAs = func(string) string { return filepath.Join(t.TempDir(), "n.txt") }
	app.OpenDoc(notesPath)
	tt := newTester(app)
	awaitDoc(t, posted, app, notesPath)
	tt.Frame()
	saved, post := make(chan func(), 1), app.Post
	app.Post = func(fn func()) { saved <- fn }
	click(t, tt, "Download")
	app.Post = post
	<-g.streamed
	app.OpenDoc(designPath)
	awaitDoc(t, posted, app, designPath)
	app.OpenDoc(notesPath)
	awaitDoc(t, posted, app, notesPath)
	tt.Frame()
	close(g.streamGo)
	select {
	case land := <-saved:
		land()
	case <-time.After(time.Minute):
		t.Fatal("the save never ended")
	}
	tt.Frame()
	mustNotText(t, tt, "Saved")
}

func TestACopyFromAnEarlierVisitDoesNotLandOnTheNewVisit(t *testing.T) {
	f := docFixture(t)
	g := &gatedCopy{fixture: f, entered: make(chan struct{}, 4), release: make(chan struct{})}
	app := newDesktop(func() (desktop.ReadModel, error) { return g, nil })
	app.DraftDir = t.TempDir()
	posted := make(chan func(), 16)
	app.Post = func(fn func()) { posted <- fn }
	app.Boot()
	drain(posted)
	app.OpenDoc(notesPath)
	tt := newTester(app)
	awaitDoc(t, posted, app, notesPath)
	tt.Frame()
	click(t, tt, "Copy contents")
	<-g.entered
	app.OpenDoc(designPath)
	drain(posted)
	app.OpenDoc(notesPath)
	drain(posted)
	tt.Frame()
	close(g.release)
	drain(posted)
	tt.Frame()
	if got := tt.Clipboard(); got != "" {
		t.Fatalf("a copy from the first visit landed: %q", got)
	}
	mustNotText(t, tt, "Copied")
}

func TestRenderedAndSourceAreOneTwoStateSwitch(t *testing.T) {
	app, _ := toolsApp(t, designPath)
	tt := newTester(app)
	if !has(tt, "Rendered, on") || !has(tt, "Source, off") {
		t.Fatalf("start: %q", tt.Texts())
	}
	click(t, tt, "Source")
	tt.Frame()
	if !app.DocSource || !has(tt, "Source, on") || !has(tt, "Rendered, off") {
		t.Fatalf("source: %v %q", app.DocSource, tt.Texts())
	}
	click(t, tt, "Source")
	tt.Frame()
	if !app.DocSource {
		t.Fatal("clicking the side that is on turned it off")
	}
	click(t, tt, "Rendered")
	tt.Frame()
	if app.DocSource || !has(tt, "Rendered, on") || !has(tt, "Source, off") {
		t.Fatalf("rendered: %v %q", app.DocSource, tt.Texts())
	}
}

func TestOverflowHoldsEveryFormerAction(t *testing.T) {
	cases := []struct {
		rel    string
		source bool
		want   []string
		not    []string
	}{
		{designPath, false, []string{"Copy contents", "Download", "Wide"}, []string{"Wrap"}},
		{designPath, true, []string{"Copy contents", "Download", "Wide", "Wrap"}, nil},
		{notesPath, false, []string{"Copy contents", "Download", "Wide", "Wrap"}, nil},
		{blobPath, false, []string{"Download"}, []string{"Copy contents", "Wide", "Wrap"}},
		{"reports/t1/plan.pdf", false, []string{"Download"}, []string{"Copy contents", "Wide", "Wrap"}},
	}
	for _, tc := range cases {
		app, _ := toolsApp(t, tc.rel)
		app.DocSource = tc.source
		tt := newTester(app)
		for _, gone := range []string{"Copy contents", "Download", "Wide", "Wrap"} {
			if gone != "Download" || slices.Contains(tc.want, "Wide") {
				mustNotShownOutside(t, tt, gone)
			}
		}
		if err := tt.Click("More document actions"); err != nil {
			t.Fatalf("%s: %v", tc.rel, err)
		}
		for _, w := range tc.want {
			if !tt.HasText(w) {
				t.Errorf("%s source=%v: menu lacks %q in %q", tc.rel, tc.source, w, tt.Texts())
			}
		}
		for _, w := range tc.not {
			if tt.HasText(w) {
				t.Errorf("%s source=%v: menu has %q", tc.rel, tc.source, w)
			}
		}
	}
}

func mustNotShownOutside(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if tt.HasText(label) {
		t.Errorf("%q is on the toolbar, want it in the overflow menu only", label)
	}
}

func TestFindButtonOpensTheFindBoxAndSourceForRenderedMarkdown(t *testing.T) {
	app, _ := toolsApp(t, designPath)
	tt := newTester(app)
	click(t, tt, "Find")
	tt.Frame()
	tt.Frame()
	mustText(t, tt, "## Goals")
	if !tt.Focused("Find in file") {
		t.Fatal("the find box has no focus")
	}
	if app.DocSource {
		t.Fatal("Find saved Source as the view of every document")
	}
	click(t, tt, "Rendered")
	tt.Frame()
	mustNotText(t, tt, "## Goals")
	click(t, tt, "Find")
	tt.Frame()
	app.OpenDoc(pagePath)
	app.OpenDoc(designPath)
	tt.Frame()
	tt.Frame()
	mustNotText(t, tt, "## Goals")
}

func settleDoc(tt *ui.Tester) {
	for range 10 {
		tt.Frame()
		tt.Advance(20 * time.Millisecond)
	}
}

func TestBracketsStepThroughTheFolder(t *testing.T) {
	app, _ := toolsApp(t, notesPath)
	tt := newTester(app)
	tt.Key(0, ui.KeyBracketRight)
	settleDoc(tt)
	if app.Ref != "reports/t1/plan.pdf" {
		t.Fatalf("] went to %q", app.Ref)
	}
	tt.Key(0, ui.KeyBracketLeft)
	settleDoc(tt)
	tt.Key(0, ui.KeyBracketLeft)
	settleDoc(tt)
	if app.Ref != designPath {
		t.Fatalf("[ twice went to %q", app.Ref)
	}
	tt.Key(0, ui.KeyBracketLeft)
	settleDoc(tt)
	if app.Ref != designPath {
		t.Fatalf("[ at the first document went to %q", app.Ref)
	}
	app.OpenDoc("reports/t1/z-last.txt")
	settleDoc(tt)
	tt.Key(0, ui.KeyBracketRight)
	settleDoc(tt)
	if app.Ref != "reports/t1/z-last.txt" {
		t.Fatalf("] at the last document went to %q", app.Ref)
	}
}

func TestBracketsTypeIntoAFocusedTextFieldAndDoNotStep(t *testing.T) {
	app, _ := toolsApp(t, notesPath)
	tt := newTester(app)
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	tt.Type("[a]")
	tt.Key(0, ui.KeyBracketRight)
	tt.Key(0, ui.KeyBracketLeft)
	tt.Frame()
	if app.Ref != notesPath {
		t.Fatalf("a bracket in the find box moved to %q", app.Ref)
	}
	if !tt.HasText("[a]") && !tt.Focused("Find in file") {
		t.Fatalf("the find box lost the text: %q", tt.Texts())
	}
}

func menuRowPixels(t *testing.T, rel string, set func(*desktop.App), label string) []uint8 {
	t.Helper()
	app, _ := toolsApp(t, rel)
	app.SaveAs = func(string) string { return "" }
	set(app)
	tt := newTester(app)
	if err := tt.Click("More document actions"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("no %q in %q", label, tt.Texts())
	}
	img := tt.Image()
	rect := image.Rect(int(r.X)+2, int(r.Y)+2, int(r.X+r.W)-2, int(r.Y+r.H)-2).Intersect(img.Bounds())
	var out []uint8
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			out = append(out, uint8(r>>8), uint8(g>>8), uint8(b>>8))
		}
	}
	return out
}

func TestMenuItemsShowTheirDisabledAndCheckedState(t *testing.T) {
	none := func(*desktop.App) {}
	if bytes.Equal(menuRowPixels(t, designPath, none, "Download"), menuRowPixels(t, designPath, func(a *desktop.App) { a.SaveAs = nil }, "Download")) {
		t.Error("Download looks the same with and without a save dialog")
	}
	if bytes.Equal(menuRowPixels(t, designPath, none, "Wide"), menuRowPixels(t, designPath, func(a *desktop.App) { a.DocWide = true }, "Wide")) {
		t.Error("Wide looks the same checked and unchecked")
	}
	src := func(a *desktop.App) { a.DocSource = true }
	srcWrap := func(a *desktop.App) { a.DocSource, a.DocWrap = true, true }
	if bytes.Equal(menuRowPixels(t, designPath, src, "Wrap"), menuRowPixels(t, designPath, srcWrap, "Wrap")) {
		t.Error("Wrap looks the same checked and unchecked")
	}
}

func TestFindButtonFocusesTheFindBoxOnText(t *testing.T) {
	app, _ := toolsApp(t, notesPath)
	tt := newTester(app)
	click(t, tt, "Find")
	settleDoc(tt)
	if !tt.Focused("Find in file") {
		t.Fatal("the find box has no focus after Find")
	}
}

func TestFindIsOnlyOnKindsThatCanFind(t *testing.T) {
	for _, rel := range []string{designPath, notesPath} {
		app, _ := toolsApp(t, rel)
		if !has(newTester(app), "Find") {
			t.Errorf("%s: no Find", rel)
		}
	}
	if _, tt := openKind(t, kindsFixture(t), pagePath, false); !has(tt, "Find") {
		t.Errorf("html: no Find")
	}
	for _, rel := range []string{salesCSV, planPath, voicePath, clipPath} {
		_, tt := openKind(t, kindsFixture(t), rel, false)
		if has(tt, "Find") {
			t.Errorf("%s: Find is shown where nothing can be found", rel)
		}
	}
	for _, rel := range []string{blobPath, "reports/t1/shot-1.png"} {
		app, _ := toolsApp(t, rel)
		if has(newTester(app), "Find") {
			t.Errorf("%s: Find is shown where nothing can be found", rel)
		}
	}
}

func TestSteppingWithBracketsLeavesNoHistory(t *testing.T) {
	app, _ := toolsApp(t, notesPath)
	tt := newTester(app)
	tt.Key(0, ui.KeyBracketRight)
	settleDoc(tt)
	click(t, tt, "Back")
	settleDoc(tt)
	if app.Screen == desktop.DocScreen {
		t.Fatalf("Back after ] landed on a document, %q", app.Ref)
	}
}

func TestTheSwitchAndTheMenuNameTheBracketKeys(t *testing.T) {
	app, _ := toolsApp(t, designPath)
	tt := newTester(app)
	for _, at := range []string{"Source", "More document actions"} {
		r, ok := tt.Find(at)
		if !ok {
			t.Fatalf("no %q", at)
		}
		tt.Move(r.X+r.W/2, r.Y+r.H/2)
		tt.Advance(time.Second)
		tt.Frame()
		seen := false
		for _, s := range tt.Texts() {
			if strings.Contains(s, "[ and ] open the previous and next document") {
				seen = true
			}
		}
		if !seen {
			t.Errorf("resting on %q shows no hint for [ and ]", at)
		}
		tt.Move(2, 2)
		tt.Advance(time.Second)
		tt.Frame()
	}
}
