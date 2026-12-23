package cli

import (
	"strings"
	"testing"
)

func TestCodexWakeWarningKeepsToTheBrokenVersions(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		codex, luvus string
		warns        bool
	}{
		{"codex-cli 0.173.0", "0.14.3", false},
		{"codex-cli 0.174.0", "0.14.3", true},
		{"codex-cli 0.179.0", "0.14.2", true},
		{"codex-cli 1.0.0", "0.14.3", true},
		{"codex-cli 0.174.0-alpha.1", "0.14.3", true},
		{"codex-cli 0.174.0", "0.14.4", false},
		{"codex-cli 0.179.0", "0.15.0", false},
		{"codex 9.9", "0.14.3", false},
	} {
		if got := codexWakeFix(c.codex, c.luvus); (got != "") != c.warns || c.warns && !strings.HasPrefix(got, "Luvus "+c.luvus+" cannot see") {
			t.Errorf("codexWakeFix(%q, %q) = %q, want warning %t", c.codex, c.luvus, got, c.warns)
		}
	}
}
