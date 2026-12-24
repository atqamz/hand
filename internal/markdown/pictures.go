package markdown

import (
	"regexp"
	"strings"
)

const MaxPictures = 6

type Picture struct{ Caption, Path string }

type Segment struct {
	Text     string
	Pictures []Picture
}

var pictureLine = regexp.MustCompile(`^\s*!\[([^\]]*)\]\(([^()]+)\)\s*$`)

func PictureLine(line string) (Picture, bool) {
	m := pictureLine.FindStringSubmatch(line)
	if m == nil || !docPath(m[2]) {
		return Picture{}, false
	}
	return Picture{Caption: strings.TrimSpace(m[1]), Path: m[2]}, true
}

func docPath(p string) bool {
	if p != strings.TrimSpace(p) || !relative(p) || strings.ContainsAny(p, "?#\x00") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func OpensFence(t string) string {
	for _, c := range []string{"`", "~"} {
		run := len(t) - len(strings.TrimLeft(t, c))
		if run >= 3 && t[0] == c[0] && !(c == "`" && strings.Contains(t[run:], "`")) {
			return strings.Repeat(c, run)
		}
	}
	return ""
}

func ClosesFence(t, open string) bool {
	return strings.HasPrefix(t, open) && strings.Trim(strings.TrimRight(t, " \t"), open[:1]) == ""
}

func Segments(text string) []Segment { return segments(text, false) }

func Typed(text string) []Segment { return segments(text, true) }

func segments(text string, typed bool) []Segment {
	var out []Segment
	var words []string
	var run []Picture
	total, fence := 0, ""
	flushWords := func() {
		for !typed && len(words) > 0 && strings.TrimSpace(words[0]) == "" {
			words = words[1:]
		}
		for !typed && len(words) > 0 && strings.TrimSpace(words[len(words)-1]) == "" {
			words = words[:len(words)-1]
		}
		if len(words) > 0 {
			out = append(out, Segment{Text: strings.Join(words, "\n")})
		}
		words = nil
	}
	flushRun := func() {
		for len(run) > 0 {
			n := min(2, len(run))
			out = append(out, Segment{Pictures: run[:n]})
			run = run[n:]
		}
	}
	for _, line := range strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text), "\n") {
		switch t := strings.TrimSpace(line); {
		case fence == "":
			fence = OpensFence(t)
		case ClosesFence(t, fence):
			fence = ""
		}
		if m := pictureLine.FindStringSubmatch(line); m != nil && fence == "" {
			if p, ok := PictureLine(line); ok && total < MaxPictures {
				total++
				if len(run) == 0 {
					flushWords()
				}
				run = append(run, p)
				continue
			}
			if !typed {
				caption := strings.TrimSpace(m[1])
				if caption == "" {
					caption = m[2]
				}
				line = "[" + caption + "](" + m[2] + ")"
			}
		}
		flushRun()
		words = append(words, line)
	}
	flushRun()
	flushWords()
	return out
}
