package kit

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestAKeyDrawnAsAnIconSaysItsName(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tt := ui.NewTester(func(c *ui.Context) {
			Keys(c, ColorsFor(dark), "⌘ ↓")
			Keycap(c, ColorsFor(dark), "Enter")
			Keycap(c, ColorsFor(dark), "K")
		}, 300, 100)
		tt.SetDark(dark)
		for _, want := range []string{"Command Down", "Enter", "K"} {
			if _, ok := tt.Find(want); !ok {
				t.Errorf("dark=%v: no element says %q, among %q", dark, want, tt.Texts())
			}
		}
	}
}
