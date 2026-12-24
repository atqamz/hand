package cli_test

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

const (
	madeUp      = "made up/value+Zq7Kd2=&x"
	madeUpLines = "first-line-Qm4x9\nsecond-line-Vb8t3"
)

func secretProbeMain(args []string) int {
	p := fakebin.Params()
	if p["log"] != "" {
		env := os.Environ()
		slices.Sort(env)
		fakebin.Append(p["log"], "args="+strings.Join(args, "|")+"\n"+strings.Join(env, "\n"))
	}
	for _, name := range strings.Fields(p["show"]) {
		if v := os.Getenv(name); v != "" {
			fmt.Println("raw", v)
			fmt.Fprintln(os.Stderr, "b64", base64.StdEncoding.EncodeToString([]byte(v)))
			fmt.Println("url", url.QueryEscape(v))
		}
	}
	if p["echo"] != "" {
		_, _ = io.Copy(os.Stdout, os.Stdin)
	}
	if path := p["cat"]; path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return 1
		}
		fmt.Println("read", string(b))
	}
	if path := p["spawn"]; path != "" {
		child := exec.Command(path)
		child.Stdout = os.Stdout
		if err := child.Start(); err != nil {
			return 1
		}
	}
	if ready := p["ready"]; ready != "" {
		if err := os.WriteFile(ready, nil, 0o644); err != nil {
			return 1
		}
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline) && !fileExists(ready+".go"); time.Sleep(10 * time.Millisecond) {
		}
		if err := os.WriteFile(ready+".done", nil, 0o644); err != nil {
			return 1
		}
	}
	code, _ := strconv.Atoi(p["exit"])
	return code
}

func secretForms(value string) []string {
	forms := []string{value, url.QueryEscape(value), url.PathEscape(value)}
	for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
		forms = append(forms, enc.EncodeToString([]byte(value)))
	}
	if strings.Contains(value, "\n") {
		forms = append(forms, strings.Split(value, "\n")...)
	}
	return forms
}

func holdsSecret(s string) bool {
	for _, value := range []string{madeUp, madeUpLines} {
		for _, form := range secretForms(value) {
			if strings.Contains(s, form) {
				return true
			}
		}
	}
	return false
}

func safe(s string) string {
	if holdsSecret(s) {
		return "(an answer that holds a value)"
	}
	return s
}

func secretAdd(h *harness, name, value string) {
	h.t.Helper()
	tty, errTTY, in := h.tty, h.errTTY, h.in
	h.tty, h.errTTY, h.in = false, true, strings.NewReader(value+"\n")
	defer func() { h.tty, h.errTTY, h.in = tty, errTTY, in }()
	if _, errOut, code := h.run("secret", "add", name); code != 0 {
		h.t.Fatalf("secret add %s: exit %d: %s", name, code, safe(errOut))
	}
}

func operator(h *harness, args ...string) (string, string, int) {
	tty := h.tty
	h.tty = true
	defer func() { h.tty = tty }()
	return h.run(args...)
}

func secretAllow(h *harness, name, permission string) {
	h.t.Helper()
	if _, errOut, code := operator(h, "secret", "allow", name, permission); code != 0 {
		h.t.Fatalf("secret allow %s %s: exit %d: %s", name, permission, code, safe(errOut))
	}
}

func secretProbe(h *harness, params map[string]string) (dir, seen string) {
	h.t.Helper()
	dir, seen = h.t.TempDir(), filepath.Join(h.t.TempDir(), "seen")
	params["log"] = seen
	fakebin.Install(h.t, dir, "probe", "secretprobe", params)
	h.vars["PATH"] = dir
	return dir, seen
}

func runsSeen(t *testing.T, seen string) int {
	t.Helper()
	b, err := os.ReadFile(seen)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Count(string(b), "args=")
}

func secretRun(h *harness, env string, argv ...string) (string, string, int) {
	return h.run(append([]string{"secret", "run", "--env", env, "--reason", "smoke test", "--"}, argv...)...)
}

func secretSQL(t *testing.T, home, query string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "hand.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestSecretRunByName(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	_, seen := secretProbe(h, map[string]string{"show": "API_TOKEN", "exit": "7"})
	h.vars["LANG"], h.vars["OTHER_SETTING"] = "C.UTF-8", "kept back"
	secretAdd(h, "staging-api", madeUp)
	if out := h.ok("secret", "list"); !strings.Contains(out, "staging-api,\"\",set,ask,\"\"") {
		t.Fatalf("list = %s", safe(out))
	}

	out, _, code := secretRun(h, "API_TOKEN=staging-api", "probe", "a b")
	if code != 3 || !strings.Contains(out, "state: refused\nreason: needs-answer") || runsSeen(t, seen) != 0 {
		t.Fatalf("a secret at ask: exit %d, %d runs, %s", code, runsSeen(t, seen), safe(out))
	}
	secretAllow(h, "staging-api", "always")

	out, errOut, code := secretRun(h, "API_TOKEN=staging-api", "probe", "a b")
	if code != 7 || !strings.Contains(out, "use: u2\nstate: finished\nreason: exit\nexit: 7") || holdsSecret(out+errOut) || strings.Contains(out+errOut, "raw ") {
		t.Fatalf("run: exit %d, %s %s", code, safe(out), safe(errOut))
	}
	b, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{"args=a b\n", "\nAPI_TOKEN=" + madeUp + "\n", "\nLANG=C.UTF-8\n"} {
		if !strings.Contains(got+"\n", want) {
			t.Fatalf("the program did not get %s", safe(want))
		}
	}
	for _, kept := range []string{"OTHER_SETTING=", "SECONDHAND_HOME=", "HAND_"} {
		if strings.Contains(got, kept) {
			t.Fatalf("the program got %s, which the short environment leaves out", kept)
		}
	}

	again, _, code := h.run("secret", "run", "u2")
	if code != 7 || again != out || runsSeen(t, seen) != 1 {
		t.Fatalf("run u2 again: exit %d, %d runs, %s", code, runsSeen(t, seen), safe(again))
	}
	history := h.ok("secret", "history", "staging-api")
	for _, want := range []string{"uses[2]{use,asked,who,task,secrets,command,why,answer,state,reason,exit,started,ended}:", "needs-answer", "agent,\"\",API_TOKEN=staging-api,probe 'a b',smoke test,always,finished,exit,7,"} {
		if !strings.Contains(history, want) {
			t.Fatalf("history has no %s: %s", want, safe(history))
		}
	}
	if out := h.ok("secret", "list"); !strings.Contains(out, "set,always,\"2026-") {
		t.Fatalf("list has no last use: %s", safe(out))
	}

	secretSQL(t, h.home, `UPDATE fleet SET id = 'another-fleet'`)
	if out := h.ok("secret", "list"); !strings.Contains(out, "staging-api,\"\",unreadable,always") {
		t.Fatalf("a value copied to another fleet: %s", safe(out))
	}

	if _, errOut, code := operator(h, "secret", "remove", "staging-api"); code != 0 {
		t.Fatalf("remove: %s", safe(errOut))
	}
	if out, _, code = secretRun(h, "API_TOKEN=staging-api", "probe"); code != 3 || !strings.Contains(out, "reason: unknown-name") {
		t.Fatalf("after remove: exit %d, %s", code, safe(out))
	}
}

func TestSecretRunRefusals(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	dir, seen := secretProbe(h, map[string]string{})
	for _, name := range []string{"sh", "bash", "fish", "env", "cmd", "powershell"} {
		fakebin.Install(t, dir, name, "secretprobe", map[string]string{"log": seen})
	}
	for _, name := range []string{"open", "asked", "locked", "moved"} {
		secretAdd(h, name, madeUp+"-"+name)
	}
	for _, name := range []string{"open", "moved"} {
		secretAllow(h, name, "always")
	}
	secretAllow(h, "locked", "never")
	secretSQL(t, h.home, `UPDATE secret SET value = (SELECT value FROM secret WHERE name = 'open') WHERE name = 'moved'`)
	probe := []string{"probe"}
	for _, c := range []struct {
		reason string
		env    []string
		argv   []string
		why    string
	}{
		{reason: "never", env: []string{"A=locked"}, argv: probe},
		{reason: "never", env: []string{"A=open", "B=asked", "C=locked"}, argv: probe},
		{reason: "needs-answer", env: []string{"A=open", "B=asked"}, argv: probe},
		{reason: "unknown-name", env: []string{"A=locked", "B=missing"}, argv: probe},
		{reason: "no-value", env: []string{"A=moved"}, argv: probe},
		{reason: "no-value", env: []string{"A=asked", "B=moved"}, argv: probe},
		{reason: "variable", env: []string{"PATH=open"}, argv: probe},
		{reason: "variable", env: []string{"HOME=open"}, argv: probe},
		{reason: "variable", env: []string{"LD_PRELOAD=open"}, argv: probe},
		{reason: "variable", env: []string{"node_options=open"}, argv: probe},
		{reason: "program", env: []string{"A=open"}, argv: []string{"no-such-program"}},
		{reason: "shell-text", env: []string{"A=open"}, argv: []string{"sh", "-c", "probe"}},
		{reason: "shell-text", env: []string{"A=open"}, argv: []string{"bash", "-o", "pipefail", "-lc", "probe"}},
		{reason: "shell-text", env: []string{"A=open"}, argv: []string{"fish", "-C", "probe"}},
		{reason: "shell-text", env: []string{"A=open"}, argv: []string{"bash", "-e", "script"}},
		{reason: "shell-text", env: []string{"A=open"}, argv: []string{"powershell", "-Command", "-File"}},
		{reason: "shell-text", env: []string{"A=open"}, argv: []string{"env", "X=1", "probe"}},
		{reason: "shell-text", env: []string{"A=open"}, argv: []string{"cmd", "/c", "probe"}},
		{reason: "shell-text", env: []string{"A=open"}, argv: []string{"powershell", "-Command", "probe"}},
		{reason: "literal-secret", env: []string{"A=open"}, argv: []string{"probe", "--token=" + madeUp + "-open"}},
		{reason: "literal-secret", env: []string{"A=open"}, argv: []string{"probe", base64.StdEncoding.EncodeToString([]byte(madeUp + "-locked"))}},
		{reason: "literal-secret", env: []string{"A=open"}, argv: []string{"probe", "ghp_" + strings.Repeat("a1", 18)}},
		{reason: "literal-secret", env: []string{"A=open"}, argv: probe, why: "use " + madeUp + "-open"},
		{reason: "too-long", env: []string{"A=open"}, argv: []string{"probe", strings.Repeat("x ", 1001)}},
	} {
		args := []string{"secret", "run", "--reason", cmp.Or(c.why, "smoke test")}
		for _, env := range c.env {
			args = append(args, "--env", env)
		}
		out, errOut, code := h.run(append(append(args, "--"), c.argv...)...)
		if code != 3 || !strings.Contains(out, "state: refused\nreason: "+c.reason+"\n") || holdsSecret(out+errOut) {
			t.Errorf("%v %s: exit %d, %s %s", c.env, c.reason, code, safe(out), safe(errOut))
		}
	}
	if n := runsSeen(t, seen); n != 0 {
		t.Fatalf("%d refused requests started a program", n)
	}
	if history := h.ok("secret", "history"); holdsSecret(history) || strings.Contains(history, "ghp_") || !strings.Contains(history, "[redacted]") {
		t.Fatalf("history keeps a literal value: %s", safe(history))
	}
	for _, argv := range [][]string{{"sh", "script", "-c"}, {"powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", "script"}} {
		if out, errOut, code := secretRun(h, "A=open", argv...); code != 0 {
			t.Errorf("%v runs a script file: exit %d, %s %s", argv, code, safe(out), safe(errOut))
		}
	}

	secretSQL(t, h.home, `INSERT INTO cache(only) VALUES (1)`)
	before := runsSeen(t, seen)
	if out, _, code := secretRun(h, "A=open", "probe"); code != 3 || !strings.Contains(out, "reason: on-runner") || runsSeen(t, seen) != before {
		t.Fatalf("on a runner: exit %d, %s", code, safe(out))
	}
}

func TestSecretCommandsForTheOperatorNeedATerminal(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	secretAdd(h, "kept", madeUp)
	before := h.ok("secret", "list")
	for _, args := range [][]string{{"secret", "add", "new"}, {"secret", "add", "kept"}, {"secret", "allow", "kept", "always"}, {"secret", "remove", "kept"}, {"secret", "output", "u1"}} {
		h.in = strings.NewReader("piped\n")
		out, errOut, code := h.run(args...)
		if code != 3 || !strings.Contains(errOut, "needs a terminal") {
			t.Errorf("%v without a terminal: exit %d, %s %s", args, code, safe(out), safe(errOut))
		}
		if args[1] == "add" {
			continue
		}
		h.errTTY = true
		if _, errOut, code := h.run(args...); code != 3 || !strings.Contains(errOut, "needs a terminal") {
			t.Errorf("%v with a terminal only on stderr: exit %d, %s", args, code, safe(errOut))
		}
		h.errTTY = false
	}
	if after := h.ok("secret", "list"); after != before {
		t.Fatalf("the list changed: %s", safe(after))
	}
	h.tty, h.errTTY = true, true
	for _, args := range [][]string{
		{"secret", "add", "new", madeUp}, {"secret", "add", madeUp}, {"secret", "add", "--value", madeUp, "new"}, {"secret", madeUp},
		{"secret", "allow", "kept", madeUp}, {"secret", "history", "--unknown", madeUp}, {"secret", "output", madeUp},
		{"secret", "run", madeUp}, {"secret", "run", "--env", "A=" + madeUp, "--reason", "r", "--", "x"},
		{"secret", "run", "--env", madeUp, "--reason", "r", "--", "x"}, {"secret", "run", "--value=" + madeUp, "--", "x"},
		{"secret", "run", "--env", "A=kept", "--reason", "r", madeUp},
	} {
		out, errOut, code := h.run(args...)
		if code != 2 || holdsSecret(out+errOut) {
			t.Errorf("%s: exit %d, %s %s", safe(strings.Join(args, " ")), code, safe(out), safe(errOut))
		}
	}
	for _, args := range [][]string{{"secret", "allow", madeUp, "always"}, {"secret", "remove", madeUp}, {"secret", "history", madeUp}} {
		if out, errOut, _ := h.run(args...); holdsSecret(out + errOut) {
			t.Errorf("%s repeats the value", safe(strings.Join(args, " ")))
		}
	}
}

func TestSecretKeyIsNeverMadeAnewInSilence(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	_, seen := secretProbe(h, map[string]string{})
	key := filepath.Join(h.vars["SECONDHAND_HOME"], "secret.key")
	secretAdd(h, "staging-api", madeUp)
	secretAllow(h, "staging-api", "always")
	saved, err := os.ReadFile(key)
	if err != nil || len(saved) != 32 {
		t.Fatalf("the key is %d bytes, %v", len(saved), err)
	}
	if info, err := os.Stat(key); runtime.GOOS != "windows" && (err != nil || info.Mode().Perm() != 0o600) {
		t.Fatalf("the key's rights: %v %v", info.Mode(), err)
	}

	other := initWithProject(t)
	other.vars = h.vars
	refused := func(who *harness, message string) {
		t.Helper()
		who.errTTY, who.in = true, strings.NewReader(madeUp+"\n")
		defer func() { who.errTTY, who.in = false, nil }()
		out, errOut, code := who.run("secret", "add", "another")
		if code != 3 || !strings.Contains(errOut, message) || holdsSecret(out+errOut) {
			t.Fatalf("add: exit %d, %s %s", code, safe(out), safe(errOut))
		}
	}
	unusable := func(message string) {
		t.Helper()
		refused(h, message)
		if out := h.ok("secret", "list"); !strings.Contains(out, ",unreadable,") || !strings.Contains(out, message) || holdsSecret(out) {
			t.Fatalf("list: %s", safe(out))
		}
		if out, _, code := secretRun(h, "A=staging-api", "probe"); code != 3 || !strings.Contains(out, "reason: no-value") || !strings.Contains(out, message) || runsSeen(t, seen) != 0 {
			t.Fatalf("run: exit %d, %s", code, safe(out))
		}
	}

	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	unusable("is missing")
	refused(other, "was made here before")
	if fileExists(key) {
		t.Fatal("a new key was made while values exist")
	}
	if err := os.WriteFile(key, saved[:31], 0o600); err != nil {
		t.Fatal(err)
	}
	unusable("is damaged")
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(key, saved, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(key, 0o640); err != nil {
			t.Fatal(err)
		}
		unusable("readable by other users")
		if err := os.Chmod(key, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(key, saved, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, errOut, code := secretRun(h, "A=staging-api", "probe"); code != 0 {
		t.Fatalf("with the key back: exit %d, %s %s", code, safe(out), safe(errOut))
	}
}

func TestSecretUseIsWrittenBeforeTheProgramStartsAndNeverRunsTwice(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	ready := filepath.Join(t.TempDir(), "ready")
	_, seen := secretProbe(h, map[string]string{"ready": ready})
	secretAdd(h, "staging-api", madeUp)
	secretAllow(h, "staging-api", "always")

	secretSQL(t, h.home, `CREATE TRIGGER no_use BEFORE INSERT ON secret_use BEGIN SELECT RAISE(ABORT, 'history is closed'); END`)
	if out, errOut, code := secretRun(h, "A=staging-api", "probe"); code != 1 || !strings.Contains(errOut, "history is closed") || runsSeen(t, seen) != 0 {
		t.Fatalf("no history, so nothing runs: exit %d, %s %s", code, safe(out), safe(errOut))
	}
	secretSQL(t, h.home, `DROP TRIGGER no_use`)

	done := make(chan int)
	go func() {
		_, _, code := secretRun(h, "A=staging-api", "probe")
		done <- code
	}()
	eventually(t, func() bool { return fileExists(ready) })
	running := h.ok("secret", "history")
	if err := os.WriteFile(ready+".go", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if code := <-done; code != 0 {
		t.Fatalf("run: exit %d", code)
	}
	if !strings.Contains(running, ",always,running,\"\",\"\",") {
		t.Fatalf("history during the run: %s", safe(running))
	}

	secretSQL(t, h.home, `UPDATE secret_use SET state = 'running', reason = '', exit_code = NULL, ended_at = ''`)
	out, _, code := h.run("secret", "run", "u1")
	if code != 1 || !strings.Contains(out, "state: unknown\nreason: lost\n") || !strings.Contains(out, "may still be running") || runsSeen(t, seen) != 1 {
		t.Fatalf("a run whose Hand died: exit %d, %d runs, %s", code, runsSeen(t, seen), safe(out))
	}
	if events := secretEvents(t, h); !slices.Contains(events, "secret.started u1 staging-api") || !slices.Contains(events, "secret.lost u1") {
		t.Fatalf("events: %s", safe(strings.Join(events, "; ")))
	}
}

func secretEvents(t *testing.T, h *harness) []string {
	t.Helper()
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	events, err := st.EventsAfter(context.Background(), 0, nil, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		out = append(out, e.Kind+" "+e.Detail)
	}
	return out
}

type secretSend struct {
	path string
	body map[string]string
	code int
}

func secretAPI(t *testing.T, h *harness, paths ...string) []string {
	t.Helper()
	sends := make([]secretSend, len(paths))
	for i, path := range paths {
		sends[i] = secretSend{path: path, code: http.StatusOK}
	}
	return secretBoard(t, h, sends...)
}

func secretBoard(t *testing.T, h *harness, sends ...secretSend) []string {
	t.Helper()
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const token = "made-up-board-token"
	api := board.New(st, token, board.Options{Controls: true, Root: h.vars["SECONDHAND_HOME"]})
	var out []string
	for i, send := range sends {
		method, body := "GET", io.Reader(nil)
		if send.body != nil {
			raw, err := json.Marshal(send.body)
			if err != nil {
				t.Fatal(err)
			}
			method, body = "POST", bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, "/api/v1/"+send.path, body)
		req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
		if method == "POST" {
			req.Header.Set("X-Hand-CSRF", token)
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != send.code {
			t.Fatalf("request %d, %s /api/v1/%s = %d, want %d", i, method, safe(send.path), rec.Code, send.code)
		}
		out = append(out, rec.Body.String())
	}
	return out
}

func TestSecretValueStaysOutOfEverything(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	h := fx.h
	work := t.TempDir()
	probes := t.TempDir()
	ready := filepath.Join(work, "ready")
	show := filepath.Join(probes, "show")
	fakebin.Install(t, probes, "show", "secretprobe", map[string]string{"show": "A B", "exit": "0"})
	fail := filepath.Join(probes, "fail")
	fakebin.Install(t, probes, "fail", "secretprobe", map[string]string{"show": "A", "exit": "4"})
	wait := filepath.Join(probes, "wait")
	fakebin.Install(t, probes, "wait", "secretprobe", map[string]string{"show": "A", "ready": ready})
	broken := exe(probes, "broken")
	if err := fakebin.WriteExecutable(broken, []byte("\x00\x01 not a program")); err != nil {
		t.Fatal(err)
	}

	var answers []string
	record := func(code int, who func() (string, string, int), name string) {
		t.Helper()
		out, errOut, got := who()
		answers = append(answers, out, errOut)
		if got != code {
			t.Fatalf("%s: exit %d, want %d: %s %s", name, got, code, safe(out), safe(errOut))
		}
	}
	agent := func(code int, args ...string) {
		t.Helper()
		record(code, func() (string, string, int) { return h.run(args...) }, safe(strings.Join(args, " ")))
	}
	human := func(code int, args ...string) {
		t.Helper()
		record(code, func() (string, string, int) { return operator(h, args...) }, safe(strings.Join(args, " ")))
	}
	typed := func(code int, input string, args ...string) {
		t.Helper()
		h.errTTY, h.in = true, strings.NewReader(input)
		defer func() { h.errTTY, h.in = false, nil }()
		record(code, func() (string, string, int) { return h.run(args...) }, safe(strings.Join(args, " ")))
	}
	run := func(code int, env string, argv ...string) {
		t.Helper()
		agent(code, append([]string{"secret", "run", "--env", env, "--reason", "smoke test", "--"}, argv...)...)
	}

	typed(0, madeUp+"\n", "secret", "add", "one", "--note", "the staging API")
	typed(0, madeUpLines+"\n", "secret", "add", "two")
	typed(2, madeUp+"\x00", "secret", "add", "three")
	typed(2, madeUp+strings.Repeat("a", 33<<10), "secret", "add", "three")
	typed(2, "", "secret", "add", "three")
	typed(2, madeUp+"\n", "secret", "add", "one", "--note", madeUp)
	typed(2, "next value\n", "secret", "add", "one", "--note", "was "+madeUp)
	typed(2, madeUp+"\n", "secret", "add", "one", madeUp)
	typed(0, madeUp+"\n", "secret", "add", "one")
	typed(2, "the staging API\n", "secret", "add", "one")
	typed(2, "five\n", "secret", "add", "five")
	agent(3, "secret", "add", "one")
	agent(2, "secret", madeUp)
	agent(0, "secret", "list")
	run(3, "A=one", show)
	human(0, "secret", "allow", "one", "always")
	human(0, "secret", "allow", "two", "always")
	human(2, "secret", "allow", "one", madeUp)
	human(3, "secret", "allow", "nothing-here", "always")
	human(3, "secret", "remove", "nothing-here")

	h.cwd = h.worktree("t1-a1")
	agent(0, "secret", "run", "--env", "A=one", "--env", "B=two", "--reason", "smoke test", "--", show)
	run(4, "A=one", fail)
	run(1, "A=one", broken)
	if out := answers[len(answers)-2]; !strings.Contains(out, "reason: not-started") || !strings.Contains(out, "`#!`") {
		t.Fatalf("a file that cannot start: %s", safe(out))
	}
	run(3, "A=one", show, madeUp)
	run(3, "A=one", show, "second-line-Vb8t3 and first-line-Qm4x9\nsecond-line-Vb8t3")
	run(3, "A=one", madeUp)
	run(3, "PATH=one", show)
	run(3, "A=missing", show)
	run(3, "A=one", "no-such-program")
	agent(2, "secret", "run", "--env", "A=one", "--reason", "with\n"+madeUp, "--", show)
	agent(2, "secret", "run", "--env", "A=one", "--reason", "smoke test", "--unknown="+madeUp, "--", show)
	agent(3, "secret", "output", "u2")
	human(0, "secret", "output", "u2")
	if kept := answers[len(answers)-2]; strings.Count(kept, "[redacted:secret]") < 6 || !strings.Contains(kept, "raw [redacted:secret]") {
		t.Fatalf("the kept output does not replace the values: %s", safe(kept))
	}
	human(3, "secret", "output", "u99")
	agent(0, "secret", "run", "u2")
	agent(3, "secret", "run", "u99")

	done := make(chan string)
	go func() {
		out, errOut, _ := secretRun(h, "A=one", wait)
		done <- out + errOut
	}()
	eventually(t, func() bool { return fileExists(ready) })
	var processes []byte
	if runtime.GOOS != "windows" {
		var err error
		if processes, err = exec.Command("ps", "-A", "-ww", "-o", "args=").Output(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(processes), wait) {
			t.Fatal("ps does not show the running program")
		}
		answers = append(answers, string(processes))
	}
	if err := os.WriteFile(ready+".go", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	answers = append(answers, <-done)

	agent(0, "secret", "history")
	agent(0, "secret", "history", "one")
	agent(0, "task", "show", "t1")
	agent(0, "orient")
	doctor, doctorErr, _ := h.run("doctor")
	answers = append(answers, doctor, doctorErr)
	key := filepath.Join(h.vars["SECONDHAND_HOME"], "secret.key")
	saved, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(key, key+".away"); err != nil {
		t.Fatal(err)
	}
	agent(0, "secret", "list")
	run(3, "A=one", show)
	typed(3, madeUp+"\n", "secret", "add", "four")
	human(3, "secret", "output", "u2")
	if err := os.Rename(key+".away", key); err != nil {
		t.Fatal(err)
	}

	human(0, "secret", "allow", "one", "ask")
	run(3, "A=one", show, "a card")
	use, card := field(answers[len(answers)-2], "use"), field(answers[len(answers)-2], "decision")
	agent(3, "secret", "ask", "missing-api", "--reason", "smoke test", "--where", "the dashboard")
	missing := field(answers[len(answers)-2], "decision")
	agent(3, "secret", "ask", "leaked-api", "--reason", "smoke test", "--where", "it is "+madeUp)
	agent(3, "secret", "check", "--env", "A=one", "--", show, madeUp)
	agent(0, "secret", "check", "--env", "A=one", "--", show)
	agent(3, "decision", "answer", card, "1")
	human(0, "decision", "answer", card, "1")
	agent(0, "secret", "run", use)
	agent(0, "decision", "show", card)
	agent(0, "decision", "list")
	answers = append(answers, secretAPI(t, h, "decision/"+card, "task/t1", "timeline", "status")...)

	h.cwd = ""
	answers = append(answers, mcpSecretRound(t, fx, "one")...)
	ok, refused := http.StatusOK, http.StatusBadRequest
	answers = append(answers, secretBoard(t, h,
		secretSend{"secrets", map[string]string{"name": "six", "note": "", "value": madeUp}, ok},
		secretSend{"secrets", map[string]string{"name": "six", "note": "", "value": madeUp}, http.StatusConflict},
		secretSend{"secrets", map[string]string{"name": "seven", "note": "was " + madeUp, "value": "made up"}, refused},
		secretSend{"secrets", map[string]string{"name": madeUp, "note": "", "value": "made up"}, refused},
		secretSend{"secret/six/value", map[string]string{"value": madeUpLines}, ok},
		secretSend{"secret/six/value", map[string]string{"value": madeUp + "\x00"}, refused},
		secretSend{"secret/six/allow", map[string]string{"permission": madeUp}, refused},
		secretSend{"secret/nothing-here/value", map[string]string{"value": madeUp}, http.StatusNotFound},
		secretSend{"decision/" + missing + "/secret", map[string]string{"value": madeUp + "\x00"}, refused},
		secretSend{"decision/" + missing + "/secret", map[string]string{"value": madeUp}, ok},
		secretSend{"decision/" + missing + "/secret", map[string]string{"value": madeUp}, http.StatusConflict},
		secretSend{"use/u2/output", map[string]string{}, ok},
		secretSend{path: "secrets", code: ok},
		secretSend{path: "secret/one/history", code: ok},
		secretSend{path: "decision/" + missing, code: ok},
		secretSend{"secret/six/remove", map[string]string{}, ok},
	)...)
	out := filepath.Join(work, "export")
	agent(0, "fleet", "export", "--out", out, "--with-files")
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	backup := filepath.Join(work, "backup.db")
	if err := st.Backup(context.Background(), backup); err != nil {
		t.Fatal(err)
	}
	answers = append(answers, strings.Join(secretEvents(t, h), "\n"))

	for i, answer := range answers {
		if holdsSecret(answer) {
			t.Errorf("answer %d holds a value", i)
		}
	}
	for _, root := range []string{h.home, h.vars["SECONDHAND_HOME"], work} {
		if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if holdsSecret(string(b)) {
				t.Errorf("%s holds a value", path)
			}
			if path != key && strings.Contains(string(b), string(saved)) {
				t.Errorf("%s holds the key", path)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSecretRunEndsWhenAChildHoldsTheOutput(t *testing.T) {
	prior := *cli.SecretWaitDelay
	*cli.SecretWaitDelay = 100 * time.Millisecond
	t.Cleanup(func() { *cli.SecretWaitDelay = prior })
	h := initWithProject(t)
	probes := t.TempDir()
	ready := filepath.Join(t.TempDir(), "ready")
	fakebin.Install(t, probes, "holder", "secretprobe", map[string]string{"ready": ready})
	_, _ = secretProbe(h, map[string]string{"spawn": exe(probes, "holder")})
	secretAdd(h, "staging-api", madeUp)
	secretAllow(h, "staging-api", "always")
	out, errOut, code := secretRun(h, "A=staging-api", "probe")
	stillHeld := !fileExists(ready + ".done")
	if err := os.WriteFile(ready+".go", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return fileExists(ready + ".done") })
	if code != 0 || !stillHeld {
		t.Fatalf("a child that holds the output: exit %d, returned before the child ended = %t, %s %s", code, stillHeld, safe(out), safe(errOut))
	}
}

func TestSecretOutputGoesWithItsTask(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	h := fx.h
	probes := t.TempDir()
	probe := filepath.Join(probes, "probe")
	notGiven := filepath.Join(t.TempDir(), "not-given")
	if err := os.WriteFile(notGiven, []byte(madeUpLines), 0o600); err != nil {
		t.Fatal(err)
	}
	fakebin.Install(t, probes, "probe", "secretprobe", map[string]string{"show": "A", "cat": notGiven})
	ready, wait := filepath.Join(t.TempDir(), "ready"), filepath.Join(probes, "wait")
	fakebin.Install(t, probes, "wait", "secretprobe", map[string]string{"show": "A", "ready": ready})
	secretAdd(h, "not-given", madeUpLines)
	secretAdd(h, "staging-api", madeUp)
	secretAllow(h, "staging-api", "always")
	h.cwd = h.worktree("t1-a1")
	if out, errOut, code := secretRun(h, "A=staging-api", probe); code != 0 {
		t.Fatalf("run: exit %d, %s %s", code, safe(out), safe(errOut))
	}
	h.cwd = ""
	if history := h.ok("secret", "history"); !strings.Contains(history, ",a1,t1,") {
		t.Fatalf("history names no worker: %s", safe(history))
	}
	if out, errOut, code := operator(h, "secret", "output", "u1"); code != 0 || !strings.Contains(out, "raw [redacted:secret]") || !strings.Contains(out, "read [redacted:secret]") || holdsSecret(out+errOut) {
		t.Fatalf("output: exit %d, %s %s", code, safe(out), safe(errOut))
	}
	h.cwd = ""
	h.ok("attempt", "stop", "a1")
	h.cwd = h.worktree("t1-a1")
	done := make(chan int)
	go func() {
		_, _, code := secretRun(h, "A=staging-api", wait)
		done <- code
	}()
	eventually(t, func() bool { return fileExists(ready) })
	supervisor := *h
	supervisor.cwd = ""
	supervisor.ok("task", "abandon", "t1")
	if err := os.WriteFile(ready+".go", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if code := <-done; code != 0 {
		t.Fatalf("a run while its task closed: exit %d", code)
	}
	h.cwd = ""
	if out, errOut, code := operator(h, "secret", "output", "u2"); code != 3 || !strings.Contains(errOut, "no output is kept for u2") {
		t.Fatalf("a task closed during the run: exit %d, %s %s", code, safe(out), safe(errOut))
	}
	out, errOut, code := operator(h, "secret", "output", "u1")
	if code != 3 || !strings.Contains(errOut, "no output is kept for u1") {
		t.Fatalf("after the task closed: exit %d, %s %s", code, safe(out), safe(errOut))
	}
	if events := secretEvents(t, h); !slices.Contains(events, "secret.output_removed u1") {
		t.Fatalf("events: %s", safe(strings.Join(events, "; ")))
	}
	h.cwd = h.worktree("t1-a1")
	if fileExists(h.cwd) {
		if out, _, code := secretRun(h, "A=staging-api", probe); code != 3 || !strings.Contains(out, "state: cancelled\nreason: task-closed") {
			t.Fatalf("a run for a closed task: exit %d, %s", code, safe(out))
		}
	}
}
