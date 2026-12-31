package desktop_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

func moreBox(tt *ui.Tester) (textBox, bool) {
	texts, _ := readBoxes(tt)
	for _, b := range texts {
		if strings.HasPrefix(b.Text, "+") && strings.HasSuffix(b.Text, " more") {
			return b, true
		}
	}
	return textBox{}, false
}

func TestTheOverflowCountIsNeverCutOrPushedPastTheEdge(t *testing.T) {
	for _, height := range []int{560, 900} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d high/%s", height, theme(dark)), func(t *testing.T) {
				items := make([]desktop.Need, 0, 14)
				for i := range 14 {
					items = append(items, reportAged(fmt.Sprintf("r%d", i+1), time.Duration(i+1)*time.Hour))
				}
				f := withItems(t, items...)
				setStatus(f, func(st *desktop.Status) { st.Needs.More = 5 })
				app := newApp(t, f)
				tt := sized(t, app, desktop.MinWindowWidth, height, dark)
				click(t, tt, "Needs")
				tt.Frame()
				ref, ok := moreBox(tt)
				if !ok {
					t.Fatal("no overflow count at the reference width")
				}
				perChar := ref.R.W / float32(len(ref.Text))
				seen := 0
				for w := desktop.MinWindowWidth; w < kit.BoardWidth; w++ {
					tt.SetSize(w, height)
					tt.Frame()
					tt.Frame()
					b, ok := moreBox(tt)
					if !ok {
						continue
					}
					r := b.R
					seen++
					if whole := perChar * float32(len(b.Text)); r.W < whole-0.5 {
						t.Fatalf("width %d: %q is %.1f px wide, cut from %.1f", w, b.Text, r.W, whole)
					}
					if r.X+r.W > float32(w)-14+layoutSlack {
						t.Fatalf("width %d: the count ends at %.1f, past the list edge at %d", w, r.X+r.W, w-14)
					}
				}
				if seen < 20 {
					t.Fatalf("the count showed at only %d widths", seen)
				}
			})
		}
	}
}
