package state

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	ScriptWorktree = "worktree"
	ScriptOutside  = "outside"
	ScriptMissing  = "missing"
	ScriptFile     = "file"
)

const (
	reusableUsageMax = 160
	reusableEllipsis = "…"
)

var (
	reusableLine = regexp.MustCompile(`(?m)^[ \t]*(?:[-*][ \t]+)?Reusable:(.*)$`)
	worktreeName = regexp.MustCompile(`^t[0-9]+-a[0-9]+$`)
)

type ScriptEntry struct {
	Project  string
	Path     string
	Usage    string
	TaskID   int64
	ReportID int64
	At       string
	State    string
}

type reusableRef struct {
	Path  string
	Usage string
}

type reusableKey struct {
	Project string
	Path    string
}

type reusableWinner struct {
	entry ScriptEntry
	at    time.Time
}

// ProjectScripts lists the reusable scripts the reports of a project name,
// newest report per path.
func (s *Store) ProjectScripts(ctx context.Context, project string) ([]ScriptEntry, error) {
	p, err := s.Project(ctx, project)
	if err != nil {
		return nil, err
	}
	winners, err := s.reusableWinners(ctx, project)
	if err != nil {
		return nil, err
	}
	roots := []string{s.home, filepath.Clean(p.Repo)}
	out := make([]ScriptEntry, 0, len(winners))
	for _, w := range winners {
		w.entry.State = scriptState(w.entry.Path, roots)
		out = append(out, w.entry)
	}
	slices.SortFunc(out, func(a, b ScriptEntry) int {
		return strings.Compare(a.Path, b.Path)
	})
	return out, nil
}

func (s *Store) reusableWinners(ctx context.Context, project string) (map[reusableKey]*reusableWinner, error) {
	q := `SELECT r.id, r.task_id, r.body, r.created_at, t.project FROM report r JOIN task t ON t.id = r.task_id WHERE instr(r.body, 'Reusable:') > 0`
	var args []any
	if project != "" {
		q += ` AND t.project = ?`
		args = append(args, project)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY r.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[reusableKey]*reusableWinner)
	for rows.Next() {
		var (
			id, taskID int64
			body, at   string
			name       string
		)
		if err := rows.Scan(&id, &taskID, &body, &at, &name); err != nil {
			return nil, err
		}
		parsed, _ := time.Parse(time.RFC3339Nano, at)
		for _, ref := range parseReusable(body) {
			clean := filepath.Clean(ref.Path)
			key := reusableKey{Project: name, Path: clean}
			w := out[key]
			if w == nil {
				w = &reusableWinner{}
				out[key] = w
			}
			if w.entry.ReportID != 0 && !parsed.After(w.at) && !(parsed.Equal(w.at) && id > w.entry.ReportID) {
				continue
			}
			w.entry = ScriptEntry{Project: name, Path: clean, Usage: ref.Usage, TaskID: taskID, ReportID: id, At: at}
			w.at = parsed
		}
	}
	return out, rows.Err()
}

func parseReusable(body string) []reusableRef {
	var out []reusableRef
	for _, m := range reusableLine.FindAllStringSubmatch(body, -1) {
		if path, usage, ok := reusableValue(m[1]); ok {
			out = append(out, reusableRef{Path: path, Usage: usage})
		}
	}
	return out
}

func reusableValue(raw string) (path, usage string, ok bool) {
	v := strings.TrimSpace(raw)
	if v == "" || v == "none" {
		return "", "", false
	}
	if len(v) >= 2 && v[0] == '`' && v[len(v)-1] == '`' && !strings.ContainsRune(v[1:len(v)-1], '`') {
		v = v[1 : len(v)-1]
	}
	path, usage = splitReusable(v)
	path = strings.TrimSpace(path)
	if len(path) >= 2 && path[0] == '`' && path[len(path)-1] == '`' {
		path = path[1 : len(path)-1]
	}
	if !reusablePath(path) {
		return "", "", false
	}
	return path, reusableUsage(usage), true
}

func splitReusable(v string) (path, usage string) {
	dash, hyphen := strings.Index(v, " — "), strings.Index(v, " - ")
	switch {
	case dash < 0 && hyphen < 0:
		return strings.TrimSpace(v), ""
	case dash >= 0 && (hyphen < 0 || dash < hyphen):
		return strings.TrimSpace(v[:dash]), strings.TrimSpace(v[dash+len(" — "):])
	default:
		return strings.TrimSpace(v[:hyphen]), strings.TrimSpace(v[hyphen+len(" - "):])
	}
}

func reusablePath(path string) bool {
	if path == "" || strings.ContainsRune(path, '`') {
		return false
	}
	for _, r := range path {
		if r < 0x20 {
			return false
		}
	}
	switch {
	case strings.HasPrefix(path, "/"):
		return true
	case len(path) >= 3 && isDriveLetter(path[0]) && path[1] == ':' && (path[2] == '\\' || path[2] == '/'):
		return true
	case strings.HasPrefix(path, `\\`):
		segs := strings.Split(strings.TrimPrefix(path, `\\`), `\`)
		return len(segs) >= 2 && segs[0] != "" && segs[1] != ""
	}
	return false
}

func isDriveLetter(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

func reusableUsage(usage string) string {
	var b strings.Builder
	for _, r := range usage {
		switch {
		case r < 0x20, r == 0x7f, r == '\u2028', r == '\u2029', r == '`':
		default:
			b.WriteRune(r)
		}
	}
	u := strings.TrimSpace(b.String())
	if len(u) <= reusableUsageMax {
		return u
	}
	cut := 0
	for i := range u {
		if i > reusableUsageMax-len(reusableEllipsis) {
			break
		}
		cut = i
	}
	if cut == 0 {
		return reusableEllipsis
	}
	return u[:cut] + reusableEllipsis
}

func scriptState(path string, roots []string) string {
	if isWorktreePath(path) {
		return ScriptWorktree
	}
	inside := false
	for _, root := range roots {
		if underRoot(path, root) {
			inside = true
			break
		}
	}
	if !inside {
		return ScriptOutside
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ScriptMissing
	}
	kept := false
	for _, root := range roots {
		if underRoot(resolved, root) || underRoot(resolved, resolvedRoot(root)) {
			kept = true
			break
		}
	}
	if !kept {
		return ScriptMissing
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return ScriptMissing
	}
	return ScriptFile
}

func resolvedRoot(root string) string {
	if real, err := filepath.EvalSymlinks(root); err == nil {
		return real
	}
	return root
}

func underRoot(path, root string) bool {
	if root == "" || path == "" {
		return false
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func isWorktreePath(path string) bool {
	segs := strings.Split(strings.ReplaceAll(filepath.ToSlash(path), `\`, "/"), "/")
	for i := 0; i+1 < len(segs); i++ {
		if segs[i] != "worktrees" {
			continue
		}
		if worktreeName.MatchString(segs[i+1]) {
			return true
		}
		if i+2 < len(segs) && FleetID.MatchString(segs[i+1]) && worktreeName.MatchString(segs[i+2]) {
			return true
		}
	}
	return false
}
