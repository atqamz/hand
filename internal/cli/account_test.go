package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/flock"
	accounts "github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/proc"
	"github.com/atqamz/hand/internal/state"
)

func accountMain(args []string) int {
	p := fakebin.Params()
	fakebin.Append(p["log"], strings.Join(args, " "))
	if p["pids"] != "" {
		fakebin.Append(p["pids"], strconv.Itoa(os.Getpid()))
	}
	for _, name := range strings.Fields(p["keys"]) {
		if os.Getenv(name) != "" {
			return 0
		}
	}
	folder := os.Getenv(p["var"])
	wd, _ := os.Getwd()
	here, _ := os.Stat(wd)
	there, _ := os.Stat(folder)
	if !os.SameFile(here, there) || p["var"] == "CLAUDE_CONFIG_DIR" && os.Getenv("ANTHROPIC_CONFIG_DIR") != filepath.Join(folder, "anthropic") {
		return 0
	}
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(folder, "hold")); err != nil {
			break
		}
	}
	if _, err := os.Stat(filepath.Join(folder, "unreadable")); err == nil {
		return 2
	}
	if _, err := os.Stat(filepath.Join(folder, "signed")); err != nil {
		return 1
	}
	return 0
}

func writeAccounts(t *testing.T, h *harness, file map[string]map[string]string) {
	t.Helper()
	b, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.vars["SECONDHAND_HOME"], "accounts.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func rowState(out, row string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "  "+row+",") {
			return l[strings.LastIndex(l, ",")+1:]
		}
	}
	return ""
}

func TestAccountChecksEachFolderByItself(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	tools := t.TempDir()
	calls := filepath.Join(t.TempDir(), "calls")
	keys := map[string]string{
		"claude": "ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN CLAUDE_CODE_OAUTH_TOKEN ANTHROPIC_PROFILE ANTHROPIC_FEDERATION_RULE_ID ANTHROPIC_ORGANIZATION_ID CLAUDE_CODE_USE_BEDROCK CLAUDE_CODE_USE_VERTEX CLAUDE_CODE_USE_FOUNDRY CLAUDE_CODE_USE_MANTLE CLAUDE_CODE_USE_ANTHROPIC_AWS CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD ANTHROPIC_IDENTITY_TOKEN_FILE CLAUDE_SECURESTORAGE_CONFIG_DIR",
		"codex":  "CODEX_API_KEY CODEX_ACCESS_TOKEN",
	}
	for name, variable := range map[string]string{"claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME"} {
		fakebin.Install(t, tools, name, "account", map[string]string{"log": calls, "keys": keys[name], "var": variable})
		for _, key := range strings.Fields(keys[name]) {
			h.vars[key] = "1"
		}
	}
	h.vars["PATH"], h.vars["HOME"] = tools, t.TempDir()
	h.vars["ANTHROPIC_CONFIG_DIR"] = t.TempDir()

	out := h.ok("account")
	has(t, "account without the file", out, "accounts: 0\n", "accounts.json")

	signed, empty, other := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(signed, "signed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	typo := filepath.Join(t.TempDir(), "typo")
	writeAccounts(t, h, map[string]map[string]string{"claude": {"a": signed, "b": empty, "typo": typo}, "codex": {"c": other}})
	h.vars["CLAUDE_CONFIG_DIR"] = empty
	out = h.ok("account")
	for row, want := range map[string]string{"claude,a": "ok", "claude,b": "not signed in", "claude,typo": "no folder", "codex,c": "not signed in"} {
		if got := rowState(out, row); got != want {
			t.Errorf("%s = %q, want %q in %q", row, got, want, out)
		}
	}
	has(t, "account", out, "CLAUDE_CONFIG_DIR here names claude (b), so `default` means ~/.claude")
	if _, err := os.Stat(typo); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a wrong path was created: %v", err)
	}
	if got, _ := os.ReadFile(calls); strings.Count(string(got), "\n") != 3 {
		t.Fatalf("status calls = %q, want one for each folder that exists", got)
	}

	shell := t.TempDir()
	h.vars["HAND_ACCOUNT_PREVIOUS_CLAUDE_CONFIG_DIR"] = shell
	out = h.ok("account")
	has(t, "account inside a named one", out, "CLAUDE_CONFIG_DIR here names claude (b), so `default` means the folder that your shell had set")
	lacks(t, "account inside a named one", out, shell)
	delete(h.vars, "HAND_ACCOUNT_PREVIOUS_CLAUDE_CONFIG_DIR")

	if runtime.GOOS != "windows" {
		writeAccounts(t, h, map[string]map[string]string{"claude": {"d": filepath.Join(signed, "signed", "sub")}})
		has(t, "a folder that cannot be checked", h.ok("account"), "claude (d): not a directory")
	}

	writeAccounts(t, h, map[string]map[string]string{"claude": {"a": "relative"}})
	if _, errOut, code := h.run("account"); code == 0 || !strings.Contains(errOut, "not an absolute path") {
		t.Fatalf("a bad file: exit %d: %s", code, errOut)
	}
}

func TestDoctorAddsRowsOnlyForListedAccounts(t *testing.T) {
	fx := newDoctorFixture(t)
	plain, _, _ := fx.h.run("doctor")
	writeAccounts(t, fx.h, map[string]map[string]string{"claude": {"typo": filepath.Join(t.TempDir(), "typo"), "bad": "relative"}})
	out, _, _ := fx.h.run("doctor")
	before, rows := checkRows(t, plain), checkRows(t, out)
	added := slices.DeleteFunc(slices.Sorted(maps.Keys(rows)), func(name string) bool { _, had := before[name]; return had })
	if want := []string{"accounts", "signed in claude (typo)"}; !slices.Equal(added, want) {
		t.Fatalf("added rows = %q, want %q in %q", added, want, out)
	}
	if row := rows["accounts"]; row[0] != "fail" || !strings.Contains(row[1], "not an absolute path") {
		t.Fatalf("accounts = %q", row)
	}
	if row := rows["signed in claude (typo)"]; row[0] != "warn" || !strings.Contains(row[1], "no folder") {
		t.Fatalf("signed in claude (typo) = %q", row)
	}
	writeAccounts(t, fx.h, map[string]map[string]string{"claude": {"work": t.TempDir()}})
	fx.h.ok("account", "default", "claude", "work")
	writeAccounts(t, fx.h, map[string]map[string]string{"claude": {"other": t.TempDir()}})
	out, _, _ = fx.h.run("doctor")
	if row := checkRows(t, out)["accounts"]; row[0] != "warn" || !strings.Contains(out, "account default claude --clear") {
		t.Fatalf("a default that names a removed account = %q in %q", row, out)
	}
	st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), fx.h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	fx.h.ok("account", "default", "claude", "--clear")
	if _, err := st.SetAccountDefault(t.Context(), "", "later", "work"); err != nil {
		t.Fatal(err)
	}
	out, _, _ = fx.h.run("doctor")
	row := checkRows(t, out)["accounts"]
	has(t, "a default of a later Hand", row[1], "update Hand, or `hand account default later --clear`")
	lacks(t, "a default of a later Hand", row[1], "fix the file")
}

func TestAccountsFaultStopsEveryStart(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	h := fx.h
	root := h.vars["SECONDHAND_HOME"]
	h.vars["HAND_INSTALL_BASE"] = "http://127.0.0.1:1"
	startClaudeSupervisor(h)
	listed := t.TempDir()
	start := []string{"attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1"}
	starts := [][]string{
		start,
		{"supervisor", "switch", "--harness", "codex", "--model", "gpt-5.5", "--effort", "low"},
		{"watch"},
		{"board", "--addr", "127.0.0.1:0"},
		{"board", "start"},
		{"update", "--channel", "edge"},
		{"attempt", "_exec", "--", "true"},
		{"--home", h.home, "attempt", "_read", "a1"},
	}
	h.ok(start...)
	for name, file := range map[string]string{"not JSON": `{"claude":{"work":%q,}}`, "one refused entry": `{"claude":{"Work":%q}}`} {
		if err := os.WriteFile(filepath.Join(root, "accounts.json"), fmt.Appendf(nil, file, filepath.ToSlash(listed)), 0o600); err != nil {
			t.Fatal(err)
		}
		h.vars["CLAUDE_CONFIG_DIR"] = listed
		for _, args := range starts {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			_, errOut, code := h.runCtx(ctx, args...)
			cancel()
			if code != 3 || !strings.Contains(errOut, "accounts.json") || !strings.Contains(errOut, "unset CLAUDE_CONFIG_DIR") {
				t.Errorf("%s: %q: exit %d: %s", name, args, code, errOut)
			}
		}
		has(t, "the supervisor after a refused switch", h.ok("supervisor", "show"), "status: running", "harness: claude")
		h.ok("orient")
		h.ok("report", "add", "--attempt", "a1", "--status", "progress", "--text", name)
		if started, err := cli.EnsureWatcher(context.Background(), h.env(io.Discard, io.Discard), h.home, root, ""); started || err == nil || !strings.Contains(err.Error(), "accounts.json") {
			t.Errorf("%s: a new watcher: started %t, err %v", name, started, err)
		}
	}
	holdWatchLock(t, h.home)
	if _, err := cli.EnsureWatcher(context.Background(), h.env(io.Discard, io.Discard), h.home, root, ""); err != nil {
		t.Errorf("a watcher that runs: %v", err)
	}
	h.ok("attempt", "stop", "a1")
	h.ok("supervisor", "stop")
	delete(h.vars, "CLAUDE_CONFIG_DIR")
	has(t, "start without the variable", h.ok(start...), "status: running")
}

func TestRunKeepsAListedFolderVariable(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": folder}})
	h.vars["CLAUDE_CONFIG_DIR"] = folder
	has(t, "run", h.ok("run", "--", self, "__run_helper__", "getenv", "CLAUDE_CONFIG_DIR"), "CLAUDE_CONFIG_DIR="+folder+"\n")
}

func TestTheBoardReadsEachSignInThroughTheHarness(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	tools, signed, empty := t.TempDir(), t.TempDir(), t.TempDir()
	calls := filepath.Join(t.TempDir(), "calls")
	fakebin.Install(t, tools, "claude", "account", map[string]string{"log": calls, "var": "CLAUDE_CONFIG_DIR"})
	h.vars["PATH"], h.vars["HOME"], h.vars["USERPROFILE"] = tools, t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(signed, "signed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writeAccounts(t, h, map[string]map[string]string{"claude": {"a": signed, "b": empty, "c": filepath.Join(empty, "none")}})
	base, _ := startBoard(t, h, "127.0.0.1")
	fleetURL, token := fleetPage(t, base, h)
	res, _, got := hostAPI(t, "GET", fleetURL, "/accounts/logins", nil, "", []*http.Cookie{hostCookie(fleetURL, token)})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("logins = %d: %s", res.StatusCode, got)
	}
	var env struct {
		Data struct {
			Accounts []struct{ Name, State string }
		}
	}
	if err := json.Unmarshal([]byte(got), &env); err != nil {
		t.Fatal(err)
	}
	if want := "[{default not checked} {a ok} {b not signed in} {c no folder} {default not checked}]"; fmt.Sprint(env.Data.Accounts) != want {
		t.Fatalf("accounts = %v, want %s", env.Data.Accounts, want)
	}
	if ran, _ := os.ReadFile(calls); string(ran) != "auth status\nauth status\n" {
		t.Fatalf("calls = %q", ran)
	}
}

func TestTheBoardAddsAndSignsOutAnAccount(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	tools, home, calls := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "calls")
	for name, variable := range map[string]string{"claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME"} {
		fakebin.Install(t, tools, name, "account", map[string]string{"log": calls, "var": variable})
	}
	h.vars["PATH"], h.vars["HOME"], h.vars["USERPROFILE"] = tools, home, home
	accounts := filepath.Join(h.vars["SECONDHAND_HOME"], "accounts")
	for _, folder := range []string{"claude-work", "codex-work"} {
		if err := os.MkdirAll(filepath.Join(accounts, folder), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(accounts, folder, "signed"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base, _ := startBoard(t, h, "127.0.0.1")
	fleetURL, token := fleetPage(t, base, h)
	cookies := []*http.Cookie{hostCookie(fleetURL, token)}
	act := func(route, harness, account string, signOut bool, status int, want string) {
		t.Helper()
		body := map[string]any{"harness": harness, "account": account}
		if signOut {
			body["sign_out"] = true
		}
		if res, _, got := hostAPI(t, "POST", fleetURL, "/accounts/"+route, body, token, cookies); res.StatusCode != status || !strings.Contains(got, want) {
			t.Fatalf("%s %v = %d, want %d %q: %s", route, body, res.StatusCode, status, want, got)
		}
	}
	act("add", "claude", "work", false, http.StatusOK, `"name":"work"`)
	act("add", "claude", "new", false, http.StatusOK, `"state":"not checked"`)
	if res, _, got := hostAPI(t, "GET", fleetURL, "/accounts/logins", nil, "", cookies); res.StatusCode != http.StatusOK || !strings.Contains(got, `"state":"not signed in"`) {
		t.Fatalf("logins = %d: %s", res.StatusCode, got)
	}
	act("add", "codex", "work", false, http.StatusOK, `"receipt":"codex (work) is added"`)
	has(t, "hand account", h.ok("account"), "claude,work,", "claude,new,", "codex,work,")
	if err := os.Remove(filepath.Join(accounts, "claude-new")); err != nil {
		t.Fatal(err)
	}
	act("remove", "claude", "new", true, http.StatusOK, "it had no folder to sign out")
	act("remove", "claude", "work", true, http.StatusOK, "signed out and removed")
	if err := os.WriteFile(filepath.Join(accounts, "codex-work", "unreadable"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	act("remove", "codex", "work", true, http.StatusConflict, "could not be signed out")
	lacks(t, "the file after the removals", h.ok("account"), "claude")
	got, _ := os.ReadFile(calls)
	seen := map[string]int{}
	for _, call := range strings.Split(strings.TrimSpace(string(got)), "\n") {
		seen[call]++
	}
	if seen["auth logout"] != 1 || seen["logout"] != 1 || seen["auth status"] == 0 || seen["login status"] == 0 || len(seen) != 4 {
		t.Fatalf("calls = %v", seen)
	}
	if _, err := os.Stat(filepath.Join(accounts, "claude-work", "signed")); err != nil {
		t.Fatalf("the folder of a removed account: %v", err)
	}
}

func TestTheBoardEndsASignOutThatRunsOutOfTimeBeforeItKeepsTheAccount(t *testing.T) {
	h := newHarness(t)
	tools, folder := t.TempDir(), t.TempDir()
	pids := filepath.Join(t.TempDir(), "pids")
	fakebin.Install(t, tools, "claude", "account", map[string]string{"log": filepath.Join(t.TempDir(), "calls"), "pids": pids, "var": "CLAUDE_CONFIG_DIR"})
	h.vars["PATH"], h.vars["HOME"], h.vars["USERPROFILE"] = tools, t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "hold"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": folder}})
	setWait(t, &proc.Linger, 2*time.Second)
	setWait(t, &proc.Grace, 500*time.Millisecond)
	base, _ := startBoard(t, h, "127.0.0.1")
	fleetURL, token := fleetPage(t, base, h)
	res, _, got := hostAPI(t, "POST", fleetURL, "/accounts/remove", map[string]any{"harness": "claude", "account": "work", "sign_out": true}, token, []*http.Cookie{hostCookie(fleetURL, token)})
	if res.StatusCode != http.StatusConflict || !strings.Contains(got, "was stopped") {
		t.Fatalf("remove = %d: %s", res.StatusCode, got)
	}
	ran, err := os.ReadFile(pids)
	if err != nil {
		t.Fatal(err)
	}
	if pid, err := strconv.Atoi(strings.TrimSpace(string(ran))); err != nil || alive(pid) {
		t.Fatalf("the sign-out %q still runs while its account is back, %v", ran, err)
	}
	if err := os.Remove(filepath.Join(folder, "hold")); err != nil {
		t.Fatal(err)
	}
	has(t, "the accounts after a sign-out that ran out of time", h.ok("account"), "claude,work,")
}

func TestACheckThatWasOnlyStoppedIsNotTakenForOneThatHangs(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	tools, work, side := t.TempDir(), t.TempDir(), t.TempDir()
	log, hold := filepath.Join(t.TempDir(), "calls"), filepath.Join(work, "hold")
	fakebin.Install(t, tools, "claude", "account", map[string]string{"log": log, "var": "CLAUDE_CONFIG_DIR"})
	h.vars["PATH"], h.vars["HOME"], h.vars["USERPROFILE"] = tools, t.TempDir(), t.TempDir()
	for _, path := range []string{hold, filepath.Join(work, "signed"), filepath.Join(side, "signed")} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work, "side": side}})
	look := func(ctx context.Context, asked int) <-chan string {
		answer := make(chan string, 1)
		go func() {
			out, _, _ := h.runCtx(ctx, "account")
			answer <- out
		}()
		eventually(t, func() bool {
			got, err := os.ReadFile(log)
			return err == nil && strings.Count(string(got), "\n") >= asked
		})
		return answer
	}
	ctx, stop := context.WithCancel(t.Context())
	stopped := look(ctx, 2)
	stop()
	<-stopped
	again := look(t.Context(), 3)
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	if out := <-again; rowState(out, "claude,work") != "ok" {
		t.Fatalf("the check after a stopped one:\n%s", out)
	}
}

func TestAStatusCommandThatHangsIsNotStartedAgain(t *testing.T) {
	h := newHarness(t)
	tools, folder := t.TempDir(), t.TempDir()
	log, hold := filepath.Join(t.TempDir(), "calls"), filepath.Join(folder, "hold")
	fakebin.Install(t, tools, "claude", "account", map[string]string{"log": log, "var": "CLAUDE_CONFIG_DIR"})
	h.vars["PATH"], h.vars["HOME"], h.vars["USERPROFILE"] = tools, t.TempDir(), t.TempDir()
	for _, path := range []string{hold, filepath.Join(folder, "signed")} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": folder}})
	setWait(t, cli.SignInWait, time.Second)
	has(t, "the first look", h.ok("account"), "did not answer in 1s")
	has(t, "the second look", h.ok("account"), "an earlier check still runs")
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	setWait(t, cli.SignInWait, 10*time.Second)
	eventually(t, func() bool { return rowState(h.ok("account"), "claude,work") == "ok" })
	eventually(t, func() bool {
		got, err := os.ReadFile(log)
		return err == nil && string(got) == "auth status\nauth status\n"
	})
}

func TestAChoiceSaysThatItWaitsForARemoval(t *testing.T) {
	t.Parallel()
	for _, choice := range []string{"default", "spare"} {
		h := newHarness(t)
		h.ok("init")
		h.vars["HOME"] = t.TempDir()
		writeAccounts(t, h, map[string]map[string]string{"claude": {"work": t.TempDir()}})
		release, err := flock.Hold(filepath.Join(h.vars["SECONDHAND_HOME"], "accounts.json.lock"))
		if err != nil {
			t.Fatal(err)
		}
		free := sync.OnceFunc(release)
		t.Cleanup(free)
		said, ended := &syncBuffer{}, make(chan int, 1)
		go func() { ended <- cli.Run([]string{"account", choice, "claude", "work"}, h.env(io.Discard, said)) }()
		eventually(t, func() bool { return strings.Contains(said.String(), "waiting for another change") })
		free()
		if code := <-ended; code != 0 || strings.Count(said.String(), "\n") != 1 {
			t.Fatalf("account %s: exit %d: %s", choice, code, said)
		}
		if _, errOut, code := h.run("account", choice, "claude", "work"); code != 0 || errOut != "" {
			t.Fatalf("account %s without a removal: exit %d: %s", choice, code, errOut)
		}
	}
}

func TestAnAccountIsNotChosenWhileItIsRemoved(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	h.vars["HOME"] = t.TempDir()
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": t.TempDir()}})
	getenv := func(name string) string { return h.vars[name] }
	chosen := func() string {
		st, err := state.OpenRead(filepath.Join(h.home, "hand.db"))
		if err != nil {
			t.Error(err)
			return ""
		}
		defer st.Close()
		defaults, err := st.AccountDefaults(t.Context())
		if err != nil {
			t.Error(err)
		}
		return defaults.Named("", "claude")
	}
	removed, once := make(chan error, 1), false
	h.onGetenv = func(name string) {
		held, err := flock.Held(filepath.Join(h.vars["SECONDHAND_HOME"], "accounts.json.lock"))
		if name != "HOME" || once || err != nil {
			return
		}
		once = true
		remove := func() {
			removed <- accounts.RemoveAccount(getenv, "claude", "work", func(accounts.Account) error {
				if chosen() == "work" {
					return state.ErrConflict
				}
				return nil
			}, func(accounts.Account) error { return nil })
		}
		if held {
			go remove()
			return
		}
		remove()
	}
	h.ok("account", "default", "claude", "work")
	if err := <-removed; !errors.Is(err, state.ErrConflict) || chosen() != "work" {
		t.Fatalf("removal = %v while the fleet chose %q", err, chosen())
	}
}
