package harness

import "testing"

func TestBackgroundReadsOnlyTheClaudeFooter(t *testing.T) {
	const box = "❯ \n──────\n"
	for _, c := range []struct {
		name, screen string
		want         bool
	}{
		{"claude", box + "  ⏵⏵ bypass permissions on · 1 shell · ↓ to manage\n", true},
		{"claude", box + "  ⏵⏵ bypass permissions on · PR #7 · 2 shells, 1 monitor · esc to interrupt · ↓ to man…", true},
		{"claude", box + "  ⏵⏵ bypass permissions on · 4 background tasks · ↓ to manage\n\n\n", true},
		{"claude", box + "  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← for agents", false},
		{"claude", "✻ Cooked for 2m 3s · 1 shell still running\n\n" + box + "  ⏵⏵ bypass permissions on (shift+tab to cycle)", false},
		{"claude", "  ⏵⏵ bypass permissions on · 1 shell · ↓ to manage\na quoted footer\n" + box + "  ⏵⏵ bypass permissions on", false},
		{"codex", box + "  ⏵⏵ bypass permissions on · 1 shell · ↓ to manage", false},
	} {
		if got := Background(c.name, c.screen); got != c.want {
			t.Errorf("Background(%s, %q) = %v, want %v", c.name, c.screen, got, c.want)
		}
	}
}
