//go:build unix

package cli_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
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
	for _, file := range []string{`{"claude":{"work":%q,}}`, `{"claude":{"Work":%q}}`} {
		if err := os.WriteFile(filepath.Join(h.vars["SECONDHAND_HOME"], "accounts.json"), fmt.Appendf(nil, file, listed), 0o600); err != nil {
			t.Fatal(err)
		}
		_, errOut, code := h.run("attempt", "send", "--text", "hi", "a1")
		after, _ := os.ReadFile(calls)
		if code != 3 || !strings.Contains(errOut, "unset CLAUDE_CONFIG_DIR and CODEX_HOME") || string(after) != string(got) {
			t.Fatalf("a faulty file: exit %d, stderr %q, calls %q", code, errOut, after)
		}
		h.ok("orient")
	}
}

func TestUpdateStartsTheServerItStoppedWhenTheAccountsFileTurnsFaulty(t *testing.T) {
	h := initWithProject(t)
	session := "secondhand-" + regexp.MustCompile(`\((f[0-9a-f]{12})\)`).FindStringSubmatch(h.ok("orient"))[1]
	bin := t.TempDir()
	calls := filepath.Join(t.TempDir(), "calls")
	list := `{"sessions":[{"name":"` + session + `","session_dir":"` + t.TempDir() + `","endpoint":{"address":"x"}}]}`
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'luvus " + luvus.Tested + "'; exit 0; fi\nif [ \"$2\" = list ]; then echo '" + list + "'; exit 0; fi\necho \"CLAUDE_CONFIG_DIR=$CLAUDE_CONFIG_DIR $*\" >> " + calls + "\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "luvus"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	listed := t.TempDir()
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": listed}})
	h.vars["PATH"], h.vars["HOME"], h.vars["CLAUDE_CONFIG_DIR"] = bin, t.TempDir(), listed
	h.vars["LUVUS_HOME"] = filepath.Dir(fakeuhp.ShortSocket(t))
	h.ok("luvus", "pin")
	socket := luvus.SocketPath(func(name string) string { return h.vars[name] }, session)
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}
	startRuntime(t, socket)
	h.vars["HAND_INSTALL_BASE"] = handRelease(t, "0.9.0", "edge", "0123456789ab", luvus.Tested)
	channel, commit := cli.Channel, cli.Commit
	cli.Channel, cli.Commit = "edge", "0123456789ab"
	asked := 0
	cli.UpdateHooks.Version = func(context.Context, fleet.Entry) (string, error) {
		if asked++; asked == 3 {
			if err := errors.Join(os.Remove(socket), os.WriteFile(filepath.Join(h.vars["SECONDHAND_HOME"], "accounts.json"), []byte("{"), 0o600)); err != nil {
				t.Error(err)
			}
		}
		return "0.0.1", nil
	}
	t.Cleanup(func() {
		cli.Channel, cli.Commit = channel, commit
		cli.UpdateHooks.Version = nil
	})
	h.advance(time.Hour)
	out, errOut, _ := h.run("update", "--channel", "edge")
	got, _ := os.ReadFile(calls)
	if !strings.Contains(string(got), "CLAUDE_CONFIG_DIR= --session "+session+" server start") {
		t.Fatalf("the server it stopped was not started again\ncalls %q\nout %s\nstderr %s", got, out, errOut)
	}
}
