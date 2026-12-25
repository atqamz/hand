//go:build e2e && linux

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRealWindowHandoff(t *testing.T) {
	outDir := os.Getenv("HAND_WINDOW_OUT")
	if outDir == "" {
		t.Skip("set HAND_WINDOW_OUT to a folder to run a real window and keep its picture there")
	}
	outDir = filepath.Join(outDir, "handoff")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp("", "hh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir := func(name string) string {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	bin, home, sh, fleet, tmp, state := dir("bin"), dir("home"), dir("sh"), dir("fleet"), dir("tmp"), dir("state")
	handBin, deskBin := filepath.Join(bin, "hand"), filepath.Join(bin, "hand-desktop")
	goBuild(t, "../..", handBin, "", ".")
	goBuild(t, ".", deskBin, "e2e", ".")

	env := []string{}
	for _, kv := range os.Environ() {
		if !denied.MatchString(kv) && !strings.HasPrefix(kv, "WAYLAND_DISPLAY=") {
			env = append(env, kv)
		}
	}
	env = append(env,
		"HOME="+home, "SECONDHAND_HOME="+sh, "XDG_STATE_HOME="+state, "XDG_RUNTIME_DIR="+dir("r"),
		"TMPDIR="+tmp, "GDK_BACKEND=x11",
		"HAND_LUVUS_BASE=http://127.0.0.1:1", "GIT_TERMINAL_PROMPT=0",
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	run := func(cmd *exec.Cmd) *exec.Cmd {
		cmd.Env = env
		cmd.Dir = fleet
		return cmd
	}
	startFleetBoard(t, run, handBin, sh, outDir)
	entries, err := os.ReadDir(filepath.Join(sh, "index"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("one fleet in the index: %v, %v", entries, err)
	}

	var auth []byte
	if p := os.Getenv("XAUTHORITY"); p != "" {
		if auth, err = os.ReadFile(p); err != nil {
			t.Fatal(err)
		}
	}
	pipe, plain := filepath.Join(root, "xauth"), filepath.Join(root, "xauth.plain")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, auth, 0o600); err != nil {
		t.Fatal(err)
	}

	winLog, err := os.Create(filepath.Join(outDir, "window.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer winLog.Close()
	sock := filepath.Join(dir("s"), "w.sock")
	win := run(exec.Command(deskBin))
	win.Env = append(append([]string{}, env...), "MYGO_AUTOMATION="+sock, "XAUTHORITY="+pipe)
	win.Stdout, win.Stderr = winLog, winLog
	if _, err := win.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := win.Start(); err != nil {
		t.Fatalf("hand-desktop: %v", err)
	}
	winDone := make(chan struct{})
	go func() { _ = win.Wait(); close(winDone) }()
	t.Cleanup(func() {
		_ = win.Process.Kill()
		<-winDone
	})

	var held *os.File
	for deadline := time.Now().Add(30 * time.Second); held == nil; time.Sleep(10 * time.Millisecond) {
		if held, err = os.OpenFile(pipe, os.O_WRONLY|syscall.O_NONBLOCK, 0); err != nil {
			held = nil
			if time.Now().After(deadline) {
				t.Fatalf("GTK did not read XAUTHORITY in 30 s: %v", err)
			}
		}
	}
	defer held.Close()

	mark := filepath.Join(root, "forwarded")
	var secondOut bytes.Buffer
	second := run(exec.Command(deskBin, "--open", "handboard://view/"+entries[0].Name()+"/tasks?q=heldlink"))
	second.Env = append(append([]string{}, env...), "XAUTHORITY="+plain, "HAND_WINDOW_HANDOFF_MARK="+mark)
	second.Stdout, second.Stderr = &secondOut, &secondOut
	if err := second.Start(); err != nil {
		t.Fatalf("the second start: %v", err)
	}
	secondDone := make(chan struct{})
	var secondErr error
	go func() {
		secondErr = second.Wait()
		close(secondDone)
	}()
	t.Cleanup(func() {
		_ = second.Process.Kill()
		<-secondDone
	})
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(mark); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the second start did not hand over while the first window was starting in 30 s")
		}
	}
	if err := os.Rename(plain, pipe); err != nil {
		t.Fatal(err)
	}
	if _, err := held.Write(auth); err != nil {
		t.Fatal(err)
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	<-secondDone
	if secondErr != nil {
		t.Fatalf("the second start: %v\n%s", secondErr, secondOut.String())
	}

	var conn net.Conn
	for deadline := time.Now().Add(30 * time.Second); conn == nil; time.Sleep(100 * time.Millisecond) {
		if conn, err = net.Dial("unix", sock); err != nil {
			conn = nil
			if time.Now().After(deadline) {
				t.Fatalf("no automation socket in 30 s: %v", err)
			}
		}
	}
	defer conn.Close()
	c := &rpc{conn: conn, r: bufio.NewReader(conn), wait: 20 * time.Second}
	var tree json.RawMessage
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		var windows struct{ Windows []struct{ ID int } }
		if err := c.call("windows", nil, &windows); err != nil {
			t.Fatalf("the window stopped answering after a second start during its own start: %v; see window.log", err)
		}
		if len(windows.Windows) > 0 {
			if err := c.call("tree", map[string]any{"window": windows.Windows[0].ID}, &tree); err != nil {
				t.Fatalf("the window stopped answering after a second start during its own start: %v; see window.log", err)
			}
			if strings.Contains(string(tree), "heldlink") {
				return
			}
		}
		if time.Now().After(deadline) {
			_ = os.WriteFile(filepath.Join(outDir, "tree.json"), tree, 0o644)
			t.Fatal("the handed-over link was not opened in 30 s; see tree.json")
		}
	}
}
