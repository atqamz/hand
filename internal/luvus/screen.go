package luvus

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"
)

const ScreenLines = 40

var countdown = regexp.MustCompile(`(deny this request in )\d+:\d{2}`)

func ScreenDigest(text string) string {
	lines := strings.Split(countdown.ReplaceAllString(text, "${1}_"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if rule(lines[i]) {
			lines = lines[i+1:]
			break
		}
	}
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t ")
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:16])
}

func Counting(text string) bool { return countdown.MatchString(text) }

func rule(line string) bool {
	t := strings.TrimRightFunc(line, unicode.IsSpace)
	return len([]rune(t)) >= 10 && strings.Trim(t, "─━") == ""
}
