package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/fakebin"
)

func TestTheHostManagesTheAccountsOfARunnerWhoseClockIsHoursOff(t *testing.T) {
	p := joinRunner(t)
	host, machine := p.host.h, p.machine.h
	host.advance(3 * time.Hour)
	machine.advance(-3 * time.Hour)
	tools, home := t.TempDir(), t.TempDir()
	fakebin.Install(t, tools, "claude", "account", map[string]string{"log": filepath.Join(t.TempDir(), "calls"), "var": "CLAUDE_CONFIG_DIR"})
	machine.vars["PATH"] = tools + string(os.PathListSeparator) + machine.vars["PATH"]
	machine.vars["HOME"], machine.vars["USERPROFILE"] = home, home
	log := startRunner(t, machine)
	connected := func() bool { return strings.Contains(host.ok("runner", "list"), "laptop,connected") }
	eventually(t, connected)

	token, err := os.ReadFile(filepath.Join(host.home, "board.token"))
	if err != nil {
		t.Fatal(err)
	}
	csrf, fleetURL := strings.TrimSpace(string(token)), p.board+"/"+fleetID(t, host)
	var answers strings.Builder
	ask := func(route string, more map[string]any, status int, want string) string {
		t.Helper()
		body := map[string]any{"machine": "laptop"}
		for k, v := range more {
			body[k] = v
		}
		res, _, got := hostAPI(t, "POST", fleetURL, "/accounts/"+route, body, csrf, []*http.Cookie{hostCookie(fleetURL, csrf)})
		answers.WriteString(got)
		if res.StatusCode != status || !strings.Contains(got, want) {
			t.Fatalf("%s %v = %d, want %d %q: %s\n%s", route, body, res.StatusCode, status, want, got, log())
		}
		var env struct{ Data board.APIMachineLogins }
		if err := json.Unmarshal([]byte(got), &env); err != nil {
			t.Fatal(err)
		}
		var rows []string
		for _, l := range env.Data.Accounts {
			if l.Name != "default" {
				rows = append(rows, l.Harness+"/"+l.Name+"="+l.State)
			}
		}
		return strings.Join(rows, " ")
	}
	lists := func(want, route string, more map[string]any, receipt string) {
		t.Helper()
		if got := ask(route, more, http.StatusOK, receipt); got != want {
			t.Fatalf("accounts = %q, want %q", got, want)
		}
	}
	root := machine.vars["SECONDHAND_HOME"]
	file, folder := filepath.Join(root, "accounts.json"), filepath.Join(root, "accounts", "claude-desk")
	desk := map[string]any{"harness": "claude", "account": "desk"}

	lists("claude/desk=not signed in", "add", desk, "claude (desk) is added")
	const secret = "made-up-login-7f3a"
	for name, text := range map[string]string{"signed": "", ".credentials.json": `{"accessToken":"` + secret + `"}`} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lists("claude/desk=ok", "check", nil, `"machine":"laptop"`)
	ask("add", desk, http.StatusConflict, "laptop: ")
	if _, err := os.Stat(filepath.Join(host.vars["SECONDHAND_HOME"], "accounts")); !os.IsNotExist(err) {
		t.Fatalf("an account folder on the host: %v", err)
	}

	p.proxy.cut(true)
	st := openStore(t, host)
	rn, err := st.RunnerNamed(t.Context(), "laptop")
	if err != nil {
		t.Fatal(err)
	}
	late, err := st.EnqueueOrder(t.Context(), rn.ID, "accounts.remove", `{"harness":"claude","account":"desk"}`)
	if err != nil {
		t.Fatal(err)
	}
	host.advance(40 * time.Second)
	p.proxy.cut(false)
	eventually(t, func() bool {
		got, err := st.Order(t.Context(), rn.ID, late.ID)
		return err == nil && strings.Contains(got.Answer, "this took 40 seconds to arrive")
	})
	eventually(t, connected)
	lists("claude/desk=ok", "check", nil, `"machine":"laptop"`)

	lists("", "remove", desk, "claude (desk)")
	if _, err := os.Stat(filepath.Join(folder, ".credentials.json")); err != nil {
		t.Fatalf("the folder of a removed account: %v", err)
	}
	const broken = `{"claude":`
	if err := os.WriteFile(file, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	ask("check", nil, http.StatusOK, `"problem":"accounts.json`)
	ask("add", desk, http.StatusConflict, "accounts.json")
	if got, err := os.ReadFile(file); err != nil || string(got) != broken {
		t.Fatalf("a broken file holds %q now, %v", got, err)
	}

	if strings.Contains(answers.String()+log(), secret) {
		t.Fatal("the login of the machine is in an answer or a log")
	}
	for _, root := range []string{host.home, host.vars["SECONDHAND_HOME"], root} {
		if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() || filepath.Dir(path) == folder || filepath.Ext(path) == ".lock" || strings.HasSuffix(path, "-shm") {
				return err
			}
			b, err := os.ReadFile(path)
			if err == nil && bytes.Contains(b, []byte(secret)) {
				err = fmt.Errorf("%s holds the login of the machine", path)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}
