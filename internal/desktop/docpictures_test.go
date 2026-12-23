package desktop_test

import (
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
	app, tt, f := auditApp(t, "![One](one.png)\n\n"+gap+"![Two](two.png)\n", "reports/t1/one.png", "reports/t1/two.png")
	defer desktop.SetShotBudget(480 * 270)()
	if got := raws(f); !slices.Equal(got, []string{"reports/t1/one.png"}) {
		t.Fatalf("read %q before the second picture was near", got)
	}
	before, _ := tt.Find("Picture One")
	for range 60 {
		tt.Scroll(600, 500, 0, 1000)
		tt.Frame()
	}
	if got := raws(f); !slices.Contains(got, "reports/t1/two.png") {
		t.Fatalf("the second picture never loaded: %q", got)
	}
	for range 60 {
		tt.Scroll(600, 500, 0, -1000)
		tt.Frame()
	}
	after, ok := tt.Find("Picture One")
	if !ok || after.H != before.H || before.H < 100 || desktop.DocPictureHeld(app) > 480*270 {
		t.Fatalf("the released picture is %v, was %v, held %d", after, before, desktop.DocPictureHeld(app))
	}
}
