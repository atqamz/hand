package kit

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestAKeyDrawnAsAnIconSaysItsName(t *testing.T) {
	tt := ui.NewTester(func(c *ui.Context) {
		Keys(c, ColorsFor(false), "⌘ ↓")
		Keycap(c, ColorsFor(false), "Enter")
		Keycap(c, ColorsFor(false), "K")
	}, 300, 100)
	for _, want := range []string{"Command Down", "Enter", "K"} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("no element says %q, among %q", want, tt.Texts())
		}
	}
}
