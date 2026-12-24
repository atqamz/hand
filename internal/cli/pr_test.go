package cli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

const fakePRGH = `#!/bin/sh
d=$(dirname "$0")
[ -e "$d/down" ] && { echo "error connecting to api.github.com" >&2; exit 1; }
case "$1 $2" in
"pr view") printf '{"headRefOid":"%s","state":"OPEN"}' "$(cat "$d/head")"; exit 0 ;;
"pr checks") cat "$d/checks"; exit 0 ;;
esac
[ "$1" = api ] || exit 9
case "$4" in
*/pulls/7/files*) cat "$d/files" ;;
*/issues/7/events*) cat "$d/events" ;;
*/check-suites*) cat "$d/suites" ;;
*/check-runs*'&page=2') cat "$d/runs2" ;;
*/check-runs*) cat "$d/runs" ;;
*/actions/runs'?head_sha='*) cat "$d/workflows" ;;
*/status*) cat "$d/statuses" ;;
user) printf '{"login":"atqa"}' ;;
*/pulls/7)
  if [ -e "$d/pull2" ] && [ -e "$d/seen" ]; then cat "$d/pull2"; else cat "$d/pull"; : > "$d/seen"; fi ;;
*) exit 9 ;;
esac
`

type checkRun struct {
	Suite      map[string]int    `json:"check_suite"`
	Name       string            `json:"name"`
	App        map[string]string `json:"app"`
	Status     string            `json:"status"`
	Conclusion string            `json:"conclusion"`
	Started    string            `json:"started_at,omitempty"`
}

func ranAs(name, app, status, conclusion string) checkRun {
	return checkRun{Name: name, App: map[string]string{"slug": app}, Status: status, Conclusion: conclusion}
}

func ran(name, conclusion string) checkRun {
	return ranAs(name, "github-actions", "completed", conclusion)
}

type prFixture struct {
	forgeFake
	h              *harness
	st             *state.Store
	author, review state.Attempt
}

func (p prFixture) json(name string, v any) {
	p.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		p.t.Fatal(err)
	}
	p.set(name, string(b))
}

func (p prFixture) pullAs(file, head, author, prState string, draft bool, changed int) {
	p.t.Helper()
	branch := p.author.Branch
	if author == bot {
		branch = "dependabot/go_modules/x"
	}
	p.json(file, map[string]any{"state": prState, "draft": draft, "changed_files": changed, "user": map[string]string{"login": author}, "head": map[string]string{"sha": head, "ref": branch}, "base": baseRef("main")})
}

func baseRef(ref string) map[string]any {
	return map[string]any{"ref": ref, "repo": map[string]string{"default_branch": "main"}}
}

func (p prFixture) pullFrom(file, branch, base string) {
	p.t.Helper()
	p.json(file, map[string]any{"state": "open", "changed_files": 1, "user": map[string]string{"login": "atqa"}, "head": map[string]string{"sha": headA, "ref": branch}, "base": baseRef(base)})
}

func (p prFixture) baseChanged(event, at string) {
	p.t.Helper()
	p.json("events", []map[string]string{{"event": "labeled", "created_at": "2099-01-01T00:00:00Z"}, {"event": event, "created_at": at}})
}

func (p prFixture) stored(a state.Attempt, body string) {
	p.t.Helper()
	if _, err := p.st.AddReport(context.Background(), a.ID, state.ReportDone, body); err != nil {
		p.t.Fatal(err)
	}
}

func (p prFixture) third() state.Attempt {
	p.t.Helper()
	p.h.ok("task", "add", "app", "Sum it up")
	p.h.ok("task", "start", "t3")
	return p.attempt(3, 0)
}

func (p prFixture) pull(head, author string) {
	p.t.Helper()
	p.pullAs("pull", head, author, "open", false, 1)
	p.set("head", head)
}

func (p prFixture) files(author string, names ...string) {
	p.t.Helper()
	rows := make([]map[string]string, len(names))
	for i, n := range names {
		old, now, renamed := strings.Cut(n, ">")
		rows[i] = map[string]string{"filename": old}
		if renamed {
			rows[i] = map[string]string{"filename": now, "previous_filename": old}
		}
	}
	p.json("files", rows)
	p.pullAs("pull", headA, author, "open", false, len(names))
}

func (p prFixture) runs(extra ...checkRun) {
	p.t.Helper()
	all := append([]checkRun{ran("Lint", "skipped"), ranAs("CodeRabbit", "coderabbitai", "completed", "neutral")}, extra...)
	p.json("runs", map[string]any{"total_count": len(all), "check_runs": all})
}

func (p prFixture) suite(status, conclusion string) {
	p.t.Helper()
	p.json("suites", map[string]any{"total_count": 2, "check_suites": []map[string]any{
		{"app": map[string]string{"slug": "github-actions"}, "status": status, "conclusion": conclusion},
		{"app": map[string]string{"slug": "claude"}, "status": "queued", "conclusion": nil},
	}})
}

func inSuite(suite int, runs ...checkRun) []checkRun {
	for i := range runs {
		runs[i].Suite = map[string]int{"id": suite}
	}
	return runs
}

func began(at string, runs ...checkRun) []checkRun {
	for i := range runs {
		runs[i].Started = at
	}
	return runs
}

func workflowRun(id int, event, started string) map[string]any {
	return map[string]any{"id": id, "workflow_id": 5, "check_suite_id": id, "event": event, "head_branch": "topic", "run_started_at": started}
}

func (p prFixture) workflows(runs ...map[string]any) {
	p.t.Helper()
	suites := make([]map[string]any, len(runs))
	for i, r := range runs {
		status, conclusion := "completed", "success"
		if s, ok := r["status"].(string); ok {
			status, conclusion = s, ""
		}
		if c, ok := r["conclusion"].(string); ok {
			conclusion = c
		}
		suites[i] = map[string]any{"id": r["check_suite_id"], "app": map[string]string{"slug": "github-actions"}, "status": status, "conclusion": conclusion}
	}
	p.json("suites", map[string]any{"total_count": len(suites), "check_suites": suites})
	p.json("workflows", map[string]any{"total_count": len(runs), "workflow_runs": runs})
}

func (p prFixture) attempt(task int64, continues int64) state.Attempt {
	p.t.Helper()
	return p.running(context.Background(), state.AttemptSpec{TaskID: task, Continues: continues})
}

func (p prFixture) reader(body string) {
	p.t.Helper()
	p.h.ok("task", "add", "app", "Read it")
	p.h.ok("task", "start", "t3")
	p.stored(p.running(context.Background(), state.AttemptSpec{TaskID: 3, Reader: true}), body)
}

func (p prFixture) running(ctx context.Context, spec state.AttemptSpec) state.Attempt {
	p.t.Helper()
	spec.Harness, spec.Model, spec.Effort, spec.Argv = "claude", "sonnet", "low", []string{"/bin/claude", "x"}
	a, err := p.st.AddAttempt(ctx, spec, "/w")
	if err != nil {
		p.t.Fatal(err)
	}
	if _, err := p.st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
		p.t.Fatal(err)
	}
	return a
}

func (p prFixture) report(a state.Attempt, status, body string) {
	p.t.Helper()
	p.h.ok("report", "add", "--attempt", state.AttemptRef(a.ID), "--status", status, "--text", body)
}

func (p prFixture) continuation() state.Attempt {
	p.t.Helper()
	ctx := context.Background()
	if _, err := p.st.EndAttempt(ctx, p.author.ID, state.AttemptExited, "terminal exited"); err != nil {
		p.t.Fatal(err)
	}
	if _, err := p.st.CleanAttempt(ctx, p.author.ID); err != nil {
		p.t.Fatal(err)
	}
	return p.attempt(p.author.TaskID, p.author.ID)
}

func (p prFixture) decide(answer string) {
	p.t.Helper()
	out := p.h.ok("decision", "ask", "--pr", ghPR, "--approve-option", "1", "t1", mergeQuestion)
	id := strings.Fields(out[strings.Index(out, "decision: ")+len("decision: "):])[0]
	p.h.ok("decision", "answer", id, answer)
}

func newPRFixture(t *testing.T) prFixture {
	t.Helper()
	h := newHarness(t)
	h.ok("init")
	repo := gitRepo(t)
	if out, err := exec.Command("git", "-C", repo, "remote", "set-url", "origin", "git@github.com:Acme/app.git").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	h.ok("project", "add", "app", repo)
	for _, title := range []string{"Write it", "Review it"} {
		h.ok("task", "add", "app", title)
	}
	h.ok("task", "start", "t1")
	h.ok("task", "start", "t2")
	p := prFixture{forgeFake: newForgeFake(t, h, "gh", fakePRGH), h: h, st: openStore(t, h)}
	p.author = p.attempt(1, 0)
	p.review = p.attempt(2, 0)
	p.pull(headA, "atqa")
	p.files("atqa", "main.go")
	p.set("events", "[]")
	p.set("workflows", `{"total_count":0,"workflow_runs":[]}`)
	p.suite("completed", "success")
	p.runs(ran("[CI] Gate", "success"), ran("[Android] Gate", "success"))
	p.json("statuses", map[string]any{"total_count": 0, "statuses": []any{}})
	writeFiles(t, p.h.home, map[string]string{"gates/app.txt": "# rules\ncheck      [CI] Gate\ncheck      [Android] Gate\nno-review  dependabot[bot]  go.mod go.sum */Cargo.toml */Cargo.lock\n"})
	return p
}

const (
	cleanA    = "Looks right.\nReview: clean " + ghPR + " " + headA
	findingsA = "Review: findings " + ghPR + " " + headA
	bot       = "dependabot[bot]"
)

func reviewedClean(p prFixture) { p.report(p.review, "done", cleanA) }

func TestPRCheckGivesAMergeLineOnlyForAGreenReviewedHead(t *testing.T) {
	t.Parallel()
	with := func(change func(prFixture)) func(prFixture) {
		return func(p prFixture) { reviewedClean(p); change(p) }
	}
	gates := func(c ...checkRun) func(prFixture) {
		return with(func(p prFixture) { p.runs(c...) })
	}
	android := ran("[Android] Gate", "success")
	const early, late, latest = "2026-12-01T00:00:00Z", "2026-12-01T01:00:00Z", "2026-12-01T02:00:00Z"
	green := func(suite int) []checkRun {
		return inSuite(suite, began(late, ran("[CI] Gate", "success"), ran("[Android] Gate", "success"))...)
	}
	red := func(suite int) []checkRun {
		return inSuite(suite, began(early, ran("[CI] Gate", "failure"), ran("[Android] Gate", "success"), ran("Test ${{ matrix.name }}", "cancelled"))...)
	}
	running := func(run map[string]any) map[string]any {
		run["status"] = "in_progress"
		return run
	}
	ended := func(run map[string]any, conclusion string) map[string]any {
		run["conclusion"] = conclusion
		return run
	}
	twoRuns := func(first, second map[string]any, jobs ...[]checkRun) func(prFixture) {
		return with(func(p prFixture) {
			p.runs(slices.Concat(jobs...)...)
			p.workflows(first, second)
		})
	}
	apart := func(key string, value any) func(prFixture) {
		older := ended(workflowRun(1, "pull_request", early), "failure")
		older[key] = value
		return twoRuns(older, workflowRun(2, "pull_request", late), green(2), inSuite(1, began(early, ran("Unit", "failure"))...), inSuite(2, began(late, ran("Unit", "success"))...))
	}
	cases := []struct {
		name  string
		setup func(prFixture)
		rule  string
		want  string
		none  bool
	}{
		{name: "green and reviewed by another attempt", setup: reviewedClean, want: "by a2 of t2"},
		{name: "pushed after the review", setup: with(func(p prFixture) { p.pull(headB, "atqa") }), rule: "review", want: "reviewed 1a2b3c4, head is now 5d6e7f8"},
		{name: "head moves while it is read", setup: with(func(p prFixture) { p.pullAs("pull2", headB, "atqa", "open", false, 1) }), rule: "read", want: "changed while it was read"},
		{name: "review by the author", setup: func(p prFixture) { p.report(p.author, "done", cleanA) }, rule: "review", want: "authored the change"},
		{name: "review by a continuation of the author", setup: func(p prFixture) { p.report(p.continuation(), "done", cleanA) }, rule: "review", want: "authored the change"},
		{name: "review by an attempt that delivered it", setup: func(p prFixture) { p.report(p.review, "done", cleanA+"\n- Delivered: "+ghPR+" (report)") }, rule: "review", want: "authored the change"},
		{name: "no author known", setup: with(func(p prFixture) { p.pullFrom("pull", "other", "main") }), rule: "review", want: "`hand decision ask --pr " + ghPR},
		{name: "no author known, approved", setup: with(func(p prFixture) { p.pullFrom("pull", "other", "main"); p.decide("1. Merge") }), want: "no task known, and an answered decision approves this commit"},
		{name: "no author known, held", setup: with(func(p prFixture) { p.pullFrom("pull", "other", "main"); p.decide("2. Hold") }), rule: "review", want: "no attempt is known as the author"},
		{name: "no author known, approved, no review", setup: func(p prFixture) { p.pullFrom("pull", "other", "main"); p.decide("1. Merge") }, rule: "review", want: "no report has a `Review:` line"},
		{name: "author known by its report only", setup: func(p prFixture) {
			p.report(p.author, "done", "Delivered: "+ghPR+".")
			reviewedClean(p)
			p.pullFrom("pull", "other", "main")
		}},
		{name: "no review", setup: func(prFixture) {}, rule: "review", want: "no report has a `Review:` line"},
		{name: "clean line of a reader", setup: func(p prFixture) { p.reader(cleanA + "\n> " + cleanA) }, rule: "review", want: "no report has a `Review:` line"},
		{name: "findings of a reader hold nothing", setup: with(func(p prFixture) { reviewedClean(p); p.reader(findingsA + "\n> " + findingsA) }), want: "by a2 of t2"},
		{name: "delivery of a reader names no author", setup: with(func(p prFixture) {
			p.pullFrom("pull", "other", "main")
			reviewedClean(p)
			p.reader("> Delivered: " + ghPR)
		}), rule: "review", want: "no attempt is known as the author"},
		{name: "newer findings", setup: with(func(p prFixture) { p.report(p.review, "done", findingsA) }), rule: "review", want: "does not say clean"},
		{name: "clean line in a progress report", setup: func(p prFixture) { p.report(p.review, "progress", cleanA) }, rule: "review", want: "counts from a done report"},
		{name: "incomplete line stored before the rule", setup: with(func(p prFixture) {
			if _, err := p.st.AddReport(context.Background(), p.review.ID, state.ReportDone, "Review: clean, "+ghPR+" at 1a2b3c4"); err != nil {
				p.t.Fatal(err)
			}
		}), rule: "review", want: "does not say clean"},
		{name: "findings held over another task's clean", setup: func(p prFixture) {
			p.report(p.review, "done", findingsA)
			p.report(p.third(), "done", cleanA)
		}, rule: "review", want: "r1 of t2 says findings at this commit; only a later `Review: clean` from t2 at this commit or a new commit lifts it"},
		{name: "findings lifted by the same task", setup: func(p prFixture) {
			p.report(p.review, "done", findingsA)
			reviewedClean(p)
		}},
		{name: "quoted clean in a code block", setup: func(p prFixture) {
			p.stored(p.review, "The brief's template:\n```\nReview: clean "+ghPR+" "+headA+"\n```")
		}, rule: "review", want: "no report has a `Review:` line"},
		{name: "stored line that names no request", setup: with(func(p prFixture) { p.stored(p.review, "review: two findings, see above") }), rule: "review", want: "does not say clean"},
		{name: "stored line that names another request", setup: with(func(p prFixture) { p.stored(p.review, "Review: blocked "+ghPR+"1 "+headA) })},
		{name: "base is not the default branch", setup: with(func(p prFixture) { p.pullFrom("pull", p.author.Branch, "stack/one") }), rule: "open", want: `the base branch is "stack/one", not the default branch "main"`},
		{name: "base changes while it is read", setup: with(func(p prFixture) { p.pullFrom("pull2", p.author.Branch, "stack/one") }), rule: "read", want: "changed while it was read"},
		{name: "base changed after the review", setup: with(func(p prFixture) { p.baseChanged("base_ref_changed", "2099-01-01T00:00:00Z") }), rule: "review", want: "the base branch changed after r1"},
		{name: "base retargeted by GitHub after the review", setup: with(func(p prFixture) { p.baseChanged("automatic_base_change_succeeded", "2099-01-01T00:00:00Z") }), rule: "review", want: "the base branch changed after r1"},
		{name: "base changed before the review", setup: with(func(p prFixture) { p.baseChanged("base_ref_changed", "2000-01-01T00:00:00Z") })},
		{name: "base changed in the same second as the review", setup: with(func(p prFixture) {
			reports, err := p.st.PRReports(context.Background(), "7")
			if err != nil || len(reports) != 1 {
				p.t.Fatal(reports, err)
			}
			at, err := time.Parse(time.RFC3339Nano, reports[0].CreatedAt)
			if err != nil {
				p.t.Fatal(err)
			}
			p.baseChanged("base_ref_changed", at.Format(time.RFC3339))
		}), rule: "review", want: "the base branch changed after r1"},
		{name: "fewer rows than GitHub counts", setup: with(func(p prFixture) {
			p.json("runs", map[string]any{"total_count": 9, "check_runs": []checkRun{ran("[CI] Gate", "success"), android}})
		}), rule: "read", want: "read 2 of 9 rows"},
		{name: "a check name that forges a line", setup: gates(ran("[CI] Gate", "success"), android, ran("x\nready", "failure")), rule: "checks", want: `"x\nready" is failure`},
		{name: "named check red", setup: gates(ran("[CI] Gate", "failure"), android), rule: "checks", want: `"[CI] Gate" is failure`},
		{name: "named check running", setup: gates(ranAs("[CI] Gate", "github-actions", "in_progress", ""), android), rule: "checks", want: `"[CI] Gate" is still running`},
		{name: "named check skipped", setup: gates(ran("[CI] Gate", "skipped"), android), rule: "checks", want: `"[CI] Gate" is skipped`},
		{name: "named check absent", setup: gates(android), rule: "checks", want: `"[CI] Gate" is absent`},
		{name: "named check from another app", setup: gates(ranAs("[CI] Gate", "intruder", "completed", "success"), android), rule: "checks", want: `from the app "intruder"`},
		{name: "another check red", setup: gates(ran("[CI] Gate", "success"), android, ran("[Windows] Test", "cancelled")), rule: "checks", want: `"[Windows] Test" is cancelled`},
		{name: "cancelled run replaced by a newer green one", setup: twoRuns(ended(workflowRun(1, "pull_request", early), "cancelled"), workflowRun(2, "pull_request", late), red(1), green(2))},
		{name: "older run started again after a newer red one", setup: twoRuns(workflowRun(1, "pull_request", late), ended(workflowRun(2, "pull_request", early), "failure"), green(1), red(2))},
		{name: "two runs started in the same second", setup: twoRuns(workflowRun(2, "pull_request", early), ended(workflowRun(1, "pull_request", early), "cancelled"), green(2), red(1))},
		{name: "newest run red after a green one", setup: twoRuns(workflowRun(1, "pull_request", early), ended(workflowRun(2, "pull_request", late), "failure"), green(1), red(2)), rule: "checks", want: `"[CI] Gate" is failure`},
		{name: "newest run queued with no job yet", setup: twoRuns(workflowRun(1, "pull_request", early), map[string]any{"id": 2, "workflow_id": 5, "check_suite_id": 2, "event": "pull_request", "head_branch": "topic", "run_started_at": late, "status": "queued"}, green(1)), rule: "checks", want: `"[CI] Gate" is absent`},
		{name: "older red run of another event", setup: twoRuns(ended(workflowRun(1, "push", early), "failure"), workflowRun(2, "pull_request", late), red(1), green(2)), rule: "checks", want: `"[CI] Gate" is failure`},
		{name: "older red run of another workflow", setup: apart("workflow_id", 6), rule: "checks", want: `"Unit" is failure`},
		{name: "older red run of another branch", setup: apart("head_branch", "other"), rule: "checks", want: `"Unit" is failure`},
		{name: "one job name twice in the newest run", setup: twoRuns(ended(workflowRun(1, "pull_request", early), "cancelled"), workflowRun(2, "pull_request", late), green(2), inSuite(2, ran("[CI] Gate", "failure"))), rule: "checks", want: `"[CI] Gate" is failure`},
		{name: "older run started again in part under a newer red job", setup: twoRuns(workflowRun(1, "pull_request", latest), ended(workflowRun(2, "pull_request", late), "failure"),
			green(1), inSuite(1, began(early, ran("Unit", "success"))...), inSuite(2, began(late, ran("Unit", "failure"))...)), rule: "checks", want: `"Unit" is failure`},
		{name: "newer run without the red job of an older one", setup: twoRuns(ended(workflowRun(1, "workflow_dispatch", early), "failure"), workflowRun(2, "workflow_dispatch", late),
			green(2), inSuite(1, began(early, ran("Unit", "failure"))...), inSuite(2, began(late, ran("Unit", "skipped"))...)), rule: "checks", want: `"Unit" is failure`},
		{name: "older run started again while the newer one runs", setup: twoRuns(workflowRun(1, "pull_request", latest), running(workflowRun(2, "pull_request", late)),
			green(1), inSuite(2, began(late, ranAs("Unit", "github-actions", "in_progress", ""))...)), rule: "checks", want: `"Unit" is still running`},
		{name: "older run still going between two jobs", setup: twoRuns(running(workflowRun(1, "pull_request", early)), workflowRun(2, "pull_request", late), green(2)), rule: "checks", want: "workflow run is still running"},
		{name: "running job of an older run beside a later green one", setup: twoRuns(running(workflowRun(1, "pull_request", early)), workflowRun(2, "pull_request", late),
			green(2), inSuite(1, began(early, ranAs("[CI] Gate", "github-actions", "in_progress", ""))...)), rule: "checks", want: `"[CI] Gate" is still running`},
		{name: "newest run listed before its check suite", setup: with(func(p prFixture) {
			other := workflowRun(3, "pull_request", early)
			other["workflow_id"] = 6
			old := ended(workflowRun(1, "pull_request", early), "cancelled")
			p.runs(slices.Concat(green(3), inSuite(1, began(early, ran("Unit", "cancelled"))...))...)
			p.workflows(old, other)
			p.json("workflows", map[string]any{"total_count": 3, "workflow_runs": []map[string]any{old, other, workflowRun(2, "pull_request", late)}})
		}), rule: "checks", want: `"Unit" is cancelled`},
		{name: "workflow run with no start time", setup: with(func(p prFixture) {
			p.workflows(workflowRun(1, "pull_request", early), map[string]any{"id": 2, "workflow_id": 5, "check_suite_id": 2})
		}), rule: "read", want: "no workflow, check suite or start time"},
		{name: "workflow run still going", setup: with(func(p prFixture) { p.suite("in_progress", "") }), rule: "checks", want: "workflow run is still running"},
		{name: "workflow failed to start", setup: with(func(p prFixture) { p.suite("completed", "startup_failure") }), rule: "checks", want: "workflow run is startup_failure"},
		{name: "commit status pending", setup: with(func(p prFixture) {
			p.json("statuses", map[string]any{"total_count": 1, "statuses": []map[string]string{{"context": "deploy", "state": "pending"}}})
		}), rule: "checks", want: `commit status "deploy" is pending`},
		{name: "red check on the second page", setup: with(func(p prFixture) {
			page := []checkRun{ran("[CI] Gate", "success"), android}
			for len(page) < 100 {
				page = append(page, ran("Test", "success"))
			}
			p.json("runs", map[string]any{"total_count": 101, "check_runs": page})
			p.json("runs2", map[string]any{"total_count": 101, "check_runs": []checkRun{ran("Late", "failure")}})
		}), rule: "checks", want: `"Late" is failure`},
		{name: "no list file", setup: with(func(p prFixture) {
			if err := os.Remove(filepath.Join(p.h.home, "gates", "app.txt")); err != nil {
				p.t.Fatal(err)
			}
		}), rule: "list", want: filepath.Join("gates", "app.txt") + "; write it with a line such as `check [CI] Gate`", none: true},
		{name: "list without a check line", setup: with(func(p prFixture) {
			writeFiles(p.t, p.h.home, map[string]string{"gates/app.txt": "# rules\nno-review dependabot[bot] go.sum\n"})
		}), rule: "list", want: "has no `check` line; add one such as `check [CI] Gate`"},
		{name: "draft", setup: with(func(p prFixture) { p.pullAs("pull", headA, "atqa", "open", true, 1) }), rule: "open", want: "draft"},
		{name: "closed", setup: with(func(p prFixture) { p.pullAs("pull", headA, "atqa", "closed", false, 1) }), rule: "open", want: "not open"},
		{name: "GitHub unreachable", setup: with(func(p prFixture) { p.flag("down", true) }), rule: "read", want: "cannot read"},
		{name: "files missing from the answer", setup: with(func(p prFixture) { p.pullAs("pull", headA, "atqa", "open", false, 2) }), rule: "read", want: "1 of 2 changed files"},
		{name: "bad list", setup: with(func(p prFixture) { writeFiles(p.t, p.h.home, map[string]string{"gates/app.txt": "chek [CI] Gate\n"}) }), rule: "list", want: "line 1: unknown rule chek"},
		{name: "two projects for the repository", setup: with(func(p prFixture) {
			repo := gitRepo(p.t)
			if out, err := exec.Command("git", "-C", repo, "remote", "set-url", "origin", "https://github.com/acme/app").CombinedOutput(); err != nil {
				p.t.Fatalf("%v: %s", err, out)
			}
			p.h.ok("project", "add", "again", repo)
		}), rule: "list", want: "all have a git remote", none: true},
		{name: "dependabot version files", setup: func(p prFixture) { p.files(bot, "go.mod", "go.sum", "iroh/Cargo.lock") }},
		{name: "dependabot touches code", setup: func(p prFixture) { p.files(bot, "go.mod", "main.go") }, rule: "review", want: "no report"},
		{name: "dependabot renames code", setup: func(p prFixture) { p.files(bot, "main.go>go.sum") }, rule: "review", want: "no report"},
		{name: "dependabot with a worker's commits", setup: func(p prFixture) {
			p.report(p.author, "done", "Delivered: "+ghPR)
			p.files(bot, "go.mod")
		}, rule: "review", want: "no report"},
		{name: "dependabot with findings at this head", setup: func(p prFixture) {
			p.report(p.review, "done", findingsA)
			p.files(bot, "go.mod")
		}, rule: "review", want: "does not say clean"},
		{name: "dependabot with findings at this head beside an old clean line", setup: func(p prFixture) {
			p.report(p.review, "done", findingsA+"\nReview: clean "+ghPR+" "+headB)
			p.files(bot, "go.mod")
		}, rule: "review", want: "does not say clean"},
		{name: "dependabot with findings at this head under an old clean report", setup: func(p prFixture) {
			p.report(p.review, "done", findingsA)
			p.report(p.review, "done", "Review: clean "+ghPR+" "+headB)
			p.files(bot, "go.mod")
		}, rule: "review", want: "reviewed 5d6e7f8"},
		{name: "dependabot beside an inexact line that names neither it nor its head", setup: func(p prFixture) {
			p.stored(p.review, "Review: 5 threads, all answered")
			p.files(bot, "go.mod")
		}, want: "not needed: a no-review line covers"},
		{name: "dependabot with an inexact line for it under one for nothing", setup: func(p prFixture) {
			p.stored(p.review, "Review: blocked "+ghPR)
			p.stored(p.review, "Review: 5 threads, all answered")
			p.files(bot, "go.mod")
		}, rule: "review", want: "does not say clean"},
		{name: "dependabot with an exact review newer than an inexact line for it", setup: func(p prFixture) {
			p.stored(p.review, "Review: blocked "+ghPR)
			p.report(p.review, "done", cleanA)
			p.files(bot, "go.mod")
		}, want: "not needed: a no-review line covers"},
		{name: "dependabot with an inexact line that names its head", setup: func(p prFixture) {
			p.stored(p.review, "Review: blocked at "+headA[:7])
			p.files(bot, "go.mod")
		}, rule: "review", want: "does not say clean"},
		{name: "outside author without a decision", setup: with(func(p prFixture) { p.pull(headA, "mallory") }), rule: "approval", want: "no decision asks"},
		{name: "outside author approved", setup: with(func(p prFixture) { p.pull(headA, "mallory"); p.decide("1. Merge") })},
		{name: "outside author approved at another head", setup: with(func(p prFixture) {
			p.pull(headB, "mallory")
			p.decide("1. Merge")
			p.pull(headA, "mallory")
		}), rule: "approval", want: "approved 5d6e7f8, head is now 1a2b3c4"},
		{name: "outside author held by a newer decision", setup: with(func(p prFixture) {
			p.pull(headA, "mallory")
			p.decide("1. Merge")
			p.decide("2. Hold")
		}), rule: "approval", want: "chose option 2"},
	}
	for name, line := range map[string]string{
		"backticks": "`" + findingsA + "`",
		"number":    "1. " + findingsA,
		"heading":   "## " + findingsA,
		"bold word": strings.Replace(findingsA, "Review:", "**Review**:", 1),
		"lowercase": strings.ToLower(findingsA),
		"www host":  strings.Replace(findingsA, "github.com", "www.github.com", 1),
	} {
		cases = append(cases, struct {
			name  string
			setup func(prFixture)
			rule  string
			want  string
			none  bool
		}{name: "stored findings with " + name, setup: with(func(p prFixture) { p.stored(p.review, line) }), rule: "review", want: "does not say clean"})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := newPRFixture(t)
			c.setup(p)
			out, errOut, code := p.h.run("pr", "check", ghPR)
			events, err := p.st.RecentEventsOf(context.Background(), []string{"pr.checked"}, 10)
			if err != nil || len(events) != 1 {
				t.Fatalf("events = %v, %v; stderr %q", events, err, errOut)
			}
			if strings.HasSuffix(events[0].Detail, "list=none") != c.none {
				t.Fatalf("event = %q", events[0].Detail)
			}
			if c.rule == "" {
				if code != 0 || !strings.Contains(out, c.want) || !strings.Contains(out, `merge: "gh pr merge `+ghPR+" --match-head-commit "+headA+`"`) {
					t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
				}
				if d := events[0].Detail; !strings.HasPrefix(d, ghPR+" "+headA+" pass rule=none report=") {
					t.Fatalf("event = %q", d)
				}
				return
			}
			if code != 2 || !strings.Contains(errOut, "error: "+c.rule+": ") || !strings.Contains(errOut, c.want) || strings.Contains(out, "merge:") {
				t.Fatalf("code=%d stdout=%q stderr=%q, want rule %s with %q", code, out, errOut, c.rule, c.want)
			}
			if !strings.Contains(events[0].Detail, " fail rule="+c.rule+" ") {
				t.Fatalf("event = %q", events[0].Detail)
			}
		})
	}
}

func TestReportAddRefusesAnIncompleteReviewLine(t *testing.T) {
	t.Parallel()
	p := newPRFixture(t)
	for _, c := range []struct {
		body   string
		opened int
	}{
		{"Review: clean " + ghPR, 0},
		{"Review: clean " + ghPR + " 1a2b3c4", 0},
		{"Review: approved " + ghPR + " " + headA, 0},
		{"- Review: clean " + ghPR + " " + headA, 0},
		{"> Review: clean " + ghPR + " " + headA, 0},
		{"**Review:** clean " + ghPR + " " + headA, 0},
		{cleanA + " with notes", 0},
		{"`" + findingsA + "`", 0},
		{"1. " + findingsA, 0},
		{"## " + findingsA, 0},
		{"**Review**: findings " + ghPR + " " + headA, 0},
		{strings.ToLower(findingsA), 0},
		{"The brief's template:\n```\n" + cleanA + "\n```", 2},
		{"- ~~~text\n" + findingsA, 1},
		{"```\n- ```\n" + cleanA + "\n```", 1},
		{"```\n> ```\n" + cleanA + "\n```", 1},
		{"```\n    ```\n" + cleanA + "\n```", 1},
		{"- ```\ntext\n```\n" + cleanA, 1},
		{"```\n``` text\n" + cleanA + "\n```", 1},
		{"```\ngo test\n```\n\n~~~\n" + cleanA, 5},
		{"```\nReview: clean PR-URL COMMIT\n```", 0},
	} {
		_, errOut, code := p.h.run("report", "add", "--attempt", "a2", "--status", "done", "--text", c.body)
		if code != 2 || !strings.Contains(errOut, "must be exactly") || !strings.Contains(errOut, "nothing was stored") {
			t.Fatalf("%q: code=%d stderr=%q", c.body, code, errOut)
		}
		want := fmt.Sprintf("in the code block opened at line %d, which is not closed before it", c.opened)
		if c.opened != 0 && !strings.Contains(errOut, want) || c.opened == 0 && strings.Contains(errOut, "opened at line") {
			t.Fatalf("%q: stderr=%q", c.body, errOut)
		}
	}
	p.report(p.review, "done", "The review: two findings.\n"+findingsA+"\r\n"+cleanA)
	p.report(p.review, "done", "The three findings of review t2458 are fixed in "+ghPR)
	p.report(p.review, "done", "```\ngo test\n```\n"+cleanA)
	p.report(p.review, "done", "> ```\n> go test\n> ```\n1. ```\n   go vet\n   ```\n\t```\nls\n\t```\n```\ngo build\n  ```\n"+cleanA)
}
