package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
)

func playRole(role string) int {
	dir := os.Getenv("HAND_PROC_DIR")
	note := func(name, body string) { _ = os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600) }
	switch role {
	case "echo":
		in, _ := io.ReadAll(os.Stdin)
		fmt.Print("out " + string(in))
		fmt.Fprint(os.Stderr, "err")
		return 3
	case "save":
		time.Sleep(4 * time.Second)
		for range 64 {
			_, _ = os.Stdout.Write(bytes.Repeat([]byte("x"), 4<<10))
			fmt.Fprint(os.Stderr, "x")
		}
		note("saved", "saved")
	case "never":
		asked := make(chan os.Signal, 1)
		signal.Notify(asked, syscall.SIGTERM)
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "HAND_PROC_ROLE=idle")
		if child.Start() != nil {
			return 1
		}
		note("pids", strconv.Itoa(os.Getpid())+" "+strconv.Itoa(child.Process.Pid))
		for end := time.After(time.Minute); ; {
			select {
			case <-asked:
				note("asked", "asked")
			case <-end:
				return 1
			}
		}
	case "idle":
		signal.Ignore(syscall.SIGTERM)
		time.Sleep(time.Minute)
	case "caller":
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		program := exec.Command(os.Args[0])
		program.Env = append(os.Environ(), "HAND_PROC_ROLE=save")
		program.Stdout, program.Stderr = &bytes.Buffer{}, &bytes.Buffer{}
		if !errors.Is(Patient(ctx, program), context.DeadlineExceeded) {
			return 1
		}
	}
	return 0
}

func role(t *testing.T, name, dir string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "HAND_PROC_ROLE="+name, "HAND_PROC_DIR="+dir)
	return cmd
}

func within(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not reached: " + what)
		}
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestPatientPassesInputOutputAndExitCode(t *testing.T) {
	cmd := role(t, "echo", t.TempDir())
	var out, errOut bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader("in"), &out, &errOut
	err := Patient(context.Background(), cmd)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || out.String() != "out in" || errOut.String() != "err" {
		t.Fatalf("err = %v, stdout %q, stderr %q", err, out.String(), errOut.String())
	}
}

func TestPatientSaysWhyAProgramCouldNotStart(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "broken.exe")
	if err := fakebin.WriteExecutable(broken, []byte("not a program")); err != nil {
		t.Fatal(err)
	}
	err := Patient(context.Background(), exec.Command(broken))
	var exit *exec.ExitError
	if err == nil || errors.As(err, &exit) || !strings.Contains(err.Error(), "broken.exe") {
		t.Fatalf("err = %v", err)
	}
}

func TestPatientLetsAProgramSaveAfterItsCallerHasExited(t *testing.T) {
	dir := t.TempDir()
	if out, err := role(t, "caller", dir).CombinedOutput(); err != nil {
		t.Fatalf("caller: %v: %s", err, out)
	}
	if exists(filepath.Join(dir, "saved")) {
		t.Fatal("the caller waited for the program")
	}
	within(t, "the program saved", func() bool { return exists(filepath.Join(dir, "saved")) })
}

func TestPatientStopsAProgramThatNeverEndsAndItsChildren(t *testing.T) {
	linger, grace := Linger, Grace
	t.Cleanup(func() { Linger, Grace = linger, grace })
	Linger, Grace = 3*time.Second, time.Second
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := Patient(ctx, role(t, "never", dir)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	var pids []string
	within(t, "the program and its child started", func() bool {
		b, _ := os.ReadFile(filepath.Join(dir, "pids"))
		pids = strings.Fields(string(b))
		return len(pids) == 2
	})
	for _, p := range pids {
		pid, err := strconv.Atoi(p)
		if err != nil {
			t.Fatal(err)
		}
		within(t, "process "+p+" ended", func() bool { return !running(pid) })
	}
	if softStop && !exists(filepath.Join(dir, "asked")) {
		t.Fatal("the program was ended without being asked")
	}
}
