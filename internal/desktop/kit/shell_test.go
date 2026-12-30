package kit

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestTintOfMatchesTheBoard(t *testing.T) {
	for id, want := range map[string]int{"": 0, "f00000000e0aa": 10, "f00000000e0ab": 11, "f00000000e00d": 4, "f6b63e98d4af2": 3, "fda07bc0c8b0f": 5} {
		if got := TintOf(id); got != want {
			t.Errorf("TintOf(%q) = %d, want %d", id, got, want)
		}
	}
}

func height(t *testing.T, tt *ui.Tester, label string) float32 {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("no %q in %q", label, tt.Texts())
	}
	return r.H
}

func TestTheTopBarIsFortyEightHighUnderItsFleetTint(t *testing.T) {
	for _, dark := range []bool{false, true} {
		k := ColorsFor(dark)
		for _, id := range []string{"f00000000e0aa", "f00000000e0ab", "f00000000e00d"} {
			tt := ui.NewTester(func(c *ui.Context) {
				TopBar(c, k, id, "busy", nil, ui.Color{}, nil, nil)
			}, 400, 200)
			tt.SetDark(dark)
			tt.Frame()
			if h := height(t, tt, "Masthead"); h != 3+Mast+1 {
				t.Errorf("the top bar is %v high", h)
			}
			want := k.Tint[TintOf(id)]
			r, g, b, _ := tt.Image().At(200, 1).RGBA()
			if got := [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}; got != [3]uint8{want.R, want.G, want.B} {
				t.Errorf("dark=%v %s: rule is %v, want %v", dark, id, got, want)
			}
		}
	}
}

func nav(t *testing.T, n NavItem) *ui.Tester {
	k := ColorsFor(false)
	return ui.NewTester(func(c *ui.Context) {
		Sidebar(c, k, func() { Nav(c, k, n) }, func() {})
	}, 400, 300)
}

func TestOnlyTheCurrentFleetHasAnInkBar(t *testing.T) {
	if _, ok := nav(t, NavItem{Key: "a", Label: "busy", Fleet: "f1", Current: true}).Find("Current fleet"); !ok {
		t.Error("no ink bar on the current fleet")
	}
	if _, ok := nav(t, NavItem{Key: "a", Label: "busy", Fleet: "f1"}).Find("Current fleet"); ok {
		t.Error("ink bar on another fleet")
	}
}

func TestAFleetRowWritesItsStateAndItsLink(t *testing.T) {
	for _, dark := range []bool{false, true} {
		k := ColorsFor(dark)
		tt := ui.NewTester(func(c *ui.Context) {
			Sidebar(c, k, func() {
				Nav(c, k, NavItem{Key: "a", Label: "lab", Fleet: "f1", Status: "blocked", Link: "Host busy", LinkIcon: SignFailed})
			}, func() {})
		}, 400, 300)
		tt.SetDark(dark)
		tt.Frame()
		for _, want := range []string{"lab", "blocked", "Host busy"} {
			if !tt.HasText(want) {
				t.Errorf("dark=%v: no %q in %q", dark, want, tt.Texts())
			}
		}
		if _, ok := tt.Find("lab, Host busy, blocked"); !ok {
			t.Errorf("dark=%v: the row has no spoken name, in %q", dark, tt.Texts())
		}
	}
}

func TestNavWorkingDotFollowsDot(t *testing.T) {
	if _, ok := nav(t, NavItem{Key: "a", Label: "Conversation", Icon: Icon("list"), Dot: true}).Find("Working"); !ok {
		t.Error("no working dot")
	}
	if _, ok := nav(t, NavItem{Key: "a", Label: "Conversation", Icon: Icon("list")}).Find("Working"); ok {
		t.Error("working dot without Dot")
	}
}

func TestANavItemNameCarriesTheConnectionWordBeforeTheStatus(t *testing.T) {
	for n, want := range map[NavItem]string{
		{Label: "lab"}:                                       "lab",
		{Label: "lab", Status: "quiet"}:                      "lab, quiet",
		{Label: "lab", Link: "Host busy"}:                    "lab, Host busy",
		{Label: "lab", Link: "Connected", Status: "waiting"}: "lab, Connected, waiting",
	} {
		if got := n.Name(); got != want {
			t.Errorf("Name() = %q, want %q", got, want)
		}
	}
}

func TestTheGearHasEightTeeth(t *testing.T) {
	gear, err := iconFiles.ReadFile("icons/gear-16.svg")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(gear), "L"); n != 31 {
		t.Errorf("the gear outline has %d line segments, want 31 for 8 teeth", n)
	}
}

func TestFleetTip(t *testing.T) {
	if got := FleetTip("f00000000e0b1"); got != "Fleet ID f00000000e0b1" {
		t.Errorf("tip = %q", got)
	}
}

func hoverShows(tt *ui.Tester, target, want string) bool {
	el, ok := tt.Find(target)
	if !ok {
		return false
	}
	tt.Move(el.X+el.W/2, el.Y+el.H/2)
	tt.Advance(time.Second)
	tt.Frame()
	_, shown := tt.Find(want)
	return shown
}

func TestTheFleetIDShowsOnlyInATooltipOnTheName(t *testing.T) {
	const id = "f00000000e0b1"
	for _, dark := range []bool{false, true} {
		k := ColorsFor(dark)
		for place, view := range map[string]func(c *ui.Context, id string){
			"sidebar": func(c *ui.Context, id string) { FleetHead(c, k, id, "golden") },
			"top bar": func(c *ui.Context, id string) { TopBar(c, k, id, "golden", nil, ui.Color{}, nil, nil) },
		} {
			tt := ui.NewTester(func(c *ui.Context) { view(c, id) }, 600, 200)
			tt.SetDark(dark)
			tt.Frame()
			if tt.HasText(FleetTip(id)) || tt.HasText(id) {
				t.Errorf("dark=%v %s: the fleet ID is written: %q", dark, place, tt.Texts())
			}
			if !hoverShows(tt, "golden", FleetTip(id)) {
				t.Errorf("dark=%v %s: no tooltip on the name, in %q", dark, place, tt.Texts())
			}
			bare := ui.NewTester(func(c *ui.Context) { view(c, "") }, 600, 200)
			bare.SetDark(dark)
			bare.Frame()
			if hoverShows(bare, "golden", FleetTip("")) {
				t.Errorf("dark=%v %s: a tooltip with no fleet ID, in %q", dark, place, bare.Texts())
			}
		}
	}
}

func TestTheSidebarEdgeIsToldFromItsGround(t *testing.T) {
	for _, dark := range []bool{false, true} {
		k := ColorsFor(dark)
		if r := wcagRatio(k.Line, k.BG); r < 1.15 {
			t.Errorf("dark=%v: Line on BG is %.2f:1, want at least 1.15:1", dark, r)
		}
	}
}
