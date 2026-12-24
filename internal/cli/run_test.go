package cli_test

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/flock"
)

func runHelper(args []string) int {
	if len(args) == 0 {
		return 2
	}
	switch args[0] {
	case "emit":
		code, _ := strconv.Atoi(args[1])
		fmt.Fprint(os.Stdout, args[2])
		fmt.Fprint(os.Stderr, args[3])
		return code
	case "getenv":
		fmt.Fprintln(os.Stdout, args[1]+"="+os.Getenv(args[1]))
		return 0
	case "gate":
		logPath, name, ready, release := args[1], args[2], args[3], args[4]
		appendRunLog(logPath, "start "+name)
		if err := os.WriteFile(ready, []byte(name), 0o644); err != nil {
			return 91
		}
		deadline := time.Now().Add(60 * time.Second)
		for {
			if _, err := os.Stat(release); err == nil {
				break
			}
			if time.Now().After(deadline) {
				return 97
			}
			time.Sleep(5 * time.Millisecond)
		}
		appendRunLog(logPath, "end "+name)
		return 0
	case "signal":
		if len(args) < 3 {
			return 2
		}
		ch := make(chan os.Signal, 8)
		signal.Notify(ch, os.Interrupt)
		if err := os.WriteFile(args[1], []byte("ready"), 0o644); err != nil {
			return 91
		}
		<-ch
		n := 1
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
	wait:
		for {
			select {
			case <-ch:
				n++
			case <-timer.C:
				break wait
			}
		}
		if err := os.WriteFile(args[2], []byte(strconv.Itoa(n)), 0o644); err != nil {
			return 92
		}
		if n != 1 {
			return 43
		}
		return 42
	}
	return 2
}

func appendRunLog(path, line string) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		os.Exit(1)
	}
	fmt.Fprintln(f, line)
	_ = f.Close()
}

type syncText struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncText) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncText) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func runFleetHome(t *testing.T, routing string) string {
	t.Helper()
	dir := t.TempDir()
	if routing != "" {
		if err := os.WriteFile(filepath.Join(dir, "routing.json"), []byte(routing), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func handRunEnv(root string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.EqualFold(name, "SECONDHAND_HOME"), strings.EqualFold(name, "HAND_HOME"), strings.EqualFold(name, "HAND_TEST_AS_HAND"):
			continue
		}
		env = append(env, kv)
	}
	return append(env, "SECONDHAND_HOME="+root, "HAND_TEST_AS_HAND=1")
}

func spawnHandRun(t *testing.T, root, fleet, stderrPath string, args ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, append([]string{"--home", fleet, "run"}, args...)...)
	cmd.Env = handRunEnv(root)
	f, err := os.Create(stderrPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = f
	if err := cmd.Start(); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	return cmd
}

func registerWorktreeFleet(t *testing.T, root, home, routing string) string {
	t.Helper()
	id := "f0123456789ab"
	if err := os.MkdirAll(filepath.Join(root, "index"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "routing.json"), []byte(routing), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index", id), []byte(home+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(root, "worktrees", id, "t1-a1")
	if err := os.MkdirAll(worktree, 0o700); err != nil {
		t.Fatal(err)
	}
	return worktree
}

func spawnWorktreeRun(t *testing.T, root, worktree, stderrPath string, args ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, append([]string{"run"}, args...)...)
	cmd.Dir = worktree
	cmd.Env = handRunEnv(root)
	f, err := os.Create(stderrPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = f
	if err := cmd.Start(); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	return cmd
}

func runSelfExe(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func readTrimmed(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func TestRunRejectsNoCommandAndUnknownSlots(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, routing string
		args          []string
		wants         []string
	}{
		{"no args", `{}`, []string{"run"}, []string{"no command"}},
		{"empty after --", `{}`, []string{"run", "--"}, []string{"no command"}},
		{"unknown slot", `{"slots":{"browser":2}}`, []string{"run", "--slot", "nope", "--", "echo"}, []string{`unknown slot "nope"`, "browser"}},
		{"default heavy absent", `{"slots":{"browser":2}}`, []string{"run", "--", "echo"}, []string{`unknown slot "heavy"`}},
		{"zero places", `{"slots":{"heavy":0}}`, []string{"run", "--", "echo"}, []string{"slots.heavy"}},
		{"bad slot name", `{"slots":{"../x":1}}`, []string{"run", "--slot", "heavy", "--", "echo"}, []string{"slots key"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			if tc.routing != "" {
				if err := os.WriteFile(filepath.Join(h.home, "routing.json"), []byte(tc.routing), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			_, errOut, code := h.run(tc.args...)
			if code != 2 {
				t.Fatalf("code=%d stderr=%q, want 2", code, errOut)
			}
			for _, want := range tc.wants {
				if !strings.Contains(errOut, want) {
					t.Errorf("stderr=%q missing %q", errOut, want)
				}
			}
		})
	}
}

func TestRunPassesExitCodeAndStreams(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	self := runSelfExe(t)
	out, errOut, code := h.run("run", "--", self, "__run_helper__", "emit", "42", "hello-out", "hello-err")
	if code != 42 || out != "hello-out" || errOut != "hello-err" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestRunPrintsWaitingLinesWhileSlotIsBusy(t *testing.T) {
	h := newHarness(t)
	if err := os.WriteFile(filepath.Join(h.home, "routing.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	root := h.vars["SECONDHAND_HOME"]
	dir := filepath.Join(root, "slots")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(dir, "heavy.0.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := flock.Lock(lock, false)
	if !ok || err != nil {
		t.Fatalf("prelock = %v, %v", ok, err)
	}
	released := false
	t.Cleanup(func() {
		if !released {
			_ = flock.Release(lock)
		}
	})
	setWait(t, cli.SlotPoll, 5*time.Millisecond)
	setWait(t, cli.SlotNotice, 25*time.Millisecond)
	self := runSelfExe(t)
	var out, errOut syncText
	env := h.env(&out, &errOut)
	done := make(chan int, 1)
	go func() {
		done <- cli.Run([]string{"run", "--", self, "__run_helper__", "emit", "0", "", ""}, env)
	}()
	eventuallyWithin(t, 10*time.Second, func() bool {
		e := errOut.String()
		return strings.Contains(e, "hand run: waiting for slot heavy (all 1 place in use)") && strings.Contains(e, "hand run: still waiting for slot heavy")
	})
	if err := flock.Release(lock); err != nil {
		t.Fatal(err)
	}
	released = true
	if code := <-done; code != 0 {
		t.Fatalf("exit=%d stderr=%q", code, errOut.String())
	}
	if got := strings.Count(errOut.String(), "hand run: waiting for slot heavy"); got != 1 {
		t.Fatalf("waiting lines = %d, want 1; stderr=%q", got, errOut.String())
	}
}

func TestRunSlotIsSharedAcrossFleets(t *testing.T) {
	root := t.TempDir()
	fleetA := runFleetHome(t, `{}`)
	fleetB := runFleetHome(t, `{"slots":{"heavy":1}}`)
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	ready := [3]string{filepath.Join(dir, "ready-one"), filepath.Join(dir, "ready-two"), filepath.Join(dir, "ready-three")}
	release := [3]string{filepath.Join(dir, "release-one"), filepath.Join(dir, "release-two"), filepath.Join(dir, "release-three")}
	errPaths := [3]string{filepath.Join(dir, "one.err"), filepath.Join(dir, "two.err"), filepath.Join(dir, "three.err")}
	self := runSelfExe(t)
	spawn := func(fleet, name string, i int) *exec.Cmd {
		return spawnHandRun(t, root, fleet, errPaths[i], "--slot", "heavy", "--", self, "__run_helper__", "gate", logPath, name, ready[i], release[i])
	}
	p1 := spawn(fleetA, "one", 0)
	var p2, p3 *exec.Cmd
	t.Cleanup(func() {
		for _, r := range release {
			_ = os.WriteFile(r, []byte("go"), 0o644)
		}
		for _, c := range []*exec.Cmd{p1, p2, p3} {
			if c != nil && c.Process != nil {
				_ = c.Process.Kill()
			}
		}
		if t.Failed() {
			t.Logf("stderr1=%q stderr2=%q stderr3=%q log=%q", readTrimmed(errPaths[0]), readTrimmed(errPaths[1]), readTrimmed(errPaths[2]), readTrimmed(logPath))
		}
	})
	eventually(t, func() bool { _, err := os.Stat(ready[0]); return err == nil })
	p2 = spawn(fleetB, "two", 1)
	p3 = spawn(fleetA, "three", 2)
	eventually(t, func() bool {
		return strings.Contains(readTrimmed(errPaths[1]), "waiting for slot heavy") && strings.Contains(readTrimmed(errPaths[2]), "waiting for slot heavy")
	})
	for _, r := range ready[1:] {
		if _, err := os.Stat(r); err == nil {
			t.Fatalf("another caller started while slot one was held: %s", r)
		}
	}
	if err := os.WriteFile(release[0], []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		_, e2 := os.Stat(ready[1])
		_, e3 := os.Stat(ready[2])
		return e2 == nil || e3 == nil
	})
	next := 1
	if _, err := os.Stat(ready[2]); err == nil {
		next = 2
	}
	other := 3 - next
	if _, err := os.Stat(ready[other]); err == nil {
		t.Fatalf("a third caller started while the second held the slot")
	}
	if err := os.WriteFile(release[next], []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { _, err := os.Stat(ready[other]); return err == nil })
	if err := os.WriteFile(release[other], []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i, c := range []*exec.Cmd{p1, p2, p3} {
		if err := c.Wait(); err != nil {
			t.Fatalf("call %d: %v; stderr=%q", i+1, err, readTrimmed(errPaths[i]))
		}
	}
	lines := strings.Split(strings.TrimSpace(readTrimmed(logPath)), "\n")
	if len(lines) != 6 {
		t.Fatalf("log = %q, want 6 lines", lines)
	}
	if lines[0] != "start one" || lines[1] != "end one" {
		t.Fatalf("log = %q, want one first and alone", lines)
	}
	for i := 2; i < len(lines); i += 2 {
		name, ok := strings.CutPrefix(lines[i], "start ")
		if !ok || lines[i+1] != "end "+name {
			t.Fatalf("log = %q, calls interleaved or missing", lines)
		}
	}
	if strings.Contains(readTrimmed(errPaths[0]), "waiting for slot") {
		t.Fatalf("first caller waited: %q", readTrimmed(errPaths[0]))
	}
}

func TestKillingRunFreesTheSlot(t *testing.T) {
	root := t.TempDir()
	fleetA := runFleetHome(t, `{}`)
	fleetB := runFleetHome(t, `{}`)
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	ready1, ready2 := filepath.Join(dir, "ready1"), filepath.Join(dir, "ready2")
	release1, release2 := filepath.Join(dir, "release1"), filepath.Join(dir, "release2")
	err1, err2 := filepath.Join(dir, "one.err"), filepath.Join(dir, "two.err")
	self := runSelfExe(t)
	first := spawnHandRun(t, root, fleetA, err1, "--slot", "heavy", "--", self, "__run_helper__", "gate", logPath, "one", ready1, release1)
	eventually(t, func() bool { _, err := os.Stat(ready1); return err == nil })
	second := spawnHandRun(t, root, fleetB, err2, "--slot", "heavy", "--", self, "__run_helper__", "gate", logPath, "two", ready2, release2)
	t.Cleanup(func() {
		_ = os.WriteFile(release1, []byte("go"), 0o644)
		_ = os.WriteFile(release2, []byte("go"), 0o644)
		for _, c := range []*exec.Cmd{first, second} {
			if c != nil && c.Process != nil {
				_ = c.Process.Kill()
			}
		}
	})
	eventually(t, func() bool { return strings.Contains(readTrimmed(err2), "waiting for slot heavy") })
	if _, err := os.Stat(ready2); err == nil {
		t.Fatalf("second caller started before the first was killed")
	}
	if err := first.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = first.Wait()
	eventuallyWithin(t, 10*time.Second, func() bool { _, err := os.Stat(ready2); return err == nil })
	if err := os.WriteFile(release2, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := second.Wait(); err != nil {
		t.Fatalf("second caller: %v; stderr=%q", err, readTrimmed(err2))
	}
	if err := os.WriteFile(release1, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return strings.Contains(readTrimmed(logPath), "end one") })
}

func TestRunSlotUsesConfiguredPlaces(t *testing.T) {
	root := t.TempDir()
	fleet := runFleetHome(t, `{"slots":{"browser":2}}`)
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	ready1, ready2 := filepath.Join(dir, "ready1"), filepath.Join(dir, "ready2")
	release1, release2 := filepath.Join(dir, "release1"), filepath.Join(dir, "release2")
	err1, err2 := filepath.Join(dir, "one.err"), filepath.Join(dir, "two.err")
	self := runSelfExe(t)
	first := spawnHandRun(t, root, fleet, err1, "--slot", "browser", "--", self, "__run_helper__", "gate", logPath, "one", ready1, release1)
	second := spawnHandRun(t, root, fleet, err2, "--slot", "browser", "--", self, "__run_helper__", "gate", logPath, "two", ready2, release2)
	t.Cleanup(func() {
		_ = os.WriteFile(release1, []byte("go"), 0o644)
		_ = os.WriteFile(release2, []byte("go"), 0o644)
		for _, c := range []*exec.Cmd{first, second} {
			if c != nil && c.Process != nil {
				_ = c.Process.Kill()
			}
		}
	})
	eventuallyWithin(t, 10*time.Second, func() bool {
		_, e1 := os.Stat(ready1)
		_, e2 := os.Stat(ready2)
		return e1 == nil && e2 == nil
	})
	for _, r := range []string{release1, release2} {
		if err := os.WriteFile(r, []byte("go"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range []*exec.Cmd{first, second} {
		if err := c.Wait(); err != nil {
			errText := readTrimmed(err1)
			if i == 1 {
				errText = readTrimmed(err2)
			}
			t.Fatalf("call %d: %v; stderr=%q", i+1, err, errText)
		}
	}
}

func TestRunFromWorktreeUsesTheFleetHomeSlots(t *testing.T) {
	root := t.TempDir()
	fleet := t.TempDir()
	worktree := registerWorktreeFleet(t, root, fleet, `{"slots":{"heavy":2}}`)
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	ready1, ready2 := filepath.Join(dir, "ready1"), filepath.Join(dir, "ready2")
	release1, release2 := filepath.Join(dir, "release1"), filepath.Join(dir, "release2")
	err1, err2 := filepath.Join(dir, "one.err"), filepath.Join(dir, "two.err")
	self := runSelfExe(t)
	first := spawnWorktreeRun(t, root, worktree, err1, "--slot", "heavy", "--", self, "__run_helper__", "gate", logPath, "one", ready1, release1)
	second := spawnWorktreeRun(t, root, worktree, err2, "--slot", "heavy", "--", self, "__run_helper__", "gate", logPath, "two", ready2, release2)
	t.Cleanup(func() {
		_ = os.WriteFile(release1, []byte("go"), 0o644)
		_ = os.WriteFile(release2, []byte("go"), 0o644)
		for _, c := range []*exec.Cmd{first, second} {
			if c != nil && c.Process != nil {
				_ = c.Process.Kill()
			}
		}
	})
	eventuallyWithin(t, 10*time.Second, func() bool {
		_, e1 := os.Stat(ready1)
		_, e2 := os.Stat(ready2)
		return e1 == nil && e2 == nil
	})
	for _, r := range []string{release1, release2} {
		if err := os.WriteFile(r, []byte("go"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range []*exec.Cmd{first, second} {
		if err := c.Wait(); err != nil {
			errText := readTrimmed(err1)
			if i == 1 {
				errText = readTrimmed(err2)
			}
			t.Fatalf("call %d: %v; stderr=%q", i+1, err, errText)
		}
	}
}

func TestRunFromWorktreeDefaultsToOnePlaceWhenSlotsAbsent(t *testing.T) {
	root := t.TempDir()
	fleet := t.TempDir()
	worktree := registerWorktreeFleet(t, root, fleet, `{}`)
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	ready1, ready2 := filepath.Join(dir, "ready1"), filepath.Join(dir, "ready2")
	release1, release2 := filepath.Join(dir, "release1"), filepath.Join(dir, "release2")
	err1, err2 := filepath.Join(dir, "one.err"), filepath.Join(dir, "two.err")
	self := runSelfExe(t)
	first := spawnWorktreeRun(t, root, worktree, err1, "--slot", "heavy", "--", self, "__run_helper__", "gate", logPath, "one", ready1, release1)
	var second *exec.Cmd
	t.Cleanup(func() {
		_ = os.WriteFile(release1, []byte("go"), 0o644)
		_ = os.WriteFile(release2, []byte("go"), 0o644)
		for _, c := range []*exec.Cmd{first, second} {
			if c != nil && c.Process != nil {
				_ = c.Process.Kill()
			}
		}
		if t.Failed() {
			t.Logf("stderr1=%q stderr2=%q log=%q", readTrimmed(err1), readTrimmed(err2), readTrimmed(logPath))
		}
	})
	eventually(t, func() bool { _, err := os.Stat(ready1); return err == nil })
	second = spawnWorktreeRun(t, root, worktree, err2, "--slot", "heavy", "--", self, "__run_helper__", "gate", logPath, "two", ready2, release2)
	eventually(t, func() bool {
		return strings.Contains(readTrimmed(err2), "waiting for slot heavy (all 1 place in use)")
	})
	if _, err := os.Stat(ready2); err == nil {
		t.Fatalf("second caller started while the single place was held")
	}
	if err := os.WriteFile(release1, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	eventuallyWithin(t, 10*time.Second, func() bool { _, err := os.Stat(ready2); return err == nil })
	if err := os.WriteFile(release2, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i, c := range []*exec.Cmd{first, second} {
		if err := c.Wait(); err != nil {
			errText := readTrimmed(err1)
			if i == 1 {
				errText = readTrimmed(err2)
			}
			t.Fatalf("call %d: %v; stderr=%q", i+1, err, errText)
		}
	}
}
