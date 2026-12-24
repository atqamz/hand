package state

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDecisionAskAnswerAndRefuseRepeat(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	ctx := context.Background()
	task, _ := s.AddTask(ctx, "hand", "Fix login", "")
	d, err := s.Ask(ctx, task.ID, "Keep the old cookie name?")
	if err != nil || d.ID != 1 || d.Status != DecisionOpen {
		t.Fatalf("ask = %+v, %v", d, err)
	}
	if n, _ := s.OpenDecisionCount(ctx, 0); n != 1 {
		t.Fatalf("open count = %d", n)
	}
	if _, err := s.Answer(ctx, d.ID, "yes", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("answer without actor err = %v", err)
	}
	a, err := s.Answer(ctx, d.ID, "yes", "operator")
	if err != nil || a.Status != DecisionAnswered || a.Answer != "yes" || a.AnsweredBy != "operator" {
		t.Fatalf("answer = %+v, %v", a, err)
	}
	if _, err := s.Answer(ctx, d.ID, "no", "operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("second answer err = %v", err)
	}
	if _, err := s.Withdraw(ctx, d.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("withdraw answered err = %v", err)
	}
	got, _ := s.OpenDecisions(ctx, 0, 10)
	if len(got) != 0 {
		t.Fatalf("open decisions = %+v", got)
	}
}

func TestAskMultiStoresTheFlagAndSingleStaysSingle(t *testing.T) {
	s, _ := openTest(t)
	task := activeTask(t, s)
	ctx := context.Background()
	d, err := s.AskMulti(ctx, task.ID, "Pick any?\n\n1. A\n2. B")
	if err != nil || !d.Multi || d.Status != DecisionOpen {
		t.Fatalf("ask multi = %+v, %v", d, err)
	}
	got, err := s.Decision(ctx, d.ID)
	if err != nil || !got.Multi {
		t.Fatalf("stored multi = %+v, %v", got, err)
	}
	single, err := s.Ask(ctx, task.ID, "Pick one?")
	if err != nil || single.Multi {
		t.Fatalf("single ask = %+v, %v", single, err)
	}
}

func TestAskRefusesClosedTaskAndEmptyQuestion(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	ctx := context.Background()
	task, _ := s.AddTask(ctx, "hand", "Fix login", "")
	if _, err := s.Ask(ctx, task.ID, " "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty question err = %v", err)
	}
	_, _ = s.Transition(ctx, task.ID, StatusAbandoned)
	if _, err := s.Ask(ctx, task.ID, "still?"); !errors.Is(err, ErrConflict) {
		t.Fatalf("closed task err = %v", err)
	}
	if _, err := s.Answer(ctx, 42, "x", "operator"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing decision err = %v", err)
	}
}

func TestClosingATaskWithdrawsItsOpenDecisions(t *testing.T) {
	for _, to := range []string{StatusDone, StatusAbandoned} {
		s, _ := openTest(t)
		seedProject(t, s)
		ctx := context.Background()
		task, _ := s.AddTask(ctx, "hand", "Fix login", "")
		if _, err := s.Transition(ctx, task.ID, StatusActive); err != nil {
			t.Fatal(err)
		}
		d, err := s.Ask(ctx, task.ID, "Keep the old cookie name?")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Transition(ctx, task.ID, to); err != nil {
			t.Fatal(err)
		}
		if n, _ := s.OpenDecisionCount(ctx, 0); n != 0 {
			t.Fatalf("%s: open decisions = %d, want 0", to, n)
		}
		if _, err := s.Answer(ctx, d.ID, "yes", "operator"); !errors.Is(err, ErrConflict) {
			t.Fatalf("%s: answer after close err = %v, want ErrConflict", to, err)
		}
		events, _ := s.RecentEvents(ctx, 10)
		var withdrawn bool
		for _, e := range events {
			withdrawn = withdrawn || (e.Kind == "decision.withdrawn" && e.TaskID == task.ID && e.Detail == DecisionRef(d.ID))
		}
		if !withdrawn {
			t.Fatalf("%s: no decision.withdrawn event in %+v", to, events)
		}
	}
}

func TestListsRefuseUnknownStatusAndNonPositiveLimit(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	for _, tc := range []struct {
		statuses []string
		limit    int
	}{{[]string{"actve"}, 10}, {[]string{""}, 10}, {nil, 0}, {nil, -1}} {
		if _, err := s.Tasks(ctx, tc.statuses, tc.limit); !errors.Is(err, ErrInvalid) {
			t.Fatalf("Tasks(%q, %d) err = %v, want ErrInvalid", tc.statuses, tc.limit, err)
		}
	}
	for _, limit := range []int{0, -1} {
		if _, err := s.OpenDecisions(ctx, 0, limit); !errors.Is(err, ErrInvalid) {
			t.Fatalf("OpenDecisions limit %d err = %v, want ErrInvalid", limit, err)
		}
	}
}

func TestDecisionByID(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	ctx := context.Background()
	task, _ := s.AddTask(ctx, "hand", "Fix login", "")
	asked, _ := s.Ask(ctx, task.ID, "Keep it?")
	got, err := s.Decision(ctx, asked.ID)
	if err != nil || got.Question != "Keep it?" || got.Status != DecisionOpen {
		t.Fatalf("decision = %+v, %v", got, err)
	}
	if _, err := s.Decision(ctx, 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing decision err = %v", err)
	}
}

func TestAskKeepsTheHeadlineShort(t *testing.T) {
	s, _ := openTest(t)
	task := activeTask(t, s)
	ctx := context.Background()
	if _, err := s.Ask(ctx, task.ID, strings.Repeat("x", 121)); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "first line is its headline") {
		t.Fatalf("a 121-character headline = %v", err)
	}
	d, err := s.Ask(ctx, task.ID, "Pick how to publish the docs\n\n1. From CI\n2. From a wiki\n")
	if err != nil {
		t.Fatal(err)
	}
	if d.Headline() != "Pick how to publish the docs" || d.Body() != "1. From CI\n2. From a wiki" {
		t.Fatalf("headline %q, body %q", d.Headline(), d.Body())
	}
	if d, err = s.Ask(ctx, task.ID, strings.Repeat("y", 120)); err != nil || d.Body() != "" {
		t.Fatalf("a 120-character one-line question = %+v, %v", d, err)
	}
}

func TestAskTakesUpToTheQuestionLimit(t *testing.T) {
	s, _ := openTest(t)
	task := activeTask(t, s)
	ctx := context.Background()
	long := "Pick one\n\n" + strings.Repeat("問", MaxQuestion-10)
	if _, err := s.Ask(ctx, task.ID, long); err != nil {
		t.Fatalf("a question of %d characters = %v", MaxQuestion, err)
	}
	if _, err := s.Ask(ctx, task.ID, long+"問問"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "1-8000") {
		t.Fatalf("a question over the limit = %v", err)
	}
}

func TestALongOldQuestionKeepsItsWholeTextInTheBody(t *testing.T) {
	old := strings.Repeat("word ", 60) + "end?"
	d := Decision{Question: old + "\nmore"}
	if h := d.Headline(); utf8.RuneCountInString(h) > MaxHeadline || !strings.HasSuffix(h, "…") {
		t.Fatalf("headline = %q", h)
	}
	if d.Body() != old+"\nmore" {
		t.Fatalf("body = %q", d.Body())
	}
}

func TestAskPRStoresTheApprovalAndRefusesABadOne(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	ctx := context.Background()
	task, _ := s.AddTask(ctx, "hand", "Fix login", "")
	head := strings.Repeat("a1", 20)
	ok := PRApproval{URL: "https://github.com/acme/app/pull/7", Head: head, Checks: ChecksRed, Approve: "1", Override: true}
	d, err := s.AskPR(ctx, task.ID, "Merge?\n\n1. Merge", ok)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Decision(ctx, d.ID)
	if err != nil || got.PR != ok || got.PR.Short() != "a1a1a1a" {
		t.Fatalf("stored = %+v, %v", got.PR, err)
	}
	for name, mutate := range map[string]func(*PRApproval){
		"no url":          func(p *PRApproval) { p.URL = "" },
		"short head":      func(p *PRApproval) { p.Head = "a1a1a1a" },
		"unknown checks":  func(p *PRApproval) { p.Checks = "blue" },
		"no option":       func(p *PRApproval) { p.Approve = "" },
		"override green":  func(p *PRApproval) { p.Checks = ChecksGreen },
		"flag-like url":   func(p *PRApproval) { p.URL = "--web" },
		"url with a line": func(p *PRApproval) { p.URL += "\nx" },
	} {
		bad := ok
		mutate(&bad)
		if _, err := s.AskPR(ctx, task.ID, "Merge?", bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	if ds, _ := s.Decisions(ctx, 0, 10); len(ds) != 1 {
		t.Fatalf("a refused ask stored %d decisions", len(ds)-1)
	}
}

func TestOnlyTheApprovingOptionsOwnLineApproves(t *testing.T) {
	t.Parallel()
	const plain = "Merge?\n\n1. Merge — land it (recommended)\n2. Hold — keep it open"
	const twice = "Merge?\n\n1. CI is green\n\n1. Merge\n2. Hold"
	for _, c := range []struct {
		question, answer string
		approves         bool
	}{
		{plain, "1. Merge", true},
		{plain, " 1. Merge \r\n\r\nsent from a phone", true},
		{plain, "1. Merge\n\nnot yet, after CI", true},
		{plain, "1. Merge — land it (recommended)", true},
		{plain, "1. not yet", false},
		{plain, "1) not yet", false},
		{plain, "1.\nnot yet", false},
		{plain, "1) Merge", false},
		{plain, "1. merge", false},
		{plain, "1.  Merge", false},
		{plain, "1. Merge it", false},
		{plain, "1. Merge; 2. Hold", false},
		{plain, "1. Merge (recommended)", false},
		{plain, "1.\u00a0Merge", false},
		{plain, "\n1. Merge", false},
		{plain, "1. Merge\rnot yet", false},
		{plain, "2. Hold", false},
		{"Merge?\n\n1) Merge", "1) Merge", true},
		{twice, "1. Merge", false},
		{twice, "1. CI is green", false},
		{"Merge?\n\n```\n1. Merge\n```", "1. Merge", false},
		{"Merge?", "1. Merge", false},
	} {
		d := Decision{Question: c.question, Status: DecisionAnswered, Answer: c.answer, PR: PRApproval{URL: "u", Approve: "1"}}
		if got, miss := d.Approves(), d.ApprovalMiss(); got != c.approves || (miss == "") != c.approves {
			t.Errorf("answer %q to %q: approves %v, warning %q, want %v", c.answer, c.question, got, miss, c.approves)
		}
	}
	d := Decision{Question: "Merge?\n\n1. Merge the \"fix\"\u00a0now", Status: DecisionAnswered, Answer: "no", PR: PRApproval{URL: "u", Approve: "1"}}
	if miss := d.ApprovalMiss(); !strings.Contains(miss, "the answer \"1. Merge the \"fix\"\u00a0now\" would") {
		t.Errorf("warning = %q, want the line as it is, unescaped", miss)
	}
}
