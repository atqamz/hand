package kit

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func headerTester(tabs []Tab, picked *string, hasField bool, clicked *bool) *ui.Tester {
	k := ColorsFor(false)
	return ui.NewTester(func(c *ui.Context) {
		var field func()
		if hasField {
			field = func() {
				if CommandField(c, k, "Go to t12", "Ctrl K") {
					*clicked = true
				}
			}
		}
		Header(c, k, "f00000000e0aa", "golden", tabs, func(key string) { *picked = key }, field, func() { ui.Text(c, "trailing") })
	}, 1000, 300)
}

func TestHeaderIsEightyEightHighWithItsTabsAndTrailing(t *testing.T) {
	tt := headerTester([]Tab{{Key: "a", Label: "Board"}, {Key: "b", Label: "Tasks"}}, new(string), true, new(bool))
	r, ok := tt.Find("Header")
	if !ok || r.H != HeaderHeight || HeaderHeight != 88 {
		t.Fatalf("header %v", r)
	}
	for _, s := range []string{"golden", "Board", "Tasks", "trailing", "Go to t12", "Ctrl K"} {
		if !tt.HasText(s) {
			t.Errorf("no %q in %q", s, tt.Texts())
		}
	}
	sec, _ := tt.Find("Sections")
	if sec.H != TabHeight {
		t.Errorf("the tab row is %v high", sec.H)
	}
}

func TestATabPicksItsKeyWhenClicked(t *testing.T) {
	var picked string
	tt := headerTester([]Tab{{Key: "a", Label: "Board"}, {Key: "b", Label: "Tasks"}}, &picked, false, new(bool))
	if err := tt.Click("Tasks"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if picked != "b" {
		t.Fatalf("picked %q", picked)
	}
}

func TestATabNamesItsWaitingCountAndShowsItsDot(t *testing.T) {
	tt := headerTester([]Tab{{Key: "a", Label: "Board", Count: 3}, {Key: "b", Label: "Chat", Dot: true}, {Key: "c", Label: "Tasks"}}, new(string), false, new(bool))
	if _, ok := tt.Find("Board, 3 waiting"); !ok {
		t.Errorf("no waiting name in %q", tt.Texts())
	}
	pills := 0
	for _, s := range tt.Texts() {
		if s == "3" {
			pills++
		}
	}
	if pills != 1 {
		t.Errorf("%d count pills in %q", pills, tt.Texts())
	}
	if _, ok := tt.Find("Working"); !ok {
		t.Error("no working dot")
	}
	if _, ok := tt.Find("Tasks, 0 waiting"); ok {
		t.Error("a tab with no count names a count")
	}
}

func TestTheCurrentTabHasAnUnderlineAndOthersDoNot(t *testing.T) {
	px := func(current bool) bool {
		tt := headerTester([]Tab{{Key: "a", Label: "Board", Current: current}}, new(string), false, new(bool))
		r, _ := tt.Find("Board")
		img := tt.Image()
		fg := ColorsFor(false).FG
		sec, _ := tt.Find("Sections")
		pr, pg, pb, _ := img.At(int(r.X+r.W/2), int(sec.Y+sec.H)-1).RGBA()
		return [3]uint8{uint8(pr >> 8), uint8(pg >> 8), uint8(pb >> 8)} == [3]uint8{fg.R, fg.G, fg.B}
	}
	if !px(true) {
		t.Error("the current tab has no underline")
	}
	if px(false) {
		t.Error("a tab that is not current has an underline")
	}
}

func TestATabWithKeysHasATooltipNamingThem(t *testing.T) {
	tt := headerTester([]Tab{{Key: "a", Label: "Board", Keys: "Ctrl 1"}}, new(string), false, new(bool))
	r, _ := tt.Find("Board")
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Advance(2 * time.Second)
	if !tt.HasText("Board · Ctrl 1") {
		t.Fatalf("no tooltip in %q", tt.Texts())
	}
}

func TestTheCommandFieldReportsAClickAndIsWideEnough(t *testing.T) {
	var clicked bool
	tt := headerTester(nil, new(string), true, &clicked)
	r, ok := tt.Find("Go to a ref, a title or a document · Ctrl K")
	if !ok || r.W != 280 || r.H != Control {
		t.Fatalf("field %v", r)
	}
	if err := tt.Click("Go to a ref, a title or a document · Ctrl K"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !clicked {
		t.Fatal("the field did not report its click")
	}
}

func TestTheHeaderHasNoFieldWhenGivenNone(t *testing.T) {
	tt := headerTester(nil, new(string), false, new(bool))
	if _, ok := tt.Find("Go to a ref, a title or a document · Ctrl K"); ok {
		t.Fatal("a field was drawn")
	}
}
