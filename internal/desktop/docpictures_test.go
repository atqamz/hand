package desktop_test

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

const auditPath = "reports/t1/audit.md"

func auditApp(t *testing.T, body string, pictures ...string) (*desktop.App, *ui.Tester, *fixture) {
	t.Helper()
	f := withDocs(t, viewFixture(t))
	blue := color.RGBA{0x40, 0x7a, 0xcc, 255}
	for _, p := range pictures {
		f.docBytes[p] = stripes(t, 480, 270, blue)
		f.docs[p] = desktop.Doc{Path: p, Name: p, Kind: "image", Size: 100, At: at("1")}
	}
	f.docBytes[auditPath] = []byte(body)
	f.docs[auditPath] = desktop.Doc{Path: auditPath, Name: "audit.md", Kind: "markdown", Text: true, Size: int64(len(body)), At: at("1")}
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenDoc(auditPath)
	for range 8 {
		tt.Frame()
	}
	return app, tt, f
}

func raws(f *fixture) (out []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for c := range f.calls {
		if rel, ok := strings.CutPrefix(c, "raw:"); ok && rel != auditPath {
			out = append(out, rel)
		}
	}
	slices.Sort(out)
	return out
}

func TestAMarkdownFileDrawsItsPictures(t *testing.T) {
	body := "# Audit\n\n**Needs**\n![](shots/needs.png)\nafter it\n\n- ![From the fleet](reports/t9/shots/root.png)\n\n" +
		"![Gone](shots/gone.png)\n\n![Out](../../../outside.png)\n\n![Far](https://example.com/a.png)\n\n" +
		"See ![the badge](shots/badge.png) here.\n\n| a |\n| - |\n| ![](shots/cell.png) |\n"
	app, tt, f := auditApp(t, body, "reports/t1/shots/needs.png", "reports/t9/shots/root.png")
	tt.SetSize(windowWidth, 3000)
	for range 4 {
		tt.Frame()
	}
	for _, label := range []string{"Picture ", "Picture From the fleet"} {
		if r, ok := tt.Find(label); !ok || r.H < 100 || r.W < 100 {
			t.Errorf("%q is not drawn: %v %v in %q", label, r, ok, tt.Texts())
		}
	}
	mustText(t, tt, "Gone", "reports/t1/shots/gone.png", "Out", "after it")
	mustNotText(t, tt, "Image")
	for _, rel := range raws(f) {
		if strings.Contains(rel, "example.com") || strings.Contains(rel, "..") || strings.Contains(rel, "badge") || strings.Contains(rel, "cell") {
			t.Errorf("the window read %q", rel)
		}
	}
	click(t, tt, "Picture From the fleet")
	if app.Ref != "reports/t9/shots/root.png" {
		t.Fatalf("a click on the picture opened %q", app.Ref)
	}
}

func TestALinkToAPictureOpensItFromTheFileOrTheFleetFolder(t *testing.T) {
	for _, c := range []struct{ link, want string }{
		{"shots/x.png", "reports/t1/shots/x.png"},
		{"reports/t9/shots/x.png", "reports/t9/shots/x.png"},
		{"../t9/shots/x.png", "reports/t9/shots/x.png"},
	} {
		app, tt, _ := auditApp(t, "Open [the shot]("+c.link+") now.\n", c.want)
		click(t, tt, "the shot")
		tt.Frame()
		if app.Ref != c.want {
			t.Errorf("%s opened %q, want %q", c.link, app.Ref, c.want)
		}
	}
}

func TestAMarkdownFileReadsAPictureOnlyNearTheViewAndKeepsItsPlace(t *testing.T) {
	gap := strings.Repeat("A line of the report.\n\n", 200)
	app, tt, f := auditApp(t, "![One](one.png)\n\n"+gap+"![Two](two.png)\n", "reports/t1/one.png")
	f.docBytes["reports/t1/two.png"] = stripes(t, 480, 90, color.RGBA{0xcc, 0x40, 0x40, 255})
	defer desktop.SetShotBudget(480 * 270)()
	if got := raws(f); !slices.Equal(got, []string{"reports/t1/one.png"}) {
		t.Fatalf("read %q before the second picture was near", got)
	}
	end := func(dy float32) float32 {
		for range 60 {
			tt.Scroll(600, 500, 0, dy)
			tt.Frame()
		}
		_, height := desktop.ViewerScroll(app)
		return height
	}
	oneReleased := end(1000)
	if got := raws(f); !slices.Contains(got, "reports/t1/two.png") {
		t.Fatalf("the second picture never loaded: %q", got)
	}
	twoReleased := end(-1000)
	if oneReleased != twoReleased || desktop.DocPictureHeld(app) > 480*270 {
		t.Fatalf("the page is %v with the first picture released and %v with the second, held %d",
			oneReleased, twoReleased, desktop.DocPictureHeld(app))
	}
}

func picturedReport(parts int) (body string, pictures []string) {
	for i := range parts {
		body += fmt.Sprintf("Line %d of the report.\n\n![P%d](p%d.png)\n\n", i, i, i)
		pictures = append(pictures, fmt.Sprintf("reports/t1/p%d.png", i))
	}
	return body, pictures
}

func settlePictures(tt *ui.Tester) {
	for range 6 {
		tt.Frame()
	}
}

func yOf(t *testing.T, tt *ui.Tester, text string) float32 {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("no %q in %q", text, tt.Texts())
	}
	return r.Y
}

func scrollToLine(tt *ui.Tester, text string, step float32) {
	for range 200 {
		if r, ok := tt.Find(text); ok && r.Y > 100 && r.Y < 400 {
			return
		}
		tt.Scroll(600, 500, 0, step)
		settlePictures(tt)
	}
}

func TestBackFromAPictureReturnsToTheSameLine(t *testing.T) {
	body, pictures := picturedReport(12)
	app, tt, _ := auditApp(t, body, pictures...)
	scrollToLine(tt, "Line 6 of the report.", 100)
	before := yOf(t, tt, "Line 6 of the report.")
	click(t, tt, "Picture P6")
	settlePictures(tt)
	if app.Ref != "reports/t1/p6.png" {
		t.Fatalf("a click opened %q", app.Ref)
	}
	app.Back()
	settlePictures(tt)
	if after := yOf(t, tt, "Line 6 of the report."); after != before {
		t.Fatalf("after Back the line stands at %v, was %v", after, before)
	}
}

func TestAPictureThatLoadsAboveTheViewDoesNotMoveTheText(t *testing.T) {
	var body string
	var pictures []string
	var lines []string
	for i := range 6 {
		body += fmt.Sprintf("![P%d](p%d.png)\n\n", i, i)
		pictures = append(pictures, fmt.Sprintf("reports/t1/p%d.png", i))
		for j := range 30 {
			lines = append(lines, fmt.Sprintf("Part %d line %d.", i, j))
			body += lines[len(lines)-1] + "\n\n"
		}
	}
	_, tt, f := auditApp(t, body, pictures...)
	tt.Scroll(600, 500, 0, 1e6)
	settlePictures(tt)
	read := len(raws(f))
	for range 80 {
		var line string
		var was float32
		for _, s := range lines {
			if r, ok := tt.Find(s); ok && r.H > 10 && r.Y > 200 && r.Y < 560 {
				line, was = s, r.Y
				break
			}
		}
		if line == "" {
			t.Fatalf("no line in view: %q", tt.Texts())
		}
		tt.Scroll(600, 500, 0, -100)
		settlePictures(tt)
		if now := yOf(t, tt, line); now < was+99 || now > was+101 {
			t.Fatalf("%q moved from %v to %v over a scroll of 100", line, was, now)
		}
		if len(raws(f)) > read+1 {
			return
		}
	}
	t.Fatalf("too few pictures loaded on the way up: %d, then %q", read, raws(f))
}

func TestAMarkdownFileKeepsOneFleetsPicturesFromAnother(t *testing.T) {
	app, tt, f := auditApp(t, "![One](one.png)\n", "reports/t1/one.png")
	first, _ := tt.Find("Picture One")
	f.mu.Lock()
	f.docBytes["reports/t1/one.png"] = stripes(t, 480, 90, color.RGBA{0xcc, 0x40, 0x40, 255})
	f.mu.Unlock()
	app.SelectFleet(secondID)
	app.OpenDoc(auditPath)
	settlePictures(tt)
	if second, ok := tt.Find("Picture One"); !ok || second.H >= first.H {
		t.Fatalf("the other fleet's file draws %v, the first drew %v", second, first)
	}
}

func TestARefreshReadsAChangedPictureAgain(t *testing.T) {
	app, tt, f := auditApp(t, "![One](one.png)\n", "reports/t1/one.png")
	first, _ := tt.Find("Picture One")
	f.mu.Lock()
	f.docBytes["reports/t1/one.png"] = stripes(t, 480, 90, color.RGBA{0xcc, 0x40, 0x40, 255})
	f.mu.Unlock()
	app.Reload()
	settlePictures(tt)
	if now, ok := tt.Find("Picture One"); !ok || now.H >= first.H {
		t.Fatalf("after a refresh the picture is %v, was %v", now, first)
	}
}

func TestAPictureShownTwiceAtTwoHeightsLeavesThePageStill(t *testing.T) {
	lines := strings.Repeat("A line of the report.\n\n", 60)
	body := "![Caption](one.png)\n\n" + lines + "![](one.png)\n\n" + lines
	app, tt, _ := auditApp(t, body, "reports/t1/one.png")
	tt.Scroll(600, 500, 0, 700)
	settlePictures(tt)
	before, _ := desktop.ViewerScroll(app)
	settlePictures(tt)
	if after, _ := desktop.ViewerScroll(app); after != before || before > 800 || tt.FramePending() {
		t.Fatalf("the page went from %v to %v on its own, frame pending %v", before, after, tt.FramePending())
	}
}

func TestAKeptPictureSizeBelongsToItsFleet(t *testing.T) {
	const picture = "reports/t1/one.png"
	app, tt, f := auditApp(t, "![One](one.png)\n", picture)
	gate := make(chan struct{})
	f.rawHeld, f.rawGate = picture, gate
	posted := make(chan func(), 64)
	app.Post = func(fn func()) { posted <- fn }
	app.SelectFleet(secondID)
	settle(t, posted)
	app.OpenDoc(auditPath)
	for range 3 {
		settle(t, posted)
		settlePictures(tt)
	}
	if r, ok := tt.Find("Picture One"); ok {
		t.Fatalf("an unread picture of the other fleet is drawn at %v", r)
	}
	mustText(t, tt, "Loading…")
	close(gate)
	settle(t, posted)
}

func TestARefreshKeepsTheOldPictureUntilTheNewOneIsThere(t *testing.T) {
	const picture = "reports/t1/one.png"
	app, tt, f := auditApp(t, "![One](one.png)\n", picture)
	gate := make(chan struct{})
	f.mu.Lock()
	f.docBytes[picture] = stripes(t, 480, 90, color.RGBA{0xcc, 0x40, 0x40, 255})
	f.mu.Unlock()
	f.rawHeld, f.rawGate = picture, gate
	posted := make(chan func(), 64)
	app.Post = func(fn func()) { posted <- fn }
	app.Reload()
	for range 3 {
		settle(t, posted)
		settlePictures(tt)
	}
	if got := f.count("raw:" + picture); got != 2 || desktop.DocPictureHeld(app) != 480*270 {
		t.Fatalf("while the new picture is read: %d reads, %d pixels held", got, desktop.DocPictureHeld(app))
	}
	close(gate)
	settle(t, posted)
	settlePictures(tt)
	if got := desktop.DocPictureHeld(app); got != 480*90 {
		t.Fatalf("after the read %d pixels are held", got)
	}
}

func TestARefreshThatFindsAPictureBrokenShowsItsPath(t *testing.T) {
	app, tt, f := auditApp(t, "![One](one.png)\n", "reports/t1/one.png")
	f.mu.Lock()
	f.docBytes["reports/t1/one.png"] = []byte("broken")
	f.mu.Unlock()
	app.Reload()
	settlePictures(tt)
	mustText(t, tt, "reports/t1/one.png")
	if r, ok := tt.Find("Picture One"); ok {
		t.Fatalf("the old picture still stands at %v", r)
	}
}
