package harness

import (
	"strings"
	"testing"
	"time"
)

func TestLimitUntilReadsTheResetOfEachHarnessInUTC(t *testing.T) {
	jakarta, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) time.Time {
		t.Helper()
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct {
		name, screen, now, want string
	}{
		{"claude", "  ⎿  You've hit your session limit · resets 6:10am (Asia/Jakarta)\n> ", "2026-12-20T20:00:00Z", "2026-12-20T23:10:00Z"},
		{"claude", "  ⎿  You've hit your session limit · resets 10pm (Asia/Jakarta)\n> ", "2026-12-20T20:00:00Z", "2026-12-21T15:00:00Z"},
		{"claude", "  ⎿  You've hit your weekly limit · resets Sep 27, 5pm (Asia/Jakarta)\n> ", "2026-09-20T00:00:00Z", "2026-09-27T10:00:00Z"},
		{"claude", "  ⎿  You've hit your weekly limit · resets Jan 2, 5pm (Asia/Jakarta)\n> ", "2026-12-30T00:00:00Z", "2027-01-02T10:00:00Z"},
		{"claude", "  ⎿  You've hit your session limit · resets 12:30am (Asia/Jakarta)\n> ", "2026-12-20T16:30:00Z", "2026-12-20T17:30:00Z"},
		{"claude", "  ⎿  You've hit your session limit · resets 12am (Asia/Jakarta)\n> ", "2026-12-20T16:30:00Z", "2026-12-20T17:00:00Z"},
		{"claude", "  ⎿  You've hit your session limit · resets 12pm (Asia/Jakarta)\n> ", "2026-12-20T16:30:00Z", "2026-12-21T05:00:00Z"},
		{"claude", "  ⎿  You've hit your session limit · resets 6:10am (America/New_York)\n> ", "2026-03-08T04:00:00Z", "2026-03-08T10:10:00Z"},
		{"claude", "  ⎿  You've hit your session limit · resets 6:10am (America/New_York)\n> ", "2026-11-01T03:00:00Z", "2026-11-01T11:10:00Z"},
		{"claude", "  ⎿  You've hit your session limit · resets 2:30am (America/New_York)\n> ", "2026-03-08T04:00:00Z", "2026-03-08T07:30:00Z"},
		{"claude", "  ⎿  You've hit your session limit · resets 1:30am (America/New_York)\n> ", "2026-11-01T03:00:00Z", "2026-11-01T05:30:00Z"},
		{"claude", "  ⎿  You've hit your session limit · resets 1:30am (America/New_York)\n> ", "2026-11-01T06:00:00Z", "2026-11-01T06:30:00Z"},
		{"claude", "  ⎿  You've hit your session limit · resets 1:30am (America/New_York)\n> ", "2026-11-01T07:00:00Z", "2026-11-02T06:30:00Z"},
		{"claude", "  ⎿  You've hit your session limit · resets 2:30am (Europe/Berlin)\n> ", "2026-10-25T00:00:00Z", "2026-10-25T00:30:00Z"},
		{"claude", "  ⎿  You've hit your session limit · resets 2:30am (Europe/Berlin)\n> ", "2026-10-25T00:45:00Z", "2026-10-25T01:30:00Z"},
		{"codex", "■ You've hit your usage limit. Upgrade to Pro (...) or try again at 6:58 PM.\n\n› ", "2026-12-20T10:00:00Z", "2026-12-20T11:58:00Z"},
		{"codex", "■ You've hit your usage limit. Upgrade to Pro (...) or try again at 6:58 PM.\n\n› ", "2026-12-20T12:00:00Z", "2026-12-21T11:58:00Z"},
		{"codex", "■ You've hit your usage limit. Upgrade to Pro (...) or try again at Sep 22nd, 2026 7:16 PM.", "2026-09-20T00:00:00Z", "2026-09-22T12:16:00Z"},
		{"agy", "⚠ Individual quota reached. Please upgrade your subscription to increase your\n  limits. Resets in 118h19m26s.\n\n> ", "2026-12-20T10:00:00Z", "2026-12-25T08:19:26Z"},
		{"agy", "⚠ Individual quota reached. Please upgrade your subscription to\n  increase your limits. Resets\n  in 1h2m3s.\n\n> ", "2026-12-20T10:00:00Z", "2026-12-20T11:02:03Z"},
	} {
		line, ok := LimitAt(tc.name, tc.screen, jakarta, at(tc.now))
		if !ok {
			t.Fatalf("%s: no limit line in %q", tc.name, tc.screen)
		}
		_, stamp, found := strings.Cut(line, resetMark)
		if !found || stamp != tc.want+")" {
			t.Errorf("%s %q at %s: line %q, want stamp %s", tc.name, tc.screen, tc.now, line, tc.want)
		}
		if got, ok := LimitUntil(tc.name, line, jakarta, at(tc.now).Add(48*time.Hour)); !ok || !got.Equal(at(tc.want)) {
			t.Errorf("%s: stored line %q read back as %s, %v; want %s", tc.name, line, got, ok, tc.want)
		}
	}
}

func TestLimitUntilSaysUnknownWhenTheLineHasNoReadableTime(t *testing.T) {
	fallback := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ name, screen, now string }{
		{"copilot", "● Session limit reached. Increase or unset the session limit to continue.\n❯\n", ""},
		{"commandcode", "  Usage limit reached\n❯ Ask your question...\n", ""},
		{"commandcode", "⚠ Error: Insufficient credits for Opus.\n", ""},
		{"claude", "  ⎿  You've hit your session limit · resets soon (Asia/Jakarta)\n> ", ""},
		{"claude", "  ⎿  You've hit your session limit · resets 6:10am (Nowhere/Land)\n> ", ""},
		{"claude", "  ⎿  You've hit your session limit · resets 6:10am (Nowhere.Land)\n> ", ""},
		{"claude", "  ⎿  You've hit your session limit · resets 6:10am (UTC+05:30)\n> ", ""},
		{"claude", "  ⎿  You've hit your session limit · resets 13:10am (Asia/Jakarta)\n> ", ""},
		{"claude", "  ⎿  You've hit your weekly limit · resets Sep 27, 5pm (Asia/Jakarta)\n> ", "2026-12-20T10:00:00Z"},
		{"claude", "  ⎿  You've hit your weekly limit · resets Jan 2, 5pm (Asia/Jakarta)\n> ", "2026-08-01T00:00:00Z"},
		{"claude", "  ⎿  You've hit your weekly limit · resets Feb 30, 5pm (UTC)\n> ", "2026-02-28T10:00:00Z"},
	} {
		now := fallback
		if tc.now != "" {
			now, _ = time.Parse(time.RFC3339, tc.now)
		}
		line, ok := LimitAt(tc.name, tc.screen, time.UTC, now)
		if !ok || strings.Contains(line, resetMark) {
			t.Errorf("%s %q: line %q, %v; want a line with no reset time", tc.name, tc.screen, line, ok)
		}
		if got, ok := LimitUntil(tc.name, line, time.UTC, now); ok {
			t.Errorf("%s %q: reset %s, want unknown", tc.name, tc.screen, got)
		}
	}
}
