package orient

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/memory"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

var handRepo, _ = filepath.Abs("/home/me/hand")

func setup(t *testing.T) (*state.Store, string) {
	t.Helper()
	home := t.TempDir()
	if err := memory.Init(home); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(filepath.Join(home, "hand.db"), func() time.Time { return time.Date(2026, 9, 26, 0, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.CreateFleet(context.Background(), "test"); err != nil {
		t.Fatal(err)
	}
	return st, home
}

func TestEmptyHomeRendersExactly(t *testing.T) {
	st, home := setup(t)
	f, err := st.Fleet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := "home: " + toon.Value(home) + "\n" +
		"fleet: test (" + f.ID + ")\n" +
		"supervisor: none\n" +
		"watch: running\n" +
		"tasks: inbox=0 active=0 done=0 abandoned=0\n" +
		"cursor: 1\n" +
		"active[0]{id,project,title,attempt,report,open_decisions}:\n" +
		"open_decisions[0]{id,task,question}:\n" +
		"unacked_reports[0]{id,attempt,status,summary}:\n" +
		"inbox[0]{id,project,title}:\n" +
		"recent[1]{seq,kind,task}:\n" +
		"  1,fleet.created,\"\"\n" +
		"operator_memory[2]:\n" +
		"  - # Operator memory\n" +
		"  - Write durable preferences and constraints for the supervisor here.\n"
	help := "help[%d]:\n" +
		"  - Capture every new request first: `hand task add --goal TEXT PROJECT TITLE`\n" +
		"  - Ask the operator only through `hand decision ask TASK QUESTION`\n"
	for _, tc := range []struct {
		name    string
		managed bool
		rows    int
		extra   string
	}{
		{"managed supervisor", true, 2, ""},
		{"no managed supervisor", false, 3, "  - Wait for workers without polling: `hand wait --after CURSOR` (needs `hand watch` running)\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Build(context.Background(), st, home, "", true, tc.managed, Turn{}, DefaultBudget)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := doc.String(), want+fmt.Sprintf(help, tc.rows)+tc.extra; got != want {
				t.Fatalf("orient =\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestOrientIsDeterministicAndShowsWork(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	a, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, a.ID, state.StatusActive)
	_, _ = st.Ask(ctx, a.ID, "Keep cookie name?")
	_, _ = st.AddTask(ctx, "hand", "Write docs", "")
	first, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if first.String() != second.String() {
		t.Fatal("orient is not deterministic")
	}
	out := first.String()
	for _, want := range []string{"t1,hand,Fix login,none,none,1", "d1,t1,Keep cookie name?", "t2,hand,Write docs", "decision.asked"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
}

func TestOrientStaysWithinBudgetForBigFleetAndHugeMemory(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	for i := range 500 {
		task, err := st.AddTask(ctx, "hand", strings.Repeat("x", 150)+string(rune('a'+i%26)), "")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = st.Transition(ctx, task.ID, state.StatusActive)
		if i < 100 {
			_, _ = st.Ask(ctx, task.ID, strings.Repeat("why ", 400))
		}
	}
	sup, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "opencode", Model: strings.Repeat("m", 200), Effort: strings.Repeat("e", 32), Argv: []string{"/bin/x"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	if err := st.NoteSupervisor(ctx, sup.ID, "blocked", state.NoteLost+": is "+strings.Repeat("m", 200)+" available?"); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("remember this preference\n", 10000)
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if len(out) >= 6000 {
		t.Fatalf("orient is %d bytes, want < 6000", len(out))
	}
	if !utf8.ValidString(out) {
		t.Fatal("orient is not valid UTF-8")
	}
	for _, want := range []string{" of 500 shown; run `hand task list --status active", "operator_memory_over:", "\nsupervisor: s1 opencode " + strings.Repeat("m", 200) + " " + strings.Repeat("e", 32) + " running (holds messages; " + state.NoteLost + ")\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q", want)
		}
	}
}

func TestOrientStaysWithinBudgetForWorstCaseText(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	project := strings.Repeat("p", 64)
	if _, err := st.AddProject(ctx, project, handRepo, ""); err != nil {
		t.Fatal(err)
	}
	titles := []string{strings.Repeat(`"`, 200), strings.Repeat("🙂", 200), strings.Repeat("漢,", 100)}
	for i := range 60 {
		task, err := st.AddTask(ctx, project, titles[i%len(titles)], "")
		if err != nil {
			t.Fatal(err)
		}
		if i < 40 {
			_, _ = st.Transition(ctx, task.ID, state.StatusActive)
			_, _ = st.Ask(ctx, task.ID, strings.Repeat("問", 2000))
		}
	}
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(strings.Repeat("a\n", 100000)), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := range state.MaxTimers {
		if _, err := st.AddTimer(ctx, state.TimerSpec{After: time.Hour, Note: strings.Repeat(string([]rune(titles[i%len(titles)])[0]), state.MaxTimerNote)}); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if len(out) >= 6000 || !utf8.ValidString(out) {
		t.Fatalf("orient is %d bytes (valid UTF-8: %v), want < 6000:\n%s", len(out), utf8.ValidString(out), out)
	}
	for _, want := range []string{"active_more:", "operator_memory_over:", "timers[20]{id,due,note}:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
}

func TestOrientShowsTheLatestAttempt(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	if _, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "codex", Model: "gpt-6-luna", Effort: "low", Argv: []string{"/bin/codex", "x"}}, "/w"); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	if out := doc.String(); !strings.Contains(out, "t1,hand,Fix login,a1 launching,none,0") {
		t.Fatalf("orient =\n%s", out)
	}
}

func TestOrientShowsReportsWithinBudget(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	for i := range 40 {
		task, _ := st.AddTask(ctx, "hand", "Task", "")
		_, _ = st.Transition(ctx, task.ID, state.StatusActive)
		a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "codex", Model: "m", Effort: "low", Argv: []string{"/bin/codex", "x"}}, "/w")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
			t.Fatal(err)
		}
		body := "Done with task " + strconv.Itoa(i) + "\n" + strings.Repeat("detail ", 9000)
		if _, err := st.AddReport(ctx, a.ID, state.ReportDone, body); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if len(out) >= 6000 {
		t.Fatalf("orient is %d bytes", len(out))
	}
	for _, want := range []string{"unacked_reports[", "r40,a40,done,Done with task 39", "unacked_reports_more:", ",a1 running,r1 done,0"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
}

func TestOrientCutsAReportSummaryAtAWordBoundary(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Task", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "codex", Model: "m", Effort: "low", Argv: []string{"/bin/codex", "x"}}, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	for _, summary := range []string{"PR https://github.com/atqamz/hand/pull/801 opened and green", "PR number nine: https://github.com/atqamz/hand/pull/801 opened"} {
		if _, err := st.AddReport(ctx, a.ID, state.ReportDone, summary); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	for _, want := range []string{`r1,a1,done,"PR https://github.com/atqamz/hand/pull/801…"`, `r2,a1,done,"PR number nine:…"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
}

func TestOrientPairsTheReportWithTheLatestAttempt(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	spec := state.AttemptSpec{TaskID: task.ID, Harness: "codex", Model: "m", Effort: "low", Argv: []string{"/bin/codex", "x"}}
	term := state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}
	a1, _ := st.AddAttempt(ctx, spec, "/w")
	_, _ = st.AttemptRunning(ctx, a1.ID, term)
	_, _ = st.AddReport(ctx, a1.ID, state.ReportDone, "first try")
	_, _ = st.EndAttempt(ctx, a1.ID, state.AttemptStopped, "retry")
	a2, _ := st.AddAttempt(ctx, spec, "/w")
	_, _ = st.AttemptRunning(ctx, a2.ID, term)
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	if out := doc.String(); !strings.Contains(out, "t1,hand,Fix login,a2 running,none,0") {
		t.Fatalf("orient =\n%s", out)
	}
}

func TestBuildAcceptsAZeroReportBudget(t *testing.T) {
	st, home := setup(t)
	b := DefaultBudget
	b.Reports = 0
	if _, err := Build(context.Background(), st, home, "", false, true, Turn{}, b); err != nil {
		t.Fatalf("zero report budget: %v", err)
	}
}

func TestOrientKeepsActiveAndInboxRowsBeforeTrimmingOperatorMemory(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	if _, err := st.AddProject(ctx, "hand", handRepo, ""); err != nil {
		t.Fatal(err)
	}
	var active []string
	for i := range 12 {
		title := "active " + strconv.Itoa(i) + " " + strings.Repeat("x", 180)
		task, err := st.AddTask(ctx, "hand", title, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Transition(ctx, task.ID, state.StatusActive); err != nil {
			t.Fatal(err)
		}
		active = append(active, state.TaskRef(task.ID)+",hand,"+Clip(title, DefaultBudget.TitleBytes)+",none,none,0")
	}
	var inbox []string
	for i := range 5 {
		title := "inbox " + strconv.Itoa(i) + " " + strings.Repeat("y", 180)
		task, err := st.AddTask(ctx, "hand", title, "")
		if err != nil {
			t.Fatal(err)
		}
		inbox = append(inbox, state.TaskRef(task.ID)+",hand,"+Clip(title, DefaultBudget.TitleBytes))
		for j := range 3 {
			if _, err := st.Ask(ctx, task.ID, "Question "+strconv.Itoa(i)+"-"+strconv.Itoa(j)+" "+strings.Repeat("?", 40)); err != nil {
				t.Fatal(err)
			}
			if _, err := st.AddTaskReport(ctx, task.ID, state.ReportProgress, "Report "+strconv.Itoa(i)+"-"+strconv.Itoa(j)+" "+strings.Repeat("r", 40)); err != nil {
				t.Fatal(err)
			}
		}
	}
	var rules []string
	for i := range 40 {
		prefix := "- rule " + strconv.Itoa(i) + ": "
		rules = append(rules, prefix+strings.Repeat("k", 99-len(prefix)))
	}
	body := strings.Join(rules, "\n") + "\n"
	if len(body) != 4000 {
		t.Fatalf("fixture is %d bytes", len(body))
	}
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTopics(t, home, 12, "topic")
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if len(out) >= DefaultBudget.Bytes {
		t.Fatalf("orient is %d bytes, want < %d", len(out), DefaultBudget.Bytes)
	}
	if strings.Contains(out, "operator_topics[") || !strings.Contains(out, "operator_topics_more: 0 of 12 shown") {
		t.Fatalf("topic rows outlast the core and the task rows:\n%s", out)
	}
	for _, row := range active {
		if !strings.Contains(out, "  "+row+"\n") {
			t.Fatalf("active row %q dropped:\n%s", row, out)
		}
	}
	for _, row := range inbox {
		if !strings.Contains(out, "  "+row+"\n") {
			t.Fatalf("inbox row %q dropped:\n%s", row, out)
		}
	}
	if strings.Contains(out, "active_more:") || strings.Contains(out, "inbox_more:") {
		t.Fatalf("active or inbox rows cut:\n%s", out)
	}
	if !strings.Contains(out, "operator_memory_over:") || !strings.Contains(out, "within budget, cut by the output size cap") {
		t.Fatalf("operator memory was not trimmed by the output cap:\n%s", out)
	}
	got := shownMemory(out)
	if len(got) == 0 || len(got) >= len(rules) || got[0] != rules[0] {
		t.Fatalf("shown memory = %d lines, first %q; want the first lines of %d", len(got), got, len(rules))
	}
}

func TestOrientShowsWorkerSignal(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	spec := state.AttemptSpec{Harness: "codex", Model: "m", Effort: "low", Argv: []string{"/bin/codex", "x"}}
	for i, title := range []string{"Fix login", "Ship it", "Write docs"} {
		task, _ := st.AddTask(ctx, "hand", title, "")
		_, _ = st.Transition(ctx, task.ID, state.StatusActive)
		spec.TaskID = task.ID
		a, err := st.AddAttempt(ctx, spec, "/w")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t" + strconv.Itoa(i), PaneID: strconv.Itoa(i + 2), PID: 1, StartMarker: "1"}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, _, err := st.RecordQuiet(ctx, 1, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.NoteAttempt(ctx, 2, "blocked", "Do you want to proceed? "+strings.Repeat("x", 100)); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	for _, want := range []string{"t1,hand,Fix login,a1 running quiet,none,0", `t2,hand,Ship it,"a2 running blocked: Do you want to proceed?…",none,0`, "t3,hand,Write docs,a3 running,none,0"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
}

func TestOrientLabelsALimitedWorkerAndARefusedOne(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	for i, c := range []struct{ harness, detail string }{
		{"claude", "You've hit your session limit · resets 3pm (Asia/Jakarta)"},
		{"omp", state.Refused + "402 Insufficient Balance (request_id: 00000000-0000-4000-8000-000000000002)"},
	} {
		task, _ := st.AddTask(ctx, "hand", "Task "+strconv.Itoa(i), "")
		_, _ = st.Transition(ctx, task.ID, state.StatusActive)
		a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: c.harness, Model: "m", Effort: "low", Argv: []string{"/bin/x", "x"}}, "/w")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t" + strconv.Itoa(i), PaneID: strconv.Itoa(i + 2), PID: 1, StartMarker: "1"}); err != nil {
			t.Fatal(err)
		}
		if err := st.NoteAttempt(ctx, a.ID, "limited", c.detail); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	for _, want := range []string{`"a1 running limited: You've hit your session limit ·…"`, `"a2 running refused: 402 Insufficient Balance…"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
}

func TestOrientKeepsARepeatedRefusalAndDropsALabelOnAStoppedAttempt(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "omp", Model: "m", Effort: "low", Argv: []string{"/bin/x", "x"}}, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	line := state.Refused + "402 Insufficient Balance (request_id: 00000000-0000-4000-8000-000000000002)"
	if err := st.NoteAttempt(ctx, a.ID, "limited", line); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.RecordQuiet(ctx, a.ID, line); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	if out := doc.String(); !strings.Contains(out, `"a1 running refused: 402 Insufficient Balance…"`) || strings.Contains(out, "running quiet") {
		t.Fatalf("orient after a repeated refusal:\n%s", out)
	}
	signals, err := st.AttemptSignals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.EndAttempt(ctx, a.ID, state.AttemptStopped, "stopped"); err != nil {
		t.Fatal(err)
	}
	c, err := taskCells(ctx, st, task, signals, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.attempt != "a1 stopped" {
		t.Fatalf("a stopped attempt reads %q", c.attempt)
	}
}

func TestTheAttemptNamesAnAccountOtherThanTheFleets(t *testing.T) {
	ctx := context.Background()
	st, _ := setup(t)
	if _, err := st.AddProject(ctx, "hand", handRepo, ""); err != nil {
		t.Fatal(err)
	}
	task, err := st.AddTask(ctx, "hand", "Work", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetAccountDefault(ctx, "", "claude", "work"); err != nil {
		t.Fatal(err)
	}
	for account, want := range map[string]string{"": "", "work": "", "side": " on claude (side)", state.DefaultAccount: " on claude (default)"} {
		a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "claude", Model: "m", Account: account, Argv: []string{"/bin/claude"}}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		c, err := taskCells(ctx, st, task, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if live := state.AttemptRef(a.ID) + " launching" + want; c.attempt != live {
			t.Errorf("account %q: attempt = %q, want %q", account, c.attempt, live)
		}
		if _, err := st.EndAttempt(ctx, a.ID, state.AttemptFailed, "gone"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInboxFolderShowsOnlyWhenLarge(t *testing.T) {
	st, home := setup(t)
	dir := filepath.Join(home, "inbox")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	build := func() string {
		t.Helper()
		doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	for i := range 500 {
		if err := os.WriteFile(filepath.Join(dir, "20261019-120000-"+strconv.Itoa(i+1)+".png"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out := build(); strings.Contains(out, "inbox_folder") || strings.Contains(out, "hand inbox size") {
		t.Fatalf("500 files shown:\n%s", out)
	}
	if err := os.WriteFile(filepath.Join(dir, "20261019-120000-501.png"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := build()
	if !strings.Contains(out, "\ninbox_folder: \"501 files, 0 MiB\"\n") || !strings.Contains(out, "  - See what fills the inbox folder: `hand inbox size`\n") {
		t.Fatalf("501 files not shown:\n%s", out)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	big, err := os.Create(filepath.Join(dir, "20261019-120000-1-video.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	defer big.Close()
	if err := big.Truncate(100 << 20); err != nil {
		t.Fatal(err)
	}
	if out := build(); strings.Contains(out, "inbox_folder") {
		t.Fatalf("100 MiB shown:\n%s", out)
	}
	if err := big.Truncate(100<<20 + 1); err != nil {
		t.Fatal(err)
	}
	if out := build(); !strings.Contains(out, "\ninbox_folder: \"1 file, 100 MiB\"\n") {
		t.Fatalf("over 100 MiB not shown:\n%s", out)
	}
}

func TestOrientWarnsAboutOldAndLargeReportsAndShots(t *testing.T) {
	st, home := setup(t)
	policy := func(retention string) {
		t.Helper()
		body := `{` + strings.TrimPrefix(retention, ",") + `}`
		if err := os.WriteFile(filepath.Join(home, "routing.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put := func(rel string, size int, age time.Duration) {
		t.Helper()
		path := filepath.Join(home, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		when := time.Now().Add(-age)
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	build := func() string {
		t.Helper()
		doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	day := 24 * time.Hour
	policy(`,"retention":{"warn_size":"1MB","warn_days":"30d"}`)
	put("reports/t1/a.md", 1<<20-10, 29*day)
	put("shots/b.png", 10, day)
	put("memory/old.md", 5<<20, 400*day)
	if out := build(); strings.Contains(out, "artifacts") || strings.Contains(out, "secondhand-cleanup") {
		t.Fatalf("at the limit and inside the age:\n%s", out)
	}
	put("shots/b.png", 11, day)
	if out := build(); !strings.Contains(out, "\nartifacts: \"reports/ and shots/ hold 1.0 MB, over the 1.0 MB limit\"\n") || !strings.Contains(out, "`secondhand-cleanup`") || !strings.Contains(out, "`hand gc --older-than 30d`") {
		t.Fatalf("over the size limit:\n%s", out)
	}
	policy(`,"retention":{"warn_size":"off","warn_days":"30d"}`)
	put("reports/t1/a.md", 1<<20, 31*day)
	if out := build(); !strings.Contains(out, "\nartifacts: 1 file is older than 30d (1.0 MB)\n") {
		t.Fatalf("old file:\n%s", out)
	}
	policy(`,"retention":{"warn_size":"off","warn_days":"12d"}`)
	if out := build(); !strings.Contains(out, "`hand gc --older-than 12d`") {
		t.Fatalf("the command ignores the configured days:\n%s", out)
	}
	policy(`,"retention":"off"`)
	if out := build(); strings.Contains(out, "artifacts") {
		t.Fatalf("retention off:\n%s", out)
	}
}

func TestOrientNestsActiveAndInboxRowsAndAddsAParentColumnOnlyWhenNested(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	a, _ := st.AddTask(ctx, "hand", "Alpha", "")
	b, _ := st.AddTask(ctx, "hand", "Beta", "")
	plain, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil || strings.Contains(plain.String(), "parent") {
		t.Fatalf("unnested orient mentions parent: %v\n%s", err, plain)
	}
	a1, _ := st.AddTaskUnder(ctx, a.ID, "hand", "Alpha one", "")
	for _, id := range []int64{a.ID, b.ID, a1.ID} {
		_, _ = st.Transition(ctx, id, state.StatusActive)
	}
	_, _ = st.AddTaskUnder(ctx, a.ID, "hand", "Inbox child", "")
	_, _ = st.AddTaskUnder(ctx, b.ID, "hand", "Inbox sibling", "")
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	for _, want := range []string{
		"open_decisions,parent}:\n  t1,hand,Alpha,",
		"\n  t3,hand,Alpha one,",
		",0,t1\n  t2,hand,Beta,",
		"inbox[2]{id,project,title,parent}:\n  t4,hand,Inbox child,t1\n  t5,hand,Inbox sibling,t2\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "t1,hand,Alpha,") > strings.Index(out, "t3,hand,Alpha one,") || strings.Index(out, "t3,hand,Alpha one,") > strings.Index(out, "t2,hand,Beta,") {
		t.Fatalf("active rows are not depth first:\n%s", out)
	}
}

func TestOrientStaysWithinBudgetForANestedFleet(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	var parent int64
	for i := range 40 {
		task, err := st.AddTaskUnder(ctx, parent, "hand", strings.Repeat("x", 150)+string(rune('a'+i%26)), "")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = st.Transition(ctx, task.ID, state.StatusActive)
		if i%3 != 0 {
			parent = task.ID
		}
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if len(out) >= DefaultBudget.Bytes {
		t.Fatalf("orient is %d bytes, want < %d", len(out), DefaultBudget.Bytes)
	}
	if !strings.Contains(out, ",parent}:") {
		t.Fatalf("nested active rows lost the parent column:\n%s", out)
	}
}

func runningAttempt(t *testing.T, st *state.Store, taskID int64) state.Attempt {
	t.Helper()
	ctx := context.Background()
	a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: taskID, Harness: "codex", Model: "m", Effort: "low", Argv: []string{"/bin/codex", "x"}}, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	return a
}

func withoutCursor(t *testing.T, doc string) (string, int64) {
	t.Helper()
	var kept []string
	var cursor int64
	for _, l := range strings.Split(doc, "\n") {
		if v, ok := strings.CutPrefix(l, "cursor: "); ok {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			cursor = n
			continue
		}
		kept = append(kept, l)
	}
	return strings.Join(kept, "\n"), cursor
}

func TestOrientPrintsTheSameAfterAHundredSupervisorReplies(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	a, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, a.ID, state.StatusActive)
	sup, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Argv: []string{"claude"}, Session: "sess1"})
	if err != nil {
		t.Fatal(err)
	}
	render := func(since int64) (string, string, int64) {
		full, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		short, err := Short(ctx, st, since, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		f, c := withoutCursor(t, full.String())
		s, _ := withoutCursor(t, short.String())
		return f, s, c
	}
	cursor, _ := st.LastEventSeq(ctx)
	fullBefore, shortBefore, cursorBefore := render(cursor)
	_, shortFrom0Before, _ := render(0)
	var replies []state.Reply
	for i := range 100 {
		replies = append(replies, state.Reply{At: "2026-11-18T10:00:00Z", N: i, Body: "reply " + strconv.Itoa(i)})
	}
	if n, err := st.AddSupervisorReplies(ctx, sup.ID, "sess1", replies); err != nil || n != 100 {
		t.Fatalf("insert = %d, %v", n, err)
	}
	fullAfter, shortAfter, cursorAfter := render(cursor)
	_, shortFrom0After, _ := render(0)
	if fullAfter != fullBefore || shortAfter != shortBefore || shortFrom0After != shortFrom0Before {
		t.Fatalf("orient changed after the replies:\n%s\n---\n%s\n%s\n---\n%s", fullBefore, fullAfter, shortBefore, shortAfter)
	}
	if cursorAfter != cursorBefore+1 {
		t.Fatalf("cursor %d to %d: one batch must be one event", cursorBefore, cursorAfter)
	}
	if strings.Contains(fullAfter, "supervisor.replied") || strings.Contains(shortAfter, "supervisor.replied") {
		t.Fatal("orient names the replied event")
	}
}

func writeTopics(t *testing.T, home string, n int, prefix string) {
	t.Helper()
	dir := filepath.Join(home, "memory", "operator")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		name := prefix + strconv.Itoa(100+i) + ".md"
		if err := os.WriteFile(filepath.Join(dir, name), []byte("# "+prefix+strconv.Itoa(100+i)+": when to read it\n- x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func shownMemory(out string) []string {
	var got []string
	in := false
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "operator_memory["):
			in = true
		case in && strings.HasPrefix(l, "  - "):
			got = append(got, strings.TrimPrefix(l, "  - "))
		default:
			in = false
		}
	}
	return got
}

func TestOrientMovesAParkedTaskToInboxWithAParkedColumnOnlyWhenSomeInboxTaskIsParked(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	a, _ := st.AddTask(ctx, "hand", "Alpha", "")
	b, _ := st.AddTask(ctx, "hand", "Beta", "")
	c, _ := st.AddTask(ctx, "hand", "Gamma", "")
	_, _ = st.AddTask(ctx, "hand", "Fresh", "")
	for _, id := range []int64{a.ID, b.ID, c.ID} {
		_, _ = st.Transition(ctx, id, state.StatusActive)
	}
	build := func() string {
		t.Helper()
		doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	if out := build(); strings.Contains(out, "parked") || !strings.Contains(out, "inbox[1]{id,project,title}:\n  t4,hand,Fresh\n") {
		t.Fatalf("orient before parking:\n%s", out)
	}
	if _, err := st.Transition(ctx, a.ID, state.StatusInbox, state.TransitionOpts{Note: "paused by operator"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Transition(ctx, b.ID, state.StatusInbox); err != nil {
		t.Fatal(err)
	}
	out := build()
	for _, want := range []string{
		"inbox[3]{id,project,title,parked}:\n  t1,hand,Alpha,paused by operator\n  t2,hand,Beta,yes\n  t4,hand,Fresh,\"\"\n",
		"tasks: inbox=3 active=1 done=0 abandoned=0\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
	active := out[strings.Index(out, "active["):strings.Index(out, "inbox[")]
	if strings.Contains(active, "t1,") || strings.Contains(active, "t2,") || !strings.Contains(active, "t3,hand,Gamma,") {
		t.Fatalf("active section = %q", active)
	}
	if _, err := st.Transition(ctx, a.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Transition(ctx, b.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	if out := build(); strings.Contains(out, "parked") {
		t.Fatalf("orient after restart still has a parked column:\n%s", out)
	}
}

func TestOffersNeverTakeTheRoomOfWork(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	rules := strings.Repeat("- keep this standing rule about the work\n", 60)
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	since, _ := st.LastEventSeq(ctx)
	a, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, a.ID, state.StatusActive)
	full := func(b Budget) string {
		t.Helper()
		doc, err := Build(ctx, st, home, "", true, true, Turn{}, b)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	short := func(b Budget) string {
		t.Helper()
		doc, err := Short(ctx, st, since, "", true, true, Turn{}, b)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	if out := full(DefaultBudget) + short(DefaultBudget); strings.Contains(out, "offers:") {
		t.Fatalf("offers line with no offer:\n%s", out)
	}
	tight := DefaultBudget
	tight.Bytes = len(full(DefaultBudget)) + 320
	for range 20 {
		if _, err := st.AddOffer(ctx, 0, "hand", "Offer "+strings.Repeat("x", 60), "I can do it."); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = st.AddTask(ctx, "hand", "Newer work", "")

	out := full(DefaultBudget)
	for _, want := range []string{
		"{id,project,title,parked}:\n  t22,hand,Newer work,\"\"\n  t2,hand,Offer",
		" of 21 shown; run `hand task list --status inbox --limit 500`",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
	out = full(tight)
	if n := strings.Count(out, "standing rule"); n != 60 || !strings.Contains(out, "t22,hand,Newer work,") || len(out) >= tight.Bytes {
		t.Fatalf("offers cut %d of 60 rules or newer work (%d bytes):\n%s", 60-n, len(out), out)
	}

	roomy := short(DefaultBudget)
	narrow := DefaultBudget
	narrow.ShortBytes = len(roomy) - 200
	for _, out := range []string{roomy, short(narrow)} {
		changed := out[strings.Index(out, "changed["):strings.Index(out, "events[")]
		work, offer := strings.Index(changed, "t1,hand,Fix login"), strings.Index(changed, ",Offer")
		if work < 0 || !strings.Contains(changed, "t22,hand,Newer work") || offer >= 0 && offer < work {
			t.Fatalf("offers ahead of work:\n%s", out)
		}
	}
	if a, b := strings.Count(roomy, ",task."), strings.Count(short(narrow), ",task."); a != b {
		t.Fatalf("events cut before offers: %d then %d", a, b)
	}
	none := DefaultBudget
	none.Bytes, none.ShortBytes = 1, 1
	for _, out := range []string{full(none), short(none)} {
		if !strings.Contains(out, "\noffers: 20 open; run `hand task list --status inbox --limit 500`\n") || strings.Contains(out, ",Offer") {
			t.Fatalf("no offer count without offer rows:\n%s", out)
		}
	}
}

func TestOrientClipsAParkedNoteToTheTitleBudget(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Alpha", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	note := strings.Repeat("waiting on the vendor reply ", 7)
	note = strings.TrimSpace(note)
	if _, err := st.Transition(ctx, task.ID, state.StatusInbox, state.TransitionOpts{Note: note}); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if strings.Contains(out, note) {
		t.Fatalf("orient carries the whole %d-byte note:\n%s", len(note), out)
	}
	want := "  t1,hand,Alpha," + Clip(note, DefaultBudget.TitleBytes) + "\n"
	if !strings.Contains(out, want) || len(Clip(note, DefaultBudget.TitleBytes)) > DefaultBudget.TitleBytes || !strings.Contains(out, "…") {
		t.Fatalf("orient missing clipped note row %q:\n%s", want, out)
	}
}

func TestOrientStaysWithinBudgetForParkedTasksWithLongNotesAndParents(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	var parent int64
	for i := range 40 {
		task, err := st.AddTaskUnder(ctx, parent, "hand", strings.Repeat("x", 150)+string(rune('a'+i%26)), "")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = st.Transition(ctx, task.ID, state.StatusActive)
		if _, err := st.Transition(ctx, task.ID, state.StatusInbox, state.TransitionOpts{Note: strings.Repeat("漢", state.MaxTaskNote)}); err != nil {
			t.Fatal(err)
		}
		if i%3 != 0 {
			parent = task.ID
		}
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if len(out) >= DefaultBudget.Bytes {
		t.Fatalf("orient is %d bytes, want < %d", len(out), DefaultBudget.Bytes)
	}
	if !strings.Contains(out, ",parent,parked}:") {
		t.Fatalf("parked inbox rows lost their columns:\n%s", out)
	}
}
