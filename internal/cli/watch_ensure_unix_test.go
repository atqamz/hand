//go:build unix

package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fakebin"
)

func TestEnsureWatcherUsesTheUserManagerThenFallsBack(t *testing.T) {
	h, _ := newSupervisorFixture(t)
	enableWatcher(t, h.home)
	runtime, bin := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(runtime, "systemd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtime, "systemd", "private"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "systemd-run.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + log + "\necho 'systemd-run boom' >&2\nexit 1\n"
	if err := fakebin.WriteExecutable(filepath.Join(bin, "systemd-run"), []byte(script)); err != nil {
		t.Fatal(err)
	}
	path := h.vars["PATH"] + string(os.PathListSeparator) + bin
	h.vars["PATH"], h.vars["XDG_RUNTIME_DIR"] = path, runtime
	startClaudeSupervisor(h)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(log)
	want := "--user --unit=secondhand-watch-" + field(h.ok("init", h.home), "id") + " --collect -p Restart=on-failure -p RestartSec=5 -p RestartPreventExitStatus=3 --setenv=HAND_HOME=" + h.home + " --setenv=PATH=" + path +
		" --setenv=SECONDHAND_HOME=" + h.vars["SECONDHAND_HOME"] + " --setenv=HAND_LUVUS_SOCKET=" + h.vars["HAND_LUVUS_SOCKET"] + " --setenv=HOME=" + h.vars["HOME"] + " " + exe + " watch"
	if !strings.Contains(string(got), want) {
		t.Fatalf("systemd-run got %q, want %q", got, want)
	}
	if n := strings.Count(string(got), "\n"); n != 1 {
		t.Fatalf("systemd-run was called %d times, want 1: %q", n, got)
	}
	eventually(t, func() bool { return watchSpawns(h.home) == 1 })
	if b, _ := os.ReadFile(filepath.Join(h.home, "watch.log")); !strings.Contains(string(b), "systemd-run boom") {
		t.Fatalf("watch.log = %q, want the systemd-run output", b)
	}
}

func TestSharedServerUnitSetsTheOOMPolicyAndDropsItWhenRefused(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	runtime, bin := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(runtime, "systemd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtime, "systemd", "private"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "systemd-run.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + log + "\nexit 1\n"
	if err := fakebin.WriteExecutable(filepath.Join(bin, "systemd-run"), []byte(script)); err != nil {
		t.Fatal(err)
	}
	fx.h.vars["PATH"], fx.h.vars["XDG_RUNTIME_DIR"] = bin+string(os.PathListSeparator)+fx.h.vars["PATH"], runtime
	caller := t.TempDir()
	t.Chdir(caller)
	useRelativePaths(t, fx.h)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d, out %q, err %q", code, out, errOut)
	}
	b, _ := os.ReadFile(log)
	var calls []string
	for _, line := range strings.Split(string(b), "\n") {
		if strings.Contains(line, "--unit=secondhand-mcp-") {
			calls = append(calls, line)
		}
	}
	if len(calls) != 2 || !strings.Contains(calls[0], " -p OOMPolicy=continue ") || calls[1] != strings.Replace(calls[0], " -p OOMPolicy=continue", "", 1) {
		t.Fatalf("systemd-run calls = %q", calls)
	}
	for name, file := range map[string]string{"SECONDHAND_HOME": "shared", "LUVUS_HOME": "luvus", "HAND_LUVUS_SOCKET": "luvus.sock"} {
		if want := " --setenv=" + name + "=" + filepath.Join(caller, file) + " "; !strings.Contains(calls[0], want) {
			t.Fatalf("systemd-run call = %q, want %q", calls[0], want)
		}
	}
}
