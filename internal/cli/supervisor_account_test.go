package cli_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

func holdSession(t *testing.T, folder, session string) {
	t.Helper()
	path := filepath.Join(folder, "projects", "p", session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func onAccount(t *testing.T, rt *fakeRuntime, harness, folder string) []string {
	t.Helper()
	argv := rt.lastCreate().Command
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{exe, "supervisor", "_exec", "--account-harness", harness, "--account-folder", folder, "--"}
	if len(argv) <= len(want) || !slices.Equal(argv[:len(want)], want) {
		t.Fatalf("argv = %q, want a start in %s", argv, folder)
	}
	return argv[len(want):]
}

func onDefault(t *testing.T, rt *fakeRuntime) []string {
	t.Helper()
	argv := rt.lastCreate().Command
	if slices.Contains(argv, "_exec") {
		t.Fatalf("argv = %q, want no wrapper", argv)
	}
	return argv
}

func TestASupervisorKeepsItsAccount(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	work, personal := t.TempDir(), t.TempDir()
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work, "personal": personal}})
	h.ok("account", "default", "claude", "work")

	out := startClaudeSupervisor(h)
	has(t, "start", out, "account: work (fleet default)\n")
	session := onAccount(t, rt, "claude", work)[3]
	has(t, "show", h.ok("supervisor", "show"), "account: work\n")
	holdSession(t, work, session)

	h.ok("account", "default", "claude", "personal")
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	has(t, "model switch", h.ok("supervisor", "switch", "--model", "opus", "--effort", "high"), "switch: applied")
	if argv := onAccount(t, rt, "claude", work); !slices.Contains(argv, "--resume") || !slices.Contains(argv, session) {
		t.Fatalf("argv after a model switch = %q", argv)
	}
	h.ok("supervisor", "stop")
	has(t, "resume", h.ok("supervisor", "resume"), "account: work\n", "session: "+session)
	onAccount(t, rt, "claude", work)
	has(t, "show", h.ok("supervisor", "show"), "account: work\n")

	h.ok("supervisor", "stop")
	has(t, "a new supervisor", startClaudeSupervisor(h), "account: personal (fleet default)\n")
	onAccount(t, rt, "claude", personal)

	h.ok("supervisor", "stop")
	has(t, "--account default", h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--account", "default"), "account: default (--account)\n")
	session = onDefault(t, rt)[3]
	holdSession(t, filepath.Join(h.vars["HOME"], ".claude"), session)
	h.ok("supervisor", "stop")
	has(t, "resume on default", h.ok("supervisor", "resume"), "account: default\n")
	onDefault(t, rt)
}

func TestASupervisorIsNeverMovedToAnotherAccount(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	work, personal := t.TempDir(), t.TempDir()
	both := map[string]map[string]string{"claude": {"work": work, "personal": personal}}
	writeAccounts(t, h, both)
	start := []string{"supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low"}
	h.ok(append(start, "--account", "work")...)
	session := onAccount(t, rt, "claude", work)[3]
	h.ok("supervisor", "stop")
	h.ok("account", "default", "claude", "personal")
	created := len(rt.srv.Calls("terminal.backend.create"))
	refused := func(what string, code int, wants ...string) {
		t.Helper()
		out, errOut, got := h.run("supervisor", "resume")
		if got != code || len(rt.srv.Calls("terminal.backend.create")) != created {
			t.Fatalf("%s: exit %d, want %d with nothing started: %s%s", what, got, code, out, errOut)
		}
		has(t, what, errOut, wants...)
	}

	refused("no session in the folder", 3, "the folder of claude (work) holds no session "+session)
	holdSession(t, personal, session)
	holdSession(t, filepath.Join(h.vars["HOME"], ".claude"), session)
	refused("the session is in other folders only", 3, "holds no session "+session)
	holdSession(t, work, session)
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": t.TempDir(), "personal": personal}})
	refused("the name points elsewhere", 3, "holds no session "+session)
	broken := filepath.Join(t.TempDir(), "[work")
	if err := os.Mkdir(broken, 0o700); err != nil {
		t.Fatal(err)
	}
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": broken, "personal": personal}})
	refused("the folder cannot be searched", 3, "holds no session "+session)
	writeAccounts(t, h, map[string]map[string]string{"claude": {"personal": personal}})
	refused("the account is gone", 2, "account work", `no claude account "work"`)
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": filepath.Join(work, "gone")}})
	refused("no folder", 3, "claude (work) has no folder")
	writeAccounts(t, h, both)
	fakebin.Install(t, h.vars["PATH"], "claude", "account", map[string]string{"log": filepath.Join(t.TempDir(), "calls"), "var": "CLAUDE_CONFIG_DIR"})
	refused("signed out", 3, "claude (work) is not signed in")
}

func TestSupervisorStartRefusesAnAccountItCannotUse(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	signedOut := t.TempDir()
	fakebin.Install(t, h.vars["PATH"], "claude", "account", map[string]string{"log": filepath.Join(t.TempDir(), "calls"), "var": "CLAUDE_CONFIG_DIR"})
	writeAccounts(t, h, map[string]map[string]string{"claude": {"out": signedOut, "gone": filepath.Join(signedOut, "gone")}})
	start := []string{"supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low"}
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--account", "nope"}, 2, `no claude account "nope"; known: default, gone, out`},
		{[]string{"--account", ""}, 2, "--account needs a name"},
		{[]string{"--account", "gone", "--anyway"}, 3, "claude (gone) has no folder"},
		{[]string{"--account", "out"}, 3, "claude (out) is not signed in"},
	} {
		if out, errOut, code := h.run(append(start, tc.args...)...); code != tc.code || !strings.Contains(errOut, tc.want) {
			t.Errorf("start %q: exit %d: %s%s", tc.args, code, out, errOut)
		}
	}
	if n := len(rt.srv.Calls("terminal.backend.create")); n != 0 {
		t.Fatalf("a refused start created %d terminals", n)
	}
	h.ok(append(start, "--account", "out", "--anyway")...)
	onAccount(t, rt, "claude", signedOut)
}

func signOutClaude(t *testing.T, h *harness) {
	t.Helper()
	fakebin.Install(t, h.vars["PATH"], "claude", "fake", map[string]string{"on --version": "fake 1.0\n", "on -p": "", "on auth": "", "code auth": "1", "sleep": "300s"})
}

func TestAnywayResumesAndSwitchesASignedOutSupervisor(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	out := t.TempDir()
	signOutClaude(t, h)
	writeAccounts(t, h, map[string]map[string]string{"claude": {"out": out}})
	h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--account", "out", "--anyway")
	session := onAccount(t, rt, "claude", out)[3]
	holdSession(t, out, session)
	refused := func(args ...string) {
		t.Helper()
		created := len(rt.srv.Calls("terminal.backend.create"))
		stdout, errOut, code := h.run(args...)
		if code != 3 || len(rt.srv.Calls("terminal.backend.create")) != created {
			t.Fatalf("%q: exit %d, want 3 with nothing started: %s%s", args, code, stdout, errOut)
		}
		has(t, "refusal", errOut, "claude (out) is not signed in; `hand account` shows how to sign it in, or pass --anyway")
		lacks(t, "refusal", errOut, out)
	}
	continued := func() {
		t.Helper()
		if argv := onAccount(t, rt, "claude", out); !slices.Contains(argv, "--resume") || !slices.Contains(argv, session) {
			t.Fatalf("argv = %q, want the session %s", argv, session)
		}
	}

	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	refused("supervisor", "switch", "--model", "opus")
	lacks(t, "show", h.ok("supervisor", "show"), "switch")
	has(t, "switch", h.ok("supervisor", "switch", "--model", "opus", "--anyway"), "switch: applied")
	continued()

	rt.set(func(rt *fakeRuntime) { rt.status = "working" })
	has(t, "pending", h.ok("supervisor", "switch", "--model", "sonnet", "--anyway"), "switch: pending")
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	h.ok("supervisor", "send", "--text", "hello")
	has(t, "applied later", h.ok("supervisor", "show"), "harness: claude sonnet ")
	continued()

	h.ok("supervisor", "stop")
	refused("supervisor", "resume")
	has(t, "resume", h.ok("supervisor", "resume", "--anyway"), "status: running", "account: out\n")
	continued()
}

func TestAPendingSwitchStopsNothingWhenItsAccountIsGone(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	work := t.TempDir()
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work}})
	h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--account", "work")
	holdSession(t, work, onAccount(t, rt, "claude", work)[3])
	has(t, "switch", h.ok("supervisor", "switch", "--model", "opus"), "switch: pending")
	writeAccounts(t, h, map[string]map[string]string{"claude": {}})
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	out, errOut, code := h.run("supervisor", "send", "--text", "hello")
	if code != 2 {
		t.Fatalf("send: exit %d: %s%s", code, out, errOut)
	}
	has(t, "send", errOut, `no claude account "work"`, "supervisor switch --cancel")
	has(t, "show", h.ok("supervisor", "show"), "supervisor: s1", "status: running")
}

func TestASwitchThatCannotResumeSaysToStopFirst(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": t.TempDir()}})
	h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--account", "work")
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	_, errOut, code := h.run("supervisor", "switch", "--model", "opus")
	if code != 3 {
		t.Fatalf("switch: exit %d: %s", code, errOut)
	}
	has(t, "switch", errOut, "holds no session", "stop it first, then start a new conversation")
}

func TestAFreshSupervisorAfterAFleetMoveKeepsItsAccount(t *testing.T) {
	h, rt := newMovedSupervisorFixture(t)
	work := t.TempDir()
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work}})
	h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--account", "work")
	first := onAccount(t, rt, "claude", work)[3]
	h.ok("supervisor", "stop")
	moveSupervisorFleet(t, h)
	has(t, "resume", h.ok("supervisor", "resume"), "account: work\n", "fresh: ")
	if argv := onAccount(t, rt, "claude", work); slices.Contains(argv, first) {
		t.Fatalf("argv = %q, want a new session", argv)
	}
}

func TestAutoresumeNamesNoFolderOfAnAccount(t *testing.T) {
	setWait(t, cli.SettleQuiet, 10*time.Millisecond)
	for name, breaks := range map[string]func(t *testing.T, h *harness, work string){
		"signed out": func(t *testing.T, h *harness, _ string) { signOutClaude(t, h) },
		"no folder": func(t *testing.T, h *harness, work string) {
			writeAccounts(t, h, map[string]map[string]string{"claude": {"work": filepath.Join(work, "gone")}})
		},
		"faulty file": func(t *testing.T, h *harness, work string) {
			writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work, "other": work}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newEndedFixture(t, true)
			h, work := fx.h, t.TempDir()
			writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work}})
			h.ok("supervisor", "stop")
			h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--account", "work")
			holdSession(t, work, onAccount(t, fx.rt, "claude", work)[3])
			fx.watch(t)
			breaks(t, h, work)
			fx.crash(t)
			fx.pass(t, 5*time.Minute)
			log, _ := fx.stop()
			_, takenOver, _ := h.run("supervisor", "resume")
			alerts := alertRows(t, fx.attemptFixture)
			if len(alerts) != 1 {
				t.Fatalf("alerts = %+v", alerts)
			}
			has(t, "log", log, "autoresume: ", "`hand account`")
			has(t, "resume", takenOver, "`hand account`")
			has(t, "alert", alerts[0].Text, "claude (work) with `hand account`")
			for _, text := range []string{log, takenOver, alerts[0].Text} {
				lacks(t, name, text, work, filepath.Join(h.vars["SECONDHAND_HOME"], "accounts.json"))
			}
		})
	}
}

func TestSwitchingHarnessTakesTheFleetsAccount(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	codexCache(t, h)
	work, own := t.TempDir(), t.TempDir()
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work}, "codex": {"own": own}})
	h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--account", "work")
	h.ok("account", "default", "codex", "own")
	rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	switchTo := []string{"supervisor", "switch", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low"}

	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work}, "codex": {"own": filepath.Join(own, "gone")}})
	if _, errOut, code := h.run(switchTo...); code != 3 || !strings.Contains(errOut, "codex (own) has no folder") {
		t.Fatalf("switch to an account with no folder: exit %d: %s", code, errOut)
	}
	has(t, "show", h.ok("supervisor", "show"), "supervisor: s1", "account: work\n", "status: running")

	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work}, "codex": {"own": own}})
	fakebin.Install(t, h.vars["PATH"], "codex", "fake", map[string]string{"on --version": "fake 1.0\n", "on debug": "", "on login": "", "code login": "1", "codexmcp": "1", "sleep": "300s"})
	if _, errOut, code := h.run(switchTo...); code != 3 || !strings.Contains(errOut, "codex (own) is not signed in") || !strings.Contains(errOut, "or pass --anyway") {
		t.Fatalf("switch to a signed-out account: exit %d: %s", code, errOut)
	}
	has(t, "switch", h.ok(append(switchTo, "--anyway")...), "harness: codex", "account: own (fleet default)\n")
	onAccount(t, rt, "codex", own)
}

func TestTheSupervisorRunsInTheFolderOfItsAccount(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	work := t.TempDir()
	envOut := filepath.Join(t.TempDir(), "env")
	fakebin.Install(t, h.vars["PATH"], "claude", "env", map[string]string{"out": envOut, "version": "2.1.354 (Claude Code)"})
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work}})
	rt.env = append(rt.env, "SECONDHAND_HOME="+h.vars["SECONDHAND_HOME"], "ANTHROPIC_API_KEY=not-a-key", "CLAUDE_CONFIG_DIR=", "ANTHROPIC_CONFIG_DIR=")
	h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--account", "work")
	eventually(t, func() bool { return envWritten(envOut) })
	env, argv := readScratchEnv(t, envOut)
	if env["CLAUDE_CONFIG_DIR"] != work || env["ANTHROPIC_CONFIG_DIR"] != filepath.Join(work, "anthropic") || env["ANTHROPIC_API_KEY"] != "" || !slices.Contains(argv, "--session-id") {
		t.Fatalf("CLAUDE_CONFIG_DIR=%q ANTHROPIC_CONFIG_DIR=%q ANTHROPIC_API_KEY=%q argv=%q", env["CLAUDE_CONFIG_DIR"], env["ANTHROPIC_CONFIG_DIR"], env["ANTHROPIC_API_KEY"], argv)
	}
	if out, errOut, code := h.run("supervisor", "_exec", "--account-harness", "claude", "--account-folder", filepath.Join(work, "gone"), "--", "claude"); code != 3 || !strings.Contains(errOut, "the folder of the chosen account is gone") {
		t.Fatalf("_exec without its folder: exit %d: %s%s", code, out, errOut)
	}
}

func TestASupervisorsLimitHoldsItsAccountOnly(t *testing.T) {
	fx := newAttemptFixture(t)
	h := fx.h
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": t.TempDir()}})
	h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--account", "work")
	st := openStore(t, h)
	sup, ok, err := st.LiveSupervisor(context.Background())
	if err != nil || !ok || sup.Account != "work" {
		t.Fatalf("supervisor = %+v, %v, %v", sup, ok, err)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.status = claudeLimit, "idle" })
	stop := startWatch(t, fx, "--every", "30ms")
	eventually(t, func() bool {
		_, limited, err := st.ActiveLimit(context.Background(), "claude", "work")
		return err == nil && limited
	})
	stop()
	if _, limited, err := st.ActiveLimit(context.Background(), "claude", ""); err != nil || limited {
		t.Fatalf("limit on the default account = %v, %v", limited, err)
	}
	if _, errOut, code := h.run(accountStart(fx, "t1", "--account", "work")...); code != 2 || !strings.Contains(errOut, "claude (work) is at its usage limit") {
		t.Fatalf("start on the supervisor's account: exit %d: %s", code, errOut)
	}
	has(t, "the default account", h.ok(accountStart(fx, "t1")...), "status: running\n")
}

func TestATurnIsReadFromTheFolderOfItsAccount(t *testing.T) {
	t.Parallel()
	fx, _ := stallFleet(t, `,"stall":"off"`)
	h := fx.h
	work, own := t.TempDir(), t.TempDir()
	h.vars["CLAUDE_CONFIG_DIR"] = own
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work}})
	h.ok(accountStart(fx, "t1", "--account", "work")...)
	st := openStore(t, h)
	a, session := attemptAndSession(t, st, 1)
	holdSession(t, own, session)
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "done", cleanScreen })
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	stallTick(t, fx)
	h.advance(time.Minute)
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = claudeLimit })
	publishStates(fx, a.PaneID, "working", "done")
	eventually(t, func() bool { return count(t, st, "attempt.limited") == 1 })
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = cleanScreen })
	h.advance(time.Minute)
	publishStates(fx, a.PaneID, "working")
	appendClaudeIn(t, fx, work, session, "claude-sonnet-5-5", "", "Done")
	publishStates(fx, a.PaneID, "done")
	eventually(t, func() bool {
		_, limited, err := st.ActiveLimit(context.Background(), "claude", "work")
		return err == nil && !limited
	})
}

func holdUsage(t *testing.T, folder, session string, at time.Time, input int) {
	t.Helper()
	path := filepath.Join(folder, "projects", "p", session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","message":{"id":"m` + strconv.Itoa(input) + `","model":"claude-sonnet-5-5","usage":{"input_tokens":` + strconv.Itoa(input) + `,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":1},"content":[]}}` + "\n"
	if err := os.WriteFile(path, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUsageByAccountReadsEachRunFromItsFolder(t *testing.T) {
	fx := newAttemptFixture(t)
	h := fx.h
	work := t.TempDir()
	own := filepath.Join(h.vars["HOME"], ".claude")
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work}})
	h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--account", "work")
	h.ok(accountStart(fx, "t1")...)
	st := openStore(t, h)
	sup, ok, err := st.LiveSupervisor(context.Background())
	if err != nil || !ok {
		t.Fatalf("supervisor: %v, %v", ok, err)
	}
	_, session := attemptAndSession(t, st, 1)
	db, err := sql.Open("sqlite", filepath.Join(h.home, "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE attempt SET account = ''"); err != nil {
		t.Fatal(err)
	}
	h.advance(time.Minute)
	holdUsage(t, own, sup.Session, h.clock(), 999)
	holdUsage(t, work, sup.Session, h.clock(), 111)
	holdUsage(t, own, session, h.clock(), 222)
	has(t, "usage", h.ok("usage", "--by", "account"), "{harness,account,input,", "claude,work,111,0,0,1,", "claude,default,222,0,0,1,")
}

func TestRolloverKeepsTheSupervisorsAccount(t *testing.T) {
	for _, tc := range []struct {
		name, breaks string
	}{
		{"fresh session", ""},
		{"fresh session refused", "create"},
		{"signed out before the ask", "before"},
		{"account gone during the ask", "during"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newRolloverFixture(t, "")
			parent := t.TempDir()
			work := filepath.Join(parent, ".claude")
			both := map[string]map[string]string{"claude": {"work": work, "personal": t.TempDir()}}
			if err := os.Mkdir(work, 0o700); err != nil {
				t.Fatal(err)
			}
			writeAccounts(t, fx.h, both)
			fx.h.ok("supervisor", "stop")
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
			fx.h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--account", "work")
			fx.h.ok("account", "default", "claude", "personal")
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
			old := fx.session()
			eventually(t, func() bool {
				started, _ := os.ReadFile(filepath.Join(fx.h.vars["PATH"], "argv"))
				return strings.Contains(string(started), "--session-id "+old)
			})
			if err := writeContext(parent, old, 350000); err != nil {
				t.Fatal(err)
			}
			fx.writesNote()
			gone := func() {
				writeAccounts(t, fx.h, map[string]map[string]string{"claude": {"personal": both["claude"]["personal"]}})
			}
			switch tc.breaks {
			case "create":
				fx.duringAsk(func(rt *fakeRuntime, _ *state.Store) { rt.createFail, rt.createFails = "create_refused", 1 })
			case "before":
				fakebin.Install(t, fx.h.vars["PATH"], "claude", "account", map[string]string{"log": filepath.Join(parent, "calls"), "var": "CLAUDE_CONFIG_DIR"})
			case "during":
				fx.duringAsk(func(*fakeRuntime, *state.Store) { gone() })
			}
			stop := startWatch(t, fx.attemptFixture, "--every", "30ms")
			defer stop()
			switch tc.breaks {
			case "":
				fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.rolledOver(t)) == 1 })
				onAccount(t, fx.rt, "claude", work)
			case "create":
				fx.advanceUntil(t, 10*time.Minute, func() bool { return len(fx.supervisors(t)) == 4 && fx.runningSupervisor(t) })
				if argv := onAccount(t, fx.rt, "claude", work); !slices.Contains(argv, old) {
					t.Fatalf("argv = %q, want the old session back", argv)
				}
			default:
				fx.advanceUntil(t, 10*time.Minute, func() bool { return len(rolloverAlerts(fx.notify)) > 0 })
				want := map[string]string{"before": "claude (work) is not signed in", "during": `no claude account "work"`}[tc.breaks]
				has(t, "alert", strings.Join(rolloverAlerts(fx.notify), "\n"), want)
				sups := fx.supervisors(t)
				if len(sups) != 2 || !sups[1].Live() || sups[1].Session != old || (tc.breaks == "before") != (fx.asked() == 0) {
					t.Fatalf("asked %d times, supervisors = %+v", fx.asked(), sups)
				}
			}
			for _, s := range fx.supervisors(t)[1:] {
				if s.Account != "work" {
					t.Fatalf("supervisors = %+v", fx.supervisors(t))
				}
			}
		})
	}
}
