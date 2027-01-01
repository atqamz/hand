package desktop_test

import (
	"image"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/egoist/mygo/ui"
)

func TestThePaneHeadShowsOnlyTheControlsThatApply(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*desktop.Supervisor)
		agent  string
		want   []string
		not    []string
	}{
		{"working", func(s *desktop.Supervisor) { s.Status, s.Live = "running", true }, "working",
			[]string{"Interrupt", "Stop"}, []string{"Start new", "Resume", "Force", "starting…"}},
		{"idle", func(s *desktop.Supervisor) { s.Status, s.Live = "running", true }, "ready",
			[]string{"Stop"}, []string{"Interrupt", "Start new", "Resume", "Force"}},
		{"blocked", func(s *desktop.Supervisor) { s.Status, s.Live, s.Blocked = "running", true, true }, "working",
			[]string{"Force", "Stop"}, []string{"Interrupt", "Start new", "Resume"}},
		{"resumable", func(s *desktop.Supervisor) { s.Status, s.Live, s.Resumable = "interrupted", false, true }, "",
			[]string{"Resume"}, []string{"Start new", "Stop", "Interrupt", "Force"}},
		{"stopped", func(s *desktop.Supervisor) { s.Status, s.Live = "stopped", false }, "",
			[]string{"Start new, same as s1"}, []string{"Resume", "Stop", "Interrupt", "Force"}},
		{"starting", func(s *desktop.Supervisor) { s.Status, s.Live = "starting", true }, "",
			[]string{"starting…"}, []string{"Start new", "Resume", "Stop", "Interrupt", "Force"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := statusWith(t, tc.change)
			st := f.status[fleetID]
			st.AgentState = tc.agent
			f.status[fleetID] = st
			tt := newTester(newApp(t, f))
			mustText(t, tt, tc.want...)
			for _, s := range tc.not {
				mustNotText(t, tt, s)
			}
		})
	}
}

func TestStopNeedsASecondPressWithinTheWindow(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	tt := newTester(app)
	click(t, tt, "Stop")
	mustText(t, tt, "Confirm: press again to stop")
	if f.count("control:stop") != 0 {
		t.Fatal("the first press stopped the supervisor")
	}
	clock.Advance(desktop.StopWindow - time.Millisecond)
	tt.Frame()
	mustText(t, tt, "Confirm: press again to stop")
	clock.Advance(time.Millisecond)
	tt.Frame()
	mustText(t, tt, "Stop")
	mustNotText(t, tt, "Confirm: press again to stop")
	click(t, tt, "Stop")
	click(t, tt, "Confirm: press again to stop")
	if f.count("control:stop") != 1 {
		t.Fatalf("Stop calls = %d after two presses", f.count("control:stop"))
	}
	mustNotText(t, tt, "Confirm: press again to stop")
}

func TestTheHeadsButtonsStartWithAnIcon(t *testing.T) {
	ended := func(resumable bool) func(*desktop.Supervisor) {
		return func(sup *desktop.Supervisor) {
			sup.Status, sup.Live, sup.Resumable, sup.Blocked, sup.Keys = "interrupted", false, resumable, false, nil
		}
	}
	for _, tc := range []struct {
		f       *fixture
		buttons []string
	}{
		{blockedFixture(t), []string{"Force", "Stop"}},
		{statusWith(t, ended(true)), []string{"Resume"}},
		{statusWith(t, ended(false)), []string{"Start new, same as s1"}},
	} {
		tt := sized(t, newApp(t, tc.f), 1100, 760, false)
		for _, label := range tc.buttons {
			if w := firstInk(tt.Image(), buttonRect(t, tt, label)); w < 6 || w > 16 {
				t.Errorf("%q starts with a mark %d wide, want an icon of at most 16", label, w)
			}
		}
	}
	tt := sized(t, newApp(t, goldenFixture(t)), 1100, 760, false)
	click(t, tt, "Stop")
	tt.Frame()
	armed := buttonRect(t, tt, "Confirm: press again to stop")
	if w := firstInk(tt.Image(), armed); w < 6 || w > 16 {
		t.Errorf("armed Stop starts with a mark %d wide, want an icon of at most 16", w)
	}
	if armed.W > 130 {
		t.Errorf("Stop keeps %.0f for a short label", armed.W)
	}
}

func firstInk(img *image.RGBA, r ui.Rect) int {
	x0, x1 := int(r.X)+3, int(r.X+r.W)-3
	y0, y1 := int(r.Y)+3, int(r.Y+r.H)-3
	fill := img.RGBAAt(x0, y0+(y1-y0)/2)
	first, last := -1, -1
	for x := x0; x < x1; x++ {
		for y := y0; y < y1; y++ {
			if img.RGBAAt(x, y) == fill {
				continue
			}
			if first >= 0 && x-last > 4 {
				return last - first + 1
			}
			if first < 0 {
				first = x
			}
			last = x
			break
		}
	}
	return last - first + 1
}

func TestAResumeRunsOnOnePress(t *testing.T) {
	f := statusWith(t, func(sup *desktop.Supervisor) {
		sup.Status, sup.Live, sup.Resumable, sup.Blocked, sup.Keys = "interrupted", false, true, false, nil
	})
	tt := newTester(newApp(t, f))
	click(t, tt, "Resume")
	if f.count("control:resume") != 1 {
		t.Fatalf("Resume calls = %d", f.count("control:resume"))
	}
}
