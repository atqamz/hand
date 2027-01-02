package cli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

func accountStart(fx *attemptFixture, task string, extra ...string) []string {
	args := []string{"attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief}
	return append(append(args, extra...), task)
}

func TestAttemptStartUsesTheChosenAccount(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	h := fx.h
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": t.TempDir(), "personal": t.TempDir()}, "codex": {"personal": t.TempDir()}})
	has(t, "account default", h.ok("account", "default"), "claude: default\n", "codex: default\n")
	next := 0
	start := func(account string, args []string) {
		t.Helper()
		next++
		ref := "a" + strconv.Itoa(next)
		has(t, "start "+ref, h.ok(args...), "attempt: "+ref+"\n", "account: "+account+"\n")
		has(t, "show "+ref, h.ok("attempt", "show", ref), "account: "+strings.Fields(account)[0]+"\n")
		harnessName, model := "claude", "sonnet"
		if i := slices.Index(args, "--harness"); i >= 0 && i+1 < len(args) {
			harnessName = args[i+1]
		}
		if i := slices.Index(args, "--model"); i >= 0 && i+1 < len(args) {
			model = args[i+1]
		}
		label := harnessName
		if name := strings.Fields(account)[0]; name != "default" {
			label = harnessName + " (" + name + ")"
		}
		has(t, "list "+ref, h.ok("attempt", "list", "--limit", "1"), ref+",t1,"+label+","+model+",running")
		h.ok("attempt", "stop", ref)
		h.ok("attempt", "clean", ref)
	}
	continued := func(extra ...string) []string {
		return append(append([]string{"attempt", "start", "--prompt-file", fx.brief}, extra...), "t1")
	}

	start("default", accountStart(fx, "t1"))
	has(t, "set", h.ok("account", "default", "claude", "personal"), "status: set\n")
	has(t, "set again", h.ok("account", "default", "claude", "personal"), "status: unchanged\n")
	start("personal (fleet default)", accountStart(fx, "t1"))
	h.ok("account", "default", "--project", "app", "claude", "work")
	has(t, "account default", h.ok("account", "default"), "claude: personal\n", "app,claude,work")
	start("work (project default)", accountStart(fx, "t1"))
	start("personal (--account)", accountStart(fx, "t1", "--account", "personal"))
	start("personal (continued a4)", continued("--continue", "a4"))
	start("default (--account)", continued("--continue", "a4", "--account", "default"))
	start("default (continued a6)", continued("--continue", "a6"))
	codexCache(t, h)
	start("default", continued("--continue", "a4", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low"))
	has(t, "clear", h.ok("account", "default", "--project", "app", "claude", "--clear"), "status: cleared\n")
	start("personal (fleet default)", accountStart(fx, "t1"))

	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--project", "nope", "claude", "work"}, 3, "project nope"},
		{[]string{"opencode", "work"}, 2, "claude or codex"},
		{[]string{"claude", "nope"}, 2, `no claude account "nope"; known: default, personal, work`},
		{[]string{"claude"}, 2, "give HARNESS ACCOUNT"},
	} {
		if _, errOut, code := h.run(append([]string{"account", "default"}, tc.args...)...); code != tc.code || !strings.Contains(errOut, tc.want) {
			t.Errorf("account default %q: exit %d: %s", tc.args, code, errOut)
		}
	}
}

func TestALaterHandsAccountsAreSkippedAndNeverUsed(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	h := fx.h
	fakebin.Install(t, h.vars["PATH"], "omp", "args", map[string]string{"out": filepath.Join(t.TempDir(), "args")})
	fakebin.Install(t, h.vars["PATH"], "claude", "account", map[string]string{"log": filepath.Join(t.TempDir(), "calls"), "var": "CLAUDE_CONFIG_DIR"})
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "signed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	folder, err := json.Marshal(work)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.vars["SECONDHAND_HOME"], "accounts.json"), fmt.Appendf(nil, `{"omp":{"work":{"folder":%s}},"claude":{"work":%s}}`, folder, folder), 0o600); err != nil {
		t.Fatal(err)
	}
	has(t, "account", h.ok("account"), "claude,work,", "skipped: omp (this Hand does not know it)\n")
	only := newHarness(t)
	if err := os.WriteFile(filepath.Join(only.vars["SECONDHAND_HOME"], "accounts.json"), []byte(`{"omp":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out := only.ok("account")
	has(t, "only skipped entries", out, "accounts: 0\n", "skipped: omp")
	lacks(t, "only skipped entries", out, "example of the file")
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	omp := []string{"attempt", "start", "--harness", "omp", "--model", "gpt", "--effort", "low", "--prompt-file", fx.brief, "t1"}
	for project, clear := range map[string][]string{"": nil, "app": {"--project", "app"}} {
		if _, err := st.SetAccountDefault(t.Context(), project, "omp", "work"); err != nil {
			t.Fatal(err)
		}
		args := append(append([]string{"account", "default"}, clear...), "omp")
		if _, errOut, code := h.run(omp...); code != 3 || !strings.Contains(errOut, "omp (work) and this Hand does not know omp accounts") || !strings.Contains(errOut, strings.Join(args, " ")+" --clear") {
			t.Errorf("start on a default of %q: exit %d: %s", project, code, errOut)
		}
		if _, errOut, code := h.run(append(args, "work")...); code != 2 || !strings.Contains(errOut, "claude or codex") {
			t.Errorf("set a default of %q: exit %d: %s", project, code, errOut)
		}
		has(t, "clear", h.ok(append(args, "--clear")...), "status: cleared\n")
	}
	if _, err := st.SetAccountDefault(t.Context(), "", "later", "work"); err != nil {
		t.Fatal(err)
	}
	has(t, "account default", h.ok("account", "default"), "codex: default\nlater: work\n")
	has(t, "clear a later harness", h.ok("account", "default", "later", "--clear"), "status: cleared\n")
	has(t, "claude", h.ok(accountStart(fx, "t1", "--account", "work")...), "account: work (--account)\n")
}

func TestAttemptStartRefusesAnAccountItCannotUse(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	h := fx.h
	signed, out, gone := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "gone")
	if err := os.WriteFile(filepath.Join(signed, "signed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fakebin.Install(t, h.vars["PATH"], "claude", "account", map[string]string{"log": filepath.Join(t.TempDir(), "calls"), "var": "CLAUDE_CONFIG_DIR"})
	listed := map[string]string{"signed": signed, "out": out, "gone": gone}
	writeAccounts(t, h, map[string]map[string]string{"claude": listed})
	refused := func(what string, code int, args []string, wants ...string) {
		t.Helper()
		stdout, errOut, got := h.run(args...)
		if got != code {
			t.Errorf("%s: exit %d, want %d: %s%s", what, got, code, stdout, errOut)
		}
		has(t, what, errOut, wants...)
	}
	refused("unknown", 2, accountStart(fx, "t1", "--account", "nope"), `account nope (--account)`, `no claude account "nope"; known: default, gone, out, signed`)
	refused("no folder", 3, accountStart(fx, "t1", "--account", "gone"), "claude (gone) has no folder; `hand account` shows how to sign it in")
	refused("no folder, forced", 3, accountStart(fx, "t1", "--account", "gone", "--anyway"), "claude (gone) has no folder")
	refused("signed out", 3, accountStart(fx, "t1", "--account", "out"), "claude (out) is not signed in; `hand account` shows how to sign it in, or pass --anyway")
	refused("empty", 2, accountStart(fx, "t1", "--account", ""), "--account needs a name")
	refused("another harness", 2, []string{"attempt", "start", "--harness", "agy", "--model", "gemini-3.8-flash-low", "--prompt-file", fx.brief, "--account", "signed", "t1"}, "--account is only for claude and codex, not agy")

	h.ok("account", "default", "--project", "app", "claude", "signed")
	writeAccounts(t, h, map[string]map[string]string{"claude": {"out": out}})
	refused("a removed default", 2, accountStart(fx, "t1"), "account signed (project default)", `no claude account "signed"`)
	if err := os.WriteFile(filepath.Join(h.vars["SECONDHAND_HOME"], "accounts.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("a faulty file", 2, accountStart(fx, "t1"), "account signed (project default)", "accounts.json")
	if _, _, code := h.run("attempt", "show", "a1"); code == 0 {
		t.Fatal("a refused start left an attempt")
	}

	writeAccounts(t, h, map[string]map[string]string{"claude": listed})
	stdout, errOut, code := h.run(accountStart(fx, "t1", "--account", "out", "--anyway")...)
	if code != 0 {
		t.Fatalf("signed out with --anyway: exit %d: %s", code, errOut)
	}
	has(t, "signed out with --anyway", stdout+errOut, "account: out (--account)\n", "claude (out) is not signed in")
}

func TestAWorkerRunsInTheFolderOfItsAccount(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	h := fx.h
	work, personal, other := t.TempDir(), t.TempDir(), t.TempDir()
	envOut := filepath.Join(t.TempDir(), "env")
	fakebin.Install(t, h.vars["PATH"], "claude", "env", map[string]string{"out": envOut, "version": "2.1.354 (Claude Code)"})
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work, "personal": personal}})
	fx.rt.env = append(fx.rt.env, "ANTHROPIC_API_KEY=not-a-key", "CLAUDE_CONFIG_DIR="+other, "ANTHROPIC_CONFIG_DIR=")
	for i, tc := range []struct{ account, folder, config, key string }{
		{"work", work, filepath.Join(work, "anthropic"), ""},
		{"personal", personal, filepath.Join(personal, "anthropic"), ""},
		{"default", other, "", "not-a-key"},
	} {
		h.ok(accountStart(fx, "t1", "--account", tc.account)...)
		eventually(t, func() bool { return envWritten(envOut) })
		env, _ := readScratchEnv(t, envOut)
		if env["CLAUDE_CONFIG_DIR"] != tc.folder || env["ANTHROPIC_CONFIG_DIR"] != tc.config || env["ANTHROPIC_API_KEY"] != tc.key {
			t.Errorf("%s: CLAUDE_CONFIG_DIR=%q ANTHROPIC_CONFIG_DIR=%q ANTHROPIC_API_KEY=%q", tc.account, env["CLAUDE_CONFIG_DIR"], env["ANTHROPIC_CONFIG_DIR"], env["ANTHROPIC_API_KEY"])
		}
		if err := os.Remove(envOut); err != nil {
			t.Fatal(err)
		}
		eventually(t, func() bool { return strings.Contains(h.ok("attempt", "show", "a"+strconv.Itoa(i+1)), "status: exited") })
	}
}

func TestALimitOnOneAccountLeavesTheOtherStartable(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	h := fx.h
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": t.TempDir(), "personal": t.TempDir()}})
	h.ok(accountStart(fx, "t1", "--account", "work")...)
	until := h.clock().Add(3 * time.Hour).UTC()
	if err := openStore(t, h).NoteAttemptLimited(context.Background(), 1, "You've hit your limit (~"+until.Format(time.RFC3339)+")", "anthropic", until); err != nil {
		t.Fatal(err)
	}
	has(t, "orient", h.ok("orient"), "account", "work")
	h.ok("task", "add", "app", "Second")
	h.ok("task", "start", "t2")
	_, errOut, code := h.run(accountStart(fx, "t2", "--account", "work")...)
	if code != 2 || strings.Contains(errOut, "personal") {
		t.Fatalf("a start on the limited account: exit %d: %s", code, errOut)
	}
	has(t, "refusal", errOut, "claude (work) is at its usage limit", "Hand does not move work to another account", "--anyway")
	has(t, "the default account", h.ok(accountStart(fx, "t2")...), "account: default\n", "status: running\n")
}

func TestARefusalInTheWorkersPaneIsRecorded(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		prepare    func(fx *attemptFixture, folder string) []string
	}{
		{"faulty file", "; start step: accounts.json is faulty while CLAUDE_CONFIG_DIR or CODEX_HOME is set in the worker's pane", func(fx *attemptFixture, folder string) []string {
			if err := os.WriteFile(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "accounts.json"), []byte("{"), 0o600); err != nil {
				fx.h.t.Fatal(err)
			}
			fx.rt.env = append(fx.rt.env, "CLAUDE_CONFIG_DIR="+folder)
			return nil
		}},
		{"folder gone", "; start step: the folder of claude (work) is gone", func(fx *attemptFixture, folder string) []string {
			fx.rt.set(func(rt *fakeRuntime) { rt.onCreate = func(createCall) { _ = os.RemoveAll(folder) } })
			return []string{"--account", "work"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			folder := t.TempDir()
			writeAccounts(t, fx.h, map[string]map[string]string{"claude": {"work": folder}})
			fx.h.ok(accountStart(fx, "t1", tc.prepare(fx, folder)...)...)
			eventually(t, func() bool {
				fx.rt.mu.Lock()
				defer fx.rt.mu.Unlock()
				return exited(fx.rt.terms[0])
			})
			has(t, "show", fx.h.ok("attempt", "show", "a1"), tc.want)
		})
	}
}

func TestAReaderRunsOnItsAccount(t *testing.T) {
	t.Parallel()
	fx := newReaderFixture(t, nil)
	work := t.TempDir()
	writeAccounts(t, fx.h, map[string]map[string]string{"claude": {"work": work}})
	fx.rt.env = append(fx.rt.env, "ANTHROPIC_API_KEY=not-a-key")
	out := fx.h.ok(fx.args("--reader", "--input", fx.input("one.txt", "first"), "--account", "work")...)
	has(t, "start", out, "account: work (--account)\n")
	fx.cleaned(1)
	b, err := os.ReadFile(fx.seen)
	if err != nil {
		t.Fatal(err)
	}
	var seen readerSeen
	if err := json.Unmarshal(b, &seen); err != nil {
		t.Fatal(err)
	}
	if seen.Config != work || slices.Contains(seen.Env, "ANTHROPIC_API_KEY") || fx.attempt(1).Account != "work" {
		t.Fatalf("CLAUDE_CONFIG_DIR = %q, account %q, env %v", seen.Config, fx.attempt(1).Account, seen.Env)
	}
}

func TestAReaderThatCannotUseItsAccountReportsStuck(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		prepare func(fx *readerFixture, folder string) []string
	}{
		{"faulty file", func(fx *readerFixture, folder string) []string {
			if err := os.WriteFile(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "accounts.json"), []byte("{"), 0o600); err != nil {
				fx.h.t.Fatal(err)
			}
			fx.rt.env = append(fx.rt.env, "CLAUDE_CONFIG_DIR="+folder)
			return nil
		}},
		{"folder gone", func(fx *readerFixture, folder string) []string {
			writeAccounts(fx.h.t, fx.h, map[string]map[string]string{"claude": {"work": folder}})
			fx.rt.set(func(rt *fakeRuntime) { rt.onCreate = func(createCall) { _ = os.RemoveAll(folder) } })
			return []string{"--account", "work"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newReaderFixture(t, nil)
			extra := tc.prepare(fx, t.TempDir())
			fx.h.ok(fx.args(append([]string{"--reader", "--input", fx.input("one.txt", "first")}, extra...)...)...)
			fx.cleaned(1)
			rows := fx.reports()
			if len(rows) != 1 || !strings.Contains(rows[0].Body, "its account cannot be used") {
				t.Fatalf("reports = %+v", rows)
			}
			if _, err := os.Stat(fx.seen); err == nil {
				t.Fatal("claude ran although its account could not be used")
			}
		})
	}
}

func TestARunnerNeverStartsAnotherAccountThanTheOneAsked(t *testing.T) {
	p := joinRunner(t)
	h, m := p.host.h, p.machine.h
	log := startRunner(t, m)
	eventually(t, func() bool { return strings.Contains(h.ok("runner", "list"), "laptop,connected") })
	m.ok("runner", "project", "add", "app", p.checkout)
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.SetAccountDefault(t.Context(), "", "omp", "work"); err != nil {
		t.Fatal(err)
	}
	omp := []string{"attempt", "start", "--runner", "laptop", "--harness", "omp", "--model", "gpt", "--effort", "low", "--prompt-file", p.host.brief, "t1"}
	if out, errOut, code := h.run(omp...); code != 3 || !strings.Contains(errOut, "does not know omp accounts") {
		t.Fatalf("a default of a later Hand on a runner: exit %d: %s%s\n%s", code, out, errOut, log())
	}
	work := append(slices.Clone(p.start[:len(p.start)-1]), "--account", "work", "t1")
	out, errOut, code := h.run(work...)
	if code == 0 || !strings.Contains(errOut, "this runner's accounts.json cannot give claude (work)") {
		t.Fatalf("a name the runner does not have: exit %d: %s%s\n%s", code, out, errOut, log())
	}
	eventually(t, func() bool { return strings.Contains(h.ok("attempt", "show", "a1"), "status: failed") })

	folder := t.TempDir()
	fakebin.Install(t, m.vars["PATH"], "claude", "account", map[string]string{"log": filepath.Join(t.TempDir(), "calls"), "var": "CLAUDE_CONFIG_DIR"})
	for i, unusable := range []string{filepath.Join(folder, "gone"), folder} {
		writeAccounts(t, m, map[string]map[string]string{"claude": {"work": unusable}})
		out, errOut, code := h.run(work...)
		if code == 0 || !strings.Contains(errOut, "claude (work) is not signed in on this runner") {
			t.Fatalf("a start in %s: exit %d: %s%s\n%s", unusable, code, out, errOut, log())
		}
		eventually(t, func() bool {
			return strings.Contains(h.ok("attempt", "show", "a"+strconv.Itoa(i+2)), "status: failed")
		})
	}
	if err := os.WriteFile(filepath.Join(folder, "signed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writeAccounts(t, m, map[string]map[string]string{"claude": {"work": folder}})
	has(t, "start", h.ok(work...), "account: work (--account)\n", "status: running")
	sent := p.machine.rt.lastSent().Command
	if i := slices.Index(sent, "--account-folder"); i < 0 || sent[i+1] != folder {
		t.Fatalf("the runner's worker = %q, want the folder %s", sent, folder)
	}
}
