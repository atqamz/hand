package fakebin_test

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
)

func TestMain(m *testing.M) {
	fakebin.Main(map[string]func([]string) int{
		"hang": func([]string) int {
			fmt.Println("up")
			time.Sleep(time.Minute)
			return 0
		},
		"echo": func(args []string) int {
			fmt.Println(fakebin.Params()["word"], strings.Join(args, " "))
			return 3
		},
	})
	os.Exit(m.Run())
}

func TestFakebinSidecar(t *testing.T) {
	dir := t.TempDir()
	path := fakebin.Install(t, dir, "fake", "echo", map[string]string{"word": "hi"})
	want := filepath.Join(dir, "fake")
	if runtime.GOOS == "windows" {
		want += ".exe"
	}
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	out, err := exec.Command(path, "a", "b").Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || string(out) != "hi a b\n" {
		t.Fatalf("with a sidecar = %q, %v", out, err)
	}
	if err := os.Remove(path + ".fake"); err != nil {
		t.Fatal(err)
	}
	out, err = exec.Command(path, "-test.run=^$").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") {
		t.Fatalf("without a sidecar = %q, %v", out, err)
	}
}

func TestFakebinEndsWhenItsSpecIsRemoved(t *testing.T) {
	path := fakebin.Install(t, t.TempDir(), "fake", "hang", nil)
	cmd := exec.Command(path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := os.Remove(path + ".fake"); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 2 || time.Since(start) > 30*time.Second {
		t.Fatalf("without its spec = %v after %v", err, time.Since(start))
	}
}

func TestFakebinCannotBeStartedOnceItsTestIsOver(t *testing.T) {
	dir := t.TempDir()
	var path string
	t.Run("installs", func(t *testing.T) {
		path = fakebin.Install(t, dir, "fake", "echo", nil)
	})
	for _, left := range []string{path, path + ".fake"} {
		if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s is still there: %v", left, err)
		}
	}
}

func TestFakebinInstallKeepsAnInstalledProgram(t *testing.T) {
	dir := t.TempDir()
	path := fakebin.Install(t, dir, "fake", "echo", map[string]string{"word": "old"})
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	fakebin.Install(t, dir, "fake", "echo", map[string]string{"word": "new"})
	out, err := exec.Command(path, "c").Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || string(out) != "new c\n" {
		t.Fatalf("installed again = %q, %v", out, err)
	}
}

func TestFakebinEmbedSurvivesACopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "copy")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if err := os.WriteFile(path, fakebin.Embed(t, "echo", map[string]string{"word": "there"}), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(path, "c").Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || string(out) != "there c\n" {
		t.Fatalf("embedded = %q, %v", out, err)
	}
}
