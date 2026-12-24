package cli_test

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/luvus"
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
	fakebin.Append(p["log"]+".env", os.Getenv("LUVUS_HOME")+"\n"+os.Getenv("HAND_LUVUS_SOCKET"))
	if p["wide"] != "" {
		host = "0.0.0.0"
	}
	fakebin.Append(p["log"], fmt.Sprintf("start %s %d", port, time.Now().UnixNano()))
	if v := os.Getenv(p["show"]); v != "" {
		fmt.Fprintln(os.Stderr, "raw", v, "b64", base64.StdEncoding.EncodeToString([]byte(v)), "url", url.QueryEscape(v))
	}
	if n, _ := strconv.Atoi(p["crashes"]); n > 0 {
		b, _ := os.ReadFile(p["count"])
		if done, _ := strconv.Atoi(strings.TrimSpace(string(b))); done < n {
			_ = os.WriteFile(p["count"], []byte(strconv.Itoa(done+1)), 0o600)
			return 1
		}
	}
	if p["reap"] != "" {
		parent := os.Getppid()
		go func() {
			for os.Getppid() == parent {
				time.Sleep(50 * time.Millisecond)
			}
			os.Exit(1)
		}()
	}
	if plan := p["plan"]; plan != "" {
		b, _ := os.ReadFile(p["count"])
		n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		_ = os.WriteFile(p["count"], []byte(strconv.Itoa(n+1)), 0o600)
		if steps := strings.Split(plan, ","); n < len(steps) {
			ms, _ := strconv.Atoi(steps[n])
			time.Sleep(time.Duration(ms) * time.Millisecond)
			return 1
		}
	}
	if gate := p["gate"]; gate != "" {
		for _, err := os.Stat(gate); err != nil; _, err = os.Stat(gate) {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if p["die"] != "" {
		fmt.Fprintln(os.Stderr, "boom: cannot start", p["die"])
		return 1
	}
	if url := p["hang"]; url != "" {
		fmt.Fprintln(os.Stderr, url)
		time.Sleep(time.Minute)
		return 1
	}
	l, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if sf := p["stopfile"]; sf != "" {
		go func() {
			for {
				if _, err := os.Stat(sf); err == nil {
					_ = os.Remove(sf)
					os.Exit(1)
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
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
	ready, lock := *cli.MCPReadyWait, *cli.WatcherStartWait
	*cli.WatcherStartWait = 30 * time.Second
	t.Cleanup(func() {
		fx.h.run("mcp", "stop", fx.name)
		*cli.WatchExe = func() (string, error) { return "", fmt.Errorf("watcher start disabled in tests") }
		*cli.MCPReadyWait, *cli.WatcherStartWait = ready, lock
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

func (fx *mcpFixture) rename(t *testing.T, name string) {
	t.Helper()
	body, err := os.ReadFile(fx.set)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fx.set, []byte(strings.ReplaceAll(string(body), fx.name, name)), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.name = name
}

func noToken(t *testing.T, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if strings.Contains(text, mcpToken) {
			t.Fatalf("a token-shaped service name was printed: %s", text)
		}
	}
}

func (fx *mcpFixture) servePID(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fx.h.home, "mcp-run", fx.name+".pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.Fields(string(b))[0])
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

func server2(m map[string]string, log string) map[string]string {
	out := map[string]string{"log": log}
	for k, v := range m {
		out[k] = v
	}
	return out
}

const mcpToken = "sk-aaaaaaaaaaaaaaaaaaaaaaaa"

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
	events, err := st.EventsAfter(context.Background(), 0, []string{"mcp.service_started", "mcp.service_restarted", "mcp.service_stopped", "mcp.service_failed"}, 100)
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

func useRelativePaths(t *testing.T, h *harness) {
	t.Helper()
	if err := os.Symlink(h.vars["HAND_LUVUS_SOCKET"], "luvus.sock"); err != nil {
		t.Fatal(err)
	}
	old := maps.Clone(h.vars)
	h.vars["SECONDHAND_HOME"], h.vars["LUVUS_HOME"], h.vars["HAND_LUVUS_SOCKET"] = "shared", "luvus", "luvus.sock"
	t.Cleanup(func() { h.vars = old })
}

func TestMCPSharedServiceStartsFromInsideAnotherFleet(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	other := t.TempDir()
	writeFiles(t, other, map[string]string{"hand.db": ""})
	t.Chdir(other)
	useRelativePaths(t, fx.h)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("code=%d out=%q stderr=%q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(fx.h.home, "shared")); !os.IsNotExist(err) {
		t.Fatalf("the server used a second shared folder inside its fleet home: %v", err)
	}
	sock := filepath.Join(other, "luvus.sock")
	eventually(t, func() bool { return len(fx.starts()) == 1 })
	got, _ := os.ReadFile(fx.log + ".env")
	if want := filepath.Join(other, "luvus") + "\n" + sock + "\n"; string(got) != want {
		t.Fatalf("the server's Luvus paths = %q, want %q", got, want)
	}
	if got := storedSocket(t, fx.h, "attempt"); got != sock {
		t.Fatalf("attempt socket = %q, want %q: a started service takes this row for another luvus's", got, sock)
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
	if !strings.Contains(status, "browser,up,"+port) {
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
	if !strings.Contains(fx.h.ok("mcp", "status"), "browser,down,") {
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
	var got []result
	for range tasks {
		got = append(got, <-results)
	}
	for _, r := range got {
		if r.code != 0 {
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

func TestMCPSharedServiceLateStartStaysDownOnlyAfterAStop(t *testing.T) {
	stop := func(_ *testing.T, fx *mcpFixture) { fx.h.ok("mcp", "stop", "browser") }
	kill := func(t *testing.T, fx *mcpFixture) {
		proc, err := os.FindProcess(fx.servePID(t))
		if err != nil || proc.Kill() != nil {
			t.Fatalf("kill: %v", err)
		}
		mcpEventually(t, "the lock of the killed service", func() bool {
			held, err := flock.Held(filepath.Join(fx.h.home, "mcp-run", "browser.lock"))
			return err == nil && !held
		})
	}
	const stoppedWords = "shared server browser was stopped while this start waited; run the start again"
	const exitedWords = "shared server browser exited before it answered"
	for _, tc := range []struct {
		name    string
		booting bool
		own     bool
		end     func(*testing.T, *mcpFixture)
		refusal string
		starts  int
		status  string
	}{
		{"stopped", false, false, stop, stoppedWords, 1, "browser,down,"},
		{"killed", false, false, kill, "", 2, "browser,up,"},
		{"stopped while booting", true, false, stop, stoppedWords, 1, "browser,stopped,"},
		{"killed while booting", true, false, kill, "", 2, "browser,up,"},
		{"killed while its own start waits", true, true, kill, exitedWords, 1, "browser,stopped,"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := map[string]string{"reap": "1"}
			if tc.booting {
				server["plan"], server["count"] = "60000", filepath.Join(t.TempDir(), "count")
			}
			fx := newMCPFixture(t, server, `{`+mcpHandArgs+`,"idle":"0"}`)
			if tc.own {
				*cli.WatcherStartWait = 3 * time.Second
			}
			other := fx.task()
			var late func() (string, string, int)
			if tc.booting {
				if !tc.own {
					serve := exec.Command(os.Args[0], "mcp", "_serve", "--file", fx.set, "browser")
					serve.Dir = fx.h.home
					serve.Env = append(fx.h.env(io.Discard, io.Discard).Environ(), "HAND_HOME="+fx.h.home)
					if err := serve.Start(); err != nil {
						t.Fatal(err)
					}
					exited := make(chan struct{})
					go func() { _ = serve.Wait(); close(exited) }()
					t.Cleanup(func() { _ = serve.Process.Kill(); <-exited })
					mcpEventually(t, "the booting server", func() bool { return len(fx.starts()) == 1 })
				}
				late = func() (out, errOut string, code int) {
					done := make(chan struct{})
					go func() { defer close(done); out, errOut, code = fx.start("t1") }()
					mcpEventually(t, "the late start waiting for the server", func() bool {
						_, err := os.Stat(filepath.Join(fx.h.home, "mcp-run", "browser.seen"))
						return err == nil && len(fx.starts()) == 1
					})
					tc.end(t, fx)
					<-done
					return
				}
			} else {
				var entered atomic.Bool
				*cli.WatchExe = func() (string, error) {
					if entered.CompareAndSwap(false, true) {
						if out, errOut, code := fx.start(other); code != 0 {
							t.Fatalf("other start = %d %s %s", code, out, errOut)
						}
						tc.end(t, fx)
					}
					return os.Executable()
				}
				late = func() (string, string, int) { return fx.start("t1") }
			}
			out, errOut, code := late()
			want := 0
			if tc.refusal != "" {
				want = 3
			}
			if code != want || !strings.Contains(errOut, tc.refusal) {
				t.Fatalf("late start = %d %s %s", code, out, errOut)
			}
			if status := fx.h.ok("mcp", "status"); len(fx.starts()) != tc.starts || !strings.Contains(status, tc.status) {
				t.Fatalf("starts = %q, status = %s", fx.starts(), status)
			}
		})
	}
}

func TestMCPSharedServiceStopsWhenIdleAndNotBeforeItsLastWorkerEnds(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"600ms"}`)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	time.Sleep(1500 * time.Millisecond)
	if !strings.Contains(fx.h.ok("mcp", "status"), "browser,up,") {
		t.Fatal("the service stopped while an attempt used it")
	}
	fx.h.ok("attempt", "stop", "a1")
	mcpEventually(t, "the idle exit", func() bool { return strings.Contains(fx.h.ok("mcp", "status"), "browser,stopped") })
	if got := fx.events(t); !slices.Contains(got, "mcp.service_stopped browser idle") {
		t.Fatalf("events = %q", got)
	}
	if mark, err := os.ReadFile(filepath.Join(fx.h.home, "mcp-run", "browser.lock")); err != nil || len(mark) != 0 {
		t.Fatalf("an idle stop left a mark, so a waiting start would not start the service again: %q %v", mark, err)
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

func TestMCPSharedServiceAStartKeepsOrMissesTheServerItAlreadyChecked(t *testing.T) {
	for _, tc := range []struct {
		name    string
		meddle  func(*mcpFixture)
		code    int
		refusal string
		rows    []string
	}{
		{"its idle time passes", func(*mcpFixture) { time.Sleep(1500 * time.Millisecond) }, 0, "", []string{"browser,up,", "slow,up,"}},
		{"it is stopped", func(fx *mcpFixture) { fx.h.ok("mcp", "stop", "browser") }, 3, "shared server browser was stopped while this start waited; run the start again", []string{"browser,stopped,"}},
		{"its address changes", func(fx *mcpFixture) {
			writeFiles(t, fx.h.home, map[string]string{"mcp-run/browser.path": "/new\n"})
		}, 3, "shared server browser was stopped while this start waited; run the start again", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"600ms"}`)
			gate, log := filepath.Join(t.TempDir(), "gate"), filepath.Join(t.TempDir(), "slow.log")
			slow := fakebin.Install(t, t.TempDir(), "mcpserver", "mcpserver", map[string]string{"log": log, "gate": gate})
			body := fmt.Sprintf(`{"mcpServers":{"slow":{"command":%q}},"hand":{"shared":{"slow":{%s,"idle":"600ms"}}}}`, slow, mcpHandArgs)
			set, err := os.ReadFile(fx.set)
			if err != nil {
				t.Fatal(err)
			}
			var both, extra map[string]any
			if err := json.Unmarshal(set, &both); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(body), &extra); err != nil {
				t.Fatal(err)
			}
			maps.Copy(both["mcpServers"].(map[string]any), extra["mcpServers"].(map[string]any))
			maps.Copy(both["hand"].(map[string]any)["shared"].(map[string]any), extra["hand"].(map[string]any)["shared"].(map[string]any))
			if set, err = json.Marshal(both); err != nil {
				t.Fatal(err)
			}
			writeFiles(t, fx.h.home, map[string]string{"mcp/web.json": string(set)})
			t.Cleanup(func() { fx.h.run("mcp", "stop", "slow") })
			var out, errOut string
			var code int
			done := make(chan struct{})
			go func() { defer close(done); out, errOut, code = fx.start("t1") }()
			for booting := false; !booting; {
				select {
				case <-done:
					t.Fatalf("the start ended before the second server booted: %d %s %s", code, out, errOut)
				case <-time.After(25 * time.Millisecond):
					_, err := os.Stat(log)
					booting = err == nil
				}
			}
			tc.meddle(fx)
			writeFiles(t, filepath.Dir(gate), map[string]string{"gate": ""})
			<-done
			if code != tc.code || !strings.Contains(errOut, tc.refusal) {
				t.Fatalf("start = %d %s %s", code, out, errOut)
			}
			status := fx.h.ok("mcp", "status")
			for _, row := range tc.rows {
				if !strings.Contains(status, row) {
					t.Fatalf("no %q in status = %s", row, status)
				}
			}
		})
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
	fx := newMCPFixture(t, map[string]string{"hang": "http://127.0.0.1:1/start/made-up-token"}, `{`+mcpHandArgs+`,"idle":"0"}`)
	*cli.MCPReadyWait = 1500 * time.Millisecond
	out, errOut, code := fx.start("t1")
	if code == 0 || !strings.Contains(errOut+out, "did not answer within 1.5s") || !strings.Contains(errOut+out, "mcp-run/browser.log") || strings.Contains(errOut+out, "made-up-token") {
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

func TestMCPSharedServiceStartsTogetherOnOneFixedPortAreNotRefused(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	fx := newMCPFixture(t, nil, fmt.Sprintf(`{%s,"port":%d,"idle":"0"}`, mcpHandArgs, port))
	tasks := []string{fx.task(), fx.task()}
	var first atomic.Bool
	release := make(chan struct{})
	*cli.MCPPortHeld = func() {
		if first.CompareAndSwap(false, true) {
			select {
			case <-release:
			case <-time.After(20 * time.Second):
			}
		}
	}
	t.Cleanup(func() { *cli.MCPPortHeld = func() {} })
	results := make(chan string, len(tasks))
	for _, task := range tasks {
		go func() {
			out, errOut, code := fx.start(task)
			results <- fmt.Sprintf("%d %s %s", code, out, errOut)
		}()
	}
	for i := range tasks {
		if got := <-results; !strings.HasPrefix(got, "0 ") {
			t.Errorf("start = %s", got)
		}
		if i == 0 {
			close(release)
		}
	}
}

func TestMCPSharedServiceThatExitsEarlyKeepsItsLogOutOfTheError(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	dead := fakebin.Install(t, t.TempDir(), "dead", "mcpserver", map[string]string{"die": "made-up-token", "log": fx.log})
	*cli.WatchExe = func() (string, error) { return dead, nil }
	out, errOut, code := fx.start("t1")
	if code == 0 || !strings.Contains(errOut+out, "exited before it answered (exit status 1)") || !strings.Contains(errOut+out, "browser.log") || strings.Contains(errOut+out, "made-up-token") {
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
	token := mcpToken
	fx.rename(t, token)
	out, errOut, code := fx.start("t1")
	if code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	status := fx.h.ok("mcp", "status")
	if !strings.Contains(status, "service #1,up,") {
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

func TestMCPSharedServiceTokenNamedFixedPortTakenNeverPrintsTheName(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	fx := newMCPFixture(t, nil, fmt.Sprintf(`{%s,"port":%d,"idle":"0"}`, mcpHandArgs, port))
	fx.rename(t, mcpToken)
	out, errOut, code := fx.start("t1")
	if code == 0 || !strings.Contains(errOut+out, "port "+strconv.Itoa(port)+" of shared server service is taken") {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	noToken(t, out, errOut)
	fx.noAttempts(t)
}

func TestMCPSharedServiceTokenNamedUnreadyServerNeverPrintsTheName(t *testing.T) {
	fx := newMCPFixture(t, map[string]string{"die": "1"}, `{`+mcpHandArgs+`,"idle":"0"}`)
	fx.rename(t, mcpToken)
	*cli.MCPReadyWait = time.Second
	out, errOut, code := fx.start("t1")
	if code == 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	noToken(t, out, errOut)
}

func TestMCPSharedServiceTokenNamedBusyChangedDefinitionNeverPrintsTheName(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	fx.rename(t, mcpToken)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	edited, _ := os.ReadFile(fx.set)
	if err := os.WriteFile(fx.set, []byte(strings.Replace(string(edited), `"idle":"0"`, `"idle":"5m"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := fx.start(fx.task())
	if code != 0 || !strings.Contains(errOut+out, "restart when idle") || !strings.Contains(errOut+out, "mcp stop NAME") {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	noToken(t, out, errOut)
}

func TestMCPSharedServiceStopAfterTheServiceDiedNamesAShownFile(t *testing.T) {
	for _, name := range []string{"browser", mcpToken} {
		t.Run(harnessShown(name), func(t *testing.T) {
			fx := newMCPFixture(t, map[string]string{"reap": "1"}, `{`+mcpHandArgs+`,"idle":"0"}`)
			if name != "browser" {
				fx.rename(t, name)
			}
			if out, errOut, code := fx.start("t1"); code != 0 {
				t.Fatalf("start = %d %s %s", code, out, errOut)
			}
			proc, err := os.FindProcess(fx.servePID(t))
			if err != nil || proc.Kill() != nil {
				t.Fatalf("kill: %v", err)
			}
			mcpEventually(t, "the service process to be gone", func() bool {
				return proc.Signal(syscall.Signal(0)) != nil && strings.Contains(fx.h.ok("mcp", "status"), ",down,")
			})
			out := fx.h.ok("mcp", "stop", name)
			want := "Removed " + harnessShown(name) + ".pid: it named a process that is gone"
			if !strings.Contains(out, want) {
				t.Fatalf("stop = %s, want %q", out, want)
			}
			if name == mcpToken {
				noToken(t, out)
			}
		})
	}
}

func harnessShown(name string) string {
	if name == mcpToken {
		return "service"
	}
	return name
}

func TestMCPSharedServiceChangedPathStillCountsTheWorkersOfTheRunningURL(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	edited, _ := os.ReadFile(fx.set)
	if err := os.WriteFile(fx.set, []byte(strings.Replace(string(edited), `"idle":"0"`, `"path":"/other","idle":"0"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := fx.start(fx.task())
	if code != 0 || !strings.Contains(errOut+out, "restart when idle") || len(fx.starts()) != 1 {
		t.Fatalf("start = %d %s %s, starts %q: the service must not be stopped under a worker", code, out, errOut, fx.starts())
	}
	if !strings.Contains(fx.h.ok("mcp", "status"), "browser,up,") {
		t.Fatal("the service was stopped under a live worker")
	}
}

func TestMCPSharedServiceChangedPathWhileBusyKeepsTheRunningPathForNewWorkers(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	port := strconv.Itoa(portOf(t, filepath.Join(fx.h.home, "mcp-run", "browser.port")))
	edited, _ := os.ReadFile(fx.set)
	if err := os.WriteFile(fx.set, []byte(strings.Replace(string(edited), `"idle":"0"`, `"path":"/other","idle":"0"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, errOut, code := fx.start(fx.task()); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	for _, a := range []string{"a1", "a2"} {
		if gen := fx.generated(t, a); !strings.Contains(gen, `"http://127.0.0.1:`+port+`/mcp"`) {
			t.Fatalf("%s config = %s: a worker must get the path the running server serves", a, gen)
		}
	}
	fx.h.ok("mcp", "stop", fx.name)
	if out, errOut, code := fx.start(fx.task()); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	if gen := fx.generated(t, "a3"); !strings.Contains(gen, `/other"`) || regexp.MustCompile(`127\.0\.0\.1:\d+/mcp"`).MatchString(gen) {
		t.Fatalf("a3 config = %s: a restarted service serves the new path", gen)
	}
}

func holdMCPService(t *testing.T, fx *mcpFixture, handler http.Handler) {
	t.Helper()
	run := filepath.Join(fx.h.home, "mcp-run")
	if err := os.MkdirAll(filepath.Join(run, "gen"), 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(run, "browser.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := flock.Lock(lock, false); !ok || err != nil {
		t.Fatalf("lock = %v, %v", ok, err)
	}
	t.Cleanup(func() { _ = flock.Release(lock); _ = lock.Close() })
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	if err := os.WriteFile(filepath.Join(run, "browser.port"), []byte(strconv.Itoa(port)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMCPSharedServiceWithoutAHashIsNotJudgedAChangedDefinition(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hand.shared is refused on Windows")
	}
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	holdMCPService(t, fx, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	sleeper := exec.Command("sleep", "60")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	gone := make(chan struct{})
	go func() { _ = sleeper.Wait(); close(gone) }()
	t.Cleanup(func() { _ = sleeper.Process.Kill(); <-gone })
	marker, err := luvus.ProcStartMarker(sleeper.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	pidFile := filepath.Join(fx.h.home, "mcp-run", "browser.pid")
	if err := os.WriteFile(pidFile, []byte(fmt.Sprintf("%d %s\n", sleeper.Process.Pid, marker)), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	select {
	case <-gone:
		t.Fatal("a service that had not written its hash yet was stopped as a changed definition")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestMCPSharedServiceReadinessDoesNotFollowARedirect(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	hit := make(chan struct{}, 1)
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit <- struct{}{} }))
	defer elsewhere.Close()
	holdMCPService(t, fx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL, http.StatusFound)
	}))
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	select {
	case <-hit:
		t.Fatal("the readiness check followed a redirect to another address")
	default:
	}
}

func TestMCPScrubRewritesTheLogAndUnitHintsOfAHiddenName(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	unit := "secondhand-mcp-f1-" + mcpToken
	log := filepath.Join(home, "mcp-run", mcpToken+".log")
	cause := fmt.Errorf("unit failed; read %s or run `journalctl --user -u %s`", log, unit)
	got := cli.MCPScrub(home, "f1", mcpToken, cause).Error()
	want := "unit failed; read the log in mcp-run/ or run `journalctl --user -u 'secondhand-mcp-f1-*'`"
	if got != want {
		t.Fatalf("shown = %q, want %q", got, want)
	}
	if shown := cli.MCPScrub(home, "f1", "browser", cause); shown != cause {
		t.Fatalf("a safe name must pass the error through unchanged, got %v", shown)
	}
	if !errors.Is(cli.MCPScrub(home, "f1", mcpToken, state.ErrConflict), state.ErrConflict) {
		t.Fatal("the shown error lost its cause")
	}
}

func TestMCPSharedServiceServerEndsWhenItsServiceIsKilled(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the server child dies with its parent only on Linux")
	}
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	port := portOf(t, filepath.Join(fx.h.home, "mcp-run", "browser.port"))
	proc, err := os.FindProcess(fx.servePID(t))
	if err != nil || proc.Kill() != nil {
		t.Fatalf("kill: %v", err)
	}
	mcpEventually(t, "the server to end with its service", func() bool {
		c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond)
		if err != nil {
			return true
		}
		_ = c.Close()
		return false
	})
}

func TestMCPSharedServiceRestartsWhenTheServiceLeavesBetweenTheCheckAndTheWait(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	run := filepath.Join(fx.h.home, "mcp-run")
	if err := os.MkdirAll(filepath.Join(run, "gen"), 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(run, "browser.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := flock.Lock(lock, false); !ok || err != nil {
		t.Fatalf("lock = %v, %v", ok, err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = flock.Release(lock)
	}()
	out, errOut, code := fx.start("t1")
	if code != 0 || len(fx.starts()) != 1 {
		t.Fatalf("start = %d %s %s, starts %q", code, out, errOut, fx.starts())
	}
}

func TestMCPSharedServiceKeepsItsPortWhileAWorkerUsesIt(t *testing.T) {
	stop := filepath.Join(t.TempDir(), "stop")
	fx := newMCPFixture(t, map[string]string{"stopfile": stop}, `{`+mcpHandArgs+`,"idle":"0"}`)
	fx.h.vars["HAND_TEST_MCP_BACKOFF"] = "400ms"
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	portFile := filepath.Join(fx.h.home, "mcp-run", "browser.port")
	port := portOf(t, portFile)
	if err := os.WriteFile(stop, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var hold net.Listener
	mcpEventually(t, "the port to be free", func() bool {
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		hold = l
		return err == nil
	})
	time.Sleep(600 * time.Millisecond)
	_ = hold.Close()
	mcpEventually(t, "the server to answer on its first port", func() bool {
		c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond)
		if err != nil {
			return false
		}
		_ = c.Close()
		return true
	})
	if got := portOf(t, portFile); got != port {
		t.Fatalf("port %d then %d: a worker holds the first one", port, got)
	}
}

func TestMCPSharedServiceBackoffStopsDoublingAtThirtyTimesTheFirstWait(t *testing.T) {
	base := *cli.MCPBackoff
	var wait time.Duration
	var waits []time.Duration
	for range 8 {
		wait = cli.MCPNextBackoff(wait, 30*base-1)
		waits = append(waits, wait/base)
	}
	if want := []time.Duration{1, 2, 4, 8, 16, 30, 30, 30}; !slices.Equal(waits, want) {
		t.Fatalf("waits = %d times the first, want %d", waits, want)
	}
}

func TestMCPSharedServiceBackoffResetsAfterALongRun(t *testing.T) {
	base := *cli.MCPBackoff
	if got := cli.MCPNextBackoff(30*base, 30*base); got != base {
		t.Fatalf("wait after a run of thirty times the first = %s, want %s", got, base)
	}
	fx := newMCPFixture(t, map[string]string{"plan": "0,0,0,0,0,0,800", "count": filepath.Join(t.TempDir(), "count")}, `{`+mcpHandArgs+`,"idle":"0"}`)
	slept := filepath.Join(t.TempDir(), "slept")
	fx.h.vars["HAND_TEST_MCP_BACKOFF"], fx.h.vars["HAND_TEST_MCP_WAITS"] = "20ms", slept
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	var waits []string
	for _, e := range fx.events(t) {
		if _, wait, ok := strings.Cut(e, "; restart in "); ok {
			waits = append(waits, wait)
		}
	}
	b, err := os.ReadFile(slept)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(b)); len(waits) != 7 || waits[6] != "20ms" || !slices.Equal(got, waits) {
		t.Fatalf("recorded waits = %q, slept = %q: want seven, each slept as recorded, and 20ms again after the run of 800ms", waits, got)
	}
}

func TestMCPBeyondLoopbackAnswersOnAnyAddressOfEitherFamily(t *testing.T) {
	v4, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer v4.Close()
	p4 := v4.Addr().(*net.TCPAddr).Port
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	none := closed.Addr().(*net.TCPAddr).Port
	_ = closed.Close()
	lo4, lo6 := net.ParseIP("127.0.0.1"), net.ParseIP("::1")
	if !cli.MCPAnyAnswers([]net.IP{lo6, lo4}, p4) {
		t.Fatal("an answer on the second address was missed")
	}
	if cli.MCPAnyAnswers([]net.IP{lo6, lo4}, none) || cli.MCPAnyAnswers(nil, p4) {
		t.Fatal("an answer was invented")
	}
	v6, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("no IPv6 loopback to listen on")
	}
	defer v6.Close()
	p6 := v6.Addr().(*net.TCPAddr).Port
	if !cli.MCPAnyAnswers([]net.IP{lo4, lo6}, p6) {
		t.Fatal("an IPv6 listener was missed")
	}
}

func TestMCPBeyondLoopbackCandidatesAreEveryRoutableAddress(t *testing.T) {
	cidr := func(s string) net.Addr {
		ip, n, err := net.ParseCIDR(s)
		if err != nil {
			t.Fatal(err)
		}
		n.IP = ip
		return n
	}
	got := cli.MCPOtherAddrs([]net.Addr{
		cidr("10.1.1.1/24"), cidr("127.0.0.1/8"), cidr("169.254.1.1/16"), cidr("192.168.1.5/24"),
		cidr("fd00::5/64"), cidr("fe80::1/64"), cidr("::1/128"), cidr("2001:db8::7/64"),
	})
	var shown []string
	for _, ip := range got {
		shown = append(shown, ip.String())
	}
	if want := []string{"10.1.1.1", "192.168.1.5", "fd00::5", "2001:db8::7"}; !slices.Equal(shown, want) {
		t.Fatalf("candidates = %q, want %q", shown, want)
	}
}

func TestMCPSharedServiceCountsACodexWorker(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"600ms"}`)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	port := strconv.Itoa(portOf(t, filepath.Join(fx.h.home, "mcp-run", "browser.port")))
	argv, err := json.Marshal([]string{"codex", "-c", `mcp_servers.browser.url="http://127.0.0.1:` + port + `/mcp"`, "prompt"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(fx.h.home, "hand.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE attempt SET argv = ? WHERE id = 1`, string(argv)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if !strings.Contains(fx.h.ok("mcp", "status"), "browser,up,"+port) {
		t.Fatal("the service stopped while a codex worker used it")
	}
}
