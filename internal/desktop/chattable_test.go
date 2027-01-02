package desktop_test

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

func TestScenesATableInABalloonWrapsBeforeItScrolls(t *testing.T) {
	const (
		changes = "The session survives the redirect back from the identity provider, so nobody is asked to sign in a second time."
		watch   = "Any form on another site that posts to us would now carry the cookie, so the token check has to stay."
		logs    = "Logs under /var/log/gateway/access/2026-11-01/redirects.log would keep 9f2c4e1ab07d5c3e8a6f1b2d4c7e9a0f13579bdf values."
	)
	sentences := "The two options:\n\n| Option | What it changes | What I would watch |\n| --- | --- | --- |\n" +
		"| Lax cookie | " + changes + " | " + watch + " |\n| Token in the URL | Nothing visible changes. | " + logs + " |\n"
	columns := "Every run:\n\n| Browser | Version | Attempts | Signed out | Cookie kept | Redirects | Median time | Slowest time | Notes |\n" +
		"|---|---|---|---|---|---|---|---|---|\n| Safari | 18.2 | 40 | 31 | no | 3 | 820 ms | 2400 ms | private window too |\n"
	for _, tc := range []struct {
		name    string
		pane    int
		text    string
		cells   []string
		scrolls bool
		shot    string
	}{
		{"sentences at 360", 360, sentences, []string{"Lax cookie", changes, watch, logs}, false, ""},
		{"sentences at 700", 700, sentences, []string{"Lax cookie", changes, watch, logs}, false, "262-chat-table-wraps"},
		{"sentences at 1650", 1650, sentences, []string{"Lax cookie", changes, watch, logs}, false, ""},
		{"nine columns at 800", 800, columns, []string{"Browser", "Attempts", "Redirects", "Notes"}, false, ""},
		{"nine columns at 360", 360, columns, []string{"Browser", "Notes"}, true, "263-chat-table-scrolls"},
	} {
		for _, dark := range []bool{false, true} {
			t.Run(tc.name+" "+theme(dark), func(t *testing.T) {
				f := goldenFixture(t)
				st := f.status[fleetID]
				st.Needs = desktop.Needs{}
				f.status[fleetID] = st
				tl := f.timeline[fleetID]
				tl.Entries = []desktop.Entry{{Role: "supervisor", Ref: "s1", No: 1, At: "2026-11-01T05:00:00Z", Text: tc.text}}
				f.timeline[fleetID] = tl
				app := newApp(t, f)
				width := int(sideColumns) + tc.pane
				if tc.pane < 900 {
					width += 500
					app.Chat = float32(tc.pane)
				}
				tt := sized(t, app, width, 1400, dark)
				if tc.pane < 900 {
					app.OpenRef("t3")
				}
				tt.Frame()
				tt.Frame()
				if tc.shot != "" {
					shotSized(t, tt, fmt.Sprintf("%s-%dx1400-%s", tc.shot, width, theme(dark)), width, 1400)
				}
				box, ok := tt.Find("Message from s1")
				if !ok {
					t.Fatal("no balloon")
				}
				if _, bar := tt.Find("More columns"); bar != tc.scrolls {
					t.Fatalf("the sideways scroll bar is drawn: %v, want %v", bar, tc.scrolls)
				}
				var last ui.Rect
				for _, cell := range tc.cells {
					r, ok := tt.Find(cell)
					if !ok {
						t.Fatalf("no cell %q", cell)
					}
					if !tc.scrolls && (r.W <= 0 || r.X+r.W > box.X+box.W) {
						t.Errorf("%q is at %v, past the balloon %v", cell, r, box)
					}
					if !tc.scrolls && cell == "Attempts" && r.H > kit.Chat.Line {
						t.Errorf("%q is %.0f high, want its word on one line", cell, r.H)
					}
					last = r
				}
				first, _ := tt.Find(tc.cells[0])
				tt.Scroll(first.X+2, first.Y+2, 2000, 0)
				tt.Frame()
				moved, _ := tt.Find(tc.cells[0])
				if !tc.scrolls && moved.X != first.X {
					t.Errorf("the table moved sideways from %.0f to %.0f: something was cut", first.X, moved.X)
				}
				if end, _ := tt.Find(tc.cells[len(tc.cells)-1]); tc.scrolls && (end.W <= last.W || end.X+end.W > box.X+box.W) {
					t.Errorf("after the scroll the last cell is at %v, before it %v, in the balloon %v", end, last, box)
				}
			})
		}
	}
}
