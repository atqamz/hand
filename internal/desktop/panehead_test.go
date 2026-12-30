package desktop_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

type headCase struct {
	name string
	w, h int
	zoom float32
	page bool
	chat float32
}

func headCases() []headCase {
	return []headCase{
		{"400-pane", 900, 700, 1, false, 0},
		{"1300-page", 1300, 760, 1, true, 0},
		{"1100", 1100, 760, 1, false, 0},
		{"zoom-150", 1440, 900, 1.5, false, 0},
		{"zoom-150-page", 2100, 900, 1.5, true, 0},
		{"chat-360", 1800, 900, 1, false, 360},
		{"chat-534", 1800, 900, 1, false, 534},
		{"chat-535", 1800, 900, 1, false, 535},
		{"chat-540", 1800, 900, 1, false, 540},
		{"chat-545", 1800, 900, 1, false, 545},
		{"chat-540-page", 1800, 900, 1, true, 540},
		{"chat-560-page", 1800, 900, 1, true, 560},
		{"chat-580-page", 1800, 900, 1, true, 580},
		{"chat-584-page", 1800, 900, 1, true, 584},
		{"chat-585-page", 1800, 900, 1, true, 585},
	}
}

func headTester(t *testing.T, hc headCase, dark bool) *ui.Tester {
	t.Helper()
	f := viewFixture(t)
	app := newApp(t, f)
	tt := sized(t, app, hc.w, hc.h, dark)
	app.Zoom, app.Chat = hc.zoom, hc.chat
	tt.Frame()
	tt.Frame()
	if hc.page {
		app.OpenRef("d1")
		tt.Frame()
		tt.Frame()
	}
	return tt
}

func modelWidth(t *testing.T, tt *ui.Tester) float32 {
	t.Helper()
	texts, _ := readBoxes(tt)
	for _, b := range texts {
		if b.Text == "sonnet · low" {
			return b.R.W
		}
	}
	t.Fatal("no model name in the supervisor head")
	return 0
}

func TestTheSupervisorHeadShowsTheWholeModelName(t *testing.T) {
	for _, hc := range headCases() {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%s", hc.name, theme(dark)), func(t *testing.T) {
				whole := modelWidth(t, headTester(t, headCase{"wide", 2400, 900, hc.zoom, false, 0}, dark))
				got := modelWidth(t, headTester(t, hc, dark))
				if got < whole-0.5 {
					t.Errorf("the model name is %.1f px wide, clipped from %.1f", got, whole)
				}
			})
		}
	}
}

func headHeight(t *testing.T, tt *ui.Tester) float32 {
	t.Helper()
	r, ok := tt.Find("Supervisor")
	if !ok {
		t.Fatal("no supervisor head")
	}
	return r.H
}

func TestTheModelNameStaysInTheHeadRowWhereItFits(t *testing.T) {
	cases := []struct {
		hc  headCase
		own bool
	}{
		{headCase{"a", 2000, 900, 1, false, 540}, true},
		{headCase{"b", 2000, 900, 1, false, 548}, false},
		{headCase{"c", 2000, 900, 1, false, 640}, false},
		{headCase{"d", 2000, 900, 1, true, 580}, true},
		{headCase{"e", 2000, 900, 1, true, 588}, false},
		{headCase{"f", 2000, 900, 1, true, 640}, false},
	}
	for _, c := range cases {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s-%v-%v/%s", c.hc.name, c.hc.page, c.hc.chat, theme(dark)), func(t *testing.T) {
				texts, _ := readBoxes(headTester(t, c.hc, dark))
				var state, model float32
				for _, b := range texts {
					switch b.Text {
					case "working":
						state = b.R.Y
					case "sonnet · low":
						model = b.R.Y
					}
				}
				if state == 0 || model == 0 {
					t.Fatalf("no state word or model name in the head")
				}
				if own := model > state+kit.Control; own != c.own {
					t.Errorf("the model name sits at y %.0f against the state word at %.0f: own row %v, want %v", model, state, own, c.own)
				}
			})
		}
	}
}

func TestScenesSupervisorHead(t *testing.T) {
	for i, hc := range headCases() {
		for _, dark := range []bool{false, true} {
			name := fmt.Sprintf("%d-head-%s-%dx%d-%s", 200+i, hc.name, hc.w, hc.h, theme(dark))
			t.Run(name, func(t *testing.T) {
				shotSized(t, headTester(t, hc, dark), name, hc.w, hc.h)
			})
		}
	}
}

func TestTheStatusLineCentresItsText(t *testing.T) {
	for _, width := range []int{880, 1100} {
		inBothThemes(t, fmt.Sprint(width), func(t *testing.T, dark bool) {
			app := newApp(t, goldenFixture(t))
			tt := sized(t, app, width, windowHeight, dark)
			app.Show(desktop.TasksScreen)
			tt.Frame()
			row, ok := tt.Find("Supervisor")
			text, found := tt.Find("1 queued")
			if !ok || !found {
				t.Fatalf("no status line in %q", tt.Texts())
			}
			if off := (text.Y + text.H/2) - (row.Y + row.H/2); math.Abs(float64(off)) > 1.5 {
				t.Errorf("%d: the text sits %v from the middle of the row %v", width, off, row)
			}
		})
	}
}
