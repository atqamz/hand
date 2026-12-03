package harness

import (
	"context"
	"database/sql"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/state"
)

func TestMCPServedPathIsOnlyAPathOnTheServiceHost(t *testing.T) {
	for path, ok := range map[string]bool{
		"/mcp": true, "/a/b": true, "/mcp/": true, "/a:b": true,
		"": false, "mcp": false, "@evil.example/x": false, "//evil.example/x": false, "/a@b": false,
		"http://evil.example/": false, "/a b": false, "/a?x": false, "/a#x": false, `/a\b`: false, "/a\nb": false,
	} {
		if got := MCPServedPath(path); got != ok {
			t.Errorf("MCPServedPath(%q) = %v, want %v", path, got, ok)
		}
	}
}

func TestMCPFlappingNeedsFiveRestartsInTenMinutes(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	at := func(ago ...time.Duration) []time.Time {
		var out []time.Time
		for _, a := range ago {
			out = append(out, now.Add(-a))
		}
		return out
	}
	m := time.Minute
	if MCPFlapping(at(m, 2*m, 3*m, 4*m), now) || !MCPFlapping(at(m, 2*m, 3*m, 4*m, 9*m), now) || MCPFlapping(at(m, 2*m, 3*m, 4*m, 11*m), now) {
		t.Fatal("five restarts within ten minutes is the line")
	}
}

func TestMCPRestartsKeepOneHourAndSkipGarbage(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "mcp-run"), 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	old := now.Add(-2 * time.Hour).Format(time.RFC3339)
	if err := os.WriteFile(MCPRunFile(home, "b", "restarts"), []byte(old+"\nnot a time\n"+now.Add(-time.Minute).Format(time.RFC3339)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := MCPNoteRestart(home, "b", now); len(got) != 2 || !got[1].Equal(now) {
		t.Fatalf("restarts = %v", got)
	}
	if got := MCPRestarts(home, "b", now); len(got) != 2 {
		t.Fatalf("restarts after the note = %v", got)
	}
}

func openMCPStore(t *testing.T, now time.Time) *state.Store {
	t.Helper()
	st, err := state.Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func holdLock(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := flock.Lock(f, false); !ok || err != nil {
		t.Fatalf("lock = %v, %v", ok, err)
	}
	t.Cleanup(func() { flock.Release(f) })
}

func TestMCPServicesStatesFollowTheLockThePortAndTheRestarts(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	home := t.TempDir()
	run := filepath.Join(home, "mcp-run")
	if err := os.MkdirAll(run, 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	write := func(name, ext, body string) {
		if err := os.WriteFile(MCPRunFile(home, name, ext), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pid := func(name string, at time.Time) {
		write(name, "pid", "1\n")
		if err := os.Chtimes(MCPRunFile(home, name, "pid"), at, at); err != nil {
			t.Fatal(err)
		}
	}
	write("stopped", "lock", "")
	holdLock(t, MCPRunFile(home, "idle", "lock"))
	write("idle", "port", port+"\n")
	pid("idle", now.Add(-time.Hour))
	holdLock(t, MCPRunFile(home, "starting", "lock"))
	pid("starting", now.Add(-time.Second))
	holdLock(t, MCPRunFile(home, "hung", "lock"))
	pid("hung", now.Add(-time.Hour))
	holdLock(t, MCPRunFile(home, "failed", "lock"))
	write("failed", "port", port+"\n")
	pid("failed", now.Add(-time.Hour))
	var five string
	for i := 1; i <= 5; i++ {
		five += now.Add(-time.Duration(i)*time.Minute).Format(time.RFC3339) + "\n"
	}
	write("failed", "restarts", five)
	write("flaky", "lock", "")
	holdLock(t, MCPRunFile(home, "twice", "lock"))
	write("twice", "port", port+"\n")
	pid("twice", now.Add(-time.Hour))
	write("twice", "restarts", now.Add(-30*time.Minute).Format(time.RFC3339)+"\n")
	got, err := ReadMCPServices(context.Background(), openMCPStore(t, now), home, now)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"failed": "failed", "flaky": "stopped", "hung": "down", "idle": "idle", "starting": "starting", "stopped": "stopped", "twice": "idle"}
	if len(got) != len(want) {
		t.Fatalf("services = %+v", got)
	}
	for _, s := range got {
		if s.State != want[s.Name] {
			t.Errorf("%s = %s, want %s", s.Name, s.State, want[s.Name])
		}
		if s.Name == "failed" && (!s.Failing || s.Restarts != 5) || s.Name == "twice" && (s.Failing || s.Restarts != 1) || s.Name == "idle" && (s.Port == 0 || s.Since.IsZero()) {
			t.Errorf("%s = %+v", s.Name, s)
		}
	}
}

func TestMCPServicesAreReadWhileAnotherConnectionHoldsTheWriter(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	path := filepath.Join(dir, "hand.db")
	st, err := state.Open(path, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(10000)&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(filepath.Join(home, "mcp-run"), 0o700); err != nil {
		t.Fatal(err)
	}
	for ext, body := range map[string]string{"lock": "", "port": "9\n"} {
		if err := os.WriteFile(MCPRunFile(home, "b", ext), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if got, err := ReadMCPServices(ctx, st, home, now); err != nil || len(got) != 1 {
		t.Fatalf("services = %+v, %v: a read must not wait for the writer", got, err)
	}
}

func TestMCPServicesAreFoundInAHomeWhoseNameHoldsPatternCharacters(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	home := filepath.Join(t.TempDir(), "a[b]")
	if err := os.MkdirAll(filepath.Join(home, "mcp-run"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(MCPRunFile(home, "browser", "lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadMCPServices(context.Background(), openMCPStore(t, now), home, now)
	if err != nil || len(got) != 1 || got[0].Name != "browser" || got[0].State != "stopped" {
		t.Fatalf("services = %+v, %v", got, err)
	}
	if names := MCPRunNames(home, "lock"); len(names) != 1 || names[0] != "browser" {
		t.Fatalf("names = %q", names)
	}
}

func TestMCPServicesErrorNamesTheShownNameNeverTheLockPath(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads any file")
	}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	token := "sk-" + strings.Repeat("a", 24)
	for name, want := range map[string]string{"browser": "browser", token: "service #1"} {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, "mcp-run"), 0o700); err != nil {
			t.Fatal(err)
		}
		lock := MCPRunFile(home, name, "lock")
		if err := os.WriteFile(lock, nil, 0o000); err != nil {
			t.Fatal(err)
		}
		_, err := ReadMCPServices(context.Background(), openMCPStore(t, now), home, now)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), home) || name != "browser" && strings.Contains(err.Error(), token) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
}

func TestMCPServicesDialAServiceOnce(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "mcp-run"), 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var dials atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			dials.Add(1)
			c.Close()
		}
	}()
	holdLock(t, MCPRunFile(home, "browser", "lock"))
	if err := os.WriteFile(MCPRunFile(home, "browser", "port"), []byte(strconv.Itoa(l.Addr().(*net.TCPAddr).Port)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadMCPServices(context.Background(), openMCPStore(t, now), home, now)
	for end := time.Now().Add(2 * time.Second); dials.Load() < 1 && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	l.Close()
	<-done
	if err != nil || len(got) != 1 || got[0].State != "idle" {
		t.Fatalf("services = %+v, %v", got, err)
	}
	if n := dials.Load(); n != 1 {
		t.Fatalf("dials = %d", n)
	}
}
