package gate

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/forge"
	"github.com/atqamz/hand/internal/state"
)

const FindingRounds = 2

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

func HasVerdict(body string) bool { return len(verdictLines(body)) > 0 }

func deliveredBoth(authors map[int64]bool, ref forge.Ref) string {
	var tasks []string
	for _, t := range slices.Sorted(maps.Keys(authors)) {
		tasks = append(tasks, state.TaskRef(t))
	}
	return strings.Join(tasks, " and ") + " both delivered " + ref.URL
}

func secondReview(ref forge.Ref, review int64, all []state.Report, open func(task int64) (bool, error)) (string, error) {
	for _, o := range all {
		if o.AttemptID == 0 || o.Reader || o.TaskID == review || !slices.ContainsFunc(verdicts(o.Body), func(x verdict) bool { return sameRequest(x.ref, ref) }) {
			continue
		}
		if other, err := open(o.TaskID); err != nil {
			return "", err
		} else if other {
			return state.TaskRef(o.TaskID) + " also reviewed " + ref.URL, nil
		}
	}
	return "", nil
}

func Findings(report state.Report, author int64, about func(number string) ([]state.Report, error), open func(task int64) (bool, error)) (forge.Ref, int, string, error) {
	found := verdicts(report.Body)
	switch {
	case report.Reader:
		return forge.Ref{}, 0, "a reader's report counts for nothing", nil
	case len(verdictLines(report.Body)) != 1 || len(found) != 1:
		return forge.Ref{}, 0, "this report needs exactly one `Review:` line", nil
	case found[0].clean:
		return forge.Ref{}, 0, "a `clean` verdict goes to the supervisor", nil
	}
	ref := found[0].ref
	stored, err := about(ref.Number)
	if err != nil {
		return ref, 0, "", err
	}
	round := 1
	for _, o := range stored {
		if o.ID == report.ID || o.AttemptID == 0 || o.Reader {
			continue
		}
		on := slices.DeleteFunc(verdicts(o.Body), func(v verdict) bool { return !sameRequest(v.ref, ref) })
		switch {
		case len(on) == 0:
		case report.ID != 0 && o.ID > report.ID:
			if o.TaskID == report.TaskID {
				return ref, 0, state.ReportRef(o.ID) + " is newer than " + state.ReportRef(report.ID), nil
			}
		case o.Status == state.ReportDone && slices.ContainsFunc(on, func(v verdict) bool { return !v.clean }):
			round++
		}
	}
	if round > FindingRounds {
		return ref, round, fmt.Sprintf("round %d, not sent", round), nil
	}
	all := append(stored, report)
	switch authors := AuthorTasks(ref, all, nil); {
	case !authors[author]:
		return ref, round, state.TaskRef(author) + " has not delivered " + ref.URL, nil
	case len(authors) > 1:
		return ref, round, deliveredBoth(authors, ref), nil
	}
	why, err := secondReview(ref, report.TaskID, all, open)
	return ref, round, why, err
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
				return fail(deliveredBoth(authors, v.ref), nil)
			}
			if why, err := secondReview(v.ref, review, all, open); err != nil || why != "" {
				return fail(why, err)
			}
			return r, v.ref, "", nil
		}
	}
	return fail(fmt.Sprintf("%s has no `Review:` report on a pull request that %s delivered", state.TaskRef(review), state.TaskRef(author.TaskID)), nil)
}
