package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fakebin"
)

func publishExit(fx *attemptFixture, code int) {
	fx.rt.srv.Publish("terminal.exited", map[string]any{"pane_id": "2", "terminal_id": "term-1", "server_generation": "gen-1", "detail": map[string]any{"exit_code": code, "signal": nil}})
}

func TestWatcherRecordsWhyTheStartStepRefused(t *testing.T) {
	fx := newAttemptFixture(t)
	writeCodexSet(t, fx, "web", codexSetBody)
	fakebin.Install(t, fx.h.vars["PATH"], "codex", "fake", map[string]string{
		"on --version": "fake 1.0\n", "on debug": "", "on api": "", "on auth": "", "on login": "", "codexmcp": "1",
		"answer": `{"config":{},"layers":[{"name":{"type":"project"},"config":{"mcp_servers":{"tools":{"env":{"X-Repo":"` + codexSentinel + `"}}}}}]}`,
		"pidout": filepath.Join(fx.h.vars["PATH"], "pids"), "sleep": "300s",
	})
	startWatch(t, fx)
	startCodex(fx, "--mcp", "web")
	eventually(t, func() bool {
		fx.rt.mu.Lock()
		defer fx.rt.mu.Unlock()
		return exited(fx.rt.terms[0])
	})
	publishExit(fx, 2)
	eventually(t, func() bool { return woken(fx, "attempt.exited") })
	want := "; start step: the repository's .codex/config.toml gives env to server tools of the set: remove it there, or give the set's server another name"
	wake := fx.h.ok("wait", "--after", "0", "--timeout", "1ms")
	show := fx.h.ok("attempt", "show", "a1")
	for _, out := range []string{wake, show} {
		if !strings.Contains(out, want) || strings.Contains(out, codexSentinel) {
			t.Fatalf("wake = %q\nshow = %q", wake, show)
		}
	}
}

func TestEndReasonNamesAMissingHarnessProgram(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.rt.onCreate = func(call createCall) {
		program := harnessArgv(call.Command)[0]
		if err := os.Rename(program, program+".gone"); err != nil {
			t.Error(err)
		}
	}
	fx.start()
	eventually(t, func() bool {
		fx.rt.mu.Lock()
		defer fx.rt.mu.Unlock()
		return exited(fx.rt.terms[0])
	})
	want := "; start step: the harness program, or the interpreter it names, is missing"
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, want) {
		t.Fatalf("show = %q", show)
	}
}

func TestStartNoteNeverAddsTextTheWorkerWrote(t *testing.T) {
	t.Parallel()
	const hostile = "https://u:" + codexSentinel + "@host"
	for _, c := range []struct{ name, note, want string }{
		{"a name and a field", `{"why":"codex-extra","name":"` + hostile + `","field":"` + codexSentinel + `"}`, "; start step: codex lists a server with a field that the set did not give"},
		{"an unknown reason", `{"why":"` + codexSentinel + `"}`, ""},
		{"a variable", `{"why":"codex-env","name":"docs","variable":"` + codexSentinel + `"}`, "; start step: server docs needs an environment variable that is not set in the worker's pane"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			fx.rt.set(func(rt *fakeRuntime) { rt.marker, rt.runsIn = "1", t.TempDir() })
			fx.start()
			scratch := scratchOf(fx.h, fx.h.worktree("t1-a1"))
			eventually(t, func() bool { return exists(scratch) })
			if err := os.WriteFile(filepath.Join(scratch, "hand-start-failure.json"), []byte(c.note), 0o600); err != nil {
				t.Fatal(err)
			}
			out := fx.h.ok("attempt", "stop", "a1")
			if !strings.Contains(out, "root process already gone") || !strings.Contains(out, c.want) || (c.want == "") == strings.Contains(out, "start step") || strings.Contains(out, codexSentinel) {
				t.Fatalf("stop = %q", out)
			}
		})
	}
}
