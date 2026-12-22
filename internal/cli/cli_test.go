package cli_test

import (
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/sidecar"
)

func TestVersionPrintsTOON(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	if got, want := h.ok("version"), "version: 0.16.0\nchannel: source\ncommit: unknown\nschema: 41\nluvus: 0.14.3\niroh: "+sidecar.Version+"\n"; got != want {
		t.Fatalf("version = %q, want %q", got, want)
	}
}

func TestVersionNamesItsBuild(t *testing.T) {
	version, channel, commit := cli.Version, cli.Channel, cli.Commit
	t.Cleanup(func() { cli.Version, cli.Channel, cli.Commit = version, channel, commit })
	cli.Version, cli.Channel, cli.Commit = "0.9.0", "edge", "0123456789abcdef0123"
	if got, want := newHarness(t).ok("version"), "version: 0.9.0\nchannel: edge\ncommit: 0123456789ab\nschema: 41\nluvus: 0.14.3\niroh: "+sidecar.Version+"\n"; got != want {
		t.Fatalf("version = %q, want %q", got, want)
	}
}

func TestUnknownCommandIsUsageError(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	_, errOut, code := h.run("frobnicate")
	if code != 2 || !strings.Contains(errOut, `unknown command "frobnicate"`) {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestNoCommandIsUsageError(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	if _, _, code := h.run(); code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
}

func TestHelpFlagPrintsFlagsAndExitsZero(t *testing.T) {
	t.Parallel()
	for _, flag := range []string{"-h", "--help"} {
		h := newHarness(t)
		out, errOut, code := h.run("init", flag)
		if code != 0 || errOut != "" || !strings.HasPrefix(out, "usage: hand init [flags]\n") || !strings.Contains(out, "  -") {
			t.Fatalf("%s: code=%d stdout=%q stderr=%q", flag, code, out, errOut)
		}
	}
}

func TestGroupHelpPrintsUsageAndExitsZero(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	for _, group := range []string{"attempt", "companion", "decision", "fleet", "history", "inbox", "luvus", "mcp", "plan", "pr", "project", "report", "skills", "supervisor", "task"} {
		for _, word := range []string{"-h", "--help", "help"} {
			out, errOut, code := h.run(group, word)
			if code != 0 || errOut != "" || !strings.HasPrefix(out, "usage: hand "+group+" SUBCOMMAND; subcommands: ") || !strings.HasSuffix(out, "\n") {
				t.Fatalf("%s %s: code=%d stdout=%q stderr=%q", group, word, code, out, errOut)
			}
		}
	}
}

func TestRootVersionFlagPrintsVersion(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	out, errOut, code := h.run("--version")
	if code != 0 || errOut != "" || out != h.ok("version") {
		t.Fatalf("--version: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestFlagsAfterPositionalArguments(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	h.ok("task", "add", "hand", "Fix login")
	h.ok("report", "add", "--task", "t1", "--status", "done", "--text", "hello")
	for _, tc := range []struct {
		name, before, after string
	}{
		{"task show", "task show --full t1", "task show t1 --full"},
		{"plan show", "plan show --full t1", "plan show t1 --full"},
		{"report show", "report show --full r1", "report show r1 --full"},
	} {
		want := h.ok(strings.Fields(tc.before)...)
		if got := h.ok(strings.Fields(tc.after)...); got != want {
			t.Fatalf("%s: after = %q, before = %q", tc.name, got, want)
		}
	}
}
