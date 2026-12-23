package gate

import (
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func TestFix(t *testing.T) {
	const url = "https://github.com/o/r/pull/7"
	head := strings.Repeat("a", 40)
	findings, clean := "Review: findings "+url+" "+head, "Review: clean "+url+" "+head
	author := state.Report{ID: 9, AttemptID: 1, TaskID: 1, Status: state.ReportDone, Body: "Delivered: " + url}
	review := func(id int64, status, body string) state.Report {
		return state.Report{ID: id, AttemptID: 2, TaskID: 2, Status: status, Body: body}
	}
	done := func(body string) []state.Report { return []state.Report{review(3, state.ReportDone, body)} }
	other := func(task int64, body string) state.Report {
		return state.Report{ID: 4, AttemptID: task, TaskID: task, Status: state.ReportDone, Body: body}
	}
	for _, tc := range []struct {
		name    string
		author  string
		reviews []state.Report
		others  []state.Report
		why     string
	}{
		{name: "findings", reviews: done(findings)},
		{name: "the newest verdict counts", reviews: []state.Report{review(2, state.ReportDone, clean), review(3, state.ReportDone, findings), review(5, state.ReportProgress, "reading")}},
		{name: "findings written after the report", reviews: []state.Report{review(3, state.ReportDone, findings), review(12, state.ReportDone, findings)}, why: "r12 is newer than r9"},
		{name: "a closed second reviewer", reviews: done(findings), others: []state.Report{other(5, clean)}},
		{name: "clean", reviews: done(clean), why: "r3 says clean, not findings"},
		{name: "not done", reviews: []state.Report{review(3, state.ReportStuck, findings)}, why: "r3, is a stuck report, not done"},
		{name: "two lines", reviews: done(findings + "\n" + findings), why: "r3 has more than one `Review:` line"},
		{name: "a quoted line", reviews: done("```\n" + findings + "\n```"), why: "t2 has no `Review:` report"},
		{name: "another task delivered it", author: "fixed", reviews: done(findings), others: []state.Report{other(5, "Delivered: "+url)}, why: "t2 has no `Review:` report on a pull request that t1 delivered"},
		{name: "two authors", reviews: done(findings), others: []state.Report{other(5, "Delivered: "+url)}, why: "t1 and t5 both delivered " + url},
		{name: "a second open reviewer", reviews: done(findings), others: []state.Report{other(6, clean)}, why: "t6 also reviewed " + url},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := author
			if tc.author != "" {
				a.Body = tc.author
			}
			got, pr, why, err := Fix(a, 2, tc.reviews,
				func(string) ([]state.Report, error) { return append(tc.others, tc.reviews...), nil },
				func(task int64) (bool, error) { return task != 5, nil })
			switch {
			case err != nil:
				t.Fatal(err)
			case tc.why == "" && (why != "" || got.ID != 3 || pr.URL != url):
				t.Fatalf("Fix = r%d %q %q, want r3 on %s", got.ID, pr.URL, why, url)
			case !strings.Contains(why, tc.why):
				t.Fatalf("why = %q, want %q", why, tc.why)
			}
		})
	}
}

func TestFindings(t *testing.T) {
	const url = "https://github.com/o/r/pull/7"
	head := strings.Repeat("a", 40)
	findings, clean := "Review: findings "+url+" "+head, "Review: clean "+url+" "+head
	at := func(id, task int64, body string) state.Report {
		return state.Report{ID: id, AttemptID: task, TaskID: task, Status: state.ReportDone, Body: body}
	}
	written := at(1, 1, "Delivered: "+url)
	for _, tc := range []struct {
		name   string
		report state.Report
		others []state.Report
		round  int
		why    string
	}{
		{name: "one author", report: at(9, 2, findings), others: []state.Report{written}, round: 1},
		{name: "not yet stored", report: at(0, 2, findings), others: []state.Report{written, at(3, 2, findings)}, round: 2},
		{name: "a later round of another reviewer does not count", report: at(9, 2, findings), others: []state.Report{written, at(3, 2, clean), at(12, 5, findings)}, round: 1},
		{name: "a report that is not done does not count", report: at(9, 2, findings), others: []state.Report{written, {ID: 3, AttemptID: 2, TaskID: 2, Status: state.ReportProgress, Body: findings}, {ID: 5, AttemptID: 2, TaskID: 2, Status: state.ReportStuck, Body: findings}}, round: 1},
		{name: "third round", report: at(9, 2, findings), others: []state.Report{written, at(3, 2, findings), at(5, 5, findings)}, round: 3, why: "round 3, not sent"},
		{name: "a newer verdict", report: at(9, 2, findings), others: []state.Report{written, at(12, 2, clean)}, why: "r12 is newer than r9"},
		{name: "clean", report: at(9, 2, clean), others: []state.Report{written}, why: "a `clean` verdict goes to the supervisor"},
		{name: "two lines", report: at(9, 2, findings+"\n"+findings), others: []state.Report{written}, why: "exactly one `Review:` line"},
		{name: "from a reader", report: state.Report{ID: 9, AttemptID: 2, TaskID: 2, Status: state.ReportDone, Body: findings, Reader: true}, others: []state.Report{written}, why: "a reader's report"},
		{name: "no Delivered line", report: at(9, 2, findings), others: []state.Report{at(1, 1, url)}, round: 1, why: "t1 has not delivered " + url},
		{name: "two authors", report: at(9, 2, findings), others: []state.Report{written, at(4, 5, "Delivered: "+url)}, round: 1, why: "t1 and t5 both delivered " + url},
		{name: "a second open reviewer", report: at(9, 2, findings), others: []state.Report{written, at(4, 6, clean)}, round: 1, why: "t6 also reviewed " + url},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr, round, why, err := Findings(tc.report, 1,
				func(string) ([]state.Report, error) { return tc.others, nil },
				func(task int64) (bool, error) { return task != 5, nil })
			switch {
			case err != nil:
				t.Fatal(err)
			case tc.why == "" && (why != "" || pr.URL != url):
				t.Fatalf("Findings = %q %q, want no reason on %s", pr.URL, why, url)
			case round != tc.round || !strings.Contains(why, tc.why):
				t.Fatalf("Findings = round %d, %q, want round %d, %q", round, why, tc.round, tc.why)
			}
		})
	}
}
