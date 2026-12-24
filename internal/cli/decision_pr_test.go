package cli_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fakebin"
)

const (
	headA = "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d"
	headB = "5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f80"
	ghPR  = "https://github.com/acme/app/pull/7"
)

const fakeGH = `#!/bin/sh
d=$(dirname "$0")
[ -e "$d/down" ] && { echo "error connecting to api.github.com" >&2; exit 1; }
case "$1 $2" in
"pr view") printf '{"headRefOid":"%s","state":"%s"}' "$(cat "$d/head")" "$(cat "$d/state")" ;;
"pr checks")
  case " $* " in
  *" --required "*) [ -e "$d/norequired" ] && { echo "no required checks reported on the 'main' branch" >&2; exit 1; } ;;
  esac
  cat "$d/checks" ;;
esac
`

type forgeFake struct {
	t   *testing.T
	dir string
}

func newForgeFake(t *testing.T, h *harness, tool, script string) forgeFake {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake provider CLI is a shell script")
	}
	dir := t.TempDir()
	if err := fakebin.WriteExecutable(filepath.Join(dir, tool), []byte(script)); err != nil {
		t.Fatal(err)
	}
	h.vars["PATH"] = dir
	f := forgeFake{t: t, dir: dir}
	f.set("head", headA)
	f.set("state", "OPEN")
	f.set("checks", `[{"bucket":"pass"},{"bucket":"skipping"}]`)
	return f
}

func (f forgeFake) set(name, content string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f forgeFake) flag(name string, on bool) {
	f.t.Helper()
	p := filepath.Join(f.dir, name)
	if !on {
		_ = os.Remove(p)
		return
	}
	f.set(name, "")
}

const mergeQuestion = "Merge #7?\n\n1. Merge — land it (recommended)\n2. Hold — keep it open"

func TestMergeApprovalHoldsForOneCommitOnly(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Ship login")
	f := newForgeFake(t, h, "gh", fakeGH)
	hold := func(ref, want string) {
		t.Helper()
		out, errOut, code := h.run("decision", "check", ref)
		if code != 2 || !strings.Contains(errOut, want) || out != "" {
			t.Fatalf("check %s code=%d stdout=%q stderr=%q, want exit 2 with %q", ref, code, out, errOut, want)
		}
	}

	ask := h.ok("decision", "ask", "--pr", ghPR, "--approve-option", "1", "t1", mergeQuestion)
	if !strings.Contains(ask, "decision: d1") {
		t.Fatalf("ask = %q", ask)
	}
	show := h.ok("decision", "show", "d1")
	for _, want := range []string{"pr: \"" + ghPR + "\"", "commit: 1a2b3c4", "checks: green", "approve: 1"} {
		if !strings.Contains(show, want) {
			t.Fatalf("show missing %q in %q", want, show)
		}
	}
	hold("d1", "still open")
	h.ok("decision", "answer", "d1", "1. Merge")
	out := h.ok("decision", "check", "d1")
	for _, want := range []string{"approved: 1a2b3c4", "merge: \"gh pr merge " + ghPR + " --match-head-commit " + headA + "\""} {
		if !strings.Contains(out, want) {
			t.Fatalf("check missing %q in %q", want, out)
		}
	}

	f.set("head", headB)
	hold("d1", "approved 1a2b3c4, head is now 5d6e7f8")
	h.ok("decision", "ask", "--pr", ghPR, "--approve-option", "1", "t1", mergeQuestion)
	h.ok("decision", "answer", "d2", "1. Merge")
	if out := h.ok("decision", "check", "d2"); !strings.Contains(out, "--match-head-commit "+headB) {
		t.Fatalf("check d2 = %q", out)
	}

	f.set("checks", `[{"bucket":"pass"},{"bucket":"fail"}]`)
	hold("d2", "checks are red")
	f.set("checks", `[{"bucket":"pass"},{"bucket":"pending"}]`)
	hold("d2", "checks are running")
	f.set("checks", `[]`)
	f.flag("norequired", true)
	hold("d2", "checks are not reported")
	f.set("checks", `[{"bucket":"pass"}]`)
	f.flag("norequired", false)
	f.flag("down", true)
	hold("d2", "cannot read "+ghPR)
	f.flag("down", false)
	f.set("state", "MERGED")
	hold("d2", "no longer open")
	f.set("state", "OPEN")

	h.ok("decision", "ask", "t1", "Plain question?")
	h.ok("decision", "answer", "d3", "yes")
	hold("d3", "has no pull request")
	h.ok("decision", "ask", "--pr", ghPR, "--approve-option", "1", "t1", mergeQuestion)
	h.ok("decision", "answer", "d4", "2. Hold")
	hold("d4", "chose option 2, the approving option is 1")
	h.ok("decision", "ask", "--pr", ghPR, "--approve-option", "1", "t1", mergeQuestion)
	h.ok("decision", "answer", "d5", "ship it")
	hold("d5", "does not choose option 1")
	h.ok("decision", "ask", "--pr", ghPR, "--approve-option", "1", "t1", mergeQuestion)
	h.ok("decision", "answer", "d6", "1. not yet")
	hold("d6", `only "1. Merge" approves; ask the question again`)
	h.ok("decision", "ask", "--pr", ghPR, "--approve-option", "1", "t1", mergeQuestion)
	h.ok("decision", "withdraw", "d7")
	hold("d7", "was withdrawn")
	h.ok("decision", "ask", "--pr", ghPR, "--approve-option", "1", "t1", mergeQuestion)
	h.ok("decision", "answer", "d8", "1. Merge\n\nnot yet")
	hold("d8", `text below option 1, and a note there approves no merge: only "1. Merge" with nothing typed below it approves`)
}

func TestOnlyAnOptionNumberAloneIsSpelledOut(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Ship login")
	newForgeFake(t, h, "gh", fakeGH)
	for i, c := range []struct {
		question, answer string
		approves         bool
	}{
		{mergeQuestion, "1", true},
		{mergeQuestion, " 1) ", true},
		{mergeQuestion, "2", false},
		{mergeQuestion, "yes", false},
		{mergeQuestion, "9", false},
		{mergeQuestion, "1 after CI", false},
		{mergeQuestion, "1, 2", false},
		{mergeQuestion, "1. not yet", false},
		{mergeQuestion, "1) not yet", false},
		{mergeQuestion, "1.\nnot yet", false},
		{mergeQuestion, "1. Merge\n\nnot yet", false},
	} {
		ref := fmt.Sprintf("d%d", i+1)
		h.ok("decision", "ask", "--pr", ghPR, "--approve-option", "1", "t1", c.question)
		out := h.ok("decision", "answer", ref, c.answer)
		if warned := strings.Contains(out, "approves no merge"); warned == c.approves {
			t.Fatalf("answer %q = %q, approves %v", c.answer, out, c.approves)
		}
		show := h.ok("decision", "show", ref)
		if spelled := strings.Contains(show, "answer: 1. Merge\n"); spelled != c.approves {
			t.Fatalf("answer %q is stored as %q", c.answer, show)
		}
		if _, errOut, code := h.run("decision", "check", ref); (code == 0) != c.approves {
			t.Fatalf("answer %q: check code=%d stderr=%q", c.answer, code, errOut)
		}
	}
}

func TestOverrideCountsForTheCommitItWasAskedAbout(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Ship login")
	f := newForgeFake(t, h, "gh", fakeGH)

	if _, errOut, code := h.run("decision", "ask", "--override", "--pr", ghPR, "--approve-option", "1", "t1", mergeQuestion); code != 2 || !strings.Contains(errOut, "no hold to override") {
		t.Fatalf("override on green code=%d stderr=%q", code, errOut)
	}
	f.set("checks", `[{"bucket":"fail"}]`)
	h.ok("decision", "ask", "--override", "--pr", ghPR, "--approve-option", "1", "t1", mergeQuestion)
	if show := h.ok("decision", "show", "d1"); !strings.Contains(show, "override: yes") || !strings.Contains(show, "checks: red") {
		t.Fatalf("show = %q", show)
	}
	h.ok("decision", "answer", "d1", "1. Merge")
	if out := h.ok("decision", "check", "d1"); !strings.Contains(out, "override: yes") || !strings.Contains(out, "checks: red") {
		t.Fatalf("check = %q", out)
	}
	f.set("head", headB)
	if _, errOut, code := h.run("decision", "check", "d1"); code != 2 || !strings.Contains(errOut, "head is now 5d6e7f8") {
		t.Fatalf("override after a push code=%d stderr=%q", code, errOut)
	}
}

func TestDecisionAskRefusesAHeadThatNothingChecks(t *testing.T) {
	t.Parallel()
	p := newPRFixture(t)
	p.set("checks", "[]")
	ask := []string{"--pr", ghPR, "--approve-option", "1", "t1", mergeQuestion}

	p.h.ok(append([]string{"decision", "ask"}, ask...)...)
	p.h.ok("decision", "answer", "d1", "1. Merge")
	if _, errOut, code := p.h.run("decision", "check", "d1"); code != 2 || !strings.Contains(errOut, "checks are not reported") || strings.Contains(errOut, "override") {
		t.Fatalf("listed but not started code=%d stderr=%q", code, errOut)
	}

	refused := func(cause string) {
		t.Helper()
		_, errOut, code := p.h.run(append([]string{"decision", "ask"}, ask...)...)
		if code != 2 || !strings.Contains(errOut, "no check is reported for 1a2b3c4") || !strings.Contains(errOut, cause) || !strings.Contains(errOut, "`--override`") {
			t.Fatalf("no checks code=%d stderr=%q, want %q", code, errOut, cause)
		}
	}
	writeFiles(t, p.h.home, map[string]string{"gates/app.txt": "check [CI] Gate\nchek x\n"})
	refused("line 2: unknown rule chek")
	if err := os.Remove(filepath.Join(p.h.home, "gates", "app.txt")); err != nil {
		t.Fatal(err)
	}
	refused("no gate list at")
	if list := p.h.ok("decision", "list", "--all"); strings.Contains(list, "d2") {
		t.Fatalf("a refused ask stored a decision: %q", list)
	}
	p.h.ok(append([]string{"decision", "ask", "--override"}, ask...)...)
	p.h.ok("decision", "answer", "d2", "1. Merge")
	if out := p.h.ok("decision", "check", "d2"); !strings.Contains(out, "override: yes") {
		t.Fatalf("check = %q", out)
	}
}

func TestDecisionAskRefusesAMisplacedApproval(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Ship login")
	f := newForgeFake(t, h, "gh", fakeGH)
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no option":      {[]string{"--pr", ghPR}, "go together"},
		"no pr":          {[]string{"--approve-option", "1"}, "go together"},
		"unknown option": {[]string{"--pr", ghPR, "--approve-option", "3"}, "no option 3"},
		"number twice":   {[]string{"--pr", ghPR, "--approve-option", "2"}, "more than one line of the question is numbered 2"},
		"bad address":    {[]string{"--pr", "https://github.com/acme/app/issues/7", "--approve-option", "1"}, "pull request URL must be"},
		"labelled Other": {[]string{"--pr", ghPR, "--approve-option", "4"}, "option 4 starts with `Other`"},
	} {
		_, errOut, code := h.run(append(append([]string{"decision", "ask"}, tc.args...), "t1", mergeQuestion+"\n\n2. CI is green\n4. Other way: merge it by hand")...)
		if code != 2 || !strings.Contains(errOut, tc.want) {
			t.Fatalf("%s: code=%d stderr=%q, want exit 2 with %q", name, code, errOut, tc.want)
		}
	}
	f.flag("down", true)
	if _, errOut, code := h.run("decision", "ask", "--pr", ghPR, "--approve-option", "1", "t1", mergeQuestion); code != 2 || !strings.Contains(errOut, "cannot read the pull request") {
		t.Fatalf("unreachable code=%d stderr=%q", code, errOut)
	}
	if list := h.ok("decision", "list", "--all"); strings.Contains(list, "d1") {
		t.Fatalf("a refused ask stored a decision: %q", list)
	}
}

const fakeGLab = `#!/bin/sh
d=$(dirname "$0")
[ "$1" = api ] && [ "$2" = --hostname ] && [ "$3" = git.example.com ] && [ "$4" = projects/team%2Fsub%2Fapp/merge_requests/9 ] || { echo "unexpected: $*" >&2; exit 1; }
cat "$d/mr"
`

func TestMergeApprovalOnGitLab(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Ship login")
	f := newForgeFake(t, h, "glab", fakeGLab)
	mr := func(sha, status string) {
		f.set("mr", `{"sha":"`+sha+`","state":"opened","head_pipeline":{"sha":"`+sha+`","status":"`+status+`"}}`)
	}
	url := "https://git.example.com/team/sub/app/-/merge_requests/9"
	mr(headA, "success")
	h.ok("decision", "ask", "--pr", url, "--approve-option", "1", "t1", mergeQuestion)
	h.ok("decision", "answer", "d1", "1. Merge")
	want := "merge: glab mr merge 9 --repo git.example.com/team/sub/app --sha " + headA
	if out := h.ok("decision", "check", "d1"); !strings.Contains(out, want) {
		t.Fatalf("check = %q, want %q", out, want)
	}
	mr(headA, "running")
	if _, errOut, code := h.run("decision", "check", "d1"); code != 2 || !strings.Contains(errOut, "checks are running") {
		t.Fatalf("running code=%d stderr=%q", code, errOut)
	}
	f.set("mr", `{"sha":"`+headA+`","state":"opened","head_pipeline":{"sha":"`+headB+`","status":"success"}}`)
	if _, errOut, code := h.run("decision", "check", "d1"); code != 2 || !strings.Contains(errOut, "checks are running") {
		t.Fatalf("stale pipeline code=%d stderr=%q", code, errOut)
	}
	mr(headB, "success")
	if _, errOut, code := h.run("decision", "check", "d1"); code != 2 || !strings.Contains(errOut, "head is now 5d6e7f8") {
		t.Fatalf("moved code=%d stderr=%q", code, errOut)
	}
}
