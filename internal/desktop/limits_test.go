package desktop_test

import (
	"testing"

	"github.com/atqamz/hand/internal/desktop"
)

func TestScenesAUsageLimitCard(t *testing.T) {
	cases := []struct {
		name   string
		width  int
		height int
		limits []desktop.Limit
		want   []string
	}{
		{"limit-known-1100x760", windowWidth, windowHeight, []desktop.Limit{
			{Harness: "claude", Provider: "anthropic", Since: "2026-11-01T10:30:00Z", Until: "2026-11-01T15:30:00Z", Stopped: []string{"a3", "a5", "s1"}},
		}, []string{"! claude is at its usage limit", "New starts on claude are refused until then. Another harness works.", "Resets Nov 1, 15:30 (in 3h30m)", "Stopped: a3, a5, s1"}},
		{"limit-two-accounts-1100x760", windowWidth, windowHeight, []desktop.Limit{
			{Harness: "claude", Account: "work", Provider: "anthropic", Since: "2026-11-01T10:30:00Z", Until: "2026-11-01T15:30:00Z", Stopped: []string{"a3"}},
			{Harness: "claude", Account: "personal", Provider: "anthropic", Since: "2026-11-01T11:30:00Z", Until: "2026-11-01T16:30:00Z"},
		}, []string{"! claude (work) is at its usage limit", "! claude (personal) is at its usage limit", "New starts on claude (work) are refused until then. Your other accounts and harnesses still work.", "New starts on claude (personal) are refused until then. Your other accounts and harnesses still work."}},
		{"limit-unknown-1100x760", windowWidth, windowHeight, []desktop.Limit{
			{Harness: "copilot", Provider: "github", Since: "2026-11-01T11:30:00Z"},
		}, []string{"! copilot is at its usage limit", "Reset unknown. Held for an hour.", "No attempt or supervisor is waiting on it."}},
		{"limit-narrow-720x700", 720, 700, []desktop.Limit{
			{Harness: "claude", Provider: "anthropic", Since: "2026-11-01T10:30:00Z", Until: "2026-11-01T15:30:00Z", Stopped: []string{"a3", "a5", "s1"}},
		}, []string{"! claude is at its usage limit", "Resets Nov 1, 15:30 (in 3h30m)"}},
	}
	for _, tc := range cases {
		for _, dark := range []bool{false, true} {
			name := tc.name + "-" + theme(dark)
			t.Run(name, func(t *testing.T) {
				f := goldenFixture(t)
				for id, st := range f.status {
					st.Limits = tc.limits
					f.status[id] = st
				}
				tt := sized(t, newApp(t, f), tc.width, tc.height, dark)
				mustText(t, tt, tc.want...)
				shotSized(t, tt, name, tc.width, tc.height)
			})
		}
	}
}

func TestNoLimitCardWithoutALimit(t *testing.T) {
	tt := sized(t, newApp(t, goldenFixture(t)), windowWidth, windowHeight, false)
	for _, s := range tt.Texts() {
		if s == "Resets" || len(s) > 2 && s[:2] == "! " {
			t.Fatalf("unexpected %q", s)
		}
	}
}
