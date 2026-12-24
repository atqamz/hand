package luvus

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"
)

const ScreenLines = 40

var (
	Countdown  = regexp.MustCompile(`((?:deny|block)\s+this\s+request\s+in\s+)(\d+:\d{2})`)
	Unreviewed = regexp.MustCompile(`cannot\s+be\s+shown\s+in\s+full|cannot\s+be\s+reviewed`)
	hidden     = regexp.MustCompile(`↑\s+\d+\s+more\s+line`)
	footer     = regexp.MustCompile(`(?i)tab\s+to\s+amend|esc\s+to\s+cancel|\(esc\)`)
)

func ScreenDigest(text string) string {
	box, _ := questionBox(text)
	lines := strings.Split(Countdown.ReplaceAllString(box, "${1}_"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t ")
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:16])
}

func Counting(text string) bool { return Countdown.MatchString(text) }

func Answerable(text string) bool {
	box, top := questionBox(text)
	times := Countdown.FindAllStringIndex(box, -1)
	return top && len(times) > 0 && footer.MatchString(box[times[len(times)-1][1]:]) && !hidden.MatchString(box) && !Unreviewed.MatchString(box)
}

func questionBox(text string) (string, bool) {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if rule(lines[i]) {
			return strings.Join(lines[i+1:], "\n"), true
		}
	}
	return text, false
}

func rule(line string) bool {
	t := strings.TrimRightFunc(line, unicode.IsSpace)
	return len([]rune(t)) >= 10 && strings.Trim(t, "─━") == ""
}
