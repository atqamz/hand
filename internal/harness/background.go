package harness

import (
	"regexp"
	"strings"
)

var claudeBackground = regexp.MustCompile(`^\s*⏵⏵ .*· \d+ (shell|monitor|background (task|agent|command)|local agent|MCP task)s?\b`)

func Background(name, screen string) bool {
	if name != "claude" {
		return false
	}
	lines := strings.Split(screen, "\n")
	for seen, i := 0, len(lines)-1; i >= 0 && seen < 3; i-- {
		line := strings.ReplaceAll(lines[i], "\u00a0", " ")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if claudeBackground.MatchString(line) {
			return true
		}
		seen++
	}
	return false
}
