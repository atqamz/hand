package cli_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

func mcpServerMain(args []string) int {
	p := fakebin.Params()
	host, port := "127.0.0.1", ""
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--host":
			host = args[i+1]
		case "--port":
			port = args[i+1]
		}
	}
	if p["wide"] != "" {
		host = "0.0.0.0"
	}
	fakebin.Append(p["log"], fmt.Sprintf("start %s %d", port, time.Now().UnixNano()))
	if n, _ := strconv.Atoi(p["crashes"]); n > 0 {
		b, _ := os.ReadFile(p["count"])
		if done, _ := strconv.Atoi(strings.TrimSpace(string(b))); done < n {
			_ = os.WriteFile(p["count"], []byte(strconv.Itoa(done+1)), 0o600)
			return 1
		}
	}
	if p["die"] != "" {
		fmt.Fprintln(os.Stderr, "boom: cannot start")
		return 1
	}
	l, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	for {
		c, err := l.Accept()
		if err != nil {
			return 1
		}
		go func() {
			_, _ = c.Write([]byte("HTTP/1.1 406 Not Acceptable\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
			_ = c.Close()
		}()
	}
}

type mcpFixture struct {
	*attemptFixture
	log   string
	tasks int
	set   string
	name  string
}

func newMCPFixture(t *testing.T, server map[string]string, hand string) *mcpFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("hand.shared is refused on Windows")
	}
	fx := &mcpFixture{attemptFixture: newAttemptFixture(t), tasks: 1, name: "browser"}
	fx.log = filepath.Join(t.TempDir(), "server.log")
	server = server2(server, fx.log)
	exe := fakebin.Install(t, t.TempDir(), "mcpserver", "mcpserver", server)
	*cli.WatchExe = os.Executable
	ready := *cli.MCPReadyWait
	*cli.MCPReadyWait = 3 * time.Second
	t.Cleanup(func() {
		fx.h.run("mcp", "stop", fx.name)
		*cli.WatchExe = func() (string, error) { return "", fmt.Errorf("watcher start disabled in tests") }
		*cli.MCPReadyWait = ready
	})
	if err := os.Mkdir(filepath.Join(fx.h.home, "mcp"), 0o700); err != nil {
		t.Fatal(err)
	}
	fx.set = filepath.Join(fx.h.home, "mcp", "web.json")
	body := fmt.Sprintf(`{"mcpServers":{"browser":{"command":%q,"env":{"TOKEN":"never-in-config"}},"docs":{"type":"http","url":"https://d.example/mcp"}},"hand":{"shared":{"browser":%s}}}`, exe, hand)
	if err := os.WriteFile(fx.set, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return fx
}

func server2(m map[string]string, log string) map[string]string {
	out := map[string]string{"log": log}
	for k, v := range m {
		out[k] = v
	}
	return out
}

const mcpHandArgs = `"args":["--host","{host}","--port","{port}"]`

func (fx *mcpFixture) task() string {
	fx.tasks++
	name := "t" + strconv.Itoa(fx.tasks)
	if fx.tasks > 1 {
		fx.h.ok("task", "add", "app", "Task "+name)
		fx.h.ok("task", "start", name)
	}
	return name
}

func (fx *mcpFixture) start(task string) (string, string, int) {
	return fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--mcp", "web", "--prompt-file", fx.brief, task)
}

func (fx *mcpFixture) starts() []string {
	b, _ := os.ReadFile(fx.log)
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func (fx *mcpFixture) events(t *testing.T) []string {
	t.Helper()
	st, err := state.OpenRead(filepath.Join(fx.h.home, "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	events, err := st.EventsAfter(context.Background(), 0, []string{"mcp.service_started", "mcp.service_restarted", "mcp.service_stopped"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		out = append(out, e.Kind+" "+e.Detail)
	}
	return out
}

func (fx *mcpFixture) generated(t *testing.T, attempt string) string {
	t.Helper()
	for _, line := range strings.Split(fx.h.ok("attempt", "show", attempt), "\n") {
		if path, ok := strings.CutPrefix(line, "mcp: "); ok {
			b, err := os.ReadFile(strings.Trim(path, `"`))
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}
	t.Fatalf("attempt %s has no mcp path", attempt)
	return ""
}

func mcpEventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (rt *fakeRuntime) created() int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return len(rt.creates)
}

func (fx *mcpFixture) noAttempts(t *testing.T) {
	t.Helper()
	if out := fx.h.ok("attempt", "list"); strings.Contains(out, "a1") || fx.rt.created() != 0 {
		t.Fatalf("an attempt or pane exists after the refusal: %s", out)
	}
}

func TestMCPSharedServiceIsStartedOnceAndConfigHoldsOnlyItsURL(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	out, errOut, code := fx.start("t1")
	if code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	status := fx.h.ok("mcp", "status")
	port := strconv.Itoa(portOf(t, filepath.Join(fx.h.home, "mcp-run", "browser.port")))
	if !strings.Contains(status, "browser,running,"+port) {
		t.Fatalf("status = %s, port %s", status, port)
	}
	config := fx.generated(t, "a1")
	for _, leak := range []string{`"env"`, `"hand"`, "never-in-config", "mcpserver", `"command"`} {
		if strings.Contains(config, leak) {
			t.Fatalf("generated config holds %s: %s", leak, config)
		}
	}
	if !strings.Contains(config, `"url":"http://127.0.0.1:`+port+`/mcp"`) || !strings.Contains(config, `"https://d.example/mcp"`) {
		t.Fatalf("config = %s", config)
	}
	if runtime.GOOS != "windows" {
		for _, line := range strings.Split(fx.h.ok("attempt", "show", "a1"), "\n") {
			if path, ok := strings.CutPrefix(line, "mcp: "); ok {
				if info, err := os.Stat(strings.Trim(path, `"`)); err != nil || info.Mode().Perm() != 0o600 {
					t.Fatalf("mode = %v, %v", info, err)
				}
			}
		}
	}
	second := fx.task()
	if out, errOut, code := fx.start(second); code != 0 {
		t.Fatalf("second start = %d %s %s", code, out, errOut)
	}
	if fx.generated(t, "a2") != config || len(fx.starts()) != 1 {
		t.Fatalf("the second attempt must share the service: starts %q", fx.starts())
	}
	if list := fx.h.ok("mcp", "list"); !strings.Contains(list, `web,"browser,docs",browser,`) {
		t.Fatalf("list = %s", list)
	}
	if got := fx.events(t); len(got) != 1 || got[0] != "mcp.service_started browser port "+port {
		t.Fatalf("events = %q", got)
	}
	if out := fx.h.ok("mcp", "stop", "browser"); !strings.Contains(out, "service: stopped") {
		t.Fatalf("stop = %s", out)
	}
	if !strings.Contains(fx.h.ok("mcp", "status"), "browser,stopped") {
		t.Fatalf("status after stop = %s", fx.h.ok("mcp", "status"))
	}
	mcpEventually(t, "the stop event", func() bool { return slices.Contains(fx.events(t), "mcp.service_stopped browser signal") })
	if out := fx.h.ok("mcp", "stop", "browser"); !strings.Contains(out, "service: not running") {
		t.Fatalf("second stop = %s", out)
	}
}

func portOf(t *testing.T, file string) int {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func TestMCPSharedServiceFirstUseRaceStartsOneProcess(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	tasks := []string{fx.task(), fx.task()}
	type result struct {
		out, errOut string
		code        int
	}
	results := make(chan result, 2)
	for _, task := range tasks {
		go func() {
			out, errOut, code := fx.start(task)
			results <- result{out, errOut, code}
		}()
	}
	for range tasks {
		if r := <-results; r.code != 0 {
			t.Fatalf("start = %d %s %s", r.code, r.out, r.errOut)
		}
	}
	if starts := fx.starts(); len(starts) != 1 {
		t.Fatalf("server starts = %q, want one process", starts)
	}
	if got := fx.events(t); len(got) != 1 || !strings.HasPrefix(got[0], "mcp.service_started browser port ") {
		t.Fatalf("events = %q", got)
	}
}

func TestMCPSharedServiceStopsWhenIdleAndNotBeforeItsLastWorkerEnds(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"600ms"}`)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	time.Sleep(1500 * time.Millisecond)
	if !strings.Contains(fx.h.ok("mcp", "status"), "browser,running") {
		t.Fatal("the service stopped while an attempt used it")
	}
	fx.h.ok("attempt", "stop", "a1")
	mcpEventually(t, "the idle exit", func() bool { return strings.Contains(fx.h.ok("mcp", "status"), "browser,stopped") })
	if got := fx.events(t); !slices.Contains(got, "mcp.service_stopped browser idle") {
		t.Fatalf("events = %q", got)
	}
	port := portOf(t, filepath.Join(fx.h.home, "mcp-run", "browser.port"))
	second := fx.task()
	if out, errOut, code := fx.start(second); code != 0 {
		t.Fatalf("restart after idle = %d %s %s", code, out, errOut)
	}
	if got := portOf(t, filepath.Join(fx.h.home, "mcp-run", "browser.port")); got != port || len(fx.starts()) != 2 {
		t.Fatalf("port %d then %d, starts %q: the port must stay while it is free", port, got, fx.starts())
	}
}

func TestMCPSharedServiceRestartsACrashedServerWithBackoffOnTheSamePort(t *testing.T) {
	fx := newMCPFixture(t, map[string]string{"crashes": "2", "count": filepath.Join(t.TempDir(), "count")}, `{`+mcpHandArgs+`,"idle":"0"}`)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	starts := fx.starts()
	if len(starts) != 3 {
		t.Fatalf("starts = %q", starts)
	}
	var ports, times []int64
	b, _ := os.ReadFile(fx.log)
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var port, at int64
		if _, err := fmt.Sscanf(line, "start %d %d", &port, &at); err != nil {
			t.Fatal(err)
		}
		ports = append(ports, port)
		times = append(times, at)
	}
	if ports[0] != ports[1] || ports[1] != ports[2] {
		t.Fatalf("ports = %v: a restart must keep the port", ports)
	}
	first, second := time.Duration(times[1]-times[0]), time.Duration(times[2]-times[1])
	if first < 90*time.Millisecond || second < 190*time.Millisecond {
		t.Fatalf("restart gaps %v, %v: want at least the backoff 100ms then 200ms", first, second)
	}
	restarts := 0
	for _, e := range fx.events(t) {
		if strings.HasPrefix(e, "mcp.service_restarted browser exited") {
			restarts++
		}
	}
	if restarts != 2 {
		t.Fatalf("events = %q", fx.events(t))
	}
}

func TestMCPSharedServiceRefusesAServerThatListensBeyondLoopback(t *testing.T) {
	addrs, _ := net.InterfaceAddrs()
	external := false
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok && ip.IP.To4() != nil && !ip.IP.IsLoopback() && !ip.IP.IsLinkLocalUnicast() {
			external = true
		}
	}
	if !external {
		t.Skip("no non-loopback IPv4 address to dial")
	}
	fx := newMCPFixture(t, map[string]string{"wide": "1"}, `{`+mcpHandArgs+`,"idle":"0"}`)
	out, errOut, code := fx.start("t1")
	if code == 0 || !strings.Contains(errOut+out, "listens beyond loopback") || strings.Contains(errOut+out, "web.json") {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	fx.noAttempts(t)
	mcpEventually(t, "the service to stop", func() bool { return strings.Contains(fx.h.ok("mcp", "status"), "browser,stopped") })
}

func TestMCPSharedServiceFailedReadinessLeavesNoWorktree(t *testing.T) {
	fx := newMCPFixture(t, map[string]string{"die": "1"}, `{`+mcpHandArgs+`,"idle":"0"}`)
	*cli.MCPReadyWait = 1500 * time.Millisecond
	out, errOut, code := fx.start("t1")
	if code == 0 || !strings.Contains(errOut+out, "did not answer within 1.5s") || !strings.Contains(errOut+out, "mcp-run/browser.log") {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	fx.noAttempts(t)
	entries, _ := os.ReadDir(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "worktrees"))
	for _, e := range entries {
		if sub, _ := os.ReadDir(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "worktrees", e.Name())); len(sub) != 0 {
			t.Fatalf("worktrees left behind: %v", sub)
		}
	}
	mcpEventually(t, "the failed service to be stopped", func() bool { return strings.Contains(fx.h.ok("mcp", "status"), "browser,stopped") })
}

func TestMCPSharedServiceFixedPortThatIsTakenRefusesTheStart(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	fx := newMCPFixture(t, nil, fmt.Sprintf(`{%s,"port":%d,"idle":"0"}`, mcpHandArgs, port))
	out, errOut, code := fx.start("t1")
	if code == 0 || !strings.Contains(errOut+out, "port "+strconv.Itoa(port)+" of shared server browser is taken") {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	fx.noAttempts(t)
}

func TestMCPSharedServiceInvalidHandKeyRefusesTheStart(t *testing.T) {
	fx := newMCPFixture(t, nil, `{"nope":1}`)
	out, errOut, code := fx.start("t1")
	if code != 2 || !strings.Contains(errOut+out, "hand: shared.browser: unknown field nope") {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	fx.noAttempts(t)
	if list := fx.h.ok("mcp", "list"); !strings.Contains(list, "invalid") || !strings.Contains(list, "unknown field nope") {
		t.Fatalf("list = %s", list)
	}
	if len(fx.starts()) != 0 {
		t.Fatalf("a refused set started a server: %q", fx.starts())
	}
}

func TestMCPSharedServiceRestartsOnAChangedDefinitionOnlyWhenIdle(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	edited, err := os.ReadFile(fx.set)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fx.set, []byte(strings.Replace(string(edited), `"idle":"0"`, `"idle":"5m"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	second := fx.task()
	out, errOut, code := fx.start(second)
	if code != 0 || !strings.Contains(errOut+out, "restart when idle") || len(fx.starts()) != 1 {
		t.Fatalf("start with a live worker = %d %s %s, starts %q", code, out, errOut, fx.starts())
	}
	fx.h.ok("attempt", "stop", "a1")
	fx.h.ok("attempt", "stop", "a2")
	third := fx.task()
	if out, errOut, code := fx.start(third); code != 0 {
		t.Fatalf("start when idle = %d %s %s", code, out, errOut)
	}
	if len(fx.starts()) != 2 {
		t.Fatalf("starts = %q, want a restart", fx.starts())
	}
}

func TestMCPSetWithoutAHandKeyIsPassedThroughUntouched(t *testing.T) {
	fx := newAttemptFixture(t)
	if err := os.Mkdir(filepath.Join(fx.h.home, "mcp"), 0o700); err != nil {
		t.Fatal(err)
	}
	set := filepath.Join(fx.h.home, "mcp", "web.json")
	if err := os.WriteFile(set, []byte(`not json at all`), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--mcp", "web", "--prompt-file", fx.brief, "t1")
	if show := fx.h.ok("attempt", "show", "a1"); !strings.Contains(show, "mcp_set: web\n") {
		t.Fatalf("show = %s", show)
	}
	if _, err := os.Stat(filepath.Join(fx.h.home, "mcp-run")); err == nil {
		t.Fatal("a plain set must not create mcp-run")
	}
}

func TestMCPSharedServiceNamedLikeASecretIsNeverPrinted(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	token := "sk-aaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	fx.name = token
	body, err := os.ReadFile(fx.set)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fx.set, []byte(strings.ReplaceAll(string(body), "browser", token)), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := fx.start("t1")
	if code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	status := fx.h.ok("mcp", "status")
	if !strings.Contains(status, "service #1,running,") {
		t.Fatalf("status = %s", status)
	}
	stop := fx.h.ok("mcp", "stop", token)
	all := append([]string{out, errOut, status, stop, fx.h.ok("mcp", "list")}, fx.events(t)...)
	if !strings.Contains(strings.Join(all[5:], "\n"), "mcp.service_started service port ") {
		t.Fatalf("events = %q", fx.events(t))
	}
	for _, text := range all {
		if strings.Contains(text, token) {
			t.Fatalf("a token-shaped service name was printed: %s", text)
		}
	}
	if _, _, code := fx.h.run("mcp", "stop", "Not A Name"); code != 2 {
		t.Fatalf("stop with a bad name = %d", code)
	}
}
