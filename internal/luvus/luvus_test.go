package luvus_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
)

func TestMain(m *testing.M) {
	fakebin.Main(map[string]func([]string) int{"args": fakebin.RecordArgs, "tool": func(args []string) int {
		p := fakebin.Params()
		line := p["name"]
		for _, a := range args {
			line += " [" + a + "]"
		}
		fakebin.Append(p["calls"], line)
		return 0
	}, "env": func([]string) int {
		p := fakebin.Params()
		var b strings.Builder
		for _, k := range []string{"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0"} {
			b.WriteString(k + "=" + os.Getenv(k) + "\n")
		}
		if os.WriteFile(p["out"], []byte(b.String()), 0o600) != nil {
			return 1
		}
		return 0
	}, "screen": func([]string) int {
		fmt.Print("\r\n  Folder access\r\n  Trust this folder?\r\n\r\n> 1. Trust and continue\r\n  2. Quit\r\n\r\n  enter continue · esc quit\r\n")
		if _, err := bufio.NewReader(os.Stdin).ReadByte(); err != nil {
			return 1
		}
		fmt.Print("\r\nkey received\r\n")
		time.Sleep(5 * time.Minute)
		return 0
	}, "sleep": func([]string) int {
		time.Sleep(5 * time.Minute)
		return 0
	}, "luvus": func(args []string) int {
		p := fakebin.Params()
		v := p["version"]
		if exe, _ := os.Executable(); p["copy"] != "" && strings.HasPrefix(filepath.Base(exe), ".luvus-") {
			v = p["copy"]
		}
		if v != "" && len(args) > 0 && args[0] == "--version" {
			fmt.Println("luvus " + v)
			return 0
		}
		if p["out"] != "" {
			fmt.Println(p["out"])
		}
		code, _ := strconv.Atoi(p["exit"])
		return code
	}})
	os.Exit(m.Run())
}

func sock(t *testing.T) string { return fakeuhp.ShortSocket(t) }

func vars(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

const longLuvusHome = "/home/operator/.local/share/hand-tests/a-luvus-home-long-enough-to-pass-one-hundred-bytes"

func socketUnder(t *testing.T, root string) {
	t.Helper()
	want := fmt.Sprintf("%s/luvus-%d/c99ecb6d59337400-api.sock", root, os.Geteuid())
	if got := luvus.SocketPath(vars(map[string]string{"LUVUS_HOME": longLuvusHome}), "hand"); got != want {
		t.Fatalf("long = %s, want %s", got, want)
	}
}

func TestCallSendsOneEnvelopeAndDecodesReplies(t *testing.T) {
	srv := fakeuhp.Start(t, sock(t))
	srv.Handle("ping", func(json.RawMessage) (any, error) {
		return map[string]any{"type": "pong", "version": "0.14.2"}, nil
	})
	srv.Handle("boom", func(json.RawMessage) (any, error) {
		return nil, fakeuhp.Fail{Code: "not_found", Message: "pane not found"}
	})
	c := luvus.Client{Socket: srv.Socket}
	var pong struct {
		Version string `json:"version"`
	}
	if err := c.Call(context.Background(), "ping", nil, &pong); err != nil || pong.Version != "0.14.2" {
		t.Fatalf("ping = %+v, %v", pong, err)
	}
	err := c.Call(context.Background(), "boom", map[string]string{"pane": "9"}, nil)
	if luvus.Code(err) != "not_found" || !strings.Contains(err.Error(), "pane not found") {
		t.Fatalf("boom err = %v", err)
	}
	if got := string(srv.Calls("boom")[0]); got != `{"pane":"9"}` {
		t.Fatalf("params = %s", got)
	}
	if got := string(srv.Calls("ping")[0]); got != `{}` {
		t.Fatalf("nil params = %s", got)
	}
	if err := (luvus.Client{Socket: sock(t)}).Call(context.Background(), "ping", nil, nil); !errors.Is(err, luvus.ErrUnreachable) {
		t.Fatalf("no server err = %v", err)
	}
}

func TestDialRelistsOnce(t *testing.T) {
	srv := fakeuhp.Start(t, sock(t))
	var stale []string
	c := luvus.Client{Socket: sock(t), Relist: func(_ context.Context, old string) (string, error) {
		stale = append(stale, old)
		return srv.Socket, nil
	}}
	if _, err := c.Check(context.Background()); err != nil || len(stale) != 1 || stale[0] != c.Socket {
		t.Fatalf("check = %v after relisting %q", err, stale)
	}
	stale = nil
	dead := sock(t)
	c.Relist = func(_ context.Context, old string) (string, error) {
		stale = append(stale, old)
		return dead, nil
	}
	if _, err := c.Check(context.Background()); !errors.Is(err, luvus.ErrUnreachable) || len(stale) != 1 {
		t.Fatalf("check = %v after relisting %q", err, stale)
	}
	c.Relist = func(context.Context, string) (string, error) { return "", errors.New("no such session") }
	if _, err := c.Check(context.Background()); !errors.Is(err, luvus.ErrUnreachable) || !strings.Contains(err.Error(), "no such session") {
		t.Fatalf("check with a failing relist = %v", err)
	}
}

func TestCheckPinsProtocolAndMethods(t *testing.T) {
	srv := fakeuhp.Start(t, sock(t))
	c := luvus.Client{Socket: srv.Socket}
	caps, err := c.Check(context.Background())
	if err != nil || caps.ServerGeneration != "gen-1" {
		t.Fatalf("check = %+v, %v", caps, err)
	}
	srv.Handle("uhp.capabilities", func(json.RawMessage) (any, error) {
		return map[string]any{"protocol": map[string]any{"name": "luvus-uhp", "major": 2}, "methods": luvus.Required}, nil
	})
	if _, err := c.Check(context.Background()); !errors.Is(err, luvus.ErrIncompatible) {
		t.Fatalf("major 2 err = %v", err)
	}
	srv.Handle("uhp.capabilities", func(json.RawMessage) (any, error) {
		return map[string]any{"protocol": map[string]any{"name": "luvus-uhp", "major": 1}, "methods": luvus.Required[1:]}, nil
	})
	if _, err := c.Check(context.Background()); !errors.Is(err, luvus.ErrIncompatible) {
		t.Fatalf("missing method err = %v", err)
	}
}

func TestEnsureStartsTheServerOnlyWhenUnreachable(t *testing.T) {
	path := sock(t)
	c := luvus.Client{Socket: path}
	starts := 0
	start := func() error {
		starts++
		fakeuhp.Start(t, path)
		return nil
	}
	if _, err := luvus.Ensure(context.Background(), c, start); err != nil || starts != 1 {
		t.Fatalf("first ensure: starts=%d err=%v", starts, err)
	}
	if _, err := luvus.Ensure(context.Background(), c, start); err != nil || starts != 1 {
		t.Fatalf("second ensure: starts=%d err=%v", starts, err)
	}
	expired, stop := context.WithTimeout(context.Background(), 0)
	defer stop()
	_, err := luvus.Ensure(expired, c, func() error { starts++; return nil })
	if !errors.Is(err, luvus.ErrUnreachable) || starts != 1 {
		t.Fatalf("a dial that ran out of time: starts=%d err=%v", starts, err)
	}
}

func TestEnsureStartsOnlyWhenLuvusListsNoServer(t *testing.T) {
	const session = "secondhand-f1"
	listed := func(address, dir string) string {
		b, _ := json.Marshal(map[string]any{"sessions": []any{map[string]any{"name": session, "session_dir": dir, "endpoint": map[string]string{"address": address}}}})
		return string(b)
	}
	stale := sock(t)
	if runtime.GOOS == "windows" {
		stale = fmt.Sprintf(`\\.\pipe\hand-test-gone-%d`, os.Getpid())
	}
	crashed := t.TempDir()
	if err := os.WriteFile(filepath.Join(crashed, "server.pid"), []byte("999999999 gone\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, known, fake string
		params            map[string]string
		timeout           time.Duration
		starts            int
		says              string
	}{
		{name: "a new machine has no session", fake: "luvus", params: map[string]string{"out": `{"sessions":[]}`}, starts: 1},
		{name: "a crash left the address and server.pid", known: stale, fake: "luvus", params: map[string]string{"out": listed(stale, crashed)}, starts: 1},
		{name: "the session list fails", fake: "luvus", params: map[string]string{"exit": "1"}},
		{name: "the session list is cut short", fake: "luvus", params: map[string]string{"out": `{"sessions":[`}},
		{name: "the session list takes too long", fake: "sleep", timeout: 500 * time.Millisecond, says: "luvus session list: took over "},
		{name: "the pipe it knew cannot be dialed", known: stale, fake: "luvus", params: map[string]string{"exit": "1"}, says: stale},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := fakebin.Install(t, dir, "luvus", tc.fake, tc.params)
			c := luvus.Client{Socket: tc.known, Timeout: tc.timeout, Relist: func(ctx context.Context, _ string) (string, error) {
				addr, _, err := luvus.Address(ctx, bin, session, os.Environ())
				return addr, err
			}}
			starts := 0
			_, err := luvus.Ensure(context.Background(), c, func() error {
				starts++
				srv := fakeuhp.Start(t, sock(t))
				fakebin.Install(t, dir, "luvus", "luvus", map[string]string{"out": listed(srv.Socket, dir)})
				return nil
			})
			if starts != tc.starts || (err == nil) != (tc.starts == 1) {
				t.Fatalf("starts=%d err=%v", starts, err)
			}
			if tc.starts == 0 && (!errors.Is(err, luvus.ErrUnreachable) || !strings.Contains(err.Error(), "luvus session list") || !strings.Contains(err.Error(), tc.says)) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestScrubDropsAgentAndPaneVariables(t *testing.T) {
	got := luvus.Scrub([]string{"HOME=/h", "CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli", "CODEX_SANDBOX=seatbelt", "LUVUS_PANE_ID=3", "LUVUS_SOCKET_PATH=/s", "LUVUS_HOME=/l", "PATH=/bin", "CLAUDECODEX=keep", "CODEX_HOME=/c", "HAND_HOME=/fleet"})
	want := []string{"HOME=/h", "LUVUS_HOME=/l", "PATH=/bin", "CLAUDECODEX=keep", "CODEX_HOME=/c"}
	if !slices.Equal(got, want) {
		t.Fatalf("scrub = %q", got)
	}
}

func TestCallGivesUpOnASilentServer(t *testing.T) {
	for _, c := range []struct {
		name    string
		timeout time.Duration
		cancel  bool
		grace   time.Duration
		answers bool
		want    error
		or      error
	}{
		{"the time is up", 200 * time.Millisecond, false, time.Hour, false, os.ErrDeadlineExceeded, nil},
		{"the context is cancelled", time.Hour, true, 10 * time.Millisecond, false, context.Canceled, nil},
		{"the answer comes after the cancel", time.Hour, true, time.Hour, true, nil, nil},
		{"the time is up before the grace ends", 500 * time.Millisecond, true, time.Hour, false, context.Canceled, os.ErrDeadlineExceeded},
	} {
		t.Run(c.name, func(t *testing.T) {
			old := *luvus.CancelGrace
			t.Cleanup(func() { *luvus.CancelGrace = old })
			*luvus.CancelGrace = c.grace
			srv := fakeuhp.Start(t, sock(t))
			reached, release, answer := make(chan struct{}), make(chan struct{}), make(chan struct{})
			t.Cleanup(func() { close(release) })
			srv.Handle("hang", func(json.RawMessage) (any, error) {
				close(reached)
				select {
				case <-release:
				case <-answer:
				}
				return nil, nil
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- luvus.Client{Socket: srv.Socket, Timeout: c.timeout}.Call(ctx, "hang", nil, nil)
			}()
			accepted := func(err error) bool {
				return errors.Is(err, c.want) || c.or != nil && errors.Is(err, c.or)
			}
			select {
			case <-reached:
			case err := <-done:
				if !accepted(err) {
					t.Fatalf("call = %v before the server got it", err)
				}
				done <- err
			case <-time.After(10 * time.Second):
				t.Fatal("the server never got the call, and it has not returned")
			}
			if c.cancel {
				cancel()
			}
			if c.answers {
				select {
				case err := <-done:
					t.Fatalf("call = %v before its answer", err)
				case <-time.After(100 * time.Millisecond):
				}
				close(answer)
			}
			select {
			case err := <-done:
				if !accepted(err) {
					t.Fatalf("call = %v, want %v", err, c.want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the call still waits")
			}
		})
	}
}

func TestStartServerWithoutAUserManagerRunsLuvusDirectly(t *testing.T) {
	bin, calls := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	fakebin.Install(t, bin, "systemd-run", "tool", map[string]string{"name": "systemd-run", "calls": calls})
	exe := fakebin.Install(t, bin, "luvus", "tool", map[string]string{"name": "luvus", "calls": calls})
	env := []string{"PATH=" + bin, "HOME=/h"}
	if err := luvus.StartServer(context.Background(), exe, "secondhand-f1", t.TempDir(), env); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(calls); string(b) != "luvus [--session] [secondhand-f1] [server] [start]\n" {
		t.Fatalf("calls = %q", b)
	}
}

func TestAttachArgv(t *testing.T) {
	if got := luvus.AttachArgv("/bin/luvus", "secondhand-f1", "7"); !slices.Equal(got, []string{"/bin/luvus", "--session", "secondhand-f1", "attach", "7"}) {
		t.Fatalf("pane argv = %q", got)
	}
	if got := luvus.AttachArgv("/bin/luvus", "secondhand-f1", ""); !slices.Equal(got, []string{"/bin/luvus", "session", "attach", "secondhand-f1"}) {
		t.Fatalf("session argv = %q", got)
	}
}
