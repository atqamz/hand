package memory

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/markdown"
)

const (
	TopicLimit   = 8000
	ProjectLimit = 12000

	noteRead   = 1 << 20
	quickRead  = 768 << 10
	quickPaths = 1000
	sameRule   = 40
)

type Kind int

const (
	Ended Kind = iota
	Over
	Gone
	Twice
)

type Fault struct {
	Kind Kind
	Text string
}

func Summary(faults []Fault) string {
	words := [...][2]string{
		Ended: {"rule past its date", "rules past their date"},
		Over:  {"file over its limit", "files over their limit"},
		Gone:  {"path gone", "paths gone"},
		Twice: {"rule stands twice", "rules stand twice"},
	}
	var count [len(words)]int
	for _, f := range faults {
		count[f.Kind]++
	}
	var parts []string
	for kind, n := range count {
		switch {
		case n == 1:
			parts = append(parts, "1 "+words[kind][0])
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, words[kind][1]))
		}
	}
	return strings.Join(parts, ", ")
}

type note struct {
	name, path string
	limit      int64
	size       int64
}

type rule struct {
	line          int
	bullet        bool
	text          []string
	prose         []string
	proseFromLine []int
}

var (
	until        = regexp.MustCompile(`\(until (\d{4}-\d{2}-\d{2})\)`)
	lineRef      = regexp.MustCompile(`(:\d+(-\d+)?(,\d+(-\d+)?)*)$`)
	placeholders = strings.Fields("YYYY MM DD NAME PROJECT TASK FILE PATH DIR ID HASH SHA DATE TIME HOME FLEET HARNESS MODEL SLUG TOPIC VERSION URL OWNER REPO USER BRANCH PORT ROUND")
	fleetDirs    = []string{"memory", "reports", "shots", "plans", "projects", "deliverables"}
)

func Check(home string, now time.Time, quick bool) ([]Fault, error) {
	var out []Fault
	notes, err := notes(home)
	errs := []error{err}
	today := now.Format(time.DateOnly)
	userHome, _ := os.UserHomeDir()
	seen := map[string]string{}
	core := map[string]bool{}
	gone := map[string]bool{}
	read := int64(0)
	for _, n := range notes {
		if n.limit > 0 && n.size > n.limit {
			out = append(out, Fault{Over, fmt.Sprintf("%s is %d bytes, limit %d", n.name, n.size, n.limit)})
		}
		if n.size > noteRead || quick && read+n.size > quickRead {
			continue
		}
		read += n.size
		b, err := os.ReadFile(n.path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		isCore := n.name == "memory/"+OperatorFile
		for _, r := range rules(string(b)) {
			if key := r.key(); utf8.RuneCountInString(key) > sameRule {
				at := fmt.Sprintf("%s:%d", n.name, r.line)
				first, ok := seen[key]
				switch {
				case !ok:
					seen[key], core[key] = at, isCore
				case core[key] && strings.HasPrefix(n.name, "memory/operator/"):
				default:
					out = append(out, Fault{Twice, at + " is the same rule as " + first})
				}
			}
			plain, spans := r.outsideQuotes()
			if strings.Contains(plain, "(until ") {
				for _, m := range until.FindAllStringSubmatch(plain, -1) {
					if _, err := time.Parse(time.DateOnly, m[1]); err == nil && m[1] < today {
						out = append(out, Fault{Ended, fmt.Sprintf("%s:%d ended on %s", n.name, r.line, m[1])})
					}
				}
			}
			for _, s := range spans {
				if !strings.Contains(s.text, "/") || strings.ContainsAny(s.text, " \t\n") {
					continue
				}
				missing, ok := gone[s.text]
				if !ok && !(quick && len(gone) >= quickPaths) {
					missing = isGone(home, userHome, s.text)
					gone[s.text] = missing
				}
				if missing {
					out = append(out, Fault{Gone, fmt.Sprintf("%s:%d names `%s`, which does not exist", n.name, s.line, s.text)})
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Fault) int { return int(a.Kind - b.Kind) })
	return out, errors.Join(errs...)
}

func notes(home string) ([]note, error) {
	var out []note
	var errs []error
	add := func(dir string, limit int64, only string) {
		entries, err := os.ReadDir(filepath.Join(home, filepath.FromSlash(dir)))
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			return
		}
		for _, e := range entries {
			if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".md") || (only != "" && e.Name() != only) {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			out = append(out, note{dir + "/" + e.Name(), filepath.Join(home, filepath.FromSlash(dir), e.Name()), limit, info.Size()})
		}
	}
	add("memory", 0, OperatorFile)
	add("memory/operator", TopicLimit, "")
	add("memory/projects", ProjectLimit, "")
	return out, errors.Join(errs...)
}

func rules(text string) []rule {
	var out []rule
	var cur rule
	fence := ""
	flush := func() {
		if len(cur.text) > 0 {
			out = append(out, cur)
		}
		cur = rule{}
	}
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		opens := ""
		if fence == "" {
			opens = markdown.OpensFence(trimmed)
		}
		code := fence != "" || opens != ""
		if !code && (trimmed == "" || strings.HasPrefix(trimmed, "#")) {
			flush()
			continue
		}
		bullet := !code && (strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* "))
		if bullet {
			flush()
		}
		if len(cur.text) == 0 {
			cur.line, cur.bullet = i+1, bullet
		}
		cur.text = append(cur.text, line)
		if !code && !strings.HasPrefix(trimmed, ">") {
			cur.prose = append(cur.prose, line)
			cur.proseFromLine = append(cur.proseFromLine, i+1)
		}
		switch {
		case opens != "":
			fence = opens
		case fence != "" && markdown.ClosesFence(trimmed, fence):
			fence = ""
		}
	}
	flush()
	return out
}

func (r rule) key() string {
	if !r.bullet {
		return ""
	}
	lines := slices.Clone(r.text)
	lines[0] = lines[0][2:]
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.TrimSpace(strings.Join(lines, " "))
}

type span struct {
	text string
	line int
}

func (r rule) outsideQuotes() (string, []span) {
	s := strings.Join(r.prose, "\n")
	var plain strings.Builder
	var spans []span
	line, counted := 0, 0
	for {
		i := strings.IndexAny(s[counted:], "`\"“")
		if i < 0 {
			if counted == 0 {
				return s, nil
			}
			plain.WriteString(s[counted:])
			return plain.String(), spans
		}
		i += counted
		open, end := s[i:i+1], ""
		switch s[i] {
		case '`':
			open = s[i : len(s)-len(strings.TrimLeft(s[i:], "`"))]
			end = open
		case '"':
			end = open
		default:
			open, end = "“", "”"
		}
		j := strings.Index(s[i+len(open):], end)
		next := i + len(open)
		if j >= 0 {
			next += j + len(end)
		}
		plain.WriteString(s[counted:i])
		line += strings.Count(s[counted:i], "\n")
		switch {
		case j < 0:
			plain.WriteString(open)
		case open[0] == '`':
			spans = append(spans, span{s[i+len(open) : next-len(end)], r.proseFromLine[line]})
		}
		line += strings.Count(s[i:next], "\n")
		counted = next
	}
}

func isGone(home, userHome, named string) bool {
	p := named
	if strings.Contains(p, ":") {
		p = lineRef.ReplaceAllString(p, "")
	}
	p = strings.TrimRight(p, "/")
	if !strings.Contains(p, "/") || strings.HasSuffix(p, ".") || strings.ContainsAny(p, " \t\n*?<>{}[]$|=,;()\"'#:%\\!&^…") || strings.Contains(p, "...") {
		return false
	}
	var tries []string
	first, _, _ := strings.Cut(p, "/")
	switch {
	case strings.HasPrefix(p, "/"):
		tries = []string{filepath.FromSlash(p)}
	case first == "~" && userHome != "":
		tries = []string{filepath.Join(userHome, filepath.FromSlash(p[2:]))}
	case slices.Contains(fleetDirs, first):
		if info, err := os.Stat(filepath.Join(home, first)); err != nil || !info.IsDir() {
			return false
		}
		tries = []string{filepath.Join(home, filepath.FromSlash(p)), filepath.Join(home, "memory", filepath.FromSlash(p))}
	default:
		return false
	}
	for _, t := range tries {
		if rel, err := filepath.Rel(home, t); err != nil || !filepath.IsLocal(rel) {
			return false
		}
		if _, err := os.Stat(t); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	return !slices.ContainsFunc(strings.FieldsFunc(p, func(c rune) bool { return c == '/' || c == '.' || c == '-' || c == '_' }), isPlaceholder)
}

func isPlaceholder(word string) bool {
	if len(word) >= 3 && strings.Trim(word, "X") == "" {
		return true
	}
	number := word
	if len(number) > 1 && strings.IndexByte("adrstvg", number[0]) >= 0 {
		number = number[1:]
	}
	return strings.Trim(number, "NM") == "" || slices.Contains(placeholders, word)
}
