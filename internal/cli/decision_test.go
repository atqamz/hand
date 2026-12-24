package cli_test

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecisionFlowThroughCLI(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Fix login")
	if out := h.ok("decision", "ask", "t1", "Keep the old cookie name?"); !strings.Contains(out, "decision: d1") {
		t.Fatalf("ask = %q", out)
	}
	list := h.ok("decision", "list")
	if !strings.Contains(list, "decisions[1]{id,task,question}:") || !strings.Contains(list, "d1,t1,Keep the old cookie name?") {
		t.Fatalf("list = %q", list)
	}
	if show := h.ok("task", "show", "t1"); !strings.Contains(show, "decisions[1]{id,status,question}:") {
		t.Fatalf("task show = %q", show)
	}
	if out := h.ok("decision", "answer", "d1", "yes"); !strings.Contains(out, "status: answered") {
		t.Fatalf("answer = %q", out)
	}
	_, errOut, code := h.run("decision", "answer", "d1", "no")
	if code != 3 || !strings.Contains(errOut, "decision d1 is answered") {
		t.Fatalf("repeat answer code=%d stderr=%q", code, errOut)
	}
}

func TestDecisionAskMultiAndAnswerText(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Fix login")
	out := h.ok("decision", "ask", "--multi", "t1", "Pick any?\n\n1. A\n2. B")
	if !strings.Contains(out, "multi: yes") {
		t.Fatalf("ask = %q", out)
	}
	if show := h.ok("decision", "show", "d1"); !strings.Contains(show, "multi: yes") {
		t.Fatalf("show = %q", show)
	}
	h.in = strings.NewReader("Pick from a file?\n\n1. A\n2. B\n")
	if out := h.ok("decision", "ask", "--multi", "--file", "-", "t1"); !strings.Contains(out, "decision: d2") || !strings.Contains(out, "multi: yes") {
		t.Fatalf("file ask = %q", out)
	}
	answer := "1. A; 2. B\n\nboth stay"
	if out := h.ok("decision", "answer", "d1", answer); !strings.Contains(out, "status: answered") || !strings.Contains(out, "multi: yes") {
		t.Fatalf("answer = %q", out)
	}
	show := h.ok("decision", "show", "d1")
	if !strings.Contains(show, `answer: "1. A; 2. B\n\nboth stay"`) {
		t.Fatalf("show = %q", show)
	}
}

func TestDecisionAskRefusesMultiWithMergeApproval(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Ship login")
	for _, args := range [][]string{
		{"--pr", "https://github.com/acme/app/pull/7"},
		{"--approve-option", "1"},
		{"--pr", "https://github.com/acme/app/pull/7", "--approve-option", "1", "--override"},
		{"--override"},
	} {
		cmd := append([]string{"decision", "ask", "--multi"}, args...)
		cmd = append(cmd, "t1", "Pick any?\n\n1. A\n2. B")
		if _, errOut, code := h.run(cmd...); code != 2 || !strings.Contains(errOut, "--multi cannot go with --pr, --approve-option or --override") {
			t.Fatalf("%v: code=%d stderr=%q", args, code, errOut)
		}
	}
	if list := h.ok("decision", "list", "--all"); strings.Contains(list, "d1") {
		t.Fatalf("a refused multi ask stored a decision: %q", list)
	}
}

func TestDecisionShowReadsTheAnswer(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Fix login")
	h.ok("decision", "ask", "t1", "Keep the old cookie name?")
	h.ok("decision", "answer", "--by", "atqa", "d1", "yes, until v2")
	out := h.ok("decision", "show", "d1")
	for _, want := range []string{"decision: d1", "task: t1", "status: answered", "question: Keep the old cookie name?", `answer: "yes, until v2"`, "answered_by: atqa"} {
		if !strings.Contains(out, want) {
			t.Fatalf("show missing %q in %q", want, out)
		}
	}
	if _, errOut, code := h.run("decision", "show", "d9"); code != 3 || !strings.Contains(errOut, "decision d9") {
		t.Fatalf("missing decision code=%d stderr=%q", code, errOut)
	}
}

func TestTaskShowListsEveryDecision(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Fix login")
	h.ok("decision", "ask", "t1", "Keep the old cookie name?")
	h.ok("decision", "ask", "t1", "Ship behind a flag?")
	h.ok("decision", "answer", "d1", "yes")
	show := h.ok("task", "show", "t1")
	for _, want := range []string{"decisions[2]{id,status,question}:", "d1,answered,Keep the old cookie name?", "d2,open,Ship behind a flag?", "hand decision show dN"} {
		if !strings.Contains(show, want) {
			t.Fatalf("task show missing %q in %q", want, show)
		}
	}
}

func TestDecisionListAllShowsAnsweredOnes(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Fix login")
	h.ok("decision", "ask", "t1", "Keep the old cookie name?")
	h.ok("decision", "ask", "t1", "Ship behind a flag?")
	h.ok("decision", "answer", "d1", "yes")
	open := h.ok("decision", "list")
	if !strings.Contains(open, "decisions[1]{id,task,question}:") || strings.Contains(open, "d1,") || !strings.Contains(open, "hand decision list --all") {
		t.Fatalf("list = %q", open)
	}
	all := h.ok("decision", "list", "--all")
	for _, want := range []string{"decisions[2]{id,task,status,question}:", "d1,t1,answered,Keep the old cookie name?", "d2,t1,open,Ship behind a flag?", "hand decision show dN"} {
		if !strings.Contains(all, want) {
			t.Fatalf("list --all missing %q in %q", want, all)
		}
	}
}

func TestACutListOfDecisionsOrReportsSaysSo(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Fix login")
	for _, q := range []string{"Keep the old cookie name?", "Ship behind a flag?"} {
		h.ok("decision", "ask", "t1", q)
		h.ok("report", "add", "--task", "t1", "--status", "progress", "--text", q)
	}
	for _, list := range [][]string{{"decision", "list"}, {"decision", "list", "--all"}, {"report", "list"}} {
		if out := h.ok(append(list, "--limit", "1")...); !strings.Contains(out, "More may exist: rerun with `--limit 2`") || strings.Count(out, "help[") != 1 {
			t.Fatalf("cut %v = %q", list, out)
		}
		if out := h.ok(append(list, "--limit", "3")...); strings.Contains(out, "More may exist") {
			t.Fatalf("whole %v = %q", list, out)
		}
	}
}

func TestClosingOrParkingATaskNamesTheWithdrawnQuestions(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	for i, verb := range []string{"done", "abandon", "park"} {
		task := fmt.Sprintf("t%d", i+1)
		h.ok("task", "add", "hand", "Fix login")
		h.ok("task", "start", task)
		for _, q := range []string{"Keep the old cookie name?", "Ship behind a flag?"} {
			h.ok("decision", "ask", task, q)
		}
		out := h.ok("task", verb, task)
		if want := fmt.Sprintf("withdrawn[2]:\n  - d%d\n  - d%d\n", 2*i+1, 2*i+2); !strings.Contains(out, want) {
			t.Fatalf("task %s = %q, want %q", verb, out, want)
		}
	}
}

func TestDecisionAskReadsAFileOrStdin(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Fix login")
	h.ok("task", "start", "t1")
	h.in = strings.NewReader("Pick one\n\n1. A\n2. B\n")
	h.ok("decision", "ask", "--file", "-", "t1")
	if out := h.ok("decision", "show", "d1"); !strings.Contains(out, `Pick one\n\n1. A\n2. B`) {
		t.Fatalf("show = %q", out)
	}
	h.in = strings.NewReader("Long one\n\n" + strings.Repeat("問", 7900))
	h.ok("decision", "ask", "--file", "-", "t1")
	if out := h.ok("decision", "show", "d2"); !strings.Contains(out, strings.Repeat("問", 7900)) {
		t.Fatal("a long multibyte question from stdin was cut")
	}
	h.in = strings.NewReader(strings.Repeat(" ", 4*8000) + "late question?")
	if _, errOut, code := h.run("decision", "ask", "--file", "-", "t1"); code != 2 || !strings.Contains(errOut, "1-8000 characters") {
		t.Fatalf("a question cut by the read limit: code=%d stderr=%q", code, errOut)
	}
	if _, errOut, code := h.run("decision", "ask", "--file", "-", "t1", "also this"); code != 2 || !strings.Contains(errOut, "exactly one") {
		t.Fatalf("both a file and a question: code=%d stderr=%q", code, errOut)
	}
}

func TestDecisionAskRefusesAPictureItCannotDraw(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Fix login")
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	reports := filepath.Join(h.home, "reports")
	if err := os.MkdirAll(reports, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"a.png": png, "notes.png": []byte("not an image")} {
		if err := os.WriteFile(filepath.Join(reports, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"reports/missing.png", "reports/notes.png", "reports"} {
		_, errOut, code := h.run("decision", "ask", "t1", "Which?\n\n![x]("+bad+")")
		if code != 2 || !strings.Contains(errOut, "picture "+bad+" is missing or not a readable image") {
			t.Fatalf("%s: code=%d stderr=%q", bad, code, errOut)
		}
	}
	for _, ok := range []string{"![x](reports/a.png)", "![x](https://example.com/a.png)", "```\n![x](reports/missing.png)\n```"} {
		if out := h.ok("decision", "ask", "t1", "Which?\n\n"+ok); !strings.Contains(out, "decision: d") {
			t.Fatalf("%s: ask = %q", ok, out)
		}
	}
}
