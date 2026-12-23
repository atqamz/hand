package orient

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/memory"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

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
	_, _, _ = st.Deliver(ctx, a.ID, "https://example.com/pr/1")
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
		"changed[1]{id,project,title,status,attempt,report,open_decisions}:\n" +
		"  t1,hand,Fix login,active,none,none,1\n" +
		"events[2]{seq,kind,task}:\n" +
		"  " + strconv.FormatInt(cursor, 10) + ",decision.asked,t1\n" +
		"  " + strconv.FormatInt(since+1, 10) + ",task.delivered,t1\n"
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
		"  t1,hand,Task 0,active,a1 running,r1 done,1\n",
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
		_, _, _ = st.Deliver(ctx, task.ID, "https://example.com/pr/"+strconv.Itoa(i))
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
