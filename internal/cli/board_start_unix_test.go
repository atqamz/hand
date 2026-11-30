//go:build unix

package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fakebin"
)

func unitShim(t *testing.T, fx *boardStartFixture, loadState string) string {
	t.Helper()
	runtime, bin := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(runtime, "systemd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtime, "systemd", "private"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls.log")
	spawn := "\"" + fx.bin + "\" >/dev/null 2>&1 &\n"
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
	return log
}

func TestBoardStartStartsTheInstalledUnit(t *testing.T) {
	fx := newBoardStartFixture(t)
	log := unitShim(t, fx, "loaded")
	out, errOut, code := fx.h.run("board", "start")
	if code != 0 || field(out, "board") != "running" {
		t.Fatalf("code=%d out=%q stderr=%q", code, out, errOut)
	}
	got, _ := os.ReadFile(log)
	want := "systemctl --user show -p LoadState --value secondhand-board.service\nsystemctl --user start secondhand-board.service\n"
	if string(got) != want {
		t.Fatalf("calls = %q, want %q", got, want)
	}
	if n := starts(t, fx.started); n != 1 {
		t.Fatalf("boards started = %d, want 1", n)
	}
}

func TestBoardStartStartsATransientUnitWithTheRecordedPath(t *testing.T) {
	fx := newBoardStartFixture(t)
	log := unitShim(t, fx, "not-found")
	root := fx.h.vars["SECONDHAND_HOME"]
	if err := os.WriteFile(filepath.Join(root, "board.path"), []byte("/opt/recorded/bin\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, errOut, code := fx.h.run("board", "start")
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	got, _ := os.ReadFile(log)
	if n := strings.Count(string(got), "--setenv=PATH="); n != 1 {
		t.Fatalf("--setenv=PATH= appears %d times in %q", n, got)
	}
	if !strings.Contains(string(got), "--setenv=PATH=/opt/recorded/bin") || strings.Contains(string(got), "--user start") {
		t.Fatalf("calls = %q", got)
	}
	if n := starts(t, fx.started); n != 1 {
		t.Fatalf("boards started = %d, want 1", n)
	}
}

func TestBoardStartPassesHandWebToATransientUnit(t *testing.T) {
	for _, tc := range []struct{ name, value, want string }{{"set", "1", "--setenv=HAND_WEB=1"}, {"unset", "", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newBoardStartFixture(t)
			log := unitShim(t, fx, "not-found")
			delete(fx.h.vars, "HAND_WEB")
			if tc.value != "" {
				fx.h.vars["HAND_WEB"] = tc.value
			}
			if _, errOut, code := fx.h.run("board", "start"); code != 0 {
				t.Fatalf("code=%d stderr=%q", code, errOut)
			}
			got, _ := os.ReadFile(log)
			if !strings.Contains(string(got), "systemd-run --user") {
				t.Fatalf("no transient unit: %q", got)
			}
			if tc.want == "" && strings.Contains(string(got), "HAND_WEB") || tc.want != "" && strings.Count(string(got), tc.want) != 1 {
				t.Fatalf("calls = %q, want %q", got, tc.want)
			}
		})
	}
}
