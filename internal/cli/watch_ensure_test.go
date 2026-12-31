package cli_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/flock"
	hh "github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/testtmp"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "__run_helper__" {
		os.Exit(runHelper(os.Args[2:]))
	}
	if os.Getenv("HAND_TEST_HOLD") != "" {
		for {
			time.Sleep(time.Hour)
		}
	}
	fakebin.Main(fakeBehaviors())
	if os.Getenv("GORACE") == "" {
		_ = os.Setenv("GORACE", "atexit_sleep_ms=0")
	}
	*cli.CheckReader = func(context.Context, string, hh.Spec, []string) (string, error) { return "2.1.356", nil }
	*cli.TrustGrace, *cli.QuietGrace = 0, 0
	*cli.PollEvery = 10 * time.Millisecond
	*cli.SettleQuiet = 50 * time.Millisecond
	*cli.SubmitPoll = 10 * time.Millisecond
	*cli.EscGap = 10 * time.Millisecond
	*cli.TrustWait, *cli.TrustConfirm = time.Second, 300*time.Millisecond
	*cli.SubmitConfirm, *cli.SubmitCheck = 300*time.Millisecond, 300*time.Millisecond
	*cli.ScreenWait, *cli.NoteWait = 300*time.Millisecond, 500*time.Millisecond
	*cli.LaunchWait, *cli.ExitWait, *cli.KillGrace = 100*time.Millisecond, 300*time.Millisecond, 300*time.Millisecond
	*cli.MCPBackoff, *cli.MCPIdleTick = 100*time.Millisecond, 100*time.Millisecond
	if d, err := time.ParseDuration(os.Getenv("HAND_TEST_MCP_BACKOFF")); err == nil {
		*cli.MCPBackoff = d
	}
	if path := os.Getenv("HAND_TEST_MCP_WAITS"); path != "" {
		after := *cli.MCPAfter
		*cli.MCPAfter = func(d time.Duration) <-chan time.Time {
			fakebin.Append(path, d.String())
			return after(d)
		}
	}
	if len(os.Args) > 2 && os.Args[1] == "board" && os.Getenv("HAND_TEST_REAL_BOARD") != "" {
		realBoard()
	}
	if len(os.Args) > 1 && os.Args[1] == "update" && os.Getenv("HAND_TEST_FAKE_UPDATE") != "" {
		fakeUpdate(os.Getenv("SECONDHAND_HOME"))
	}
	if len(os.Args) > 1 && os.Args[1] == "watch" && os.Getenv("HAND_HOME") != "" {
		if len(os.Args) == 2 && os.Getenv("HAND_TEST_REAL_WATCH") != "" {
			os.Exit(cli.Run(os.Args[1:], cli.Env{Name: "hand", Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Getenv: cli.HostGetenv, Environ: os.Environ, Now: time.Now, Getwd: os.Getwd}))
		}
		fakeWatch(os.Getenv("HAND_HOME"))
	}
	if len(os.Args) > 1 && os.Args[1] == "board" && os.Getenv("SECONDHAND_HOME") != "" {
		fakeBoard(os.Getenv("SECONDHAND_HOME"))
	}
	*cli.WatchExe = func() (string, error) { return "", errors.New("watcher start disabled in tests") }
	if len(os.Args) > 1 && os.Getenv("HAND_TEST_AS_HAND") != "" {
		os.Exit(cli.Run(os.Args[1:], cli.Env{Name: "hand", Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Getenv: cli.HostGetenv, Environ: os.Environ, Now: time.Now, Getwd: os.Getwd}))
	}
	_ = os.Unsetenv("HAND_HOME")
	_ = os.Unsetenv("XDG_RUNTIME_DIR")
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); name == "CLAUDE_CONFIG_DIR" || name == "CODEX_HOME" || name == "ANTHROPIC_CONFIG_DIR" || strings.HasPrefix(name, "HAND_ACCOUNT_") {
			_ = os.Unsetenv(name)
		}
	}
	os.Exit(testtmp.Run(m))
}

func enableWatcher(t *testing.T, home string) {
	t.Helper()
	*cli.WatchExe = os.Executable
	t.Cleanup(func() {
		*cli.WatchExe = func() (string, error) { return "", errors.New("watcher start disabled in tests") }
		_ = os.Remove(filepath.Join(home, "watch.started"))
		time.Sleep(300 * time.Millisecond)
	})
}

func fakeWatch(home string) {
	if err := os.WriteFile(filepath.Join(home, "watch.child"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		fakeExit(1, err.Error())
	}
	generation := os.Getenv("HAND_GENERATION")
	if generation == "" {
		if b, err := os.ReadFile(filepath.Join(os.Getenv("SECONDHAND_HOME"), "board.generation")); err == nil {
			generation = strings.TrimSpace(string(b))
		}
	}
	if err := os.WriteFile(filepath.Join(home, "watch.generation"), []byte(generation+"\n"), 0o600); err != nil {
		fakeExit(1, err.Error())
	}
	started, err := os.OpenFile(filepath.Join(home, "watch.started"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		fakeExit(1, err.Error())
	}
	_, _ = started.WriteString("started\n")
	_ = started.Close()
	lock, err := os.OpenFile(filepath.Join(home, "watch.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		fakeExit(1, err.Error())
	}
	for try := 1; ; try++ {
		ok, err := flock.Lock(lock, false)
		if err != nil {
			fakeExit(1, err.Error())
		}
		if ok {
			break
		}
		if try == 5 {
			fakeExit(1, "watch.lock is held")
		}
		time.Sleep(20 * time.Millisecond)
	}
	for {
		runtime.KeepAlive(lock)
		if _, err := os.Stat(filepath.Join(home, "watch.started")); err != nil {
			fakeExit(0, err.Error())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func fakeExit(code int, why string) {
	fmt.Fprintln(os.Stderr, "fake watcher exits:", why)
	os.Exit(code)
}

func holdWatchLock(t *testing.T, home string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(home, "watch.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if ok, err := flock.Lock(f, false); !ok || err != nil {
		t.Fatalf("lock = %v, %v", ok, err)
	}
}

func watchSpawns(home string) int {
	b, _ := os.ReadFile(filepath.Join(home, "watch.started"))
	return strings.Count(string(b), "\n")
}

func TestEnsureWatcherStartsOnce(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	enableWatcher(t, h.home)
	if !strings.Contains(h.ok("orient"), "watch: missing") {
		t.Fatal("orient must report a missing watcher before the supervisor starts")
	}
	startClaudeSupervisor(h)
	eventually(t, func() bool { return strings.Contains(h.ok("orient"), "watch: running") })
	h.ok("supervisor", "stop")
	has(t, "restart", h.ok("supervisor", "start"), "status: running")
	if n := watchSpawns(h.home); n != 1 {
		log, _ := os.ReadFile(filepath.Join(h.home, "watch.log"))
		t.Fatalf("watchers started = %d, want 1; watch.log:\n%s", n, log)
	}
}

func TestEnsureWatcherSkipsHeldLock(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	enableWatcher(t, h.home)
	holdWatchLock(t, h.home)
	has(t, "start", startClaudeSupervisor(h), "status: running")
	time.Sleep(300 * time.Millisecond)
	if n := watchSpawns(h.home); n != 0 {
		t.Fatalf("watchers started = %d, want 0", n)
	}
	if !strings.Contains(h.ok("orient"), "watch: running") {
		t.Fatal("orient must report the held lock as a running watcher")
	}
}

func TestOrientDoesNotCreateWatchLock(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	if !strings.Contains(h.ok("orient"), "watch: missing") {
		t.Fatal("orient must report a missing watcher")
	}
	if _, err := os.Stat(filepath.Join(h.home, "watch.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orient left watch.lock behind: %v", err)
	}
}
