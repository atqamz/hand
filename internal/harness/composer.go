package harness

import "strings"

func EmptyComposer(name, screen string) bool {
	rows := strings.Split(strings.ReplaceAll(screen, "\u00a0", " "), "\n")
	for i := len(rows) - 1; i >= 0; i-- {
		t := strings.TrimSpace(rows[i])
		switch name {
		case "claude", "copilot":
			if strings.HasPrefix(t, "❯") {
				return t == "❯" && ruleBelow(rows[i+1:])
			}
		case "commandcode":
			if strings.HasPrefix(t, "❯") {
				return t == "❯ Ask your question..." && ruleBelow(rows[i+1:])
			}
		case "codex":
			if strings.HasPrefix(t, "›") {
				return t == "› Ask Codex to do anything"
			}
		case "omp":
			if rest, ok := strings.CutPrefix(rows[i], "╰─"); ok {
				rest = strings.TrimRight(rest, " ")
				return rest == "" || strings.HasPrefix(rest, "  ")
			}
		case "opencode":
			if edge, _, ok := strings.Cut(rows[i], "╹▀"); ok {
				return emptyRail(rows[:i], len([]rune(edge)))
			}
		}
	}
	return false
}

func ruleBelow(rows []string) bool {
	return len(rows) > 0 && ruleLine.MatchString(rows[0])
}

const railMargin = "        "

func emptyRail(rows []string, col int) bool {
	seen := 0
	for i := len(rows) - 1; i >= 0; i-- {
		r := []rune(rows[i])
		if len(r) <= col || r[col] != '┃' {
			break
		}
		rest := strings.TrimRight(string(r[col+1:]), " ")
		if seen > 0 && rest != "" && !strings.HasPrefix(rest, railMargin) {
			return false
		}
		seen++
	}
	return seen > 1
}

var interrupted = map[string]string{
	"claude": "Interrupted · What should Claude do instead?",
	"codex":  "Conversation interrupted",
}

func Interrupted(name, screen string) bool {
	mark, ok := interrupted[name]
	return ok && strings.Contains(strings.ReplaceAll(screen, "\u00a0", " "), mark)
}
