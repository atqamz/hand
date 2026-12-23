package retention

import (
	"context"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/atqamz/hand/internal/state"
)

type Mark struct {
	Reason string
	Keep   bool
}

var (
	bareWord   = regexp.MustCompile("[^\\s\"'`()<>\\[\\]{},;|*=]+")
	globbed    = regexp.MustCompile("^([^\\s\"'`()<>,;|*?{}\\[\\]]*)[*?{\\[]")
	taskFolder = regexp.MustCompile("^[a-z]+/(?:t[0-9]+)?$")
	quotedSpan = []*regexp.Regexp{
		regexp.MustCompile("`([^`\n]+)`"),
		regexp.MustCompile(`"([^"\n]+)"`),
		regexp.MustCompile(`'([^'\n]+)'`),
		regexp.MustCompile(`\]\(([^()\n]+)\)`),
	}
)

func Marks(ctx context.Context, st *state.Store, home string, files []File) (map[string]Mark, error) {
	tasks, err := st.Tasks(ctx, nil, 1<<30)
	if err != nil {
		return nil, err
	}
	decisions, err := st.OpenDecisions(ctx, 0, 1<<30)
	if err != nil {
		return nil, err
	}
	unread, err := st.Reports(ctx, state.ReportFilter{Unacked: true}, 1<<30)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	reports, err := st.ReportsMentioning(ctx, []string{"Delivered:"}, ids)
	if err != nil {
		return nil, err
	}
	events, err := st.DeliveredEvents(ctx, ids...)
	if err != nil {
		return nil, err
	}
	m := newMarker(home, files)
	open := map[int64]bool{}
	for _, t := range tasks {
		if t.Status != state.StatusActive && t.Status != state.StatusInbox {
			continue
		}
		open[t.ID] = true
		ref := state.TaskRef(t.ID)
		for _, folder := range Folders {
			m.path(folder+"/"+ref, Mark{t.Status + " task " + ref, true})
		}
	}
	for _, d := range decisions {
		m.text(d.Question, Mark{"named in " + state.DecisionRef(d.ID), true})
	}
	for _, r := range unread {
		m.text(r.Body, Mark{"named in unread " + state.ReportRef(r.ID), true})
	}
	for _, t := range tasks {
		if !open[t.ID] {
			continue
		}
		attempts, err := st.Attempts(ctx, t.ID, 1<<30)
		if err != nil {
			return nil, err
		}
		mark := Mark{"named in " + state.TaskRef(t.ID), true}
		m.text(t.Goal, mark)
		for _, a := range attempts {
			if n := len(a.Argv); n > 1 {
				m.text(a.Argv[n-1], mark)
			}
		}
	}
	for _, keep := range []bool{true, false} {
		delivered := func(task int64, text string) {
			if open[task] != keep {
				return
			}
			mark := Mark{"delivered by " + state.TaskRef(task), keep}
			if !keep {
				mark.Reason += ", finished"
			}
			m.text(text, mark)
		}
		for _, r := range reports {
			if r.Reader {
				continue
			}
			for _, line := range state.DeliveredLine.FindAllString(r.Body, -1) {
				delivered(r.TaskID, line)
			}
		}
		for _, e := range events {
			delivered(e.TaskID, e.Detail)
		}
	}
	return m.marks, nil
}

type marker struct {
	homes   []string
	under   map[string][]string
	globs   map[string]bool
	longest int
	marks   map[string]Mark
}

func newMarker(home string, files []File) *marker {
	m := &marker{homes: []string{home}, under: map[string][]string{}, globs: map[string]bool{}, marks: map[string]Mark{}}
	if real, err := filepath.EvalSymlinks(home); err == nil && real != home {
		m.homes = append(m.homes, real)
	}
	for _, f := range files {
		m.longest = max(m.longest, len(f.Path))
		for p := f.Path; strings.Contains(p, "/"); p = path.Dir(p) {
			m.under[p] = append(m.under[p], f.Path)
		}
	}
	return m
}

func (m *marker) add(named string, mark Mark) {
	for _, f := range m.under[named] {
		if _, ok := m.marks[f]; !ok {
			m.marks[f] = mark
		}
	}
	delete(m.under, named)
}

func (m *marker) prefix(p string, mark Mark) {
	dir, name := path.Split(p)
	p = path.Clean(dir) + "/" + name
	if taskFolder.MatchString(p) || m.globs[p] {
		return
	}
	m.globs[p] = true
	for named := range m.under {
		if strings.HasPrefix(named, p) {
			m.add(named, mark)
		}
	}
}

func (m *marker) text(text string, mark Mark) {
	text = strings.ReplaceAll(text, `\`, "/")
	for _, folder := range Folders {
		for from := 0; ; {
			i := strings.Index(text[from:], folder+"/")
			if i < 0 {
				break
			}
			start := from + i
			from = start + len(folder) + 1
			if start > 0 && (nameByte(text[start-1]) || text[start-1] == '.') {
				continue
			}
			if g := globbed.FindStringSubmatch(text[start:]); g != nil {
				m.prefix(g[1], mark)
			}
			for end := from + 1; end <= min(len(text), start+m.longest); end++ {
				if _, ok := m.under[text[start:end]]; ok && pathEnds(text[end:]) {
					m.add(text[start:end], mark)
				}
			}
		}
	}
	words := bareWord.FindAllString(text, -1)
	for _, re := range quotedSpan {
		for _, q := range re.FindAllStringSubmatch(text, -1) {
			words = append(words, q[1])
		}
	}
	for _, w := range words {
		w = strings.TrimRight(strings.TrimLeft(w, "_"), ".:!?_")
		if !strings.Contains(w, "/") || strings.Contains(w, "://") {
			continue
		}
		m.path(w, mark)
		if plain, err := url.PathUnescape(w); err == nil && plain != w {
			m.path(plain, mark)
		}
	}
}

func (m *marker) path(p string, mark Mark) {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if user, err := os.UserHomeDir(); err == nil {
			p = user + "/" + rest
		}
	}
	if !filepath.IsAbs(p) {
		p = m.homes[0] + "/" + p
	}
	readings := []string{filepath.Clean(p)}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		readings = append(readings, real)
	}
	for _, r := range readings {
		for _, home := range m.homes {
			if rel, err := filepath.Rel(home, r); err == nil {
				m.add(filepath.ToSlash(rel), mark)
			}
		}
	}
}

func nameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

func pathEnds(rest string) bool {
	if rest == "" {
		return true
	}
	var next byte
	if len(rest) > 1 {
		next = rest[1]
	}
	switch rest[0] {
	case '.':
		return !nameByte(next)
	case '/':
		return !nameByte(next) && next != '.' && next < 0x80
	}
	return !nameByte(rest[0])
}
