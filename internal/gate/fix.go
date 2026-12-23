package gate

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/forge"
	"github.com/atqamz/hand/internal/state"
)

type verdict struct {
	clean bool
	ref   forge.Ref
}

func verdicts(body string) []verdict {
	var out []verdict
	for _, l := range verdictLines(body) {
		if word, ref, _, ok := completeReview(l.text); ok && l.block == 0 {
			out = append(out, verdict{word == VerdictClean, ref})
		}
	}
	return out
}

func Fix(author state.Report, review int64, reviews []state.Report, about func(number string) ([]state.Report, error), open func(task int64) (bool, error)) (state.Report, forge.Ref, string, error) {
	fail := func(why string, err error) (state.Report, forge.Ref, string, error) {
		return state.Report{}, forge.Ref{}, why, err
	}
	if len(verdictLines(author.Body)) > 0 {
		return fail("this report has a `Review:` line, and a verdict goes to the supervisor", nil)
	}
	for _, r := range slices.Backward(reviews) {
		if r.Reader || r.AttemptID == 0 {
			continue
		}
		found := verdicts(r.Body)
		for _, v := range found {
			all, err := about(v.ref.Number)
			if err != nil {
				return fail("", err)
			}
			authors := AuthorTasks(v.ref, append(all, author), nil)
			if !authors[author.TaskID] {
				continue
			}
			switch id := state.ReportRef(r.ID); {
			case author.ID != 0 && r.ID > author.ID:
				return fail(id+" is newer than "+state.ReportRef(author.ID), nil)
			case r.Status != state.ReportDone:
				return fail(fmt.Sprintf("the newest review, %s, is a %s report, not done", id, r.Status), nil)
			case len(found) > 1:
				return fail(id+" has more than one `Review:` line", nil)
			case v.clean:
				return fail(id+" says clean, not findings", nil)
			case len(authors) > 1:
				var tasks []string
				for _, t := range slices.Sorted(maps.Keys(authors)) {
					tasks = append(tasks, state.TaskRef(t))
				}
				return fail(strings.Join(tasks, " and ")+" both delivered "+v.ref.URL, nil)
			}
			for _, o := range all {
				if o.AttemptID == 0 || o.Reader || o.TaskID == review || !slices.ContainsFunc(verdicts(o.Body), func(x verdict) bool { return sameRequest(x.ref, v.ref) }) {
					continue
				}
				if other, err := open(o.TaskID); err != nil {
					return fail("", err)
				} else if other {
					return fail(state.TaskRef(o.TaskID)+" also reviewed "+v.ref.URL, nil)
				}
			}
			return r, v.ref, "", nil
		}
	}
	return fail(fmt.Sprintf("%s has no `Review:` report on a pull request that %s delivered", state.TaskRef(review), state.TaskRef(author.TaskID)), nil)
}
