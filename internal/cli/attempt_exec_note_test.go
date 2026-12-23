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
	for _, harness := range []string{"claude", "codex"} {
		t.Run(harness, func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			fx.rt.onCreate = func(call createCall) {
				program := harnessArgv(call.Command)[0]
				if err := os.Rename(program, program+".gone"); err != nil {
					t.Error(err)
				}
			}
			if harness == "codex" {
				writeCodexSet(t, fx, "web", codexSetBody)
				startCodex(fx, "--mcp", "web")
			} else {
				fx.start()
			}
			eventually(t, func() bool {
				fx.rt.mu.Lock()
				defer fx.rt.mu.Unlock()
				return exited(fx.rt.terms[0])
			})
			want := "; start step: the harness program, or the interpreter it names, is missing"
			if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, want) {
				t.Fatalf("show = %q", show)
			}
		})
	}
}

func startWithoutRoot(t *testing.T, codex bool) (*attemptFixture, string) {
	t.Helper()
	fx := newAttemptFixture(t)
	fx.rt.set(func(rt *fakeRuntime) { rt.marker, rt.runsIn = "1", t.TempDir() })
	if codex {
		writeCodexSet(t, fx, "web", codexSetBody)
		startCodex(fx, "--mcp", "web")
	} else {
		fx.start()
	}
	fx.awaitWorker()
	scratch := scratchOf(fx.h, fx.h.worktree("t1-a1"))
	eventually(t, func() bool { return exists(scratch) })
	return fx, filepath.Join(scratch, "hand-start-failure.json")
}

func TestStartNoteNeverAddsTextTheWorkerWrote(t *testing.T) {
	t.Parallel()
	const hostile = "https://u:" + codexSentinel + "@host"
	const sentence = "; start step: "
	for _, c := range []struct {
		name, note, want string
		claude           bool
	}{
		{name: "a name and a field", note: `{"why":"codex-extra","name":"` + hostile + `","field":"` + codexSentinel + `"}`, want: sentence + "codex lists a server with a field that the set did not give"},
		{name: "a name outside the set", note: `{"why":"codex-unlisted","name":"run-this-now"}`, want: sentence + "codex does not list a server of the set"},
		{name: "a name of the set", note: `{"why":"codex-lacks","name":"docs","field":"url"}`, want: sentence + "codex lists server docs without url"},
		{name: "an exit number", note: `{"why":"codex-list","exit":4111}`, want: sentence + "codex mcp list failed; check the repository's"},
		{name: "an unknown reason", note: `{"why":"` + codexSentinel + `"}`},
		{name: "a variable", note: `{"why":"codex-env","name":"docs","variable":"` + codexSentinel + `"}`, want: sentence + "server docs needs an environment variable that is not set in the worker's pane"},
		{name: "a codex reason on another harness", note: `{"why":"codex-config"}`, claude: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx, path := startWithoutRoot(t, !c.claude)
			if err := os.WriteFile(path, []byte(c.note), 0o600); err != nil {
				t.Fatal(err)
			}
			out := fx.h.ok("attempt", "stop", "a1")
			if !strings.Contains(out, "root process already gone") || !strings.Contains(out, c.want) || (c.want == "") == strings.Contains(out, "start step") || strings.Contains(out, codexSentinel) || strings.Contains(out, "4111") {
				t.Fatalf("stop = %q", out)
			}
		})
	}
}

func TestStartNoteIsNotReadThroughALink(t *testing.T) {
	t.Parallel()
	fx, path := startWithoutRoot(t, false)
	target := filepath.Join(t.TempDir(), "note")
	if err := os.WriteFile(target, []byte(`{"why":"exec-denied"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skip(err)
	}
	if out := fx.h.ok("attempt", "stop", "a1"); !strings.Contains(out, "root process already gone") || strings.Contains(out, "start step") {
		t.Fatalf("stop = %q", out)
	}
}

func TestStartNoteIsNotAddedToAnInterruptedAttempt(t *testing.T) {
	t.Parallel()
	fx, path := startWithoutRoot(t, false)
	if err := os.WriteFile(path, []byte(`{"why":"exec-denied"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.rt.srv.SetGeneration("gen-2")
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "luvus server restarted") || strings.Contains(show, "start step") {
		t.Fatalf("show = %q", show)
	}
}
