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
		"active[0]{id,project,title,plan,attempt,report,open_decisions}:\n" +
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
	_, _ = st.SetPlan(ctx, a.ID, "fix cookie")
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
	for _, want := range []string{"t1,hand,Fix login,p1,none,none,1", "d1,t1,Keep cookie name?", "t2,hand,Write docs", "decision.asked"} {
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
	if out := doc.String(); !strings.Contains(out, "t1,hand,Fix login,none,a1 launching,none,0") {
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
	if out := doc.String(); !strings.Contains(out, "t1,hand,Fix login,none,a2 running,none,0") {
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

func TestOrientNamesTheSupervisor(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	orient := func() string {
		t.Helper()
		doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	if out := orient(); !strings.Contains(out, "\nsupervisor: none\n") || strings.Contains(out, "supervisor resume") {
		t.Fatalf("none = %q", out)
	}
	sup, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	if out := orient(); !strings.Contains(out, "\nsupervisor: s1 claude sonnet low running\n") || strings.Contains(out, "supervisor resume") {
		t.Fatalf("running = %q", out)
	}
	if err := st.NoteSupervisor(ctx, sup.ID, "blocked", state.NoteLost+": is sonnet available?"); err != nil {
		t.Fatal(err)
	}
	if out := orient(); !strings.Contains(out, "\nsupervisor: s1 claude sonnet low running (holds messages; "+state.NoteLost+")\n") {
		t.Fatalf("held = %q", out)
	}
	if _, err := st.EndSupervisor(ctx, sup.ID, state.AttemptInterrupted, "luvus server restarted"); err != nil {
		t.Fatal(err)
	}
	if out := orient(); !strings.Contains(out, "\nsupervisor: s1 claude sonnet low interrupted\n") || !strings.Contains(out, "  - Resume the supervisor: `hand supervisor resume`\n") {
		t.Fatalf("interrupted = %q", out)
	}
	if err := st.SetSupervisorSession(ctx, sup.ID, "S"); err != nil {
		t.Fatal(err)
	}
	resumed, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "--resume", "S"}, Session: "S"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, resumed.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t2", PaneID: "3", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	if out := orient(); !strings.Contains(out, "\nsupervisor: s2 claude sonnet low running (resumes s1)\n") {
		t.Fatalf("resumed = %q, want the live ref and the ref the session's launch prompt named", out)
	}
}

func TestOrientJoinsOnlyTheSupervisorPartsThatExist(t *testing.T) {
	for _, c := range []struct {
		spec state.SupervisorSpec
		want string
	}{
		{state.SupervisorSpec{Harness: "claude", Model: "sonnet", Effort: "high"}, "supervisor: s1 claude sonnet high running\n"},
		{state.SupervisorSpec{Harness: "opencode", Model: "anthropic/claude-sonnet-5-5"}, "supervisor: s1 opencode anthropic/claude-sonnet-5-5 running\n"},
		{state.SupervisorSpec{Harness: "codex", Effort: "low"}, "supervisor: s1 codex low running\n"},
		{state.SupervisorSpec{Harness: "agy"}, "supervisor: s1 agy running\n"},
		{state.SupervisorSpec{Harness: "opencode", Model: strings.Repeat("m", 5000)}, "supervisor: s1 opencode " + strings.Repeat("m", 197) + "… running\n"},
		{state.SupervisorSpec{Harness: "opencode", Model: "x", Effort: strings.Repeat("e", 100)}, "supervisor: s1 opencode x " + strings.Repeat("e", 29) + "… running\n"},
		{state.SupervisorSpec{Harness: "opencode", Model: "ollama/llama3:8b"}, "supervisor: \"s1 opencode ollama/llama3:8b running\"\n"},
		{state.SupervisorSpec{Harness: "opencode", Model: "openrouter/some/model:free", Effort: "high"}, "supervisor: \"s1 opencode openrouter/some/model:free high running\"\n"},
	} {
		st, home := setup(t)
		ctx := context.Background()
		c.spec.Argv = []string{"/bin/x"}
		sup, err := st.AddSupervisor(ctx, c.spec)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "m"}); err != nil {
			t.Fatal(err)
		}
		doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		if out := doc.String(); !strings.Contains(out, "\n"+c.want) {
			t.Fatalf("%+v: %q", c.spec, out)
		}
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
		active = append(active, state.TaskRef(task.ID)+",hand,"+Clip(title, DefaultBudget.TitleBytes)+",none,none,none,0")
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

func TestOrientWatchLine(t *testing.T) {
	st, home := setup(t)
	running, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	missing, err := Build(context.Background(), st, home, "", false, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(running.String(), "supervisor: none\nwatch: running\ntasks:") || strings.Contains(running.String(), "Start the watcher") {
		t.Fatalf("running orient =\n%s", running)
	}
	if !strings.Contains(missing.String(), "supervisor: none\nwatch: missing\ntasks:") || !strings.Contains(missing.String(), "Start the watcher: `hand watch`") {
		t.Fatalf("missing orient =\n%s", missing)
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
	for _, want := range []string{"t1,hand,Fix login,none,a1 running quiet,none,0", `t2,hand,Ship it,none,"a2 running blocked: Do you want to proceed?…",none,0`, "t3,hand,Write docs,none,a3 running,none,0"} {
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

func TestOrientTellsASessionWhetherItIsTheSupervisor(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	you := func(pane string) string {
		t.Helper()
		doc, err := Build(ctx, st, home, pane, true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range strings.Split(doc.String(), "\n") {
			if strings.HasPrefix(l, "you: ") {
				return l
			}
		}
		return ""
	}
	sup, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	for pane, want := range map[string]string{"": "", "2": "you: s1", "7": "you: not the supervisor"} {
		if got := you(pane); got != want {
			t.Fatalf("pane %q: %q, want %q", pane, got, want)
		}
	}
	if _, err := st.EndSupervisor(ctx, sup.ID, state.AttemptStopped, "x"); err != nil {
		t.Fatal(err)
	}
	if got := you("2"); got != "" {
		t.Fatalf("ended supervisor: %q", got)
	}
}

func TestOrientNamesUnwatchedTasks(t *testing.T) {
	home := t.TempDir()
	if err := memory.Init(home); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 26, 0, 0, 0, 0, time.UTC)
	st, err := state.Open(filepath.Join(home, "hand.db"), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if _, err := st.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	orient := func() string {
		t.Helper()
		doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	one, _ := st.AddTask(ctx, "hand", "Fix login", "")
	two, _ := st.AddTask(ctx, "hand", "Write docs", "")
	if out := orient(); strings.Contains(out, "unwatched") {
		t.Fatalf("orient names unwatched tasks with none active:\n%s", out)
	}
	_, _ = st.Transition(ctx, one.ID, state.StatusActive)
	_, _ = st.Transition(ctx, two.ID, state.StatusActive)
	now = now.Add(23 * time.Minute)
	if out := orient(); !strings.Contains(out, "cursor: 6\nunwatched[2]:\n  - t1\n  - t2\nunwatched_idle: 23m\nactive[2]") {
		t.Fatalf("orient =\n%s", out)
	}
	d, err := st.Ask(ctx, one.ID, "Keep the cookie?")
	if err != nil {
		t.Fatal(err)
	}
	if out := orient(); strings.Contains(out, "unwatched") {
		t.Fatalf("orient names unwatched tasks while a decision is open:\n%s", out)
	}
	if _, err := st.Withdraw(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: two.ID, Harness: "codex", Model: "gpt-6-luna", Effort: "low", Argv: []string{"/bin/codex", "x"}}, "/w"); err != nil {
		t.Fatal(err)
	}
	if out := orient(); strings.Contains(out, "unwatched") {
		t.Fatalf("orient names unwatched tasks while an attempt runs:\n%s", out)
	}
}

func TestOrientCapsTheUnwatchedList(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	for range 40 {
		task, _ := st.AddTask(ctx, "hand", "Fix login", "")
		_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if !strings.Contains(out, "unwatched[15]:\n  - t1\n") || !strings.Contains(out, "  - t15\nunwatched_more: 15 of 40 shown; run `hand task list --status active --limit 500`\nunwatched_idle: <1m\n") || len(out) >= DefaultBudget.Bytes {
		t.Fatalf("orient = %d bytes\n%s", len(out), out)
	}
}

func TestOrientListsArmedTimers(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	orient := func() string {
		t.Helper()
		doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	if out := orient(); strings.Contains(out, "timers") || !strings.Contains(out, "unwatched[1]") {
		t.Fatalf("orient without timers =\n%s", out)
	}
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 30 * time.Minute, Note: "check PR 909 and its CodeRabbit review before you merge it"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTimer(ctx, state.TimerSpec{Every: 10 * time.Minute, TaskID: task.ID}); err != nil {
		t.Fatal(err)
	}
	out := orient()
	if !strings.Contains(out, "cursor: 6\ntimers[2]{id,due,note}:\n  w2,\"2026-09-26T00:10:00Z\",\"\"\n  w1,\"2026-09-26T00:30:00Z\",check PR 909 and its CodeRabbit review before…\nactive[1]") || strings.Contains(out, "unwatched") {
		t.Fatalf("orient =\n%s", out)
	}
}

func TestOrientMarksATimerBeyondTheHorizon(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 7 * time.Hour, Note: "check PR 909"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 8 * time.Hour}); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if !strings.Contains(out, "unwatched[1]") || !strings.Contains(out, "timers[2]{id,due,note}:\n  w1,\"2026-09-26T07:00:00Z\",(beyond the horizon) check PR 909\n  w2,\"2026-09-26T08:00:00Z\",(beyond the horizon)\n") {
		t.Fatalf("orient =\n%s", out)
	}
}

func TestOrientReadsTheClockOnceForUnwatchedAndTimers(t *testing.T) {
	home := t.TempDir()
	if err := memory.Init(home); err != nil {
		t.Fatal(err)
	}
	now, tick := time.Date(2026, 9, 26, 0, 0, 0, 0, time.UTC), time.Duration(0)
	st, err := state.Open(filepath.Join(home, "hand.db"), func() time.Time {
		at := now
		now = now.Add(tick)
		return at
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if _, err := st.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 6*time.Hour + 30*time.Second}); err != nil {
		t.Fatal(err)
	}
	tick = time.Minute
	doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	if out := doc.String(); !strings.Contains(out, "unwatched[1]") || !strings.Contains(out, "(beyond the horizon)") {
		t.Fatalf("orient lists unwatched work with a timer that is not beyond the horizon:\n%s", out)
	}
}

func TestOrientMarksATimerNoManagedSupervisorFires(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 30 * time.Minute, Note: "check PR 909"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 8 * time.Hour}); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(ctx, st, home, "", true, false, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if !strings.Contains(out, "unwatched[1]") || !strings.Contains(out, "timers[2]{id,due,note}:\n  w1,\"2026-09-26T00:30:00Z\",\"(no managed supervisor: not fired) check PR 909\"\n  w2,\"2026-09-26T08:00:00Z\",\"(no managed supervisor: not fired)\"\n") {
		t.Fatalf("orient =\n%s", out)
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

func TestOrientMarksAWaitingTaskAndItsTimer(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	one, _ := st.AddTask(ctx, "hand", "Review outside PR", "")
	two, _ := st.AddTask(ctx, "hand", "Write docs", "")
	_, _ = st.Transition(ctx, one.ID, state.StatusActive)
	_, _ = st.Transition(ctx, two.ID, state.StatusActive)
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: 3 * 24 * time.Hour, TaskID: one.ID, Waits: true, Note: "outside PR"}); err != nil {
		t.Fatal(err)
	}
	build := func(managed bool) string {
		t.Helper()
		doc, err := Build(ctx, st, home, "", true, managed, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	out := build(true)
	for _, want := range []string{
		"unwatched[1]:\n  - t2\n",
		"timers[1]{id,due,note}:\n  w1,\"2026-09-29T00:00:00Z\",(waits t1) outside PR\n",
		"  t1,hand,Review outside PR,none,none (waits until 2026-09-29),none,0\n",
		"  t2,hand,Write docs,none,none,none,0\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient =\n%s\nmissing %q", out, want)
		}
	}
	if strings.Contains(out, "beyond the horizon") {
		t.Fatalf("a wait is no far timer:\n%s", out)
	}
	out = build(false)
	for _, want := range []string{
		"unwatched[2]:\n  - t1\n  - t2\n",
		"w1,\"2026-09-29T00:00:00Z\",\"(no managed supervisor: not fired) (waits t1) outside PR\"\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient without a managed supervisor =\n%s\nmissing %q", out, want)
		}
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

func TestShortListsExactlyWhatChangedSinceTheCursor(t *testing.T) {
	st, _ := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	a, _ := st.AddTask(ctx, "hand", "Fix login", "")
	b, _ := st.AddTask(ctx, "hand", "Write docs", "")
	_, _ = st.Transition(ctx, a.ID, state.StatusActive)
	since, err := st.LastEventSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.SetPlan(ctx, a.ID, "fix cookie")
	if _, err := st.Ask(ctx, a.ID, "Keep cookie name?"); err != nil {
		t.Fatal(err)
	}
	cursor, _ := st.LastEventSeq(ctx)
	doc, err := Short(ctx, st, since, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	want := "since: " + strconv.FormatInt(since, 10) + "\n" +
		"cursor: " + strconv.FormatInt(cursor, 10) + "\n" +
		"tasks: inbox=1 active=1 done=0 abandoned=0\n" +
		"open_decisions[1]{id,task,question}:\n" +
		"  d1,t1,Keep cookie name?\n" +
		"changed[1]{id,project,title,status,plan,attempt,report,open_decisions}:\n" +
		"  t1,hand,Fix login,active,p1,none,none,1\n" +
		"events[2]{seq,kind,task}:\n" +
		"  " + strconv.FormatInt(cursor, 10) + ",decision.asked,t1\n" +
		"  " + strconv.FormatInt(since+1, 10) + ",plan.set,t1\n"
	if got := doc.String(); got != want {
		t.Fatalf("short =\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(doc.String(), b.Title) || strings.Contains(doc.String(), "help") || strings.Contains(doc.String(), "operator_memory") {
		t.Fatalf("short carries unchanged or static text:\n%s", doc.String())
	}
}

func TestShortOfAnUnchangedFleetIsTiny(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	for i := 0; i < 12; i++ {
		_, _ = st.AddTask(ctx, "hand", "Task "+strconv.Itoa(i), "")
	}
	cursor, _ := st.LastEventSeq(ctx)
	full, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Short(ctx, st, cursor, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	want := "since: " + strconv.FormatInt(cursor, 10) + "\ncursor: " + strconv.FormatInt(cursor, 10) + "\ntasks: inbox=12 active=0 done=0 abandoned=0\n"
	if got := doc.String(); got != want {
		t.Fatalf("short =\n%s\nwant\n%s", got, want)
	}
	if len(doc.String())*10 > len(full.String()) {
		t.Fatalf("short is %d bytes, full %d", len(doc.String()), len(full.String()))
	}
}

func TestShortKeepsTheUnwatchedLine(t *testing.T) {
	st, _ := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	a, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, a.ID, state.StatusActive)
	cursor, _ := st.LastEventSeq(ctx)
	doc, err := Short(ctx, st, cursor, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	if out := doc.String(); !strings.Contains(out, "unwatched[1]:\n  - t1\nunwatched_idle: ") {
		t.Fatalf("short =\n%s", out)
	}
}

func TestShortReportsAMissingWatcherAndWhoYouAre(t *testing.T) {
	st, _ := setup(t)
	ctx := context.Background()
	cursor, _ := st.LastEventSeq(ctx)
	doc, err := Short(ctx, st, cursor, "", false, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	if out := doc.String(); !strings.Contains(out, "watch: missing\n") {
		t.Fatalf("short =\n%s", out)
	}
}

func TestShortRefusesACursorAheadOfTheFleet(t *testing.T) {
	st, _ := setup(t)
	if _, err := Short(context.Background(), st, 99, "", true, true, Turn{}, DefaultBudget); err == nil || !strings.Contains(err.Error(), "run `hand orient`") {
		t.Fatalf("err = %v", err)
	}
}

func TestShortCutsALongRunOfEventsAndSaysSo(t *testing.T) {
	st, _ := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	for i := 0; i < 30; i++ {
		_, _ = st.AddTask(ctx, "hand", "Task "+strconv.Itoa(i), "")
	}
	doc, err := Short(ctx, st, 0, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if !strings.Contains(out, "events_more: 20 of 32 shown; run `hand orient`\nmore: rows were cut; run `hand orient`") || !strings.Contains(out, "changed_more: 15 of 30 shown; run `hand orient`") || !strings.Contains(out, "events[20]") || strings.Contains(out, ",task.added,t1\n") || len(out) >= DefaultBudget.ShortBytes {
		t.Fatalf("short (%d bytes) =\n%s", len(out), out)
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

func TestShortFromAFarBehindCursorStillListsTheReportAndTheDecision(t *testing.T) {
	st, _ := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	var first state.Task
	for i := 0; i < 40; i++ {
		task, _ := st.AddTask(ctx, "hand", "Task "+strconv.Itoa(i), "")
		if i == 0 {
			first = task
		}
	}
	_, _ = st.Transition(ctx, first.ID, state.StatusActive)
	a := runningAttempt(t, st, first.ID)
	if _, err := st.AddReport(ctx, a.ID, state.ReportDone, "Fixed it"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Ask(ctx, first.ID, "Keep cookie name?"); err != nil {
		t.Fatal(err)
	}
	cursor, _ := st.LastEventSeq(ctx)
	doc, err := Short(ctx, st, 0, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	for _, want := range []string{
		"open_decisions[1]{id,task,question}:\n  d1,t1,Keep cookie name?\n",
		"unacked_reports[1]{id,attempt,status,summary}:\n  r1,a1,done,Fixed it\n",
		"  t1,hand,Task 0,active,none,a1 running,r1 done,1\n",
		"  " + strconv.FormatInt(cursor, 10) + ",decision.asked,t1,\"\"\n",
		"more: rows were cut; run `hand orient`",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("short lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, ",task.added,t1\n") || strings.Contains(out, "\n  2,task.added,t2\n") {
		t.Fatalf("short shows the oldest events:\n%s", out)
	}
}

func TestShortListsOpenDecisionsAndUnackedReportsFromBeforeTheCursor(t *testing.T) {
	st, _ := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	a, _ := st.AddTask(ctx, "hand", "Fix login", "")
	b, _ := st.AddTask(ctx, "hand", "Write docs", "")
	_, _ = st.Transition(ctx, a.ID, state.StatusActive)
	_, _ = st.Transition(ctx, b.ID, state.StatusActive)
	if _, err := st.Ask(ctx, a.ID, "Keep cookie name?"); err != nil {
		t.Fatal(err)
	}
	seen := runningAttempt(t, st, a.ID)
	acked, err := st.AddReport(ctx, seen.ID, state.ReportDone, "Acked work")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AckReport(ctx, acked.ID, "supervisor"); err != nil {
		t.Fatal(err)
	}
	other := runningAttempt(t, st, b.ID)
	if _, err := st.AddReport(ctx, other.ID, state.ReportProgress, "Halfway"); err != nil {
		t.Fatal(err)
	}
	cursor, _ := st.LastEventSeq(ctx)
	doc, err := Short(ctx, st, cursor, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	want := "since: " + strconv.FormatInt(cursor, 10) + "\ncursor: " + strconv.FormatInt(cursor, 10) + "\ntasks: inbox=0 active=2 done=0 abandoned=0\n" +
		"open_decisions[1]{id,task,question}:\n  d1,t1,Keep cookie name?\n" +
		"unacked_reports[1]{id,attempt,status,summary}:\n  r2,a2,progress,Halfway\n"
	if got := doc.String(); got != want {
		t.Fatalf("short =\n%s\nwant\n%s", got, want)
	}
}

func TestShortSaysWhenTheQueuesAreCut(t *testing.T) {
	st, _ := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	for i := 0; i < 17; i++ {
		task, _ := st.AddTask(ctx, "hand", "Task "+strconv.Itoa(i), "")
		_, _ = st.Transition(ctx, task.ID, state.StatusActive)
		if _, err := st.Ask(ctx, task.ID, "Question?"); err != nil {
			t.Fatal(err)
		}
	}
	b := DefaultBudget
	b.ShortBytes = 1 << 20
	cursor, _ := st.LastEventSeq(ctx)
	doc, err := Short(ctx, st, cursor, "", true, true, Turn{}, b)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if !strings.Contains(out, "open_decisions[15]{id,task,question}:") || !strings.Contains(out, "open_decisions_more: 15 of 17 shown; run `hand decision list --limit 500`\nmore: rows were cut; run `hand orient`") {
		t.Fatalf("short =\n%s", out)
	}
}

func TestShortCapsTheUnwatchedAndChangedTasks(t *testing.T) {
	st, _ := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	for i := 0; i < 20; i++ {
		task, _ := st.AddTask(ctx, "hand", "Task "+strconv.Itoa(i), "")
		_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	}
	b := DefaultBudget
	b.ShortBytes = 1 << 20
	doc, err := Short(ctx, st, 0, "", true, true, Turn{}, b)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	for _, want := range []string{
		"unwatched[15]:\n",
		"unwatched_more: 15 of 20 shown; run `hand task list --status active --limit 500`\nunwatched_idle: ",
		"changed[15]{",
		"changed_more: 15 of 20 shown; run `hand orient`\n",
		"  t20,hand,Task 19,active,",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("short lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "  t5,hand,Task 4,") || strings.Contains(out, "  - t5\n") == false {
		t.Fatalf("short =\n%s", out)
	}
}

func TestShortCutForBytesKeepsDecisionsAndSaysWhatItDropped(t *testing.T) {
	st, _ := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	for i := 0; i < 8; i++ {
		task, _ := st.AddTask(ctx, "hand", "Task "+strconv.Itoa(i), "")
		_, _ = st.Transition(ctx, task.ID, state.StatusActive)
		if _, err := st.Ask(ctx, task.ID, "Question?"); err != nil {
			t.Fatal(err)
		}
	}
	b := DefaultBudget
	b.ShortBytes = 600
	doc, err := Short(ctx, st, 0, "", true, true, Turn{}, b)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if len(out) >= b.ShortBytes {
		t.Fatalf("short is %d bytes:\n%s", len(out), out)
	}
	for _, want := range []string{"open_decisions[8]{", "events_more: ", "changed_more: ", "more: rows were cut; run `hand orient`"} {
		if !strings.Contains(out, want) {
			t.Fatalf("short lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "events[") {
		t.Fatalf("events survived the cut:\n%s", out)
	}
}

func TestShortPutsWakeEventsBeforePlainOnesAndDropsThemLast(t *testing.T) {
	st, _ := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	a := runningAttempt(t, st, task.ID)
	if err := st.NoteAttempt(ctx, a.ID, "blocked", "needs input"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		_, _ = st.AddTask(ctx, "hand", "Task "+strconv.Itoa(i), "")
	}
	doc, err := Short(ctx, st, 0, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	blocked, _, _ := st.LatestEvent(ctx, "attempt.blocked")
	if !strings.Contains(out, "events[20]{seq,kind,task}:\n  "+strconv.FormatInt(blocked.Seq, 10)+",attempt.blocked,t1\n  ") {
		t.Fatalf("short =\n%s", out)
	}
	b := DefaultBudget
	b.ShortBytes = 480
	doc, err = Short(ctx, st, 0, "", true, true, Turn{}, b)
	if err != nil {
		t.Fatal(err)
	}
	out = doc.String()
	if !strings.Contains(out, "attempt.blocked,t1") || strings.Contains(out, "task.added") || len(out) >= b.ShortBytes {
		t.Fatalf("short (%d bytes) =\n%s", len(out), out)
	}
}

func TestShortKeepsATasklessStallAndTimerOverPlainRows(t *testing.T) {
	home := t.TempDir()
	if err := memory.Init(home); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 26, 0, 0, 0, 0, time.UTC)
	st, err := state.Open(filepath.Join(home, "hand.db"), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if _, err := st.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	sup, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"/bin/claude", "x"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTimer(ctx, state.TimerSpec{After: time.Minute, Note: "check PR 909"}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if err := st.NoteSupervisor(ctx, sup.ID, "stalled", "t1 is active"); err != nil {
		t.Fatal(err)
	}
	if fired, err := st.FireTimers(ctx); err != nil || len(fired) != 1 {
		t.Fatalf("fired = %v, %v", fired, err)
	}
	for i := 0; i < 30; i++ {
		_, _ = st.AddTask(ctx, "hand", "Task "+strconv.Itoa(i), "")
	}
	b := DefaultBudget
	b.ShortBytes = 560
	doc, err := Short(ctx, st, 0, "", true, true, Turn{}, b)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if !strings.Contains(out, ",supervisor.stalled,\"\"\n") || !strings.Contains(out, ",timer.fired,\"\"\n") || strings.Contains(out, "task.added") || len(out) >= b.ShortBytes {
		t.Fatalf("short (%d bytes) =\n%s", len(out), out)
	}
}

func TestShortKeepsABlockedAttemptWhoseTaskIsBeyondTheTaskCap(t *testing.T) {
	st, _ := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	first, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, first.ID, state.StatusActive)
	a := runningAttempt(t, st, first.ID)
	if err := st.NoteAttempt(ctx, a.ID, "blocked", "needs input"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 16; i++ {
		task, _ := st.AddTask(ctx, "hand", "Task "+strconv.Itoa(i), "")
		_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	}
	doc, err := Short(ctx, st, 0, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if strings.Contains(out, "  t1,hand,Fix login,") || !strings.Contains(out, ",attempt.blocked,t1\n") || !strings.Contains(out, "changed_more: 15 of 17 shown") || !strings.Contains(out, "more: rows were cut; run `hand orient`") {
		t.Fatalf("short =\n%s", out)
	}
}

func TestShortSaysMoreOnlyWhenTasksQueuesOrWakesWereCut(t *testing.T) {
	st, _ := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	for i := 0; i < 25; i++ {
		_, _ = st.SetPlan(ctx, task.ID, "plan "+strconv.Itoa(i))
	}
	doc, err := Short(ctx, st, 0, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if !strings.Contains(out, "events_more: 20 of ") || strings.Contains(out, "\nmore:") {
		t.Fatalf("short =\n%s", out)
	}
	a := runningAttempt(t, st, task.ID)
	for i := 0; i < 25; i++ {
		if err := st.NoteAttempt(ctx, a.ID, "quiet", "no output "+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	doc, err = Short(ctx, st, 0, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	if out := doc.String(); !strings.Contains(out, "\nmore: rows were cut; run `hand orient`") {
		t.Fatalf("short =\n%s", out)
	}
}

func TestTurnHintNamesTheAgeOnlyPastTheBound(t *testing.T) {
	for _, c := range []struct {
		turn Turn
		want string
	}{
		{Turn{}, ""},
		{Turn{Ref: "s2", Age: 10 * time.Minute}, "s2 is still working 10m0s after its last message or wake; an operator message waits until the turn ends. If you wait on something outside Hand, arm `hand wake` and end the turn; otherwise finish the work"},
		{Turn{Ref: "s2", Age: 59 * time.Second, Bound: time.Minute}, ""},
		{Turn{Ref: "s2", Age: time.Minute, Bound: time.Minute}, ""},
		{Turn{Ref: "s2", From: "it started", Age: 61500 * time.Millisecond, Bound: time.Minute}, "s2 is still working 1m1s after it started; an operator message waits until the turn ends. If you wait on something outside Hand, arm `hand wake` and end the turn; otherwise finish the work"},
	} {
		if got := c.turn.hint(); got != c.want {
			t.Fatalf("%+v hint = %q, want %q", c.turn, got, c.want)
		}
	}
	st, home := setup(t)
	turn := Turn{Ref: "s2", Age: time.Hour, Bound: time.Minute}
	full, err := Build(context.Background(), st, home, "", true, true, turn, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	short, err := Short(context.Background(), st, 0, "", true, true, turn, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []*toon.Doc{full, short} {
		if strings.Contains(d.String(), "turn_warn") {
			t.Fatalf("a turn without a warning prints one:\n%s", d)
		}
		if n := strings.Count(d.String(), "turn_long: "); n != 1 {
			t.Fatalf("turn_long lines = %d in\n%s", n, d)
		}
	}
	if len(short.String()) >= DefaultBudget.ShortBytes {
		t.Fatalf("short orient with the hint is %d bytes", len(short.String()))
	}
}

func TestTurnWarningPrintsOnceWithoutAHint(t *testing.T) {
	st, home := setup(t)
	turn := Turn{Warn: "routing.json unreadable, the turn_long bound uses 1m0s: bad key"}
	full, err := Build(context.Background(), st, home, "", true, true, turn, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	short, err := Short(context.Background(), st, 0, "", true, true, turn, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []*toon.Doc{full, short} {
		if n := strings.Count(d.String(), "turn_warn: \"routing.json unreadable"); n != 1 || strings.Contains(d.String(), "turn_long: ") {
			t.Fatalf("warning lines = %d in\n%s", n, d)
		}
	}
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

func padded(prefix string, n int) string {
	return prefix + strings.Repeat("x", n-len(prefix))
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

func TestOverBudgetCoreShowsWholeLinesAndNamesWhatIsHidden(t *testing.T) {
	st, home := setup(t)
	const total = 48995
	var fixture []string
	heading := func(i int) bool { return i == 1 || i%9 == 0 }
	fixed := func(i int) int {
		switch {
		case i == 66:
			return 1721
		case heading(i):
			return 20
		case i <= 19:
			return 250
		}
		return 0
	}
	fixedBytes, free := 0, 0
	for i := 1; i <= 106; i++ {
		if n := fixed(i); n > 0 {
			fixedBytes += n + 1
		} else {
			free++
		}
	}
	rest := (total-fixedBytes)/free - 1
	spare := total - fixedBytes - free*(rest+1)
	for i := 1; i <= 106; i++ {
		n := fixed(i)
		if n == 0 {
			n = rest
			if i == 106 {
				n += spare
			}
		}
		prefix := "- bullet " + strconv.Itoa(i) + " "
		if heading(i) {
			prefix = "## heading " + strconv.Itoa(i) + " "
		}
		fixture = append(fixture, padded(prefix, n))
	}
	body := strings.Join(fixture, "\n") + "\n"
	if len(body) != total {
		t.Fatalf("fixture is %d bytes, want %d", len(body), total)
	}
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	for _, want := range []string{"operator_memory_over:", "48995 bytes, budget 4000", "18 of 106 lines shown", "largest: 66=1721, ", "split it, see the secondhand skill", "Operator memory is over budget"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "operator_memory_truncated") || len(out) > 6000 {
		t.Fatalf("orient is %d bytes or names the old field:\n%s", len(out), out)
	}
	got := shownMemory(out)
	if len(got) != 18 {
		t.Fatalf("%d memory lines shown, want 18", len(got))
	}
	for i, l := range got {
		if l != fixture[i] {
			t.Fatalf("shown line %d is not whole fixture line %d", i, i+1)
		}
	}
	if strings.Index(out, "operator_memory[") > strings.Index(out, "operator_memory_over:") {
		t.Fatalf("operator_memory must come first:\n%s", out)
	}
}

func TestSplitCoreIsPrintedWholeWithTheTopicIndex(t *testing.T) {
	st, home := setup(t)
	var core []string
	for i := range 11 {
		core = append(core, padded("- rule "+strconv.Itoa(i)+" [topic"+strconv.Itoa(i%7)+"] ", 208))
	}
	core[0] = "# Operator memory"
	body := strings.Join(core, "\n") + "\n"
	if pad := 2299 - len(body); pad > 0 {
		core[10] += strings.Repeat("y", pad)
		body = strings.Join(core, "\n") + "\n"
	}
	if len(body) != 2299 {
		t.Fatalf("core is %d bytes", len(body))
	}
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "memory", "operator")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var rows []string
	for i := range 7 {
		name := "topic" + strconv.Itoa(i) + ".md"
		text := "# topic" + strconv.Itoa(i) + ": when to read it\n" + strings.Repeat("- verbatim line\n", i+1)
		if i == 3 {
			text += padded("- big ", 48995-len(text)-1) + "\n"
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, "  "+name+","+strconv.FormatInt(fi.Size(), 10)+","+toon.Value("topic"+strconv.Itoa(i)+": when to read it"))
	}
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if strings.Contains(out, "operator_memory_over") || strings.Contains(out, "operator_topics_more") || len(out) > 6000 {
		t.Fatalf("split core flagged or too big (%d):\n%s", len(out), out)
	}
	if got := shownMemory(out); strings.Join(got, "\n")+"\n" != body {
		t.Fatalf("core not printed byte for byte:\n%s", out)
	}
	want := "operator_topics[7]{file,bytes,title}:\n" + strings.Join(rows, "\n") + "\n"
	if !strings.Contains(out, want) {
		t.Fatalf("orient missing\n%s\nin\n%s", want, out)
	}
	if !strings.Contains(out, ",48995,") {
		t.Fatalf("big topic size missing:\n%s", out)
	}
}

func TestTopicIndexIsCappedAndTitlesClipped(t *testing.T) {
	st, home := setup(t)
	writeTopics(t, home, 14, "t")
	long := "# " + strings.Repeat("long title ", 20) + "\n"
	if err := os.WriteFile(filepath.Join(home, "memory", "operator", "t100.md"), []byte(long), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	for _, want := range []string{"operator_topics[12]{file,bytes,title}:\n  t100.md,", "\n  t111.md,", "operator_topics_more: 12 of 14 shown; list memory/operator/\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "t112.md") || strings.Contains(out, "t113.md") {
		t.Fatalf("more than 12 rows:\n%s", out)
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "  t100.md,") {
			if title := strings.TrimPrefix(l, "  t100.md,"+strconv.Itoa(len(long))+","); len(title) > 50 || !strings.HasSuffix(title, "…") {
				t.Fatalf("title %q is not cut to 50 bytes", title)
			}
		}
	}
}

func TestOrientIgnoresATopicFolderItCannotRead(t *testing.T) {
	st, home := setup(t)
	dir := filepath.Join(home, "memory", "operator")
	if err := os.WriteFile(dir, []byte("not a folder\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil || strings.Contains(doc.String(), "operator_topics") {
		t.Fatalf("regular file: err %v:\n%s", err, doc)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	writeTopics(t, home, 2, "t")
	if err := os.Chmod(dir, 0); err != nil {
		t.Skip("chmod unavailable:", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("folder stays readable with mode 000 here")
	}
	doc, err = Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil || strings.Contains(doc.String(), "operator_topics") || !strings.Contains(doc.String(), "operator_memory[") {
		t.Fatalf("mode 000: err %v:\n%s", err, doc)
	}
}

func TestOverLineSaysSplitOnlyWhenTheCoreIsOverBudget(t *testing.T) {
	st, home := setup(t)
	var lines []string
	for i := range 5 {
		lines = append(lines, padded("- rule "+strconv.Itoa(i)+" ", 600))
	}
	core := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(core), 0o644); err != nil {
		t.Fatal(err)
	}
	b := DefaultBudget
	b.Bytes = 2000
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, b)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if shown := len(shownMemory(out)); shown == 0 || shown == 5 {
		t.Fatalf("%d of 5 lines shown, want the size cap to cut some:\n%s", shown, out)
	}
	for _, want := range []string{"operator_memory_over: \"3005 bytes, budget 4000;", "within budget, cut by the output size cap"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "split it") || strings.Contains(out, "over budget") {
		t.Fatalf("a core within budget is told to split:\n%s", out)
	}

	big := core + strings.Repeat("- more "+strings.Repeat("y", 400)+"\n", 3)
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err = Build(context.Background(), st, home, "", true, true, Turn{}, b)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"split it, see the secondhand skill", "Operator memory is over budget"} {
		if !strings.Contains(doc.String(), want) {
			t.Fatalf("orient missing %q:\n%s", want, doc)
		}
	}
}

func TestBytesOverBudgetWithEveryLineShownIsNotOver(t *testing.T) {
	st, home := setup(t)
	core := "- rule one\n- rule two\n" + strings.Repeat("\n", 4100)
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(core), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if strings.Contains(out, "operator_memory_over") || strings.Contains(out, "over budget") || len(shownMemory(out)) != 2 {
		t.Fatalf("a core with every line shown is flagged:\n%s", out)
	}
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

func TestShortListsAParkEvent(t *testing.T) {
	st, _ := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	a, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, a.ID, state.StatusActive)
	since, _ := st.LastEventSeq(ctx)
	if _, err := st.Transition(ctx, a.ID, state.StatusInbox, state.TransitionOpts{Note: "paused"}); err != nil {
		t.Fatal(err)
	}
	doc, err := Short(ctx, st, since, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if !strings.Contains(out, "tasks: inbox=1 active=0 done=0 abandoned=0\n") || !strings.Contains(out, ","+"task.inbox,t1\n") {
		t.Fatalf("short = \n%s", out)
	}
}
