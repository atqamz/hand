package testtmp

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	switch {
	case os.Getenv("HAND_TESTTMP_SERVER") == "run":
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	case os.Getenv("HAND_TESTTMP_RUN") != "":
		os.Exit(otherRun(os.Getenv("HAND_TESTTMP_RUN")))
	}
	os.Exit(m.Run())
}

func otherRun(root string) int {
	dir, _, err := claim(root)
	if err != nil {
		return 1
	}
	if os.Getenv("HAND_TESTTMP_SERVER") == "start" {
		server := exec.Command(os.Args[0])
		server.Env = append(os.Environ(), "HAND_TESTTMP_SERVER=run")
		server.Stdin, server.Dir = os.Stdin, dir
		if server.Start() != nil {
			return 1
		}
	}
	_, _ = os.Stdout.WriteString(dir + "\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

func killedRun(t *testing.T, root, server string) (dir string, stopServer func()) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = w.Close(), r.Close() })
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "HAND_TESTTMP_RUN="+root, "HAND_TESTTMP_SERVER="+server)
	cmd.Stdin = r
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if err != nil {
		t.Fatal("the other run made no folder")
	}
	return strings.TrimSpace(line), func() { _ = w.Close() }
}

func TestSweep(t *testing.T) {
	if runtime.GOOS != "windows" && os.Geteuid() != 0 && mine(string(os.PathSeparator)) {
		t.Error("a folder of another user counts as mine")
	}
	root := t.TempDir()
	folder := func(name string, files map[string]string) string {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for file, content := range files {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	live, done, err := claim(root)
	if err != nil {
		t.Fatal(err)
	}
	dead, _ := killedRun(t, root, "")
	served, stopServer := killedRun(t, root, "start")
	closed := filepath.Join(dead, "closed")
	if err := os.MkdirAll(filepath.Join(closed, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(closed, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	kept := map[string]string{
		"a run that still lives":             live,
		"a killed run whose server lives":    served,
		"a folder of an older version":       folder(prefix+"unmarked", map[string]string{"data": "x"}),
		"a run that has not locked yet":      folder(prefix+"claiming", map[string]string{mark: ""}),
		"a folder that is not a test folder": folder("other", map[string]string{mark: "held\n"}),
	}

	eventually(t, "the killed run's folder goes", func() bool {
		sweep(root)
		return gone(dead)
	})
	for name, dir := range kept {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("%s: removed: %v", name, err)
		}
	}

	stopServer()
	eventually(t, "the folder goes once the server ended", func() bool {
		sweep(root)
		return gone(served)
	})
	done()
	if !gone(live) {
		t.Errorf("a run that ended normally left %s", live)
	}
}

func gone(dir string) bool {
	_, err := os.Stat(dir)
	return os.IsNotExist(err)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
	}
}
