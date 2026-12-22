package gate

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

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
	reviewStart   = regexp.MustCompile(`^[\s>*+-]*Review:`)
	reviewLine    = regexp.MustCompile(`^Review: (clean|findings) (\S+) ([0-9a-f]{40})$`)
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

func CheckReport(body string) error {
	for _, line := range lines(body) {
		if !reviewStart.MatchString(line) {
			continue
		}
		if _, _, _, ok := completeReview(line); !ok {
			return errors.New("a line that starts with `Review:` must be exactly `Review: clean PR-URL COMMIT` or `Review: findings PR-URL COMMIT`, at the start of the line, with the full 40-character commit; start prose about a review another way")
		}
	}
	return nil
}

func names(text string, ref forge.Ref) bool {
	return slices.ContainsFunc(pullURL.FindAllString(text, -1), func(u string) bool {
		got, err := forge.Parse(u)
		return err == nil && strings.EqualFold(got.URL, ref.URL)
	})
}

func AuthorTasks(ref forge.Ref, reports []state.Report, onBranch []int64) map[int64]bool {
	out := map[int64]bool{}
	for _, task := range onBranch {
		out[task] = true
	}
	for _, r := range reports {
		if r.AttemptID != 0 && slices.ContainsFunc(lines(r.Body), func(l string) bool { return deliveredLine.MatchString(l) && names(l, ref) }) {
			out[r.TaskID] = true
		}
	}
	return out
}

type Facts struct {
	PR          forge.PR
	Reports     []state.Report // newest first
	AuthorTasks map[int64]bool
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
	add(RuleOpen, open(f.PR), "the pull request is open")
	n, err := checks(list, f.PR)
	add(RuleChecks, err, fmt.Sprintf("%d check runs passed", n))
	review, detail, err := reviewed(ref, list, f)
	res.Review = review
	add(RuleReview, err, detail)
	switch {
	case strings.EqualFold(f.PR.Author, f.PR.Me):
		add(RuleApproval, nil, "not needed: "+f.PR.Author+" is the logged-in account")
	case list.authorListed(f.PR.Author):
		add(RuleApproval, nil, "not needed: "+f.PR.Author+" is on a no-review line")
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
				return 0, fmt.Errorf("%s comes from the app %q, not GitHub Actions", name, c.App)
			case c.Status != "completed":
				return 0, fmt.Errorf("%s is still running", name)
			case c.Conclusion != "success":
				return 0, fmt.Errorf("%s is %s, not success", name, c.Conclusion)
			}
		}
		if !found {
			return 0, fmt.Errorf("%s is absent", name)
		}
	}
	n := 0
	for _, c := range pr.Runs {
		if err := passed(c.Status, c.Conclusion); err != nil {
			return 0, fmt.Errorf("%s is %w", c.Name, err)
		}
		if c.Conclusion == "success" {
			n++
		}
	}
	// Other installed apps leave empty check suites queued forever, so only Actions suites are read.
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
			return 0, fmt.Errorf("the commit status %s is %s", s.Context, s.State)
		}
	}
	if n == 0 {
		return 0, errors.New("no check run succeeded at this commit")
	}
	return n, nil
}

type review struct {
	report  state.Report
	clean   bool
	current bool
	head    string
}

func newestReview(ref forge.Ref, head string, reports []state.Report) (review, bool) {
	for _, r := range reports {
		out, found := review{report: r, clean: true, current: true}, false
		for _, line := range lines(r.Body) {
			if !reviewStart.MatchString(line) || !names(line, ref) {
				continue
			}
			found = true
			verdict, _, at, ok := completeReview(line)
			if !ok || verdict != VerdictClean {
				out.clean = false
			}
			if at != head {
				out.current, out.head = false, at
			}
		}
		if found {
			return out, true
		}
	}
	return review{}, false
}

func findingsAt(ref forge.Ref, head string, reports []state.Report) bool {
	for _, r := range reports {
		found, held := false, false
		for _, line := range lines(r.Body) {
			if !reviewStart.MatchString(line) || !names(line, ref) {
				continue
			}
			verdict, _, at, ok := completeReview(line)
			if ok && at != head {
				continue
			}
			found = true
			held = held || !ok || verdict != VerdictClean
		}
		if found {
			return held
		}
	}
	return false
}

func reviewed(ref forge.Ref, list List, f Facts) (int64, string, error) {
	r, found := newestReview(ref, f.PR.Head, f.Reports)
	exempt := len(f.AuthorTasks) == 0 && list.exempts(f.PR.Author, f.PR.Files) && !findingsAt(ref, f.PR.Head, f.Reports)
	if exempt {
		return 0, "not needed: a no-review line covers the author and every changed path", nil
	}
	if !found {
		return 0, "", errors.New("no report has a `Review:` line for this pull request")
	}
	id := r.report.ID
	name := state.ReportRef(id)
	switch {
	case !r.clean:
		return id, "", fmt.Errorf("the newest review, %s, does not say clean", name)
	case !r.current:
		return id, "", fmt.Errorf("%s reviewed %s, head is now %s", name, state.ShortHead(r.head), state.ShortHead(f.PR.Head))
	case r.report.AttemptID == 0:
		return id, "", fmt.Errorf("%s is a task report, not a review by an attempt", name)
	case r.report.Status != state.ReportDone:
		return id, "", fmt.Errorf("%s is a %s report; a clean review counts from a done report", name, r.report.Status)
	case strings.EqualFold(f.PR.Author, f.PR.Me) && len(f.AuthorTasks) == 0:
		return id, "", fmt.Errorf("no attempt is known as the author: none is on branch %s and none reported the pull request as `Delivered:`", f.PR.Branch)
	case f.AuthorTasks[r.report.TaskID]:
		return id, "", fmt.Errorf("%s comes from %s of %s, which authored the change", name, state.AttemptRef(r.report.AttemptID), state.TaskRef(r.report.TaskID))
	}
	return id, fmt.Sprintf("%s by %s says clean at this commit", name, state.AttemptRef(r.report.AttemptID)), nil
}
