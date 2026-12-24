package cli_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
)

type secretSetFixture struct {
	t                 *testing.T
	fx                *attemptFixture
	h                 *harness
	server, cfg, seen string
	env               map[string]string
	tasks             int
}

var cardRef = regexp.MustCompile(`decision (d\d+)`)

func newSecretSet(t *testing.T, fx *attemptFixture, secret string) *secretSetFixture {
	t.Helper()
	dir := t.TempDir()
	s := &secretSetFixture{t: t, fx: fx, h: fx.h, cfg: filepath.Join(dir, "config"), seen: filepath.Join(dir, "seen"), tasks: 1}
	s.server = fakebin.Install(t, dir, "server", "secretprobe", map[string]string{"log": s.seen, "show": "API_TOKEN", "echo": "1", "exit": "7"})
	s.write(s.cfg, "first\n")
	s.set(secret, "--config", s.cfg)
	return s
}

func (s *secretSetFixture) write(path, body string) {
	s.t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func (s *secretSetFixture) set(secret string, args ...string) {
	s.t.Helper()
	env := map[string]string{"API_TOKEN": "${secret:" + secret + "}", "GORACE": "atexit_sleep_ms=0"}
	maps.Copy(env, s.env)
	body, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"search": map[string]any{"command": s.server, "args": args, "env": env}}})
	if err != nil {
		s.t.Fatal(err)
	}
	writeCodexSet(s.t, s.fx, "web", string(body))
}

func (s *secretSetFixture) task() string {
	s.tasks++
	name := "t" + string(rune('0'+s.tasks))
	s.h.ok("task", "add", "app", "Task "+name)
	s.h.ok("task", "start", name)
	return name
}

func (s *secretSetFixture) start(harness, model, task string) (string, int) {
	out, errOut, code := s.h.run("attempt", "start", "--harness", harness, "--model", model, "--effort", "low", "--mcp", "web", "--prompt-file", s.fx.brief, task)
	return out + errOut, code
}

func (s *secretSetFixture) claude(task string) (string, int) {
	return s.start("claude", "sonnet", task)
}

func (s *secretSetFixture) card(task string) string {
	s.t.Helper()
	out, code := s.claude(task)
	m := cardRef.FindStringSubmatch(out)
	if code != 3 || m == nil {
		s.t.Fatalf("start on %s does not wait for a card: exit %d, %s", task, code, safe(out))
	}
	return m[1]
}

func (s *secretSetFixture) answer(card, answer string) {
	s.t.Helper()
	if _, errOut, code := operator(s.h, "decision", "answer", card, answer); code != 0 {
		s.t.Fatalf("answer %s %s: exit %d, %s", card, answer, code, safe(errOut))
	}
}

func (s *secretSetFixture) generated(attempt string) (string, []string) {
	s.t.Helper()
	for _, line := range strings.Split(s.h.ok("attempt", "show", attempt), "\n") {
		if path, ok := strings.CutPrefix(line, "mcp: "); ok {
			b, err := os.ReadFile(strings.Trim(path, `"`))
			if err != nil {
				s.t.Fatal(err)
			}
			var doc struct {
				MCPServers map[string]struct {
					Command string
					Args    []string
				} `json:"mcpServers"`
			}
			if err := json.Unmarshal(b, &doc); err != nil || holdsSecret(string(b)) {
				s.t.Fatalf("generated set is no JSON or holds a value: %v", err)
			}
			return doc.MCPServers["search"].Command, doc.MCPServers["search"].Args
		}
	}
	s.t.Fatalf("attempt %s has no mcp path", attempt)
	return "", nil
}

func (s *secretSetFixture) worker(command string, args []string) (string, string, int) {
	s.t.Helper()
	cmd := exec.Command(command, args...)
	for k, v := range s.h.vars {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Env = append(cmd.Env, "SystemRoot="+os.Getenv("SystemRoot"))
	cmd.Dir = s.h.worktree("t1-a1")
	cmd.Stdin = strings.NewReader("ping\n")
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	_ = cmd.Run()
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}

func mcpSecretRound(t *testing.T, fx *attemptFixture, name string) []string {
	t.Helper()
	s := newSecretSet(t, fx, name)
	task := s.task()
	asked, _ := s.claude(task)
	before := s.h.ok("mcp", "check")
	card := s.card(task)
	out := []string{asked, before, s.h.ok("decision", "show", card)}
	s.answer(card, "1")
	if said, code := s.claude(task); code != 0 {
		t.Fatalf("allowed start: exit %d, %s", code, safe(said))
	}
	command, args := s.generated("a2")
	if _, errOut, code := s.worker(command, args); code != 7 {
		t.Fatalf("the server did not run: exit %d, %s", code, safe(errOut))
	}
	secretAllow(s.h, name, "never")
	_, refused, _ := s.worker(command, args)
	secretAllow(s.h, name, "ask")
	return append(out, refused, s.h.ok("mcp", "check"), s.h.ok("secret", "history"), strings.Join(s.fx.rt.lastCreate().Command, " "))
}

func TestMCPSecretServerStartsOnlyAsTheOperatorAllowedIt(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	s := newSecretSet(t, fx, "search-key")
	h := s.h
	says := func(out string, code int, want string) {
		t.Helper()
		if code != 3 || !strings.Contains(out, want) || holdsSecret(out) {
			t.Fatalf("exit %d, want a refusal with %q: %s", code, want, safe(out))
		}
	}
	check := func() string {
		t.Helper()
		out := h.ok("mcp", "check")
		if holdsSecret(out) {
			t.Fatal("check holds a value")
		}
		return out
	}

	out, code := s.claude("t1")
	says(out, code, "secret add search-key")
	if out := check(); !strings.Contains(out, "there is no secret search-key") {
		t.Fatalf("check: %s", out)
	}
	secretSQL(t, h.home, `INSERT INTO secret(name, created_at, updated_at) VALUES ('search-key', '2026-09-26T00:00:00Z', '2026-09-26T00:00:00Z')`)
	out, code = s.claude("t1")
	says(out, code, "has no value")
	if out := check(); !strings.Contains(out, "has no value") {
		t.Fatalf("check: %s", out)
	}
	secretAdd(h, "search-key", madeUp)
	secretAllow(h, "search-key", "always")
	if out := check(); !strings.Contains(out, "no consent yet") || strings.Contains(h.ok("decision", "list"), "d1") {
		t.Fatalf("check asks or names no missing consent: %s", out)
	}
	card := s.card("t1")
	if again := s.card("t1"); again != card {
		t.Fatalf("a second card %s beside %s", again, card)
	}
	body := strings.ReplaceAll(strings.NewReplacer(`⟨+⟩\n  » `, "", `\n  » `, " ").Replace(h.ok("decision", "show", card)), `\\`, `\`)
	for _, want := range []string{"Allow this server", "Not now", "Never for this secret", s.cfg} {
		if !strings.Contains(body, want) {
			t.Fatalf("card lacks %q: %s", want, safe(body))
		}
	}
	if _, errOut, code := h.run("decision", "answer", card, "1"); code == 0 {
		t.Fatalf("answered without a terminal: %s", safe(errOut))
	}
	if fx.rt.created() != 0 || fileExists(s.seen) {
		t.Fatal("something started before the answer")
	}
	s.answer(card, "1")

	if out, code := s.claude("t1"); code != 0 {
		t.Fatalf("allowed start: exit %d, %s", code, safe(out))
	}
	if argv := strings.Join(fx.rt.lastCreate().Command, " "); holdsSecret(argv) {
		t.Fatal("the harness command line holds a value")
	}
	command, args := s.generated("a1")
	if !slices.Contains(args, "_run") {
		t.Fatalf("the server is not started through Hand: %q %q", command, args)
	}
	works := func() {
		t.Helper()
		out, errOut, code := s.worker(command, args)
		if code != 7 || !strings.Contains(out, "raw "+madeUp) || !strings.HasSuffix(out, "ping\n") {
			t.Fatalf("the server did not run as itself: exit %d, value %v, %s", code, strings.Contains(out, madeUp), safe(errOut))
		}
	}
	works()
	path, elsewhere := h.vars["PATH"], t.TempDir()
	h.vars["PATH"] = elsewhere + string(os.PathListSeparator) + path
	works()
	h.vars["PATH"] = path
	if b, err := os.ReadFile(s.seen); err != nil || strings.Contains(string(b), filepath.Base(filepath.Dir(elsewhere))+string(filepath.Separator)+filepath.Base(elsewhere)) {
		t.Fatalf("the start took the caller's search path: %v", err)
	}
	if history := h.ok("secret", "history", "search-key"); !strings.Contains(history, "started") || holdsSecret(history) {
		t.Fatalf("history: %s", safe(history))
	}
	if out := check(); strings.Contains(out, "mcpServers.search") {
		t.Fatalf("check after the consent: %s", out)
	}

	if out, code := s.start("codex", "gpt-6-luna", s.task()); code != 0 {
		t.Fatalf("codex start: exit %d, %s", code, safe(out))
	}
	argv := strings.Join(fx.rt.lastCreate().Command, " ")
	if holdsSecret(argv) || strings.Contains(argv, "${secret:") || !strings.Contains(argv, "_run") {
		t.Fatalf("codex command line: %s", safe(argv))
	}

	refused := func(want string) {
		t.Helper()
		before := runsSeen(t, s.seen)
		_, errOut, code := s.worker(command, args)
		says(errOut, code, want)
		if runsSeen(t, s.seen) != before {
			t.Fatal("a refused server ran")
		}
	}
	secretSQL(t, h.home, `CREATE TRIGGER no_history BEFORE INSERT ON secret_use BEGIN SELECT RAISE(ABORT, 'full'); END`)
	before := runsSeen(t, s.seen)
	if _, errOut, code := s.worker(command, args); code == 0 || runsSeen(t, s.seen) != before || !strings.Contains(errOut, "could not be recorded") {
		t.Fatalf("a start without history: exit %d, %s", code, safe(errOut))
	}
	secretSQL(t, h.home, `DROP TRIGGER no_history`)

	secretSQL(t, h.home, `INSERT INTO cache(only) VALUES (1)`)
	refused("stay on the host")
	out, code = s.claude(s.task())
	says(out, code, "stay on the host")
	secretSQL(t, h.home, `DELETE FROM cache`)
	works()

	s.write(s.cfg, "changed\n")
	refused("no consent")
	changed := s.task()
	second := s.card(changed)
	if second == card {
		t.Fatal("a changed file keeps the card")
	}
	s.answer(second, "2")
	refused("no consent")
	s.write(s.cfg, "first\n")
	works()

	s.set("search-key", "--config", s.cfg, "--more")
	refused("no consent")
	s.env = map[string]string{"GORACE": "atexit_sleep_ms=1"}
	s.set("search-key", "--config", s.cfg)
	refused("no consent")
	s.env = map[string]string{"Path": elsewhere}
	s.set("search-key", "--config", s.cfg)
	refused("sets no `PATH`")
	out, code = s.claude(changed)
	says(out, code, "sets no `PATH`")
	s.env = nil
	s.set("search-key", "--config", s.cfg)

	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		if err := os.Chmod(s.cfg, 0); err != nil {
			t.Fatal(err)
		}
		if out := check(); !strings.Contains(out, "mcpServers.search") || !strings.Contains(out, "permission denied") {
			t.Fatalf("check with an unreadable file: %s", out)
		}
		if err := os.Chmod(s.cfg, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	program, shadow := s.server, t.TempDir()
	s.server = filepath.Base(program)
	h.vars["PATH"] = shadow + string(os.PathListSeparator) + filepath.Dir(program) + string(os.PathListSeparator) + path
	s.set("search-key", "--config", s.cfg)
	bare := s.task()
	allowed := s.card(bare)
	s.answer(allowed, "1")
	fakebin.Install(t, shadow, "server", "secretprobe", map[string]string{"exit": "0"})
	h.vars["PATH"] = filepath.Dir(program) + string(os.PathListSeparator) + path
	renewed := s.card(bare)
	if renewed == allowed {
		t.Fatal("a shadowed program keeps the card")
	}
	s.answer(renewed, "1")
	if out, code := s.claude(bare); code != 0 {
		t.Fatalf("start after the new card: exit %d, %s", code, safe(out))
	}
	h.vars["PATH"], s.server = path, program
	s.set("search-key", "--config", s.cfg)

	secretAllow(h, "search-key", "never")
	refused("is at never")
	out, code = s.claude(changed)
	says(out, code, "is at never")
	if out := check(); !strings.Contains(out, "is at never") {
		t.Fatalf("check: %s", out)
	}
	secretAllow(h, "search-key", "ask")

	s.set("search-key", madeUp)
	out, code = s.claude(changed)
	says(out, code, "looks like a secret")
	for _, root := range []string{h.home, h.vars["SECONDHAND_HOME"]} {
		if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() || path == filepath.Join(h.home, "mcp", "web.json") {
				return err
			}
			if b, err := os.ReadFile(path); err != nil || holdsSecret(string(b)) {
				t.Errorf("%s holds a value: %v", path, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMCPSecretSharedServerNeedsConsentOnEveryStartAndHidesItsLog(t *testing.T) {
	fx := newMCPFixture(t, map[string]string{"show": "API_TOKEN"}, `{`+mcpHandArgs+`,"idle":"0"}`)
	h := fx.h
	body, err := os.ReadFile(fx.set)
	if err != nil {
		t.Fatal(err)
	}
	body = []byte(strings.ReplaceAll(string(body), "never-in-config", "${secret:search-key}"))
	body = []byte(strings.ReplaceAll(string(body), `"TOKEN"`, `"API_TOKEN"`))
	write := func(b string) {
		t.Helper()
		if err := os.WriteFile(fx.set, []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(string(body))
	secretAdd(h, "search-key", madeUp)
	out, errOut, code := fx.start("t1")
	card := cardRef.FindStringSubmatch(out + errOut)
	if code != 3 || card == nil || len(fx.starts()) != 0 {
		t.Fatalf("before the consent: exit %d, starts %q, %s", code, fx.starts(), safe(errOut))
	}
	if _, errOut, code := operator(h, "decision", "answer", card[1], "1"); code != 0 {
		t.Fatalf("answer: %s", safe(errOut))
	}
	if _, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("allowed start: %s", safe(errOut))
	}
	log := func() string {
		b, err := os.ReadFile(filepath.Join(h.home, "mcp-run", "browser.log"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	mcpEventually(t, "the output of the server", func() bool { return strings.Contains(log(), "raw [redacted:secret] b64 [redacted:secret]") })
	if holdsSecret(log()) {
		t.Fatal("the log holds a value")
	}

	secretAdd(h, "search-key", "another made up value")
	h.ok("attempt", "stop", "a1")
	if _, errOut, code := fx.start(fx.task()); code != 0 || len(fx.starts()) != 2 {
		t.Fatalf("a new value does not restart an idle server: exit %d, starts %q, %s", code, fx.starts(), safe(errOut))
	}

	secretAllow(h, "search-key", "never")
	mcpEventually(t, "the server to stop", func() bool { return strings.Contains(h.ok("mcp", "status"), "browser,down,") })
	restart := func(want string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, errOut, code := h.runCtx(ctx, "mcp", "_serve", "--file", fx.set, "browser")
		if code == 0 || !strings.Contains(errOut, want) || len(fx.starts()) != 2 || holdsSecret(errOut) {
			t.Fatalf("a restart: exit %d, starts %q, want %q: %s", code, fx.starts(), want, safe(errOut))
		}
	}
	restart("is at never")
	secretAllow(h, "search-key", "ask")
	write(strings.ReplaceAll(string(body), `"{port}"]`, `"{port}","--more"]`))
	restart("no consent")
	write(string(body))
	secretSQL(t, h.home, `CREATE TRIGGER no_history BEFORE INSERT ON secret_use BEGIN SELECT RAISE(ABORT, 'full'); END`)
	restart("could not be recorded")
	if holdsSecret(log()) {
		t.Fatal("the log holds a value")
	}
	secretSQL(t, h.home, `DROP TRIGGER no_history`)

	var doc struct {
		MCPServers map[string]struct{ Command string } `json:"mcpServers"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	exe := doc.MCPServers["browser"].Command
	write(strings.ReplaceAll(string(body), exe, filepath.Base(exe)))
	shadow, path := t.TempDir(), h.vars["PATH"]
	without := filepath.Dir(exe) + string(os.PathListSeparator) + path
	allow := func(search string) string {
		t.Helper()
		h.vars["PATH"] = search
		task := fx.task()
		out, errOut, _ := fx.start(task)
		card := cardRef.FindStringSubmatch(out + errOut)
		if card == nil {
			t.Fatalf("no card: %s", safe(errOut))
		}
		if _, errOut, code := operator(h, "decision", "answer", card[1], "1"); code != 0 {
			t.Fatalf("answer: %s", safe(errOut))
		}
		return task
	}
	allow(shadow + string(os.PathListSeparator) + without)
	fakebin.Install(t, shadow, filepath.Base(exe), "secretprobe", map[string]string{"exit": "0"})
	allow(without)
	if err := os.Remove(filepath.Join(shadow, filepath.Base(exe))); err != nil {
		t.Fatal(err)
	}
	stopped := regexp.MustCompile(`a\d+`)
	start := func() {
		t.Helper()
		out, errOut, code := fx.start(fx.task())
		if code != 0 || strings.Contains(out+errOut, "older definition") {
			t.Fatalf("start with two consents: exit %d, %s", code, safe(out+errOut))
		}
		h.ok("attempt", "stop", stopped.FindString(out))
	}
	start()
	settled := len(fx.starts())
	start()
	if n := len(fx.starts()); n != settled {
		t.Fatalf("two matching consents restart an unchanged server %d times", n-settled)
	}
}
