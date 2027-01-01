package cli_test

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/fakebin"
)

func TestLiveAHostSignsInOnARunnerAndKeepsNothing(t *testing.T) {
	if os.Getenv("HAND_LUVUS_IT") != "1" {
		t.Skip("set HAND_LUVUS_IT=1 to run against the installed luvus")
	}
	bin, err := exec.LookPath("luvus")
	if err != nil {
		t.Fatal(err)
	}
	p := joinRunner(t)
	host, machine := p.host.h, p.machine.h
	host.advance(3 * time.Hour)
	machine.advance(-3 * time.Hour)
	machine.inheritEnv()
	tools := t.TempDir()
	machine.vars["PATH"] = strings.Join([]string{tools, filepath.Dir(bin), machine.vars["PATH"]}, string(os.PathListSeparator))
	machine.vars["HOME"], machine.vars["LUVUS_HOME"] = t.TempDir(), t.TempDir()
	machine.vars["USERPROFILE"] = machine.vars["HOME"]
	machine.vars["HAND_TEST_AS_HAND"] = "1"
	id, mark := fleetID(t, host), "M4RK"+strconv.Itoa(os.Getpid())
	rigs := map[string]signInRig{}
	for harness, folder := range map[string]string{"claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME"} {
		rig := signInRig{h: machine, id: id, bin: bin, mark: mark, log: filepath.Join(t.TempDir(), "calls")}
		fakebin.Install(t, tools, harness, "signin", map[string]string{"var": folder, "log": rig.log, "mark": mark})
		rigs[harness] = rig
	}
	rigs["claude"].stopAfter(t)
	log := startRunner(t, machine)
	eventually(t, func() bool { return strings.Contains(host.ok("runner", "list"), "laptop,connected") })

	token, err := os.ReadFile(filepath.Join(host.home, "board.token"))
	if err != nil {
		t.Fatal(err)
	}
	csrf, fleetURL := strings.TrimSpace(string(token)), p.board+"/"+id
	ask := func(method, route string, body map[string]any, data any) {
		t.Helper()
		res, _, got := hostAPI(t, method, fleetURL, "/accounts/"+route, body, csrf, []*http.Cookie{hostCookie(fleetURL, csrf)})
		if err := json.Unmarshal([]byte(got), &struct{ Data any }{data}); err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("%s %s = %d, %v: %s\n%s", method, route, res.StatusCode, err, got, log())
		}
	}
	for harness, args := range map[string]string{"claude": "", "codex": "login --device-auth"} {
		rig, account := rigs[harness], map[string]any{"harness": harness, "account": "desk", "machine": "laptop"}
		var now board.APISignIns
		until := func(ok func(*board.APISignIn) bool) {
			t.Helper()
			eventually(t, func() bool {
				now = board.APISignIns{}
				ask("GET", "sign-in", nil, &now)
				return now.SignIn != nil && ok(now.SignIn)
			})
		}
		ask("POST", "add", account, &struct{}{})
		ask("POST", "sign-in", account, &now)
		until(func(s *board.APISignIn) bool { return strings.Contains(string(s.Screen), "link-"+mark) })
		if s := now.SignIn; s.Machine != "laptop" || s.SignedIn {
			t.Fatalf("the sign-in of %s = machine %q, signed in %v", harness, s.Machine, s.SignedIn)
		}
		ask("POST", "sign-in/input", map[string]any{"id": now.SignIn.ID, "paste": "code-" + mark}, &struct{}{})
		ask("POST", "sign-in/input", map[string]any{"id": now.SignIn.ID, "key": "enter"}, &struct{}{})
		until(func(s *board.APISignIn) bool { return s.SignedIn && s.Running })
		ask("POST", "sign-in/input", map[string]any{"id": now.SignIn.ID, "key": "enter"}, &struct{}{})
		until(func(s *board.APISignIn) bool { return s.SignedIn && !s.Running })
		eventually(t, func() bool { return len(rig.left(t)) == 0 })
		if _, got := rig.calls(t); !slices.Equal(got, []string{args}) {
			t.Errorf("%s was started as %q, want one start as %q", harness, got, args)
		}
	}
	if strings.Contains(log()+p.stop(), mark) {
		t.Error("a log holds a text of the sign-in")
	}
	rigs["claude"].keptNothing(t, mark)
	signInRig{h: host}.keptNothing(t, mark)
}
