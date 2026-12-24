package harness

import (
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/lazy"
)

var (
	limitLines = map[string]*lazy.Regexp{
		"claude":      lazy.MustCompile(`(?m)^[^\w\n]*(You've hit your [^\n]*limit[^\n]*)`),
		"codex":       lazy.MustCompile(`(?m)^[^\w\n]*(You['’]ve hit your usage limit[^\n]*)`),
		"agy":         lazy.MustCompile(`(?m)^[^\w\n]*(Individual quota reached\.(?:[^\n]*\n){0,2}?[^\n]*?Resets\s+in\s+(\w+)\.)`),
		"commandcode": lazy.MustCompile(`(?m)^[^\w\n]*(?:Error: )?((?:Insufficient credits|Usage limit reached|Spend limit reached|Premium credits exhausted|Premium requests used up)[^\n]*)`),
		"copilot":     lazy.MustCompile(`(?m)^[ \t]*(?:●[ \t]*)?(Session\s+limit\s+reached\.\s+Increase\s+or\s+unset\s+the\s+session\s+limit\s+to\s+continue\.)`),
	}
	apiErrorLines = map[string]*lazy.Regexp{
		"claude": lazy.MustCompile(`(?m)^[^\w\n]*(API Error:[^\n]*)`),
	}
	turnBullet    = lazy.MustCompile(`(?m)^[●⏺]`)
	answerBullets = map[string]*lazy.Regexp{
		"claude": turnBullet,
		"codex":  lazy.MustCompile(`(?m)^• .*`),
	}
	ompBanner  = lazy.MustCompile(`(?m)^((?:Error: |✘ )[^\n]*(?:\n[ \t]*\S[^\n]*)*?)\nDismissed when you send your next message\.[ \t]*(?:\n(?:[ \t]*|[^\w\n●][^\n]*)){0,7}\z`)
	ompEntry   = lazy.MustCompile(`^(?:Error: |✘ Retry failed after \d+ attempts?: )(.*)$`)
	ompNoRetry = lazy.MustCompile(`(?i)^(?:[a-z][\w .-]{0,40}: )?(?:40[12]\b|4\d\d\b.*(?:insufficient[_ ](?:balance|funds|credits?|quota)|credit balance|payment[_ ](?:required|method)|billing[_ ]details|billing_(?:hard_limit|not_active)|(?:invalid|expired)[_ ](?:x-)?api[_ -]?key|api[_ -]?key[_ ](?:is[_ ])?(?:invalid|expired)))`)
	wrapped    = lazy.MustCompile(`\s*\n\s*`)
)

func Limit(name, screen string) (string, bool) {
	return LimitAt(name, screen, time.Local, time.Now())
}

func LimitStands(name, screen string) (stands, known bool) {
	re, listed := limitLines[name]
	if !listed {
		return false, false
	}
	bullet, known := answerBullets[name]
	all := re.FindAllStringIndex(screen, -1)
	answers := func(m []string) bool { return !strings.HasPrefix(m[0], "• Queued follow-up") }
	return all != nil && (!known || !slices.ContainsFunc(bullet.FindAllStringSubmatch(screen[all[len(all)-1][1]:], -1), answers)), known
}

func LimitAt(name, screen string, loc *time.Location, now time.Time) (string, bool) {
	re, ok := limitLines[name]
	if !ok {
		return "", false
	}
	all := re.FindAllStringSubmatch(screen, -1)
	if all == nil {
		return "", false
	}
	m := all[len(all)-1]
	line := wrapped.ReplaceAllString(strings.TrimSpace(m[1]), " ")
	if t, ok := LimitUntil(name, line, loc, now); ok {
		line += resetMark + t.UTC().Format(time.RFC3339) + ")"
	}
	return line, true
}

const apiErrorMax = 160

func APIError(name, screen string) (string, bool) {
	if name == "omp" {
		line, ok := ompFailure(screen)
		if r := []rune(line); len(r) > apiErrorMax {
			line = string(r[:apiErrorMax]) + "…"
		}
		return line, ok
	}
	re, ok := apiErrorLines[name]
	if !ok {
		return "", false
	}
	all := re.FindAllStringSubmatchIndex(screen, -1)
	if all == nil {
		return "", false
	}
	m := all[len(all)-1]
	if turnBullet.MatchString(screen[m[1]:]) {
		return "", false
	}
	line := strings.TrimSpace(screen[m[2]:m[3]])
	if r := []rune(line); len(r) > apiErrorMax {
		line = string(r[:apiErrorMax]) + "…"
	}
	return line, true
}

func Refusal(name, screen string) (string, bool) {
	if name != "omp" {
		return "", false
	}
	line, ok := ompFailure(screen)
	return line, ok && ompNoRetry.MatchString(line)
}

func ompFailure(screen string) (string, bool) {
	all := ompBanner.FindAllStringSubmatch(strings.TrimRight(strings.ReplaceAll(screen, "\r", ""), " \t\n"), -1)
	if all == nil {
		return "", false
	}
	var entries []string
	for _, row := range strings.Split(all[len(all)-1][1], "\n") {
		row = strings.TrimSpace(row)
		if strings.HasPrefix(row, "Error: ") || strings.HasPrefix(row, "✘ ") || len(entries) == 0 {
			entries = append(entries, row)
		} else {
			entries[len(entries)-1] += " " + row
		}
	}
	m := ompEntry.FindStringSubmatch(entries[len(entries)-1])
	if m == nil {
		return "", false
	}
	return m[1], true
}

var limitProviders = map[string]string{
	"claude":      "anthropic",
	"codex":       "openai",
	"agy":         "google",
	"copilot":     "github",
	"commandcode": "commandcode",
}

func LimitProvider(name string) string {
	if p, ok := limitProviders[name]; ok {
		return p
	}
	return name
}

func ContinuesAtReset(name string) bool { return name == "claude" }
