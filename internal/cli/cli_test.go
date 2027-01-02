package cli_test

import (
	"runtime"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/sidecar"
)

func TestVersionPrintsTOON(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	if got, want := h.ok("version"), "version: 0.16.0\nchannel: source\ncommit: unknown\nschema: 51\nluvus: "+luvus.Tested+"\niroh: "+sidecar.Version+"\n"; got != want {
		t.Fatalf("version = %q, want %q", got, want)
	}
}

func TestVersionNamesItsBuild(t *testing.T) {
	version, channel, commit := cli.Version, cli.Channel, cli.Commit
	t.Cleanup(func() { cli.Version, cli.Channel, cli.Commit = version, channel, commit })
	cli.Version, cli.Channel, cli.Commit = "0.9.0", "edge", "0123456789abcdef0123"
	if got, want := newHarness(t).ok("version"), "version: 0.9.0\nchannel: edge\ncommit: 0123456789ab\nschema: 51\nluvus: "+luvus.Tested+"\niroh: "+sidecar.Version+"\n"; got != want {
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
	h := newHarness(t)
	h.ok("init")
	for name, args := range cli.Arguments {
		if name == "unit" && runtime.GOOS != "linux" {
			continue
		}
		for _, flag := range []string{"-h", "--help"} {
			out, errOut, code := h.run(append(strings.Fields(name), flag)...)
			if code != 0 || errOut != "" || !strings.HasPrefix(out, "usage: hand "+name+" [flags] "+args+"\n") {
				t.Fatalf("%s %s: code=%d stdout=%q stderr=%q", name, flag, code, out, errOut)
			}
		}
	}
	for command, want := range map[string]string{
		"-h":         "usage: hand [--home DIR] COMMAND; commands: ",
		"--help":     "usage: hand [--home DIR] COMMAND; commands: ",
		"help":       "usage: hand [--home DIR] COMMAND; commands: ",
		"wake help":  "usage: hand wake [flags] | list | cancel wN\n  -",
		"board help": "usage: hand board [flags] | start | stop\n  -",
		"watch help": "usage: hand watch [flags] | stop\n  -",
	} {
		out, errOut, code := h.run(strings.Fields(command)...)
		if code != 0 || errOut != "" || !strings.HasPrefix(out, want) {
			t.Fatalf("%s: code=%d stdout=%q stderr=%q", command, code, out, errOut)
		}
	}
}

func TestEveryCommandNamesItsArgumentsOrTakesNone(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	none := map[string]bool{}
	for _, name := range []string{
		"account",
		"board start",
		"board stop",
		"wake list",
		"watch stop",
		"version",
		"doctor",
		"orient",
		"update",
		"uninstall",
		"wait",
		"attempt gc",
		"attempt list",
		"attempt track",
		"companion link",
		"decision list",
		"fleet adopt",
		"fleet export",
		"fleet list",
		"fleet unlock",
		"history import",
		"inbox prune",
		"inbox size",
		"luvus show",
		"mcp list",
		"mcp status",
		"project list",
		"report add",
		"report list",
		"runner link",
		"runner list",
		"runner run",
		"runner status",
		"secret list",
		"skills list",
		"skills outdated",
		"supervisor force",
		"supervisor interrupt",
		"supervisor resume",
		"supervisor send",
		"supervisor show",
		"supervisor start",
		"supervisor stop",
		"supervisor switch",
		"task list",
	} {
		none[name] = true
	}
	var walk func(name string)
	walk = func(name string) {
		out, _, code := h.run(append(strings.Fields(name), "-h")...)
		if _, list, ok := strings.Cut(out, " SUBCOMMAND; subcommands: "); ok && code == 0 {
			for _, leaf := range strings.Split(strings.TrimSpace(list), ", ") {
				walk(name + " " + leaf)
			}
			return
		}
		if _, ok := cli.Arguments[name]; ok == none[name] {
			t.Errorf("%s: put it in one of the argument table and the list of commands without arguments", name)
		}
		delete(none, name)
	}
	_, list, _ := strings.Cut(strings.TrimSpace(h.ok("-h")), "; commands: ")
	inHandler := []string{"account default", "account fill", "account spare", "board start", "board stop", "wake cancel", "wake list", "watch stop"}
	for _, name := range append(strings.Split(list, ", "), inHandler...) {
		walk(name)
	}
	if len(none) != 0 {
		t.Errorf("listed as taking no argument, but no such command: %v", none)
	}
}

func TestGroupHelpPrintsUsageAndExitsZero(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	for _, group := range []string{"attempt", "companion", "decision", "fleet", "history", "inbox", "luvus", "mcp", "pr", "project", "report", "skills", "supervisor", "task"} {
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
		{"report show", "report show --full r1", "report show r1 --full"},
	} {
		want := h.ok(strings.Fields(tc.before)...)
		if got := h.ok(strings.Fields(tc.after)...); got != want {
			t.Fatalf("%s: after = %q, before = %q", tc.name, got, want)
		}
	}
}
