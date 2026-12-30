package desktop_test

import (
	"strings"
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
		shares []desktop.Share
		fault  string
	}{
		{"limit-known-1100x760", windowWidth, windowHeight, []desktop.Limit{
			{Harness: "claude", Provider: "anthropic", Since: "2026-11-01T10:30:00Z", Until: "2026-11-01T15:30:00Z", Stopped: []string{"a3", "a5", "s1"}},
		}, []string{"! claude is at its usage limit", "New starts on claude are refused until then. Another harness works.", "Resets Nov 1, 15:30 (in 3h30m)", "Stopped: a3, a5, s1"}, nil, ""},
		{"limit-two-accounts-1100x760", windowWidth, windowHeight, []desktop.Limit{
			{Harness: "claude", Account: "work", Provider: "anthropic", Since: "2026-11-01T10:30:00Z", Until: "2026-11-01T15:30:00Z", Stopped: []string{"a3"}},
			{Harness: "claude", Account: "personal", Provider: "anthropic", Since: "2026-11-01T11:30:00Z", Until: "2026-11-01T16:30:00Z"},
		}, []string{"! claude (work) is at its usage limit", "! claude (personal) is at its usage limit", "New starts on claude (work) are refused until then. Your other accounts and harnesses still work.", "New starts on claude (personal) are refused until then. Your other accounts and harnesses still work."}, nil, ""},
		{"limit-unknown-1100x760", windowWidth, windowHeight, []desktop.Limit{
			{Harness: "copilot", Provider: "github", Since: "2026-11-01T11:30:00Z"},
		}, []string{"! copilot is at its usage limit", "Reset unknown. Held for an hour.", "No attempt or supervisor is waiting on it."}, nil, ""},
		{"limit-narrow-720x700", 720, 700, []desktop.Limit{
			{Harness: "claude", Provider: "anthropic", Since: "2026-11-01T10:30:00Z", Until: "2026-11-01T15:30:00Z", Stopped: []string{"a3", "a5", "s1"}},
		}, []string{"! claude is at its usage limit", "Resets Nov 1, 15:30 (in 3h30m)"}, nil, ""},
		{"share-open-1100x760", windowWidth, windowHeight, nil, []string{"claude (studio): 52% used, 60% open today", "claude (side): no reading yet, not held"}, []desktop.Share{
			{Harness: "claude", Account: "studio", Known: true, Used: 52, Open: 60},
			{Harness: "claude", Account: "side"},
		}, ""},
		{"share-held-1100x760", windowWidth, windowHeight, nil, []string{"! claude (studio) is at your own share", "61% of the week used, 60% open. Opens Nov 2, 00:00 (in 12h)", "Stopped: a12, a15", "! claude (side) is at your own share", "20% of the week used, 20% open. Opens Nov 3, 00:00 (in 36h)", "No worker is waiting on it."}, []desktop.Share{
			{Harness: "claude", Account: "studio", Known: true, Held: true, Used: 61, Open: 60, Opens: "2026-11-02T00:00:00Z", Stopped: []string{"a12", "a15"}},
			{Harness: "claude", Account: "side", Known: true, Held: true, Used: 20, Open: 20, Opens: "2026-11-03T00:00:00Z", Stopped: []string{}},
		}, ""},
		{"share-held-narrow-720x700", 720, 700, nil, []string{"! claude (studio) is at your own share", "Stopped: a12, a15", "New workers start on the spare, claude (side)."}, []desktop.Share{
			{Harness: "claude", Account: "studio", Known: true, Held: true, Used: 61, Open: 60, Opens: "2026-11-02T00:00:00Z", Spare: "side", Stopped: []string{"a12", "a15"}},
		}, ""},
		{"share-fault-1100x760", windowWidth, windowHeight, nil, []string{"The shares cannot be read: budget.json: claude side wants a number above 0 and at most 100"}, nil, "budget.json: claude side wants a number above 0 and at most 100"},
	}
	for _, tc := range cases {
		for _, dark := range []bool{false, true} {
			name := tc.name + "-" + theme(dark)
			t.Run(name, func(t *testing.T) {
				f := goldenFixture(t)
				for id, st := range f.status {
					st.Limits, st.Shares, st.ShareFault = tc.limits, tc.shares, tc.fault
					f.status[id] = st
				}
				tt := sized(t, newApp(t, f), tc.width, tc.height, dark)
				mustText(t, tt, tc.want...)
				shotSized(t, tt, name, tc.width, tc.height)
			})
		}
	}
}

func TestNoLimitOrShareIsShownWithoutOne(t *testing.T) {
	tt := sized(t, newApp(t, goldenFixture(t)), windowWidth, windowHeight, false)
	for _, s := range tt.Texts() {
		if s == "Resets" || strings.Contains(s, "% open") || strings.Contains(s, "shares") || len(s) > 2 && s[:2] == "! " {
			t.Fatalf("unexpected %q", s)
		}
	}
}
