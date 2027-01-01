package cli_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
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
	"github.com/atqamz/hand/internal/luvus"
)

func exe(dir, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}

func fakeBehaviors() map[string]func([]string) int {
	return map[string]func([]string) int{"sidecar": sidecarMain, "reader": readerMain, "secretprobe": secretProbeMain, "heldgit": heldGitMain, "mcpserver": mcpServerMain, "desktop": desktopMain, "args": fakebin.RecordArgs, "env": envMain, "fake": fakeMain, "account": accountMain, "signin": signInMain, "codexmcp": codexMCPMain, "gh": ghMain, "ghstatus": ghStatusMain, "proof": proofMain, "click": clickMain, "lister": listerMain, "ocexport": ocexportMain, "ocapi": ocapiMain, "ocsession": ocsessionMain, "wrap": wrapMain, "die": func([]string) int { fmt.Fprint(os.Stderr, "board cannot start\n"); return 1 }, "linger": lingerMain, "quiet": quietMain, "reporter": reporterMain, "idle": idleMain, "notifyenv": notifyEnvMain, "tailscale": tailscaleMain, "joined": func(args []string) int {
		fakebin.Append(os.Getenv("XDG_LOG"), strings.Join(args, " "))
		return 0
	}, "deskopen": func(args []string) int {
		fakebin.Append(os.Getenv("XDG_LOG"), "desktop "+strings.Join(args, " "))
		return 0
	}, "opener": func(args []string) int {
		fakebin.Append(os.Getenv("XDG_LOG"), args[len(args)-1])
		return 0
	}}
}

func envMain(args []string) int {
	if slices.Equal(args, []string{"--version"}) {
		fmt.Println(fakebin.Params()["version"])
		return 0
	}
	if len(args) > 0 && args[0] == "auth" {
		return 0
	}
	var lines []string
	for _, name := range []string{"TMPDIR", "TMP", "TEMP", "GOTMPDIR", "CLAUDE_CODE_TMPDIR", "HOME", "PATH", "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE", "DISPLAY", "WAYLAND_DISPLAY", "OMP_SKIP_SETUP", "CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION", "CLAUDE_CONFIG_DIR", "ANTHROPIC_CONFIG_DIR", "ANTHROPIC_API_KEY"} {
		lines = append(lines, name+"="+os.Getenv(name))
	}
	argv, err := json.Marshal(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	lines = append(lines, "argv="+string(argv))
	if err := os.WriteFile(fakebin.Params()["out"], []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func clickMain(args []string) int {
	p := fakebin.Params()
	if len(args) == 1 && args[0] == "--help" {
		fakebin.Append(p["helplog"], "--help")
		fmt.Print(p["help"])
		return 0
	}
	if p["pids"] != "" {
		fakebin.Append(p["pids"], strconv.Itoa(os.Getpid()))
	}
	if p["log"] != "" {
		fakebin.Append(p["log"], strings.Join(args, "|"))
	}
	if p["child"] != "" {
		c := exec.Command("/bin/sleep", p["child"])
		if err := c.Start(); err == nil {
			fakebin.Append(p["pids"], strconv.Itoa(c.Process.Pid))
			_ = c.Wait()
			return 0
		}
	}
	if p["releasedir"] != "" && slices.Contains(args, "--wait") {
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(filepath.Join(p["releasedir"], strconv.Itoa(os.Getpid()))); err == nil {
				return 0
			}
		}
		return 0
	}
	d, _ := time.ParseDuration(p["sleep"])
	if p["clickhold"] != "" && slices.Contains(args, "--wait") {
		d, _ = time.ParseDuration(p["clickhold"])
	}
	time.Sleep(d)
	fmt.Print(p["print"])
	code, _ := strconv.Atoi(p["exit"])
	return code
}

func ocexportMain(args []string) int {
	p := fakebin.Params()
	if len(args) > 1 && args[1] == "list" {
		fakebin.Append(p["count"], "list")
		fmt.Print(p["list"])
		return 0
	}
	if args[0] == "api" {
		fakebin.Append(p["count"], "api")
		if p["api"] == "" {
			fmt.Fprintln(os.Stderr, "no api")
			return 1
		}
		fmt.Print(p["api"])
		return 0
	}
	fakebin.Append(p["count"], "export")
	if p["ids"] != "" && !slices.Contains(strings.Split(p["ids"], ","), args[len(args)-1]) {
		fmt.Fprintln(os.Stderr, "no such session")
		return 1
	}
	fmt.Print(p["export"])
	return 0
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func ocapiMain(args []string) int {
	p := fakebin.Params()
	switch {
	case len(args) == 1 && args[0] == "--version":
		fmt.Println("opencode 9.9")
	case len(args) > 0 && args[0] == "models":
		fmt.Print(p["models"])
		if b, err := os.ReadFile(p["more"]); err == nil {
			fmt.Print(string(b))
		}
	case len(args) > 3 && args[0] == "api" && args[3] == "/api/model":
		fmt.Print(p["modelapi"])
	case len(args) > 4 && args[0] == "api" && args[2] == "session.create":
		fakebin.Append(p["log"], "create "+args[4])
		if p["die"] != "" {
			fmt.Fprintln(os.Stderr, p["die"])
			return 1
		}
		if p["reject"] != "" {
			fmt.Printf(`{"_tag":"InvalidRequestError","message":%q,"kind":"Payload"}`+"\n", p["reject"])
			fmt.Fprintln(os.Stderr, "HTTP 400 Bad Request")
			return 1
		}
		var body struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal([]byte(args[4]), &body)
		id := body.ID
		if p["answer"] != "" {
			id = p["answer"]
		}
		if p["garbage"] != "" {
			fmt.Print(p["garbage"])
			return 0
		}
		fmt.Printf(`{"data":{"id":%q,"model":{"id":"m2","providerID":"local"},"location":{"directory":"/x"}}}`, id)
	case len(args) > 2 && args[0] == "api" && args[2] == "session.message.list":
		if b, err := os.ReadFile(p["listdie"]); err == nil {
			fmt.Fprint(os.Stderr, string(b))
			return 1
		}
		if p["msgs"] == "" {
			fmt.Print(`{"data":[]}`)
			return 0
		}
		b, _ := os.ReadFile(p["msgs"])
		sent := strings.Split(strings.TrimSpace(string(b)), "\n")
		if sent[0] == "" {
			fmt.Print(`{"data":[{"id":"msg_0","type":"user","text":"launch brief"}]}`)
			return 0
		}
		fmt.Printf(`{"data":[{"id":"msg_%d","type":"user","text":%s}]}`, len(sent), sent[len(sent)-1])
	case len(args) > 4 && args[0] == "api" && args[2] == "session.get":
		if p["getdie"] != "" {
			fmt.Fprintln(os.Stderr, p["getdie"])
			return 1
		}
		if p["getlater"] != "" {
			if fileExists(p["getlater"]) {
				fmt.Fprintln(os.Stderr, "database is locked")
				return 1
			}
			fakebin.Append(p["getlater"], "read")
		}
		if b, err := os.ReadFile(p["swapply"]); err == nil && p["swapply"] != "" {
			fmt.Printf(`{"data":{"id":"ses","model":%s}}`, b)
			return 0
		}
		if p["sessionmodel"] == "" {
			fmt.Print(`{"data":{"id":"ses"}}`)
			return 0
		}
		fmt.Printf(`{"data":{"id":"ses","model":%s}}`, p["sessionmodel"])
	case len(args) > 6 && args[0] == "api" && args[2] == "session.switchModel":
		fakebin.Append(p["log"], "switch "+strings.TrimPrefix(args[4], "sessionID=")+" "+args[6])
		switch {
		case p["swonce"] != "" && !fileExists(p["swonce"]):
			fakebin.Append(p["swonce"], "failed")
			fmt.Fprintln(os.Stderr, "database is locked")
			return 1
		case p["swdiebody"] != "" && strings.Contains(args[6], p["swdiebody"]):
			fmt.Fprintln(os.Stderr, "database is locked")
			return 1
		case p["swdie"] != "":
			if p["swdieapply"] != "" {
				var body struct {
					Model json.RawMessage `json:"model"`
				}
				if json.Unmarshal([]byte(args[6]), &body) == nil {
					_ = os.WriteFile(p["swapply"], body.Model, 0o644)
				}
			}
			fmt.Fprintln(os.Stderr, p["swdie"])
			return 1
		case p["swreject"] != "":
			fmt.Printf(`{"_tag":"InvalidRequestError","message":%q,"kind":"Payload"}`+"\n", p["swreject"])
			fmt.Fprintln(os.Stderr, "HTTP 400 Bad Request")
			return 1
		}
		var body struct {
			Model json.RawMessage `json:"model"`
		}
		if p["swapply"] != "" && json.Unmarshal([]byte(args[6]), &body) == nil {
			_ = os.WriteFile(p["swapply"], body.Model, 0o644)
		}
		fmt.Print(p["swanswer"])
	case len(args) == 4 && args[0] == "api" && args[2] == "GET" && strings.HasPrefix(args[3], "/api/session"):
		if b, err := os.ReadFile(p["sessionlist"]); err == nil {
			fmt.Print(string(b))
			return 0
		}
		fmt.Print(`{"data":[]}`)
	case len(args) > 1 && args[0] == "session" && args[1] == "export":
		fmt.Print(`{"messages":[]}`)
	default:
		time.Sleep(5 * time.Minute)
	}
	return 0
}

func ocsessionMain(args []string) int {
	p := fakebin.Params()
	if len(args) > 0 {
		if out, ok := p["on "+args[0]]; ok {
			fmt.Print(out)
			return 0
		}
	}
	if p["tui"] != "" && len(args) > 0 && args[0] == "--standalone" {
		time.Sleep(time.Hour)
		return 0
	}
	if strings.Join(args, " ") == "api --standalone GET /api/session?limit=1000" {
		hang, _ := time.ParseDuration(p["sessionsleep"])
		_ = os.WriteFile(p["sessions"]+".started", nil, 0o644)
		time.Sleep(hang)
		b, err := os.ReadFile(p["sessions"])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if os.Remove(p["sessions"]+".failonce") == nil {
			fmt.Fprintln(os.Stderr, "failing once")
			return 1
		}
		fmt.Print(string(b))
		return 0
	}
	if p["pid"] != "" && len(args) > 0 && args[0] == "api" {
		fakebin.Append(p["pid"], strconv.Itoa(os.Getpid()))
	}
	d, _ := time.ParseDuration(p["apisleep"])
	time.Sleep(d)
	want := []string{"api", "--standalone", "session.message.list", "--param", "sessionID=", "--param", "type=user", "--param", "order=desc", "--param", "limit=1"}
	if len(args) != len(want) || !strings.HasPrefix(args[4], "sessionID=ses_hand") || strings.Contains(strings.Join(args, ""), "&") {
		fmt.Fprintf(os.Stderr, "unexpected argv %q\n", args)
		return 1
	}
	for i, w := range want {
		if i != 4 && args[i] != w {
			fmt.Fprintf(os.Stderr, "unexpected argv %q\n", args)
			return 1
		}
	}
	if body, ok := p["body"]; ok {
		fmt.Print(body)
		return 0
	}
	data := []string{}
	if slices.Contains(strings.Split(p["messages"], ","), "user") {
		data = append(data, `{"id":"msg_1","type":"user","text":"brief"}`)
	}
	fmt.Printf(`{"data":[%s]}`, strings.Join(data, ","))
	return 0
}

func lingerMain([]string) int {
	p := fakebin.Params()
	if p["pids"] != "" {
		fakebin.Append(p["pids"], strconv.Itoa(os.Getpid()))
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(p["stop"]); err == nil {
			break
		}
	}
	if p["done"] != "" {
		_ = os.WriteFile(p["done"], nil, 0o644)
	}
	return 1
}

func quietMain([]string) int {
	if pids := fakebin.Params()["pids"]; pids != "" {
		fakebin.Append(pids, strconv.Itoa(os.Getpid()))
	}
	return 1
}

func idleMain(args []string) int {
	if slices.Equal(args, []string{"--version"}) {
		return 0
	}
	fmt.Print("> ")
	time.Sleep(time.Hour)
	return 0
}

func notifyEnvMain(args []string) int {
	line := strings.Join(append(args, os.Getenv("HAND_NOTIFY_KIND"), os.Getenv("HAND_NOTIFY_REF"), os.Getenv("HAND_NOTIFY_TEXT"), os.Getenv("HAND_NOTIFY_URL"), os.Getenv("HAND_NOTIFY_APP_URL")), "|")
	fakebin.Append(fakebin.Params()["log"], line)
	if _, err := os.Stat(fakebin.Params()["fail"]); err == nil {
		fmt.Fprintln(os.Stderr, "no such topic: "+strings.Join(args, " "))
		return 3
	}
	return 0
}

func wrapMain(args []string) int {
	p := fakebin.Params()
	fmt.Fprint(os.Stderr, p["stderr"])
	cmd := exec.Command(p["exec"], args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		return 1
	}
	return 0
}

func listerMain(args []string) int {
	p := fakebin.Params()
	if len(args) == 1 && args[0] == "--version" {
		fmt.Println(p["version"])
		return 0
	}
	listing := len(args) > 0 && slices.Contains([]string{"models", "debug", "-p"}, args[0])
	if p["log"] != "" && listing {
		fakebin.Append(p["log"], strings.Join(args, " "))
	}
	if !listing {
		hold, _ := time.ParseDuration(p["hold"])
		time.Sleep(hold)
	}
	d, _ := time.ParseDuration(p["sleep"])
	time.Sleep(d)
	fmt.Fprint(os.Stderr, p["stderr"])
	fmt.Print(p["stdout"])
	code, _ := strconv.Atoi(p["exit"])
	return code
}

func fakeMain(args []string) int {
	p := fakebin.Params()
	// codexMCPStep gives its helper its own process group, so it can outlive
	// the terminal kill and rewrite the pid log inside a temp dir the test is
	// already removing; it is no worker, so it is not recorded.
	if p["codexmcp"] != "" && len(args) > 0 && (args[0] == "mcp" || args[0] == "app-server") {
		return codexMCPMain(args)
	}
	if out := p["pidout"]; out != "" && (len(args) == 0 || args[0] != "--version") {
		marker, _ := luvus.ProcStartMarker(os.Getpid())
		fakebin.Append(out, strconv.Itoa(os.Getpid())+" "+marker)
	}
	if out := p["argv"]; out != "" {
		fakebin.Append(out, strings.Join(args, " "))
	}
	if len(args) > 0 {
		if out, ok := p["on "+args[0]]; ok {
			fmt.Print(out)
			code, _ := strconv.Atoi(p["code "+args[0]])
			return code
		}
	}
	d, _ := time.ParseDuration(p["sleep"])
	time.Sleep(d)
	for gate := p["gate"]; gate != ""; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(gate); err == nil {
			break
		}
	}
	if log := cmp.Or(p["log"], os.Getenv(p["logenv"])); log != "" {
		fakebin.Append(log, strings.TrimSpace(p["prefix"]+" "+strings.Join(args, " ")))
	}
	fmt.Fprint(os.Stderr, p["stderr"])
	code, _ := strconv.Atoi(p["exit"])
	return code
}

type harness struct {
	name   string
	t      *testing.T
	home   string
	mu     *sync.Mutex
	now    time.Time
	vars   map[string]string
	cwd    string
	in     io.Reader
	tty    bool
	errTTY bool
	exec   [][]string
	board  bool

	onGetenv func(string)
}

func newHarness(t *testing.T) *harness {
	return &harness{t: t, mu: new(sync.Mutex), home: t.TempDir(), now: time.Date(2026, 9, 26, 0, 0, 0, 0, time.UTC), vars: map[string]string{"SECONDHAND_HOME": t.TempDir(), "HAND_LUVUS_BASE": "http://127.0.0.1:1", "HAND_TEST_AS_HAND": "1", "GORACE": os.Getenv("GORACE"), "XDG_CACHE_HOME": filepath.Join(os.TempDir(), "hand-test-cache")}}
}

func (h *harness) clock() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *harness) advance(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = h.now.Add(d)
}

func (h *harness) env(out, errOut io.Writer) cli.Env {
	return cli.Env{
		Name:   h.name,
		Board:  h.board,
		Stdin:  h.stdin(),
		Stdout: out,
		Stderr: errOut,
		Getenv: func(k string) string {
			if h.onGetenv != nil {
				h.onGetenv(k)
			}
			if v, ok := h.vars[k]; ok || k != "HAND_HOME" {
				return v
			}
			return h.home
		},
		Environ: func() []string {
			var kv []string
			for k, v := range h.vars {
				kv = append(kv, k+"="+v)
			}
			return kv
		},
		Now: h.clock,
		Exec: func(argv0 string, argv, _ []string) error {
			h.exec = append(h.exec, append([]string{argv0}, argv...))
			return nil
		},
		Terminal:       func() bool { return h.tty },
		StderrTerminal: func() bool { return h.errTTY },
		Getwd: func() (string, error) {
			if h.cwd != "" {
				return h.cwd, nil
			}
			return h.home, nil
		},
	}
}

func (h *harness) stdin() io.Reader {
	if h.in == nil {
		return strings.NewReader("")
	}
	return h.in
}

func (h *harness) run(args ...string) (string, string, int) {
	var out, errOut bytes.Buffer
	code := cli.Run(args, h.env(&out, &errOut))
	return out.String(), errOut.String(), code
}

func (h *harness) ok(args ...string) string {
	h.t.Helper()
	out, errOut, code := h.run(args...)
	if code != 0 {
		h.t.Fatalf("hand %q: exit %d: %s", args, code, errOut)
	}
	return out
}

func (h *harness) runCtx(ctx context.Context, args ...string) (string, string, int) {
	var out, errOut bytes.Buffer
	env := h.env(&out, &errOut)
	env.Context = ctx
	code := cli.Run(args, env)
	return out.String(), errOut.String(), code
}

func field(out, name string) string {
	for _, l := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(l, name+": "); ok {
			if u, err := strconv.Unquote(v); err == nil {
				return u
			}
			return v
		}
	}
	return ""
}

func (h *harness) worktree(name string) string {
	h.t.Helper()
	return filepath.Join(h.vars["SECONDHAND_HOME"], "worktrees", field(h.ok("init", h.home), "id"), name)
}

func (h *harness) branch(name string) string {
	h.t.Helper()
	return "hand/" + filepath.Base(filepath.Dir(h.worktree(name))) + "/" + name
}
