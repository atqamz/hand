package gate

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/forge"
	"github.com/atqamz/hand/internal/state"
)

const (
	RuleList     = "list"
	RuleRead     = "read"
	RuleOpen     = "open"
	RuleChecks   = "checks"
	RuleReview   = "review"
	RuleApproval = "approval"

	VerdictClean = "clean"
	actionsApp   = "github-actions"
)

type List struct {
	Hash     string
	Checks   []string
	NoReview []Exemption
}

type Exemption struct {
	Author string
	Paths  []string
}

func ParseList(data []byte) (List, error) {
	sum := sha256.Sum256(data)
	l := List{Hash: hex.EncodeToString(sum[:])}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		bad := func(why string) (List, error) { return l, fmt.Errorf("line %d: %s", i+1, why) }
		word := strings.Fields(line)[0]
		rest := strings.TrimSpace(strings.TrimPrefix(line, word))
		switch word {
		case "check":
			if rest == "" {
				return bad("check needs a name")
			}
			l.Checks = append(l.Checks, rest)
		case "no-review":
			f := strings.Fields(rest)
			if len(f) < 2 {
				return bad("no-review needs an author and at least one path")
			}
			for _, p := range f[1:] {
				if _, err := path.Match(p, ""); err != nil {
					return bad("bad path pattern " + p)
				}
			}
			l.NoReview = append(l.NoReview, Exemption{Author: f[0], Paths: f[1:]})
		default:
			return bad("unknown rule " + word)
		}
	}
	if len(l.Checks) == 0 {
		return l, errors.New("has no `check` line; add one such as `check [CI] Gate`")
	}
	return l, nil
}

func (l List) authorListed(author string) bool {
	return slices.ContainsFunc(l.NoReview, func(e Exemption) bool { return strings.EqualFold(e.Author, author) })
}

func (l List) exempts(author string, files []string) bool {
	return len(files) > 0 && slices.ContainsFunc(l.NoReview, func(e Exemption) bool {
		return strings.EqualFold(e.Author, author) && !slices.ContainsFunc(files, func(file string) bool {
			return !slices.ContainsFunc(e.Paths, func(p string) bool { ok, _ := path.Match(p, file); return ok })
		})
	})
}

var (
	reviewStart   = regexp.MustCompile("(?i)^(?:[\\s\\p{Z}\\p{Cf}>#*_~`|\\[+-]|\\d+[.)]|\\[[ x]\\])*review[*_~`]*[\\s\\p{Z}]*:")
	codeFence     = regexp.MustCompile("^((?:[\\s>]|[*+-] |\\d+[.)] )*)(`{3,}|~{3,})(.*)$")
	reviewLine    = regexp.MustCompile(`^Review: (clean|findings) (\S+) ([0-9a-f]{40})$`)
	commitID      = regexp.MustCompile(`\b[0-9a-fA-F]{7,40}\b`)
	deliveredLine = regexp.MustCompile(`(?i)^[\s>*+-]*Delivered:`)
	pullURL       = regexp.MustCompile(`https://[A-Za-z0-9.:-]+/[A-Za-z0-9._-]+/[A-Za-z0-9._-]+/pull/[0-9]+`)
)

func lines(body string) []string {
	out := strings.Split(body, "\n")
	for i := range out {
		out[i] = strings.TrimRight(out[i], " \t\r")
	}
	return out
}

func completeReview(line string) (verdict string, ref forge.Ref, head string, ok bool) {
	m := reviewLine.FindStringSubmatch(line)
	if m == nil {
		return "", forge.Ref{}, "", false
	}
	ref, err := forge.Parse(m[2])
	if err != nil || ref.Tool != "gh" {
		return "", forge.Ref{}, "", false
	}
	return m[1], ref, m[3], true
}

type verdictLine struct {
	text  string
	block int
}

func closes(opened, prefix string) bool {
	opened, prefix = strings.ReplaceAll(opened, "\t", "    "), strings.ReplaceAll(prefix, "\t", "    ")
	least := 0
	if strings.ContainsAny(opened, "*+-.)") {
		least = len(opened)
	}
	return strings.Trim(prefix, " >") == "" && strings.Count(prefix, ">") == strings.Count(opened, ">") && len(prefix) >= least && len(prefix) <= max(3, len(opened))
}

func verdictLines(body string) []verdictLine {
	var out []verdictLine
	fence, opened, from := "", "", 0
	for i, line := range lines(body) {
		block := from
		if m := codeFence.FindStringSubmatch(line); m != nil {
			switch {
			case fence == "" && (m[2][0] == '~' || !strings.Contains(m[3], "`")):
				opened, fence, from, block = m[1], m[2], i+1, i+1
			case fence != "" && strings.HasPrefix(m[2], fence) && m[3] == "" && closes(opened, m[1]):
				fence, from = "", 0
			}
		}
		if reviewStart.MatchString(line) {
			out = append(out, verdictLine{line, block})
		}
	}
	return out
}

func CheckReport(body string) error {
	for _, l := range verdictLines(body) {
		if _, _, _, ok := completeReview(l.text); !ok || l.block != 0 {
			why := ""
			if ok {
				why = fmt.Sprintf("the exact `Review:` line is in the code block opened at line %d, which is not closed before it; ", l.block)
			}
			return errors.New(why + "a line that starts with `Review:`, with Markdown in front or not, must be exactly `Review: clean PR-URL COMMIT` or `Review: findings PR-URL COMMIT`, at the start of the line, outside a code block, with the full 40-character commit; write `findings` for a blocked review; nothing was stored, so send the whole report again; start prose about a review another way")
		}
	}
	return nil
}

func sameRequest(a, b forge.Ref) bool {
	trim := func(r forge.Ref) string {
		return strings.Replace(strings.ToLower(r.URL), "https://www.", "https://", 1)
	}
	return trim(a) == trim(b)
}

func requests(text string) []forge.Ref {
	var out []forge.Ref
	for _, u := range pullURL.FindAllString(text, -1) {
		if ref, err := forge.Parse(u); err == nil {
			out = append(out, ref)
		}
	}
	return out
}

func names(text string, ref forge.Ref) bool {
	return slices.ContainsFunc(requests(text), func(got forge.Ref) bool { return sameRequest(got, ref) })
}

func AuthorTasks(ref forge.Ref, reports []state.Report, onBranch []int64) map[int64]bool {
	out := map[int64]bool{}
	for _, task := range onBranch {
		out[task] = true
	}
	for _, r := range reports {
		if r.AttemptID != 0 && !r.Reader && slices.ContainsFunc(lines(r.Body), func(l string) bool { return deliveredLine.MatchString(l) && names(l, ref) }) {
			out[r.TaskID] = true
		}
	}
	return out
}

type Facts struct {
	PR          forge.PR
	Reports     []state.Report
	AuthorTasks map[int64]bool
	Title       func(int64) string
	Approval    error
}

type Row struct {
	Rule   string
	OK     bool
	Detail string
}

type Result struct {
	Rows   []Row
	Review int64
}

func (r Result) Failed() (Row, bool) {
	for _, row := range r.Rows {
		if !row.OK {
			return row, true
		}
	}
	return Row{}, false
}

func Evaluate(ref forge.Ref, list List, f Facts) Result {
	var res Result
	add := func(rule string, err error, ok string) {
		if err != nil {
			res.Rows = append(res.Rows, Row{Rule: rule, Detail: err.Error()})
			return
		}
		res.Rows = append(res.Rows, Row{Rule: rule, OK: true, Detail: ok})
	}
	add(RuleOpen, open(f.PR), fmt.Sprintf("the pull request is open against %q", f.PR.Base))
	n, err := checks(list, f.PR)
	add(RuleChecks, err, fmt.Sprintf("%d check runs passed", n))
	review, detail, err := reviewed(ref, list, f)
	res.Review = review
	add(RuleReview, err, detail)
	switch {
	case strings.EqualFold(f.PR.Author, f.PR.Me):
		add(RuleApproval, nil, fmt.Sprintf("not needed: %q is the logged-in account", f.PR.Author))
	case list.authorListed(f.PR.Author):
		add(RuleApproval, nil, fmt.Sprintf("not needed: %q is on a no-review line", f.PR.Author))
	default:
		add(RuleApproval, f.Approval, "an answered decision approves this commit")
	}
	return res
}

func open(pr forge.PR) error {
	switch {
	case !pr.Open:
		return errors.New("the pull request is not open")
	case pr.Draft:
		return errors.New("the pull request is a draft")
	case pr.Base != pr.DefaultBranch:
		return fmt.Errorf("the base branch is %q, not the default branch %q", pr.Base, pr.DefaultBranch)
	}
	return nil
}

func passed(status, conclusion string) error {
	switch {
	case status != "completed":
		return errors.New("still running")
	case conclusion != "success" && conclusion != "skipped" && conclusion != "neutral":
		return errors.New(conclusion)
	}
	return nil
}

func checks(list List, pr forge.PR) (int, error) {
	for _, name := range list.Checks {
		found := false
		for _, c := range pr.Runs {
			if c.Name != name {
				continue
			}
			found = true
			switch {
			case c.App != actionsApp:
				return 0, fmt.Errorf("%q comes from the app %q, not GitHub Actions", name, c.App)
			case c.Status != "completed":
				return 0, fmt.Errorf("%q is still running", name)
			case c.Conclusion != "success":
				return 0, fmt.Errorf("%q is %s, not success", name, c.Conclusion)
			}
		}
		if !found {
			return 0, fmt.Errorf("%q is absent", name)
		}
	}
	n := 0
	for _, c := range pr.Runs {
		if err := passed(c.Status, c.Conclusion); err != nil {
			return 0, fmt.Errorf("%q is %w", c.Name, err)
		}
		if c.Conclusion == "success" {
			n++
		}
	}
	for _, s := range pr.Suites {
		if s.App != actionsApp {
			continue
		}
		if err := passed(s.Status, s.Conclusion); err != nil {
			return 0, fmt.Errorf("a GitHub Actions workflow run is %w", err)
		}
	}
	for _, s := range pr.Statuses {
		if s.State != "success" {
			return 0, fmt.Errorf("the commit status %q is %s", s.Context, s.State)
		}
	}
	return n, nil
}

type review struct {
	report  state.Report
	clean   bool
	current bool
	broken  bool
	named   bool
	against bool
	head    string
}

func reviewIn(ref forge.Ref, head string, r state.Report) (review, bool) {
	out, found := review{report: r, clean: true, current: true}, false
	if r.Reader {
		return out, false
	}
	for _, l := range verdictLines(r.Body) {
		if l.block != 0 {
			continue
		}
		verdict, at, commit, exact := completeReview(l.text)
		if exact {
			if !sameRequest(at, ref) {
				continue
			}
		} else if len(requests(l.text)) > 0 && !names(l.text, ref) {
			continue
		}
		found = true
		here := commit == head
		if !exact {
			here = slices.ContainsFunc(commitID.FindAllString(l.text, -1), func(id string) bool { return strings.HasPrefix(head, strings.ToLower(id)) })
			out.broken, out.clean = true, false
			out.named = out.named || names(l.text, ref)
		} else if !here {
			out.current, out.head = false, commit
		}
		if !exact || verdict != VerdictClean {
			out.clean = false
			out.against = out.against || here
		}
	}
	return out, found
}

func newestReview(ref forge.Ref, head string, reports []state.Report) (review, bool) {
	for _, r := range reports {
		if out, found := reviewIn(ref, head, r); found {
			return out, true
		}
	}
	return review{}, false
}

func brokenFor(ref forge.Ref, head string, reports []state.Report) bool {
	for _, r := range reports {
		if v, found := reviewIn(ref, head, r); found && (v.named || !v.broken) {
			return v.broken
		}
	}
	return false
}

func held(ref forge.Ref, head string, reports []state.Report) (state.Report, bool) {
	lifted := map[int64]bool{}
	for _, r := range reports {
		v, found := reviewIn(ref, head, r)
		if !found {
			continue
		}
		if v.against && !lifted[r.TaskID] {
			return r, true
		}
		if v.clean && v.current && r.Status == state.ReportDone {
			lifted[r.TaskID] = true
		}
	}
	return state.Report{}, false
}

func reviewed(ref forge.Ref, list List, f Facts) (int64, string, error) {
	r, found := newestReview(ref, f.PR.Head, f.Reports)
	hold, holds := held(ref, f.PR.Head, f.Reports)
	exempt := len(f.AuthorTasks) == 0 && list.exempts(f.PR.Author, f.PR.Files) && !holds && !brokenFor(ref, f.PR.Head, f.Reports)
	if exempt {
		return 0, "not needed: a no-review line covers the author and every changed path", nil
	}
	if !found {
		return 0, "", errors.New("no report has a `Review:` line for this pull request")
	}
	id, newest := r.report.ID, state.ReportRef(r.report.ID)
	unknown := len(f.AuthorTasks) == 0 && strings.EqualFold(f.PR.Author, f.PR.Me)
	switch {
	case r.broken:
		return id, "", fmt.Errorf("the newest review, %s, does not say clean: it has a `Review:` line that is not exact", newest)
	case !r.clean:
		return id, "", fmt.Errorf("the newest review, %s, does not say clean", newest)
	case !r.current:
		return id, "", fmt.Errorf("%s reviewed %s, head is now %s", newest, state.ShortHead(r.head), state.ShortHead(f.PR.Head))
	case holds:
		task := state.TaskRef(hold.TaskID)
		return id, "", fmt.Errorf("%s of %s says findings at this commit; only a later `Review: clean` from %s at this commit or a new commit lifts it", state.ReportRef(hold.ID), task, task)
	case changedSince(f.PR.BaseChanged, r.report.CreatedAt):
		return id, "", fmt.Errorf("the base branch changed after %s was written; review the request again", newest)
	case r.report.AttemptID == 0:
		return id, "", fmt.Errorf("%s is a task report, not a review by an attempt", newest)
	case r.report.Status != state.ReportDone:
		return id, "", fmt.Errorf("%s is a %s report; a clean review counts from a done report", newest, r.report.Status)
	case unknown && f.Approval != nil:
		return id, "", fmt.Errorf("no attempt is known as the author: none is on branch %q and none reported the pull request as `Delivered:`; no answered decision approves this commit, so ask with `hand decision ask --pr %s --approve-option N tN`", f.PR.Branch, ref.URL)
	case f.AuthorTasks[r.report.TaskID]:
		return id, "", fmt.Errorf("%s comes from %s of %s, which authored the change", newest, state.AttemptRef(r.report.AttemptID), state.TaskRef(r.report.TaskID))
	}
	detail := fmt.Sprintf("%s by %s of %s says clean at this commit; %s", newest, state.AttemptRef(r.report.AttemptID), f.task(r.report.TaskID), f.authors())
	if unknown {
		detail += ", and an answered decision approves this commit"
	}
	return id, detail, nil
}

func changedSince(changed time.Time, written string) bool {
	if changed.IsZero() {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, written)
	return err != nil || !changed.Before(at.Truncate(time.Second))
}

func (f Facts) task(id int64) string {
	return fmt.Sprintf("%s %q", state.TaskRef(id), f.Title(id))
}

func (f Facts) authors() string {
	if len(f.AuthorTasks) == 0 {
		return "author: no task known"
	}
	var out []string
	for _, id := range slices.Sorted(maps.Keys(f.AuthorTasks)) {
		out = append(out, f.task(id))
	}
	return "author: " + strings.Join(out, ", ")
}
