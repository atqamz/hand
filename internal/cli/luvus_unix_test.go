//go:build unix

package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestTheServerStartsFromThePin(t *testing.T) {
	h := initWithProject(t)
	bin := t.TempDir()
	calls := filepath.Join(t.TempDir(), "calls")
	for name, script := range map[string]string{
		"systemd-run": "#!/bin/sh\necho \"$*\" >> " + calls + "\necho 'Failed to start transient service unit' >&2\nexit 1\n",
		"systemctl":   "#!/bin/sh\nexit 0\n",
		"luvus":       "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'luvus 0.14.3'; exit 0; fi\necho \"PI_NOTIFICATIONS=$PI_NOTIFICATIONS\" >> " + calls + "\necho \"CLAUDE_CONFIG_DIR=$CLAUDE_CONFIG_DIR CODEX_HOME=$CODEX_HOME\" >> " + calls + "\necho \"LUVUS-SPAWNED-DIRECTLY $*\" >> " + calls + "\nexit 1\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run := t.TempDir()
	if err := os.MkdirAll(filepath.Join(run, "systemd"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(run, "systemd", "private"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.vars["PATH"], h.vars["XDG_RUNTIME_DIR"] = bin, run
	h.vars["HAND_LUVUS_SOCKET"] = filepath.Join(t.TempDir(), "absent.sock")
	h.vars["PI_NOTIFICATIONS"] = "off"
	listed, unlisted := t.TempDir(), t.TempDir()
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": listed}})
	h.vars["CLAUDE_CONFIG_DIR"], h.vars["CODEX_HOME"] = listed, unlisted
	pinned := pinnedPath(t, h.ok("luvus", "pin"))
	id := regexp.MustCompile(`\((f[0-9a-f]{12})\)`).FindStringSubmatch(h.ok("orient"))[1]
	h.run("attempt", "send", "--text", "hi", "a1")
	got, _ := os.ReadFile(calls)
	if !strings.Contains(string(got), pinned+" --session secondhand-"+id+" server start") || strings.Contains(string(got), filepath.Join(bin, "luvus")) {
		t.Fatalf("calls = %q", got)
	}
	if !strings.Contains(string(got), "PI_NOTIFICATIONS=0\n") || strings.Contains(string(got), "PI_NOTIFICATIONS=off") {
		t.Fatalf("calls = %q, want the server's environment to hold PI_NOTIFICATIONS=0", got)
	}
	if !strings.Contains(string(got), "CLAUDE_CONFIG_DIR= CODEX_HOME="+unlisted+"\n") {
		t.Fatalf("calls = %q, want the server without the listed folder and with the unlisted one", got)
	}
}
