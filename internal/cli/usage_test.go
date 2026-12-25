package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func hasUsageRow(out, want string) bool {
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}

func seedUsage(t *testing.T, h *harness) int64 {
	t.Helper()
	ctx := context.Background()
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.AddProject(ctx, "hand", filepath.Join(t.TempDir(), "repo"), ""); err != nil {
		t.Fatal(err)
	}
	task, err := st.AddTask(ctx, "hand", "Fix login", "goal")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "claude", Model: "sonnet", Effort: "low", Argv: []string{"claude", "--session-id", "sess-1"}}, h.home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "1", TerminalID: "t", PaneID: "p", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	ended, err := st.EndAttempt(ctx, a.ID, state.AttemptExited, "done")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StoreUsage(ctx, state.Usage{Kind: state.UsageAttempt, ID: ended.ID, TaskID: task.ID, Model: "sonnet", EndedAt: ended.EndedAt, Input: 1000, CacheWrite: 100, CacheRead: 200, Output: 300}); err != nil {
		t.Fatal(err)
	}
	sup, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "opus", Effort: "high", Argv: []string{"claude"}, Session: "sup-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "1", TerminalID: "t", PaneID: "p", PID: 2, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	send, err := st.EndSupervisor(ctx, sup.ID, state.AttemptExited, "done")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StoreUsage(ctx, state.Usage{Kind: state.UsageSupervisor, ID: send.ID, Model: "opus", EndedAt: send.EndedAt, Input: 50, CacheWrite: 0, CacheRead: 0, Output: 6}); err != nil {
		t.Fatal(err)
	}
	return task.ID
}

func TestUsagePrintsStoredRows(t *testing.T) {
	h := newHarness(t)
	h.ok("init")
	seedUsage(t, h)

	out := h.ok("usage")
	for _, want := range []string{"a1", "worker", "sonnet", "1k", "300", "s1", "supervisor", "opus"} {
		if !strings.Contains(out, want) {
			t.Fatalf("usage = %q, want it to contain %q", out, want)
		}
	}

	out = h.ok("usage", "--by", "role")
	for _, want := range []string{"worker", "supervisor"} {
		if !strings.Contains(out, want) {
			t.Fatalf("usage --by role = %q, want %q", out, want)
		}
	}

	out = h.ok("usage", "--by", "model")
	for _, want := range []string{"sonnet", "opus"} {
		if !strings.Contains(out, want) {
			t.Fatalf("usage --by model = %q, want %q", out, want)
		}
	}

	out = h.ok("usage", "--by", "task")
	if !strings.Contains(out, "t1") || !strings.Contains(out, "supervisor") {
		t.Fatalf("usage --by task = %q", out)
	}

	out = h.ok("usage", "t1")
	if strings.Contains(out, "supervisor") || !strings.Contains(out, "a1") {
		t.Fatalf("usage t1 = %q", out)
	}

	out = h.ok("usage", "--since", "2026-09-26")
	if !strings.Contains(out, "a1") {
		t.Fatalf("usage --since = %q", out)
	}
	if out, _, code := h.run("usage", "--since", "2026-09-27"); code != 0 || strings.Contains(out, "a1") {
		t.Fatalf("usage --since future = %q (exit %d)", out, code)
	}
}

func TestUsageRejectsABadGroupingAndBadDate(t *testing.T) {
	h := newHarness(t)
	h.ok("init")
	if _, errOut, code := h.run("usage", "--by", "nope"); code != 2 || !strings.Contains(errOut, "task, model, role or account") {
		t.Fatalf("usage --by nope = exit %d, %q", code, errOut)
	}
	if _, errOut, code := h.run("usage", "--since", "not-a-date"); code != 2 || !strings.Contains(errOut, "YYYY-MM-DD") {
		t.Fatalf("usage --since bad = exit %d, %q", code, errOut)
	}
}

func TestTaskShowPrintsUsage(t *testing.T) {
	h := newHarness(t)
	h.ok("init")
	taskID := seedUsage(t, h)
	out := h.ok("task", "show", state.TaskRef(taskID))
	usage := field(out, "usage")
	if !strings.Contains(usage, "1k") || !strings.Contains(usage, "300") {
		t.Fatalf("task show usage = %q", usage)
	}
}

func TestAttemptStopStoresUsageThatSurvivesTranscriptRemoval(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	ctx := context.Background()
	ro, err := state.OpenRead(filepath.Join(fx.h.home, "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := ro.Attempt(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := ro.Close(); err != nil {
		t.Fatal(err)
	}
	var session string
	for i, arg := range a.Argv {
		if arg == "--session-id" && i+1 < len(a.Argv) {
			session = a.Argv[i+1]
		}
	}
	if session == "" {
		t.Fatalf("attempt argv = %q, want a --session-id", a.Argv)
	}
	wt := fx.h.worktree("t1-a1")
	transcriptPath := filepath.Join(fx.h.vars["HOME"], ".claude", "projects", nonAlnum.ReplaceAllString(wt, "-"), session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(transcriptPath), 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","timestamp":"2026-09-26T00:00:00Z","message":{"id":"m1","model":"sonnet","stop_reason":"end_turn","usage":{"input_tokens":7,"cache_creation_input_tokens":1,"cache_read_input_tokens":2,"output_tokens":3},"content":[{"type":"text","text":"x"}]}}` + "\n"
	if err := os.WriteFile(transcriptPath, []byte(line+line), 0o600); err != nil {
		t.Fatal(err)
	}
	const wantRow = "a1,worker,sonnet,7,1,2,3,13"
	const wantShow = `usage: "13 (input 7, cache write 1, cache read 2, output 3)"`
	if out := fx.h.ok("usage"); !hasUsageRow(out, wantRow) {
		t.Fatalf("usage before stop = %q, want row %q", out, wantRow)
	}
	if out := fx.h.ok("task", "show", "t1"); !strings.Contains(out, wantShow) {
		t.Fatalf("task show before stop = %q, want %q", out, wantShow)
	}
	fx.h.ok("attempt", "stop", "a1")
	if err := os.Remove(transcriptPath); err != nil {
		t.Fatal(err)
	}
	if out := fx.h.ok("usage"); !hasUsageRow(out, wantRow) {
		t.Fatalf("usage after stop and transcript removal = %q, want row %q", out, wantRow)
	}
	if out := fx.h.ok("task", "show", "t1"); !strings.Contains(out, wantShow) {
		t.Fatalf("task show after stop and transcript removal = %q, want %q", out, wantShow)
	}
	if out := fx.h.ok("usage", "--by", "role"); !hasUsageRow(out, "worker,7,1,2,3,13") {
		t.Fatalf("usage by role after stop = %q, want worker,7,1,2,3,13", out)
	}
}

func TestUsageShowsUnknownForEndedRunsWithoutNumbers(t *testing.T) {
	h := newHarness(t)
	h.ok("init")
	ctx := context.Background()
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddProject(ctx, "hand", filepath.Join(t.TempDir(), "repo"), ""); err != nil {
		t.Fatal(err)
	}
	task, err := st.AddTask(ctx, "hand", "No numbers", "goal")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "copilot", Model: "auto", Argv: []string{"copilot", "--session-id", "c"}}, h.home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "1", TerminalID: "t", PaneID: "p", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EndAttempt(ctx, a.ID, state.AttemptExited, "done"); err != nil {
		t.Fatal(err)
	}
	sup, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "opus", Effort: "high", Argv: []string{"claude"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "1", TerminalID: "t", PaneID: "p", PID: 2, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EndSupervisor(ctx, sup.ID, state.AttemptExited, "done"); err != nil {
		t.Fatal(err)
	}
	counted, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "claude", Model: "opus", Argv: []string{"claude"}}, h.home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AttemptRunning(ctx, counted.ID, state.Terminal{ServerGeneration: "1", TerminalID: "t", PaneID: "p", PID: 3, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EndAttempt(ctx, counted.ID, state.AttemptExited, "done"); err != nil {
		t.Fatal(err)
	}
	if err := st.StoreUsage(ctx, state.Usage{Kind: state.UsageAttempt, ID: counted.ID, TaskID: task.ID, Model: "opus", Input: 100}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	for by, want := range map[string][]string{
		"role":    {"total,unknown runs}", "worker,100,0,0,0,100,1", "supervisor,unknown,unknown,unknown,unknown,unknown,1"},
		"task":    {"total,unknown runs}", "t1,100,0,0,0,100,1", "supervisor,unknown,unknown,unknown,unknown,unknown,1"},
		"model":   {"total,unknown runs}", "auto,unknown,unknown,unknown,unknown,unknown,1", "opus,100,0,0,0,100,1"},
		"account": {"{harness,account,input,", "total,unknown runs}", "claude,default,100,0,0,0,100,1", ",unknown,unknown,unknown,unknown,unknown,1"},
	} {
		out := h.ok("usage", "--by", by)
		for _, part := range want {
			if !strings.Contains(out, part) {
				t.Fatalf("usage --by %s = %q, want %q", by, out, part)
			}
		}
	}
	if out := h.ok("task", "show", "t1"); field(out, "unknown runs") != "1" || !strings.HasPrefix(field(out, "usage"), "100 (input 100,") {
		t.Fatalf("task show = %q, want 100 tokens and 1 unknown run", out)
	}
	out := h.ok("usage")
	for _, want := range []string{
		"a1,worker,auto,unknown,unknown,unknown,unknown,unknown",
		"s1,supervisor,opus,unknown,unknown,unknown,unknown,unknown",
	} {
		if !hasUsageRow(out, want) {
			t.Fatalf("usage = %q, want row %q", out, want)
		}
	}
}

func TestUsageCountsAResumedSupervisorSessionOnce(t *testing.T) {
	h := newHarness(t)
	home := t.TempDir()
	h.vars["HOME"] = home
	h.ok("init")
	ctx := context.Background()
	session := "11111111-1111-4111-8111-111111111111"
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	sup, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "opus", Effort: "high", Argv: []string{"claude"}, Session: session})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "1", TerminalID: "t", PaneID: "p", PID: 2, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	ended, err := st.EndSupervisor(ctx, sup.ID, state.AttemptExited, "done")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StoreUsage(ctx, state.Usage{Kind: state.UsageSupervisor, ID: ended.ID, Model: "opus", EndedAt: ended.EndedAt, Input: 100}); err != nil {
		t.Fatal(err)
	}
	resumed, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "opus", Effort: "high", Argv: []string{"claude"}, Session: session})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, resumed.ID, state.Terminal{ServerGeneration: "1", TerminalID: "t2", PaneID: "p2", PID: 3, StartMarker: "m2"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".claude", "projects", "-fleet")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","timestamp":"2026-09-26T00:00:00Z","message":{"id":"m1","model":"claude-opus-5-5","stop_reason":"end_turn","usage":{"input_tokens":150,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0},"content":[{"type":"text","text":"x"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, session+".jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	out := h.ok("usage", "--by", "role")
	var supervisors []string
	for _, line := range strings.Split(out, "\n") {
		if row := strings.TrimSpace(line); strings.HasPrefix(row, "supervisor,") {
			supervisors = append(supervisors, row)
		}
	}
	if len(supervisors) != 1 || supervisors[0] != "supervisor,150,0,0,0,150" {
		t.Fatalf("usage by role = %q, want one supervisor row supervisor,150,0,0,0,150", out)
	}
}

func TestTaskShowPrintsUnknownWithoutNumbers(t *testing.T) {
	h := newHarness(t)
	h.ok("init")
	ctx := context.Background()
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.AddProject(ctx, "hand", filepath.Join(t.TempDir(), "repo"), ""); err != nil {
		t.Fatal(err)
	}
	task, err := st.AddTask(ctx, "hand", "No numbers", "goal")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "copilot", Model: "auto", Effort: "", Argv: []string{"copilot", "--session-id", "c"}}, h.home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "1", TerminalID: "t", PaneID: "p", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EndAttempt(ctx, a.ID, state.AttemptExited, "done"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	out := h.ok("task", "show", state.TaskRef(task.ID))
	if got := field(out, "usage"); got != "unknown" {
		t.Fatalf("task show usage = %q, want unknown", got)
	}
}
