package desktop_test

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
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
		{"400-pane-page", 900, 700, 1, true, 0},
		{"1100", 1100, 760, 1, false, 0},
		{"1100-page", 1100, 760, 1, true, 0},
		{"zoom-150", 1440, 900, 1.5, false, 0},
		{"zoom-150-page", 1440, 900, 1.5, true, 0},
		{"chat-360", 1440, 900, 1, false, 360},
		{"chat-459", 1440, 900, 1, false, 459},
		{"chat-460", 1440, 900, 1, false, 460},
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
