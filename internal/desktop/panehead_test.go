package desktop_test

import (
	"fmt"
	"math"
	"strings"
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
		{"chat-360-page", 1800, 900, 1, true, 360},
		{"chat-534", 994, 760, 1, false, 0},
		{"chat-535", 995, 760, 1, false, 0},
		{"chat-540", 1000, 760, 1, false, 0},
		{"chat-545", 1005, 760, 1, false, 0},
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
		{headCase{"a", 1000, 900, 1, false, 0}, true},
		{headCase{"b", 1008, 900, 1, false, 0}, false},
		{headCase{"c", 1100, 900, 1, false, 0}, false},
		{headCase{"d", 2000, 900, 1, true, 580}, true},
		{headCase{"e", 2000, 900, 1, true, 588}, false},
		{headCase{"f", 2000, 900, 1, true, 640}, false},
	}
	for _, c := range cases {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s-%d-%v-%v/%s", c.hc.name, c.hc.w, c.hc.page, c.hc.chat, theme(dark)), func(t *testing.T) {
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

func TestAStoppedSupervisorsHeadShowsTheWholeModelName(t *testing.T) {
	states := map[string]struct {
		resumable bool
		drop      string
	}{"ended": {}, "resumable": {resumable: true}, "held-switch": {resumable: true, drop: "opus high"}}
	for state, st := range states {
		for _, model := range []string{"sonnet · low", "claude-sonnet-5-6 · medium"} {
			f := viewFixture(t)
			status := f.status[fleetID]
			sup := *status.Supervisor
			sup.Status, sup.Live, sup.Resumable, sup.Blocked, sup.Keys = "interrupted", false, st.resumable, false, nil
			sup.Model, sup.Effort, _ = strings.Cut(model, " · ")
			status.Supervisor = &sup
			f.status[fleetID] = status
			models := f.models[fleetID]
			models.Drop, models.DropRef = st.drop, "s1"
			f.models[fleetID] = models
			nameWidth := func(width int, zoom float32) float32 {
				app := newApp(t, f)
				tt := sized(t, app, width, 900, false)
				app.Zoom = zoom
				tt.Frame()
				tt.Frame()
				texts, _ := readBoxes(tt)
				for _, b := range texts {
					if b.Text == model {
						return b.R.W
					}
				}
				t.Fatalf("no model %q in %q", model, tt.Texts())
				return 0
			}
			var whole float32
			ui.NewTester(func(c *ui.Context) {
				whole, _ = c.MeasureText(1e6, ui.Span{Text: model, Font: kit.Sans, Size: kit.Body.Size, Weight: 700})
			}, 100, 100)
			for _, width := range []int{860, 900, 905, 910, 920, 985, 995, 1005, 1140, 1142} {
				if got := nameWidth(width, 1); got < whole-0.5 {
					t.Errorf("%s %q at %d: the name is %.1f px wide, clipped from %.1f", state, model, width, got, whole)
				}
			}
			if got := nameWidth(1720, 1.5); got < whole-0.5 {
				t.Errorf("%s %q at 1720 zoom 150: the name is %.1f px wide, clipped from %.1f", state, model, got, whole)
			}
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
