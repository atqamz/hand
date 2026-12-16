package cli_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeMCPSet(t *testing.T, h *harness, name string) {
	t.Helper()
	dir := filepath.Join(h.home, "mcp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func withTask(t *testing.T) *harness {
	t.Helper()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Fix login")
	return h
}

func withStartedTask(t *testing.T) *harness {
	t.Helper()
	h := withTask(t)
	h.ok("task", "start", "t1")
	return h
}

func withReport(t *testing.T) *harness {
	t.Helper()
	h := withTask(t)
	h.ok("report", "add", "--task", "t1", "--status", "done", "--text", "hello")
	return h
}

func withDecision(t *testing.T, start bool) *harness {
	t.Helper()
	h := withTask(t)
	if start {
		h.ok("task", "start", "t1")
	}
	h.ok("decision", "ask", "t1", "Keep it?")
	return h
}

func withPlan(t *testing.T) *harness {
	t.Helper()
	h := withTask(t)
	h.ok("plan", "set", "--body", "1. do it", "t1")
	return h
}

func withTwoTasks(t *testing.T) *harness {
	t.Helper()
	h := withTask(t)
	h.ok("task", "add", "hand", "Second")
	return h
}

func TestParseServedCommandsAcceptFlagsAndDoubleDash(t *testing.T) {
	t.Parallel()
	planFile := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(planFile, []byte("1. from a file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setFile := filepath.Join(t.TempDir(), "set.json")
	if err := os.WriteFile(setFile, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	questionFile := filepath.Join(t.TempDir(), "question.txt")
	if err := os.WriteFile(questionFile, []byte("Keep it?\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := gitRepo(t)
	for _, tc := range []struct {
		name          string
		setup         func(*testing.T) *harness
		before, after func(*harness) []string
		wantCode      int
		wantText      string
	}{
		{
			name:  "task add",
			setup: withTask,
			before: func(*harness) []string {
				return []string{"task", "add", "--goal", "users log in", "--parent", "t1", "hand", "Fix login"}
			},
			after: func(*harness) []string {
				return []string{"task", "add", "hand", "Fix login", "--goal", "users log in", "--parent", "t1"}
			},
			wantCode: 0, wantText: "status: inbox",
		},
		{
			name:  "task parent",
			setup: withTwoTasks,
			before: func(*harness) []string {
				return []string{"task", "parent", "--parent", "t1", "t2"}
			},
			after: func(*harness) []string {
				return []string{"task", "parent", "t2", "--parent", "t1"}
			},
			wantCode: 0, wantText: "parent: t1",
		},
		{
			name:  "task edit",
			setup: withTask,
			before: func(*harness) []string {
				return []string{"task", "edit", "--title", "New title", "t1"}
			},
			after: func(*harness) []string {
				return []string{"task", "edit", "t1", "--title", "New title"}
			},
			wantCode: 0, wantText: "status: edited",
		},
		{
			name:  "task show",
			setup: withTask,
			before: func(*harness) []string {
				return []string{"task", "show", "--full", "t1"}
			},
			after: func(*harness) []string {
				return []string{"task", "show", "t1", "--full"}
			},
			wantCode: 0, wantText: "task: t1",
		},
		{
			name:  "task start double dash",
			setup: withTask,
			before: func(*harness) []string {
				return []string{"task", "start", "--", "t1"}
			},
			after: func(*harness) []string {
				return []string{"task", "start", "t1"}
			},
			wantCode: 0, wantText: "status: active",
		},
		{
			name:  "task done",
			setup: withStartedTask,
			before: func(*harness) []string {
				return []string{"task", "done", "--deliverable", "/tmp/out.pdf", "t1"}
			},
			after: func(*harness) []string {
				return []string{"task", "done", "t1", "--deliverable", "/tmp/out.pdf"}
			},
			wantCode: 0, wantText: "status: done",
		},
		{
			name:  "task abandon double dash",
			setup: withTask,
			before: func(*harness) []string {
				return []string{"task", "abandon", "--", "t1"}
			},
			after: func(*harness) []string {
				return []string{"task", "abandon", "t1"}
			},
			wantCode: 0, wantText: "status: abandoned",
		},
		{
			name:  "task park",
			setup: withStartedTask,
			before: func(*harness) []string {
				return []string{"task", "park", "--note", "waiting", "t1"}
			},
			after: func(*harness) []string {
				return []string{"task", "park", "t1", "--note", "waiting"}
			},
			wantCode: 0, wantText: "status: inbox",
		},
		{
			name:  "plan set body",
			setup: withTask,
			before: func(*harness) []string {
				return []string{"plan", "set", "--body", "1. do it", "t1"}
			},
			after: func(*harness) []string {
				return []string{"plan", "set", "t1", "--body", "1. do it"}
			},
			wantCode: 0, wantText: "plan: p1",
		},
		{
			name:  "plan set body file",
			setup: withTask,
			before: func(*harness) []string {
				return []string{"plan", "set", "--body-file", planFile, "t1"}
			},
			after: func(*harness) []string {
				return []string{"plan", "set", "t1", "--body-file", planFile}
			},
			wantCode: 0, wantText: "plan: p1",
		},
		{
			name:  "plan show",
			setup: withPlan,
			before: func(*harness) []string {
				return []string{"plan", "show", "--full", "t1"}
			},
			after: func(*harness) []string {
				return []string{"plan", "show", "t1", "--full"}
			},
			wantCode: 0, wantText: "plan: p1",
		},
		{
			name:  "report show",
			setup: withReport,
			before: func(*harness) []string {
				return []string{"report", "show", "--full", "r1"}
			},
			after: func(*harness) []string {
				return []string{"report", "show", "r1", "--full"}
			},
			wantCode: 0, wantText: "report: r1",
		},
		{
			name:  "history search trailing flag",
			setup: withTask,
			before: func(*harness) []string {
				return []string{"history", "search", "--who", "task", "Fix"}
			},
			after: func(*harness) []string {
				return []string{"history", "search", "Fix", "--who", "task"}
			},
			wantCode: 0, wantText: "login",
		},
		{
			name:  "decision ask trailing flag",
			setup: withTask,
			before: func(*harness) []string {
				return []string{"decision", "ask", "--file", questionFile, "t1"}
			},
			after: func(*harness) []string {
				return []string{"decision", "ask", "t1", "--file", questionFile}
			},
			wantCode: 0, wantText: "decision: d1",
		},
		{
			name:  "report ack",
			setup: withReport,
			before: func(*harness) []string {
				return []string{"report", "ack", "--by", "sup", "r1"}
			},
			after: func(*harness) []string {
				return []string{"report", "ack", "r1", "--by", "sup"}
			},
			wantCode: 0, wantText: "acked_by: sup",
		},
		{
			name:  "decision answer",
			setup: func(t *testing.T) *harness { return withDecision(t, false) },
			before: func(*harness) []string {
				return []string{"decision", "answer", "--by", "sup", "d1", "yes"}
			},
			after: func(*harness) []string {
				return []string{"decision", "answer", "d1", "yes", "--by", "sup"}
			},
			wantCode: 0, wantText: "status: answered",
		},
		{
			name:  "decision withdraw double dash",
			setup: func(t *testing.T) *harness { return withDecision(t, false) },
			before: func(*harness) []string {
				return []string{"decision", "withdraw", "--", "d1"}
			},
			after: func(*harness) []string {
				return []string{"decision", "withdraw", "d1"}
			},
			wantCode: 0, wantText: "status: withdrawn",
		},
		{
			name:  "decision show double dash",
			setup: func(t *testing.T) *harness { return withDecision(t, false) },
			before: func(*harness) []string {
				return []string{"decision", "show", "--", "d1"}
			},
			after: func(*harness) []string {
				return []string{"decision", "show", "d1"}
			},
			wantCode: 0, wantText: "decision: d1",
		},
		{
			name: "project add double dash",
			setup: func(t *testing.T) *harness {
				h := newHarness(t)
				h.ok("init")
				return h
			},
			before: func(*harness) []string {
				return []string{"project", "add", "--", "app", repo}
			},
			after: func(*harness) []string {
				return []string{"project", "add", "app", repo}
			},
			wantCode: 0, wantText: "project: app",
		},
		{
			name: "project trust double dash",
			setup: func(t *testing.T) *harness {
				h := newHarness(t)
				h.ok("init")
				h.ok("project", "add", "app", repo)
				return h
			},
			before: func(*harness) []string {
				return []string{"project", "trust", "--", "app"}
			},
			after: func(*harness) []string {
				return []string{"project", "trust", "app"}
			},
			wantCode: 0, wantText: "project: app",
		},
		{
			name:  "project note double dash",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"project", "note", "--", "hand", "Remember this"}
			},
			after: func(*harness) []string {
				return []string{"project", "note", "hand", "Remember this"}
			},
			wantCode: 0, wantText: "project: hand",
		},
		{
			name:  "project notes double dash",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"project", "notes", "--", "hand"}
			},
			after: func(*harness) []string {
				return []string{"project", "notes", "hand"}
			},
			wantCode: 0, wantText: "notes: no notes",
		},
		{
			name:  "project scripts double dash",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"project", "scripts", "--", "hand"}
			},
			after: func(*harness) []string {
				return []string{"project", "scripts", "hand"}
			},
			wantCode: 0, wantText: "scripts: no reusable scripts",
		},
		{
			name:  "wake cancel double dash",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"wake", "cancel", "--", "w1"}
			},
			after: func(*harness) []string {
				return []string{"wake", "cancel", "w1"}
			},
			wantCode: 3, wantText: "not found: timer w1",
		},
		{
			name: "mcp default",
			setup: func(t *testing.T) *harness {
				h := initWithProject(t)
				writeMCPSet(t, h, "web")
				return h
			},
			before: func(*harness) []string {
				return []string{"mcp", "default", "--project", "hand", "web"}
			},
			after: func(*harness) []string {
				return []string{"mcp", "default", "web", "--project", "hand"}
			},
			wantCode: 0, wantText: "status: set",
		},
		{
			name: "mcp check double dash",
			setup: func(t *testing.T) *harness {
				h := initWithProject(t)
				writeMCPSet(t, h, "web")
				return h
			},
			before: func(*harness) []string {
				return []string{"mcp", "check", "--", "web"}
			},
			after: func(*harness) []string {
				return []string{"mcp", "check", "web"}
			},
			wantCode: 0, wantText: "checked: 1",
		},
		{
			name:  "mcp stop double dash",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"mcp", "stop", "--", "browser"}
			},
			after: func(*harness) []string {
				return []string{"mcp", "stop", "browser"}
			},
			wantCode: 0, wantText: "service: not running",
		},
		{
			name:  "mcp serve trailing flag",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"mcp", "_serve", "--file", setFile, "wrong"}
			},
			after: func(*harness) []string {
				return []string{"mcp", "_serve", "wrong", "--file", setFile}
			},
			wantCode: 3, wantText: "declares no shared server wrong",
		},
		{
			name:  "fleet move double dash",
			setup: initWithProject,
			before: func(h *harness) []string {
				return []string{"fleet", "move", "--dry-run", h.home}
			},
			after: func(h *harness) []string {
				return []string{"fleet", "move", h.home, "--dry-run"}
			},
			wantCode: 3, wantText: "already this fleet's home",
		},
		{
			name: "fleet import",
			setup: func(t *testing.T) *harness {
				h := initWithProject(t)
				h.vars["SECONDHAND_HOME"] = t.TempDir()
				return h
			},
			before: func(*harness) []string {
				return []string{"fleet", "import", "--dry-run", "nosuchsrc", "INTO", "nosuchdst"}
			},
			after: func(*harness) []string {
				return []string{"fleet", "import", "nosuchsrc", "INTO", "nosuchdst", "--dry-run"}
			},
			wantCode: 2, wantText: "nosuchsrc",
		},
		{
			name:  "init trailing flag",
			setup: newHarness,
			before: func(*harness) []string {
				return []string{"init", "--name", strings.Repeat("x", 65), "fleet"}
			},
			after: func(*harness) []string {
				return []string{"init", "fleet", "--name", strings.Repeat("x", 65)}
			},
			wantCode: 2, wantText: "1-64 bytes",
		},
		{
			name:  "models trailing flag",
			setup: newHarness,
			before: func(*harness) []string {
				return []string{"models", "--refresh", "bogus"}
			},
			after: func(*harness) []string {
				return []string{"models", "bogus", "--refresh"}
			},
			wantCode: 2, wantText: `harness "bogus"`,
		},
		{
			name:  "attempt start trailing flag",
			setup: withTask,
			before: func(*harness) []string {
				return []string{"attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", "/nonexistent/missing.md", "t1"}
			},
			after: func(*harness) []string {
				return []string{"attempt", "start", "t1", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", "/nonexistent/missing.md"}
			},
			wantCode: 2, wantText: "missing.md",
		},
		{
			name:  "attempt show double dash",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"attempt", "show", "--", "a1"}
			},
			after: func(*harness) []string {
				return []string{"attempt", "show", "a1"}
			},
			wantCode: 2, wantText: "luvus not found on PATH",
		},
		{
			name:  "attempt send trailing flag",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"attempt", "send", "--text", "hi", "a1"}
			},
			after: func(*harness) []string {
				return []string{"attempt", "send", "a1", "--text", "hi"}
			},
			wantCode: 2, wantText: "luvus not found on PATH",
		},
		{
			name:  "attempt read trailing flag",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"attempt", "read", "--lines", "5", "a1"}
			},
			after: func(*harness) []string {
				return []string{"attempt", "read", "a1", "--lines", "5"}
			},
			wantCode: 2, wantText: "luvus not found on PATH",
		},
		{
			name:  "attempt keys trailing flag",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"attempt", "keys", "--revision", "0", "a1", "enter"}
			},
			after: func(*harness) []string {
				return []string{"attempt", "keys", "a1", "enter", "--revision", "0"}
			},
			wantCode: 2, wantText: "luvus not found on PATH",
		},
		{
			name:  "attempt stop double dash",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"attempt", "stop", "--", "a1"}
			},
			after: func(*harness) []string {
				return []string{"attempt", "stop", "a1"}
			},
			wantCode: 2, wantText: "luvus not found on PATH",
		},
		{
			name:  "attempt clean trailing flag",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"attempt", "clean", "--discard", "a1"}
			},
			after: func(*harness) []string {
				return []string{"attempt", "clean", "a1", "--discard"}
			},
			wantCode: 2, wantText: "luvus not found on PATH",
		},
		{
			name:  "attempt switch trailing flag",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"attempt", "switch", "--model", "bad model", "a1"}
			},
			after: func(*harness) []string {
				return []string{"attempt", "switch", "a1", "--model", "bad model"}
			},
			wantCode: 2, wantText: "opencode model",
		},
		{
			name:  "supervisor keys trailing flag",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"supervisor", "keys", "--revision", "0", "nope"}
			},
			after: func(*harness) []string {
				return []string{"supervisor", "keys", "nope", "--revision", "0"}
			},
			wantCode: 2, wantText: `key "nope" is not allowed`,
		},
		{
			name:  "skills remove trailing flag",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"skills", "remove", "--fleet", "../x"}
			},
			after: func(*harness) []string {
				return []string{"skills", "remove", "../x", "--fleet"}
			},
			wantCode: 2, wantText: `"../x" is not a skill name`,
		},
		{
			name:  "skills propose trailing flag",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"skills", "propose", "--fleet", "../x"}
			},
			after: func(*harness) []string {
				return []string{"skills", "propose", "../x", "--fleet"}
			},
			wantCode: 2, wantText: `"../x" is not a skill name`,
		},
		{
			name:  "luvus pin double dash",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"luvus", "pin", "--", "/nonexistent/luvus"}
			},
			after: func(*harness) []string {
				return []string{"luvus", "pin", "/nonexistent/luvus"}
			},
			wantCode: 2,
		},
		{
			name:  "attach double dash",
			setup: initWithProject,
			before: func(*harness) []string {
				return []string{"attach", "--", "bogus"}
			},
			after: func(*harness) []string {
				return []string{"attach", "bogus"}
			},
			wantCode: 2, wantText: "attach opens the supervisor or an attempt",
		},
		{
			name:  "task deliver double dash",
			setup: withStartedTask,
			before: func(*harness) []string {
				return []string{"task", "deliver", "--", "t1", "/tmp/out.pdf"}
			},
			after: func(*harness) []string {
				return []string{"task", "deliver", "t1", "/tmp/out.pdf"}
			},
			wantCode: 0, wantText: "task: t1",
		},
		{
			name:  "task attach double dash",
			setup: withTask,
			before: func(*harness) []string {
				return []string{"task", "attach", "--", "t1", "missing-file"}
			},
			after: func(*harness) []string {
				return []string{"task", "attach", "t1", "missing-file"}
			},
			wantCode: 2, wantText: "missing-file",
		},
		{
			name:  "task detach double dash",
			setup: withTask,
			before: func(*harness) []string {
				return []string{"task", "detach", "--", "t1", "missing-file"}
			},
			after: func(*harness) []string {
				return []string{"task", "detach", "t1", "missing-file"}
			},
			wantCode: 2, wantText: "missing-file",
		},
		{
			name: "unit trailing flag",
			setup: func(t *testing.T) *harness {
				if runtime.GOOS != "linux" {
					t.Skip("unit is linux-only")
				}
				return newHarness(t)
			},
			before: func(*harness) []string {
				return []string{"unit", "--addr", "127.0.0.1:9999", "board"}
			},
			after: func(*harness) []string {
				return []string{"unit", "board", "--addr", "127.0.0.1:9999"}
			},
			wantCode: 0, wantText: "Description=Hand board",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			run := func(args func(*harness) []string) (string, string, int, *harness) {
				h := tc.setup(t)
				out, errOut, code := h.run(args(h)...)
				return out, errOut, code, h
			}
			bOut, bErr, bCode, bh := run(tc.before)
			aOut, aErr, aCode, ah := run(tc.after)
			normalize := func(h *harness, s string) string {
				return strings.NewReplacer(h.home, "<HOME>", h.vars["SECONDHAND_HOME"], "<ROOT>").Replace(s)
			}
			bOut, bErr = normalize(bh, bOut), normalize(bh, bErr)
			aOut, aErr = normalize(ah, aOut), normalize(ah, aErr)
			if bOut != aOut || bErr != aErr || bCode != aCode {
				t.Fatalf("flags before = %d %q %q; after = %d %q %q", bCode, bOut, bErr, aCode, aOut, aErr)
			}
			if bCode != tc.wantCode {
				t.Fatalf("code = %d, want %d; out=%q err=%q", bCode, tc.wantCode, bOut, bErr)
			}
			if tc.wantText != "" && !strings.Contains(bOut+bErr, tc.wantText) {
				t.Fatalf("output = %q %q, want %q", bOut, bErr, tc.wantText)
			}
		})
	}
}

func TestMCPStopAcceptsDoubleDashName(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	out, errOut, code := h.run("mcp", "stop", "--", "browser")
	if code != 0 || errOut != "" || !strings.Contains(out, "service: not running") {
		t.Fatalf("mcp stop -- browser: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestMCPServeReadsNameAfterFlags(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	set := filepath.Join(t.TempDir(), "set.json")
	if err := os.WriteFile(set, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, errOut, code := h.run("mcp", "_serve", "wrong", "--file", set)
	if code != 3 || !strings.Contains(errOut, "declares no shared server wrong") {
		t.Fatalf("mcp _serve wrong --file: code=%d stderr=%q", code, errOut)
	}
}
