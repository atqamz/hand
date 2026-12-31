package desktop_test

import (
	"fmt"
	"image"
	"image/color"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

type layoutSize struct{ w, h int }

func (s layoutSize) String() string { return fmt.Sprintf("%dx%d", s.w, s.h) }

var layoutSizes = []layoutSize{
	{1440, 900},
	{1024, 768},
	{desktop.MinWindowWidth, 720},
}

func eachLayout(t *testing.T, scenes []layoutScene, run func(t *testing.T, sc layoutScene, sz layoutSize, dark bool, tt *ui.Tester)) {
	t.Helper()
	for _, sc := range scenes {
		for _, sz := range layoutSizes {
			for _, dark := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/%s", sc.name, sz, theme(dark)), func(t *testing.T) {
					run(t, sc, sz, dark, sc.open(t, sz.w, sz.h, dark))
				})
			}
		}
	}
}

func underlay(t *testing.T, sc layoutScene, sz layoutSize, dark bool) []textBox {
	if sc.under == nil {
		return nil
	}
	texts, _ := readBoxes(sc.under(t, sz.w, sz.h, dark))
	return texts
}

func layerFor(t *testing.T, sc layoutScene, sz layoutSize, dark bool, tt *ui.Tester) layer {
	t.Helper()
	v, bad := layerOf(tt, underlay(t, sc, sz, dark))
	if bad != "" {
		t.Fatal(bad)
	}
	return v
}

func TestLayoutNoTextIsSilentlyLeftUnchecked(t *testing.T) {
	eachLayout(t, layoutScenes(), func(t *testing.T, sc layoutScene, sz layoutSize, dark bool, tt *ui.Tester) {
		v := layerFor(t, sc, sz, dark, tt)
		modal := sc.modal != nil && sc.modal(sz.w)
		if (v.dropped > 0) != modal {
			t.Fatalf("modal %v but %d of %d texts are under a modal dialog", modal, v.dropped, v.total)
		}
		if named := sc.under != nil && !modal; (v.known > 0) != named {
			t.Fatalf("%d texts taken out as the underlay, scene names one: %v", v.known, named)
		}
		if v.checked() < 5 {
			t.Fatalf("only %d of %d texts are checked", v.checked(), v.total)
		}
		if modal && v.checked() != sc.dialog {
			t.Fatalf("the dialog has %d checked texts, the scene expects %d (of %d, %d under it)", v.checked(), sc.dialog, v.total, v.dropped)
		}
	})
}

func TestLayoutEverySceneLoadsAndDrawsText(t *testing.T) {
	eachLayout(t, layoutScenes(), func(t *testing.T, sc layoutScene, sz layoutSize, dark bool, tt *ui.Tester) {
		if len(tt.Texts()) < 5 {
			t.Fatalf("the scene draws %d texts: %q", len(tt.Texts()), tt.Texts())
		}
		for _, s := range tt.Texts() {
			if s == "Could not reach the board" || s == "The board refused the request" {
				t.Fatalf("the scene shows the error screen %q", s)
			}
			if bad := errorText(s); bad && !contains(sc.errors, s) {
				t.Fatalf("the scene shows an error state %q the fixture does not name", s)
			}
		}
	})
}

func TestLayoutNothingOverflowsTheWindowOrItsPane(t *testing.T) {
	eachLayout(t, layoutScenes(), func(t *testing.T, sc layoutScene, sz layoutSize, dark bool, tt *ui.Tester) {
		report(t, "overflow", noOverflow(tt, sz.w, sz.h, false, nil))
	})
}

func TestLayoutNoControlReachesPastItsClip(t *testing.T) {
	eachLayout(t, layoutScenes(), func(t *testing.T, sc layoutScene, sz layoutSize, dark bool, tt *ui.Tester) {
		report(t, "clip", pastClip(layerFor(t, sc, sz, dark, tt).hits))
	})
}

func TestLayoutControlsKeepTheirMinimumHitSize(t *testing.T) {
	eachLayout(t, layoutScenes(), func(t *testing.T, sc layoutScene, sz layoutSize, dark bool, tt *ui.Tester) {
		report(t, "hit size", smallTargets(hitsOf(tt), tolerances(), sz.w))
	})
}

func TestLayoutNoTextIsOverprinted(t *testing.T) {
	eachLayout(t, layoutScenes(), func(t *testing.T, sc layoutScene, sz layoutSize, dark bool, tt *ui.Tester) {
		v := layerFor(t, sc, sz, dark, tt)
		report(t, "overprint", overprinted(v))
		report(t, "text outside the label that names it", strayed(v))
		report(t, "collapsed text", collapsed(v, sz.w, sz.h))
	})
}

func TestLayoutTextKeepsItsContrast(t *testing.T) {
	eachLayout(t, layoutScenes(), func(t *testing.T, sc layoutScene, sz layoutSize, dark bool, tt *ui.Tester) {
		report(t, "contrast", lowContrast(layerFor(t, sc, sz, dark, tt), tt.Image(), tolerances()))
	})
}

func TestLayoutNoRuleIsDoubled(t *testing.T) {
	eachLayout(t, layoutScenes(), func(t *testing.T, sc layoutScene, sz layoutSize, dark bool, tt *ui.Tester) {
		pairs := rulePairs(tt.Image(), dark)
		hits := hitsOf(tt)
		report(t, "double hairline", doubledRules(pairs, hits, tolerances()))
		report(t, "double hairline with the macOS and Windows exemption", doubledRules(pairs, hits, otherTolerance(darwinInk)))
	})
}

func TestLayoutAnEdgeScrolledToTheAnswerRowIsNoSecondRule(t *testing.T) {
	for _, sc := range layoutScenes() {
		if sc.name != "ask" {
			continue
		}
		inBothThemes(t, "1024x768", func(t *testing.T, dark bool) {
			tt := sc.open(t, 1024, 768, dark)
			board, ok := tt.Find("Open ticket")
			if !ok || board.H == 0 {
				t.Fatalf("no open item in %q", brief(tt))
			}
			var found []string
			for range 90 {
				tt.Scroll(board.X+board.W/2, board.Y+board.H/2, 0, 1)
				tt.Frame()
				found = append(found, doubledRules(rulePairs(tt.Image(), dark), hitsOf(tt), tolerances())...)
			}
			report(t, "double hairline", found)
		})
	}
}

func ruleRows(img *image.RGBA, colors ...ui.Color) map[int][][2]int {
	b := img.Bounds()
	want := make([][3]uint8, len(colors))
	for i, c := range colors {
		want[i] = [3]uint8{c.R, c.G, c.B}
	}
	rows := map[int][][2]int{}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := img.Pix[(y-b.Min.Y)*img.Stride:]
		start := -1
		for x := b.Min.X; x <= b.Max.X; x++ {
			hit := false
			if x < b.Max.X {
				o := (x - b.Min.X) * 4
				px := [3]uint8{row[o], row[o+1], row[o+2]}
				for _, w := range want {
					if px == w {
						hit = true
						break
					}
				}
			}
			switch {
			case hit && start < 0:
				start = x
			case !hit && start >= 0:
				if x-start >= 120 {
					rows[y] = append(rows[y], [2]int{start, x})
				}
				start = -1
			}
		}
	}
	return rows
}

const controlRadius = 6

type rulePair struct{ y1, y2, lo, hi int }

func (p rulePair) String() string {
	return fmt.Sprintf("rules at y=%d and y=%d, x %d to %d", p.y1, p.y2, p.lo, p.hi)
}

func ownBorder(p rulePair, hits []hitBox, tol tolerance) bool {
	for _, h := range hits {
		top, bot := int(h.R.Y), int(h.R.Y+h.R.H)
		left, right := int(h.R.X), int(h.R.X+h.R.W)
		switch {
		case h.Flags&hitClickable != 0 && h.R.H > 0 && h.R.H <= 60:
			if p.y2-p.y1 != 1 || p.lo-left < controlRadius-1 || p.lo-left > controlRadius+1+tol.arc {
				continue
			}
			if cut, ok := clippedRight(h, hits); ok {
				if cut-p.hi < 0 || cut-p.hi > 1 {
					continue
				}
			} else if right-p.hi < controlRadius-1 || right-p.hi > controlRadius+1+tol.arc {
				continue
			}
			if near(p.y1, top) || near(p.y2, bot-1) {
				return true
			}
		case tol.viewer && h.Flags&hitScrollY != 0 && h.R.H > 300:
			if p.y2 >= bot-1 && p.y2 <= bot+1 && p.y1 >= bot-3 && p.lo >= left-1 && p.hi <= right+1 {
				return true
			}
		}
	}
	return false
}

func clippedRight(c hitBox, hits []hitBox) (int, bool) {
	right := int(c.R.X + c.R.W)
	cut := right
	for _, h := range hits {
		if h.Flags&hitClip == 0 || h.R.H < c.R.H || h.R.X > c.R.X || h.R.Y > c.R.Y || h.R.Y+h.R.H < c.R.Y+c.R.H {
			continue
		}
		if r := int(h.R.X + h.R.W); r > int(c.R.X) && r < cut {
			cut = r
		}
	}
	return cut, cut < right
}

func near(a, b int) bool { return a-b >= -1 && a-b <= 1 }

func rulePairs(img *image.RGBA, dark bool) []rulePair {
	k := kit.ColorsFor(dark)
	rows := ruleRows(img, k.Line, k.LineStrong)
	var out []rulePair
	for y, a := range rows {
		for gap := 1; gap <= 3; gap++ {
			for _, sa := range a {
				for _, sb := range rows[y+gap] {
					lo, hi := max(sa[0], sb[0]), min(sa[1], sb[1])
					if hi-lo >= 120 && hi-lo >= min(sa[1]-sa[0], sb[1]-sb[0])*9/10 {
						out = append(out, rulePair{y, y + gap, lo, hi})
					}
				}
			}
		}
	}
	return out
}

func nearbyHits(p rulePair, hits []hitBox) string {
	var b strings.Builder
	for _, h := range hits {
		if h.Flags&hitClickable == 0 || h.R.H <= 0 || h.R.H > 60 {
			continue
		}
		if int(h.R.Y) < p.y1-45 || int(h.R.Y+h.R.H) > p.y2+45 || int(h.R.X) > p.hi || int(h.R.X+h.R.W) < p.lo {
			continue
		}
		fmt.Fprintf(&b, "; control %.1f,%.1f %.1fx%.1f", h.R.X, h.R.Y, h.R.W, h.R.H)
	}
	return b.String()
}

func doubledRules(pairs []rulePair, hits []hitBox, tol tolerance) []string {
	var out []string
	for _, p := range pairs {
		if !ownBorder(p, hits, tol) {
			out = append(out, p.String()+nearbyHits(p, hits))
		}
	}
	return out
}

func TestLayoutNestedTasksIndentPastTheirParent(t *testing.T) {
	for _, sz := range layoutSizes {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%s", sz, theme(dark)), func(t *testing.T) {
				tt := boardOpen(layoutNested, nil)(t, sz.w, sz.h, dark)
				openTasks(t, tt, sz.w)
				x := map[string]float32{}
				for ref, title := range map[string]string{"t10": "Ship the nightly export pipeline", "t11": "Write the nightly job", "t12": "Retry the upload when the bucket is busy"} {
					r, ok := tt.Find(title)
					if !ok {
						t.Fatalf("no title for %s in %q", ref, tt.Texts())
					}
					x[ref] = r.X
				}
				if !(x["t11"] > x["t10"]) || !(x["t12"] > x["t11"]) {
					t.Fatalf("depth 1 and 2 rows are not indented past depth 0: t10 %v, t11 %v, t12 %v", x["t10"], x["t11"], x["t12"])
				}
			})
		}
	}
}

func TestLayoutMenusAndSheetsStayInsideTheWindow(t *testing.T) {
	open := map[string]func(t *testing.T, tt *ui.Tester, width int){
		"overflow menu": func(t *testing.T, tt *ui.Tester, width int) { click(t, tt, menuButton(width)) },
		"shortcut sheet": func(t *testing.T, tt *ui.Tester, width int) {
			tt.TypeKey(ui.Shift, ui.KeySlash, "?")
			tt.Frame()
		},
	}
	opened := func(name string, width int) string {
		switch {
		case name == "shortcut sheet":
			return "Keyboard shortcuts"
		case width < 900:
			return "Pages and fleets"
		}
		return "Refresh now"
	}
	names := make([]string, 0, len(open))
	for n := range open {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		for _, sz := range layoutSizes {
			for _, dark := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/%s", name, sz, theme(dark)), func(t *testing.T) {
					tt := sized(t, newApp(t, goldenFixture(t)), sz.w, sz.h, dark)
					known := hitsOf(tt)
					open[name](t, tt, sz.w)
					if len(tt.Texts()) == 0 {
						t.Fatal("nothing drawn")
					}
					if want := opened(name, sz.w); !tt.HasText(want) {
						t.Fatalf("%s did not open: no %q in %q", name, want, tt.Texts())
					}
					report(t, name, noOverflow(tt, sz.w, sz.h, true, known))
				})
			}
		}
	}
}

var dayText = regexp.MustCompile(`^[A-Z][a-z]{2}, [A-Z][a-z]{2} \d{1,2}$`)

func TestLayoutTheConversationShowsDayDividers(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			tt := sized(t, historyApp(t, historyModel(t)), windowWidth, windowHeight, dark)
			n := 0
			for _, s := range tt.Texts() {
				if dayText.MatchString(s) {
					n++
				}
			}
			if n == 0 {
				t.Fatalf("no day dividers in %q", tt.Texts())
			}
		})
	}
}

func TestLayoutDayDividersFollowTheLocalZone(t *testing.T) {
	zone := time.FixedZone("WIB", 7*3600)
	old := time.Local
	time.Local = zone
	t.Cleanup(func() { time.Local = old })
	instants := []time.Time{
		time.Date(2026, 11, 1, 3, 0, 0, 0, time.UTC),
		time.Date(2026, 10, 31, 17, 30, 0, 0, time.UTC),
		time.Date(2026, 10, 31, 16, 30, 0, 0, time.UTC),
		time.Date(2026, 10, 31, 2, 0, 0, 0, time.UTC),
	}
	f := goldenFixture(t)
	var entries []desktop.Entry
	for i, at := range instants {
		entries = append(entries, desktop.Entry{Role: "hand", At: at.Format(time.RFC3339), Text: fmt.Sprintf("line %d", i)})
	}
	f.timeline[fleetID] = desktop.Timeline{Live: true, Entries: entries}
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			tt := sized(t, newApp(t, f), windowWidth, windowHeight, dark)
			var got []string
			for _, s := range tt.Texts() {
				if dayText.MatchString(s) {
					got = append(got, s)
				}
			}
			if fmt.Sprint(got) != "[Sun, Nov 1]" {
				t.Fatalf("dividers %v, want one at the local day change [Sun, Nov 1]", got)
			}
			for _, clock := range []string{"Oct 31 09:00", "Oct 31 23:30"} {
				if !tt.HasText(clock) {
					t.Fatalf("no card time %q in the local zone", clock)
				}
			}
			before, okBefore := tt.Find("line 2")
			divider, okDivider := tt.Find("Sun, Nov 1")
			after, okAfter := tt.Find("line 1")
			if !okBefore || !okDivider || !okAfter {
				t.Fatalf("missing card or divider: line 2 %v, divider %v, line 1 %v in %q", okBefore, okDivider, okAfter, tt.Texts())
			}
			if !(before.Y < divider.Y && divider.Y < after.Y) {
				t.Fatalf("divider not between the last Oct 31 line and the first Nov 1 line: %v %v %v", before.Y, divider.Y, after.Y)
			}
		})
	}
}

func TestLayoutTheNavigationTargetsCanBeClicked(t *testing.T) {
	for _, sz := range layoutSizes {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%s", sz, theme(dark)), func(t *testing.T) {
				app := newApp(t, goldenFixture(t))
				tt := sized(t, app, sz.w, sz.h, dark)
				openTasks(t, tt, sz.w)
				click(t, tt, "Fix login")
				if app.Screen != desktop.TaskScreen || app.Ref != "t1" {
					t.Fatalf("Fix login opened %v %q, want the task screen for t1", app.Screen, app.Ref)
				}
			})
		}
	}
}

func openTasks(t *testing.T, tt *ui.Tester, width int) {
	t.Helper()
	if narrow(width) {
		click(t, tt, "Places")
		tt.Frame()
	}
	click(t, tt, "Tasks")
	tt.Frame()
}

func TestScenesLayout(t *testing.T) {
	n := 142
	for _, sc := range layoutScenes() {
		if !sc.fresh {
			continue
		}
		for _, dark := range []bool{false, true} {
			name := fmt.Sprintf("%d-layout-%s-%dx%d-%s", n, sc.name, windowWidth, windowHeight, theme(dark))
			t.Run(name, func(t *testing.T) {
				shotSized(t, sc.open(t, windowWidth, windowHeight, dark), name, windowWidth, windowHeight)
			})
		}
		n++
	}
}

func errorText(s string) bool {
	l := strings.ToLower(s)
	for _, w := range []string{"not found", "could not", "couldn't", "unavailable", "not_found", "refused", "unauthorized", "forbidden", "internal error"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestLayoutDetectorsSeeWhatTheyAreMeantTo(t *testing.T) {
	label := func(text string, x, y, w, h float32) textBox {
		return textBox{Text: text, R: ui.Rect{X: x, Y: y, W: w, H: h}}
	}
	for _, c := range []struct {
		name  string
		texts []textBox
		want  int
	}{
		{"an unrelated label inside a 44 px label", []textBox{label("Row title", 10, 10, 300, 44), label("Unrelated", 40, 20, 80, 17)}, 1},
		{"an unrelated label inside a 44 px label that holds two", []textBox{label("Row title", 10, 10, 300, 44), label("Other", 200, 40, 40, 12), label("Unrelated", 40, 20, 80, 17)}, 2},
		{"a landmark holding a label", []textBox{label("Masthead", 0, 0, 800, 48), label("working", 700, 16, 50, 17)}, 0},
		{"an accessible name holding its words", []textBox{label("golden, failed", 0, 0, 200, 40), label("failed", 100, 10, 40, 17)}, 0},
		{"two labels partly over each other", []textBox{label("One", 10, 10, 100, 20), label("Two", 60, 15, 100, 20)}, 1},
		{"a balloon's time on the last line of its text", []textBox{label("Message from s1", 0, 0, 300, 61), label("two lines", 14, 8, 270, 44), label("Oct 31 12:00", 220, 32, 64, 18)}, 0},
		{"a balloon's time over an upper line of its text", []textBox{label("Message from s1", 0, 0, 300, 61), label("two lines", 14, 8, 270, 44), label("Oct 31 12:00", 220, 12, 64, 18)}, 1},
		{"a balloon's time over the start of its text", []textBox{label("Message from s1", 0, 0, 300, 61), label("one line", 14, 8, 100, 22), label("12:00", 14, 10, 64, 18)}, 1},
		{"a balloon's time over the end of a full line", []textBox{label("Message from s1", 0, 0, 300, 61), label("words that reach up to the time", 14, 8, 270, 22), label("Oct 31 12:00", 220, 10, 64, 18)}, 1},
		{"a time over a line that no balloon holds", []textBox{label("two lines", 14, 8, 270, 44), label("12:00", 220, 32, 64, 18)}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := overprinted(layer{texts: c.texts}); len(got) != c.want {
				t.Fatalf("%d overprints %q, want %d", len(got), got, c.want)
			}
		})
	}

	named := []textBox{label("group Active", 76, 589, 528, 35), label("Active", 716, 603, 37, 17), label("Active 3", 119, 603, 19, 17)}
	if got := strayed(layer{texts: named}); len(got) != 1 {
		t.Fatalf("a group name pushed outside its group: %d found, want 1: %q", len(got), got)
	}
	named[1] = label("Active", 90, 603, 37, 17)
	if got := strayed(layer{texts: named}); len(got) != 0 {
		t.Fatalf("a group name inside its group: %q", got)
	}

	box := func(x, y, w, h float32, flags uint32) hitBox {
		return hitBox{R: ui.Rect{X: x, Y: y, W: w, H: h}, Flags: flags}
	}
	for _, c := range []struct {
		name string
		ref  textBox
		want int
	}{
		{"a ref in the column left of its task's title", label("t1", 142, 661, 52, 17), 0},
		{"a ref drawn to the right of its task's title", label("t1", 640, 661, 20, 17), 1},
		{"a ref straddling its task's title", label("t1", 200, 661, 52, 17), 1},
	} {
		got := strayed(layer{texts: []textBox{label("task t1", 214, 660, 412, 20), c.ref}})
		if len(got) != c.want {
			t.Fatalf("%s: %d found, want %d: %q", c.name, len(got), c.want, got)
		}
	}
	for _, c := range []struct {
		name  string
		flags uint32
		w     float32
		want  int
	}{
		{"a pointer-only 8 px resize grip", hitClickable | hitAbsolute | hitDraggable, 8, 0},
		{"a focusable draggable absolute 8 px target", hitClickable | hitFocusable | hitAbsolute | hitDraggable, 8, 1},
		{"a clickable 8 px target that is not a grip", hitClickable, 8, 1},
		{"a draggable absolute target wider than a grip", hitClickable | hitAbsolute | hitDraggable, 9, 1},
	} {
		if got := smallTargets([]hitBox{box(600, 589, c.w, 32, c.flags)}, tolerance{linkW: 12, linkH: 16}, 1440); len(got) != c.want {
			t.Fatalf("%s: %d found, want %d: %q", c.name, len(got), c.want, got)
		}
	}
	scroll := box(625, 140, 399, 500, hitScrollY)
	for _, c := range []struct {
		name  string
		hits  []hitBox
		want  int
		width int
	}{
		{"a 20x32 control in the supervisor head row", []hitBox{box(752, 52, 20, 32, hitClickable)}, 1, desktop.MinWindowWidth},
		{"a 32x32 control in the supervisor head row", []hitBox{box(752, 52, 32, 32, hitClickable)}, 0, desktop.MinWindowWidth},
		{"a 32x32 control in the supervisor head row with a 20 px high pill", []hitBox{box(752, 52, 32, 20, hitClickable)}, 1, desktop.MinWindowWidth},
		{"a link scrolled above its conversation viewport", []hitBox{scroll, box(752, 60, 13, 21, hitClickable)}, 0, desktop.MinWindowWidth},
		{"a link drawn above a viewport that comes later", []hitBox{box(752, 60, 13, 21, hitClickable), scroll}, 1, desktop.MinWindowWidth},
		{"a 10x32 target below a viewport that comes first", []hitBox{scroll, box(752, 700, 10, 32, hitClickable)}, 1, desktop.MinWindowWidth},
		{"a 22 px high control in the head from the split width", []hitBox{box(600, 10, 32, 22, hitClickable)}, 1, 1440},
		{"a 24 px high control in the head from the split width", []hitBox{box(600, 10, 32, 24, hitClickable)}, 0, 1440},
	} {
		if got := smallTargets(c.hits, tolerance{linkW: 12, linkH: 16}, c.width); len(got) != c.want {
			t.Fatalf("%s: %d found, want %d: %q", c.name, len(got), c.want, got)
		}
	}
	card := box(68, 182, 536, 427, hitClip)
	for _, c := range []struct {
		name string
		hits []hitBox
		want int
	}{
		{"a button wider than its card", []hitBox{card, box(110, 485, 505, 32, hitClickable)}, 1},
		{"a button that ends at its card's edge", []hitBox{card, box(110, 485, 494, 32, hitClickable)}, 0},
		{"a button 1 px past its card's edge", []hitBox{card, box(110, 485, 495, 32, hitClickable)}, 1},
		{"a button wider than a card that comes after it", []hitBox{box(110, 485, 505, 32, hitClickable), card}, 0},
		{"a wide button below its card", []hitBox{card, box(110, 640, 505, 32, hitClickable)}, 0},
		{"a button that starts outside the card", []hitBox{card, box(20, 485, 700, 32, hitClickable)}, 0},
		{"a link scrolled above its viewport inside another clip", []hitBox{card, box(450, 650, 300, 100, hitScrollY), box(500, 200, 150, 21, hitClickable)}, 0},
		{"a link in its viewport inside another clip", []hitBox{card, box(450, 150, 300, 500, hitScrollY), box(500, 200, 150, 21, hitClickable)}, 1},
	} {
		if got := pastClip(c.hits); len(got) != c.want {
			t.Fatalf("%s: %d found, want %d: %q", c.name, len(got), c.want, got)
		}
	}
	paint := func(extra func(img *image.RGBA)) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 60, 20))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 255, 255, 255, 255
		}
		for y := 5; y < 10; y++ {
			for x := 10; x < 15; x++ {
				img.SetRGBA(x, y, color.RGBA{200, 200, 200, 255})
			}
		}
		extra(img)
		return img
	}
	cell := ui.Rect{X: 0, Y: 0, W: 60, H: 20}
	for _, c := range []struct {
		name  string
		extra func(img *image.RGBA)
		low   bool
	}{
		{"light text alone", func(*image.RGBA) {}, true},
		{"light text beside one black pixel", func(img *image.RGBA) { img.SetRGBA(40, 3, color.RGBA{0, 0, 0, 255}) }, true},
		{"light text with a black rule across the label", func(img *image.RGBA) {
			for x := 0; x < 60; x++ {
				img.SetRGBA(x, 15, color.RGBA{0, 0, 0, 255})
			}
		}, true},
		{"light text of stems as tall as its label", func(img *image.RGBA) {
			for y := 0; y < 20; y++ {
				for x := 30; x < 32; x++ {
					img.SetRGBA(x, y, color.RGBA{190, 190, 190, 255})
				}
			}
		}, true},
		{"black stems as tall as the label", func(img *image.RGBA) {
			for y := 0; y < 20; y++ {
				for x := 30; x < 32; x++ {
					img.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
				}
			}
		}, false},
		{"black text", func(img *image.RGBA) {
			for y := 5; y < 10; y++ {
				for x := 20; x < 25; x++ {
					img.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
				}
			}
		}, false},
	} {
		got := lowContrast(layer{texts: []textBox{label("Muted", cell.X, cell.Y, cell.W, cell.H)}}, paint(c.extra), tolerance{ink: 4.5})
		if (len(got) == 1) != c.low {
			t.Fatalf("%s: flagged %v, want %v: %q", c.name, len(got) == 1, c.low, got)
		}
	}
	tied := image.NewRGBA(image.Rect(0, 0, 20, 10))
	for y := 0; y < 10; y++ {
		for x := 0; x < 20; x++ {
			c := color.RGBA{0, 0, 0, 255}
			if x >= 10 {
				c = color.RGBA{0, 0, 255, 255}
			}
			if x >= 4 && x < 6 && y >= 4 && y < 6 {
				c = color.RGBA{128, 128, 128, 255}
			}
			if x >= 14 && x < 16 && y >= 4 && y < 6 {
				c = color.RGBA{128, 128, 128, 255}
			}
			tied.SetRGBA(x, y, c)
		}
	}
	first, _ := inkContrast(tied, ui.Rect{W: 20, H: 10})
	for i := 0; i < 40; i++ {
		if got, _ := inkContrast(tied, ui.Rect{W: 20, H: 10}); got != first {
			t.Fatalf("equal black and blue backgrounds measured %.2f and %.2f from the same pixels", first, got)
		}
	}
	edge := []hitBox{box(0, 0, 200, 200, hitClip)}
	for _, c := range []struct {
		name string
		h    float32
		low  bool
	}{
		{"a light sliver cut by a viewport's edge", 14, false},
		{"a light card top 17 px high cut by a viewport's edge", 17, false},
		{"light text of normal height at a viewport's edge", 20, true},
	} {
		got := lowContrast(layer{texts: []textBox{label("Muted", 0, 0, 60, c.h)}, hits: edge}, paint(func(*image.RGBA) {}), tolerance{ink: 4.5})
		if (len(got) == 1) != c.low {
			t.Fatalf("%s: flagged %v, want %v: %q", c.name, len(got) == 1, c.low, got)
		}
	}
	bar := image.NewRGBA(image.Rect(0, 0, 20, 40))
	for i := 0; i < len(bar.Pix); i += 4 {
		bar.Pix[i], bar.Pix[i+1], bar.Pix[i+2], bar.Pix[i+3] = 255, 255, 255, 255
	}
	for y := 2; y < 38; y++ {
		for x := 6; x < 13; x++ {
			c := color.RGBA{150, 150, 150, 255}
			if y == 2 {
				c = color.RGBA{210, 210, 210, 255}
			}
			bar.SetRGBA(x, y, c)
		}
	}
	outline := image.NewRGBA(bar.Bounds())
	for i := 0; i < len(outline.Pix); i += 4 {
		outline.Pix[i], outline.Pix[i+1], outline.Pix[i+2], outline.Pix[i+3] = 255, 255, 255, 255
	}
	for y := 2; y < 38; y++ {
		for x := 6; x < 13; x++ {
			if y < 4 || y >= 36 || x < 8 || x >= 11 {
				outline.SetRGBA(x, y, color.RGBA{190, 190, 190, 255})
			}
		}
	}
	for _, c := range []struct {
		name string
		text string
		img  *image.RGBA
		low  bool
	}{
		{"a solid mark with a blended edge row", "supervisor.stopped 1m0s", bar, false},
		{"an outlined mark whose border straddles two pixel rows", "supervisor.stopped 1m0s", outline, false},
		{"a faint glyph with no letter or digit", "–", paint(func(*image.RGBA) {}), false},
		{"the same faint ink under a word", "ab", paint(func(*image.RGBA) {}), true},
	} {
		r := ui.Rect{X: 0, Y: 0, W: 60, H: 20}
		if c.img == bar || c.img == outline {
			r = ui.Rect{X: 6, Y: 2, W: 7, H: 36}
		}
		got := lowContrast(layer{texts: []textBox{{c.text, r}}}, c.img, tolerance{ink: 4.0})
		if (len(got) == 1) != c.low {
			t.Fatalf("%s: flagged %v, want %v: %q", c.name, len(got) == 1, c.low, got)
		}
	}
	for _, c := range []struct {
		name string
		top  float32
		low  bool
	}{
		{"light text flush with the top of a scroll panel, under its fade", 0, false},
		{"light text partly scrolled above a scroll panel", 10, false},
		{"light text 20 px below the top of a scroll panel", -20, true},
	} {
		got := lowContrast(layer{texts: []textBox{label("Muted", 0, 0, 60, 17.4)}, hits: []hitBox{box(0, c.top, 300, 300, hitScrollY|hitClip)}}, paint(func(*image.RGBA) {}), tolerance{ink: 4.5})
		if (len(got) == 1) != c.low {
			t.Fatalf("%s: flagged %v, want %v: %q", c.name, len(got) == 1, c.low, got)
		}
	}
	scroller := box(100, 150, 400, 400, hitScrollY|hitClip)
	header := []textBox{label("Header", 160, 80, 0, 0)}
	for _, c := range []struct {
		name string
		hits []hitBox
		want int
	}{
		{"a collapsed header above a scroll panel it does not belong to", []hitBox{scroller}, 1},
		{"a collapsed header outside the content box of the panel", []hitBox{scroller, box(100, 100, 400, 900, 0)}, 1},
		{"a collapsed child scrolled above its own panel", []hitBox{scroller, box(100, 0, 400, 900, 0)}, 0},
	} {
		if got := collapsed(layer{texts: header, hits: c.hits}, 1000, 800); len(got) != c.want {
			t.Fatalf("%s: %d found, want %d: %q", c.name, len(got), c.want, got)
		}
	}
	sideways := box(200, 250, 400, 200, hitScrollX|hitClip)
	aside := []textBox{label("Column", 800, 300, 0, 17)}
	for _, c := range []struct {
		name string
		hits []hitBox
		want int
	}{
		{"a collapsed label beside a sideways scroller it does not belong to", []hitBox{sideways}, 1},
		{"a collapsed label in the content of a sideways scroller", []hitBox{sideways, box(200, 260, 700, 180, 0)}, 0},
	} {
		if got := collapsed(layer{texts: aside, hits: c.hits}, 1000, 800); len(got) != c.want {
			t.Fatalf("%s: %d found, want %d: %q", c.name, len(got), c.want, got)
		}
	}
	control := box(100, 400, 300, 32, hitClickable|hitFocusable)
	viewer := box(100, 100, 800, 700, hitScrollY|hitClip)
	linux, other := tolerance{}, otherTolerance(darwinInk)
	for _, c := range []struct {
		name         string
		p            rulePair
		hits         []hitBox
		linux, other bool
	}{
		{"a control's own border, inset by its radius", rulePair{430, 431, 106, 394}, []hitBox{control}, false, false},
		{"a control's own top border", rulePair{400, 401, 106, 394}, []hitBox{control}, false, false},
		{"a second rule inset 4 px under a control's border", rulePair{430, 431, 104, 396}, []hitBox{control}, true, true},
		{"a second rule inset 2 px under a control's border", rulePair{430, 431, 102, 398}, []hitBox{control}, true, true},
		{"a control's own top border, cut at the right by the card that clips it", rulePair{400, 401, 106, 350}, []hitBox{control, box(60, 380, 290, 120, hitClip)}, false, false},
		{"a 120 px rule 1 px under a clipped control's border", rulePair{400, 401, 106, 226}, []hitBox{control, box(60, 380, 290, 120, hitClip)}, true, true},
		{"a 150 px rule 1 px under a control's border, from its left inset", rulePair{400, 401, 106, 256}, []hitBox{control}, true, true},
		{"a rule 1 px under a control's border, from its right inset", rulePair{400, 401, 244, 394}, []hitBox{control}, true, true},
		{"a rule 3 px under a control's border", rulePair{428, 431, 106, 394}, []hitBox{control}, true, true},
		{"the viewer's bottom border and the content's last rule", rulePair{797, 799, 120, 880}, []hitBox{viewer}, true, false},
		{"a second rule under the viewer's top edge", rulePair{99, 101, 120, 880}, []hitBox{viewer}, true, true},
		{"a second rule adjacent to the viewer's top edge", rulePair{99, 100, 120, 880}, []hitBox{viewer}, true, true},
		{"a rule pair inside the viewer", rulePair{300, 301, 120, 880}, []hitBox{viewer}, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := len(doubledRules([]rulePair{c.p}, c.hits, linux)) == 1; got != c.linux {
				t.Fatalf("Linux rules flag it: %v, want %v", got, c.linux)
			}
			if got := len(doubledRules([]rulePair{c.p}, c.hits, other)) == 1; got != c.other {
				t.Fatalf("macOS and Windows rules flag it: %v, want %v", got, c.other)
			}
		})
	}
}
