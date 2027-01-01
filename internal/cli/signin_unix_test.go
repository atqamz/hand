//go:build unix

package cli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/fleet"
	hh "github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
)

func rootProcess(t *testing.T, collect func(*exec.Cmd)) luvus.Root {
	t.Helper()
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	marker, err := luvus.ProcStartMarker(cmd.Process.Pid)
	reaped := make(chan struct{})
	go func() {
		defer close(reaped)
		collect(cmd)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-reaped
	})
	if err != nil {
		t.Fatal(err)
	}
	return luvus.Root{PID: cmd.Process.Pid, StartMarker: marker}
}

func TestASignInServerThatNeverAnswersIsEnded(t *testing.T) {
	for _, c := range []struct {
		name string
		left bool
	}{
		{"closed by its board", false},
		{"left by an earlier board", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			setWait(t, cli.LuvusTimeout, time.Second)
			setWait(t, cli.StopGrace, 300*time.Millisecond)
			setWait(t, cli.KillGrace, 300*time.Millisecond)
			setWait(t, &luvus.ServerExitBy, 100*time.Millisecond)
			setWait(t, &luvus.MuteAfter, 300*time.Millisecond)
			setWait(t, cli.SignInStopWait, luvus.ServerExitBy+luvus.MuteAfter)
			h, tools := newHarness(t), t.TempDir()
			fakebin.Install(t, tools, "claude", "signin", nil)
			h.vars["PATH"], h.vars["HOME"], h.vars["LUVUS_HOME"] = tools, t.TempDir(), t.TempDir()
			env, session := h.env(nil, nil), fleet.Session("f1")+"-sign-in"
			dir, socket := luvus.SessionDir(env.Getenv, session), luvus.SocketPath(env.Getenv, session)
			for _, folder := range []string{h.home, dir, filepath.Dir(socket)} {
				if err := os.MkdirAll(folder, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			gone := make(chan struct{})
			program := rootProcess(t, func(cmd *exec.Cmd) { <-gone; _ = cmd.Wait() })
			server := rootProcess(t, func(cmd *exec.Cmd) { _ = cmd.Wait(); close(gone) })
			uhp := fakeuhp.Start(t, socket)
			uhp.Handle("uhp.capabilities", func(json.RawMessage) (any, error) {
				return map[string]any{"protocol": map[string]any{"name": "luvus-uhp", "major": 1}, "methods": slices.Concat(luvus.Required, luvus.Typed)}, nil
			})
			uhp.Handle("terminal.backend.create", func(json.RawMessage) (any, error) { return luvus.Terminal{TerminalID: "t1", Root: program}, nil })
			uhp.Handle("terminal.backend.observe", func(json.RawMessage) (any, error) { return map[string]any{}, nil })
			uhp.Handle("ping", func(json.RawMessage) (any, error) { return nil, fakeuhp.Fail{Code: "busy", Message: "starting"} })
			uhp.Handle("terminal.backend.inventory", func(json.RawMessage) (any, error) { return map[string]any{}, nil })
			s := cli.NewSignIns(env, h.home, "f1")
			if !c.left {
				if _, err := s.Start(context.Background(), hh.Account{Harness: "claude", Name: "work", Folder: filepath.Join(h.vars["SECONDHAND_HOME"], "accounts", "claude-work")}); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "server.pid"), fmt.Appendf(nil, "%d %s\n", server.PID, server.StartMarker), 0o600); err != nil {
				t.Fatal(err)
			}
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			for _, method := range []string{"ping", "server.stop", "terminal.backend.inventory"} {
				uhp.Handle(method, func(json.RawMessage) (any, error) { <-release; return nil, fakeuhp.Drop })
			}
			err := s.Close()
			if (err != nil) != c.left {
				t.Errorf("the close = %v", err)
			}
			if _, err := luvus.ProcStartMarker(server.PID); err == nil {
				t.Error("the server still runs")
			}
		})
	}
}
