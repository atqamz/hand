//go:build unix

package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fakebin"
)

func userManagerBoard(t *testing.T, loadState string) (*openFixture, string) {
	t.Helper()
	fx := openWithoutBoard(t)
	runtime, bin := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(runtime, "systemd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtime, "systemd", "private"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls.log")
	spawn := "\"" + exe + "\" board >/dev/null 2>&1 &\n"
	tools := map[string]string{
		"systemd-run": "#!/bin/sh\nprintf 'systemd-run %s\\n' \"$*\" >> " + log + "\n" + spawn,
		"systemctl":   "#!/bin/sh\nprintf 'systemctl %s\\n' \"$*\" >> " + log + "\ncase \"$*\" in\n*show*) echo " + loadState + ";;\n*start*) " + spawn + ";;\nesac\n",
	}
	for name, body := range tools {
		if err := fakebin.WriteExecutable(filepath.Join(bin, name), []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	fx.h.vars["PATH"] += string(os.PathListSeparator) + bin
	fx.h.vars["XDG_RUNTIME_DIR"] = runtime
	return fx, log
}

func TestOpenStartsTheInstalledBoardUnit(t *testing.T) {
	needDesktop(t)
	fx, log := userManagerBoard(t, "loaded")
	out := fx.h.ok("open")
	if !strings.Contains(out, "opened:") {
		t.Fatalf("open = %q", out)
	}
	got, _ := os.ReadFile(log)
	want := "systemctl --user show -p LoadState --value secondhand-board.service\nsystemctl --user start secondhand-board.service\n"
	if string(got) != want {
		t.Fatalf("calls = %q, want %q", got, want)
	}
	if n := boardSpawns(fx.h); n != 1 {
		t.Fatalf("boards started = %d, want 1", n)
	}
}

func TestOpenStartsATransientBoardUnit(t *testing.T) {
	needDesktop(t)
	fx, log := userManagerBoard(t, "not-found")
	out := fx.h.ok("open")
	if !strings.Contains(out, "opened:") {
		t.Fatalf("open = %q", out)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(log)
	want := "systemd-run --user --unit=secondhand-board --collect -p Restart=on-failure -p RestartSec=5 -p RestartPreventExitStatus=3 --setenv=PATH=" + fx.h.vars["PATH"] +
		" --setenv=SECONDHAND_HOME=" + fx.h.vars["SECONDHAND_HOME"] + " --setenv=HAND_WEB=" + fx.h.vars["HAND_WEB"] + " " + exe + " board\n"
	if !strings.Contains(string(got), want) || strings.Contains(string(got), "--user start") {
		t.Fatalf("calls = %q, want %q", got, want)
	}
	if n := boardSpawns(fx.h); n != 1 {
		t.Fatalf("boards started = %d, want 1", n)
	}
}

func TestOpenKeepsTheUpdateIntervalOfTheBoardItRestarts(t *testing.T) {
	needDesktop(t)
	fx, log := userManagerBoard(t, "not-found")
	if err := os.WriteFile(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "board.update-every"), []byte("1h0m0s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("open")
	got, _ := os.ReadFile(log)
	if !strings.Contains(string(got), " -p KillMode=process ") || !strings.Contains(string(got), " board --update-every 1h0m0s\n") {
		t.Fatalf("calls = %q", got)
	}
}

func TestOpenKeepsTheIrohSettingOfTheBoardItRestarts(t *testing.T) {
	needDesktop(t)
	for state, want := range map[string]bool{"stopped": true, "ready " + irohID + " " + relayURL: true, "": false} {
		fx, log := userManagerBoard(t, "not-found")
		if state != "" {
			if err := os.WriteFile(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "board.iroh"), []byte(state+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		fx.h.ok("open")
		got, _ := os.ReadFile(log)
		if has := strings.Contains(string(got), " board --iroh\n"); has != want {
			t.Fatalf("with board.iroh %q: iroh passed = %v, want %v in %q", state, has, want, got)
		}
	}
}
