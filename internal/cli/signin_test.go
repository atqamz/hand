package cli_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/fleet"
	hh "github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
)

func signInMain(args []string) int {
	folder := os.Getenv(fakebin.Params()["var"])
	signed := filepath.Join(folder, "signed")
	if len(args) > 0 && args[len(args)-1] == "status" {
		if _, err := os.Stat(signed); err != nil {
			return 1
		}
		return 0
	}
	if os.Getenv("ANTHROPIC_API_KEY") != "" {
		fmt.Print("The key of another account is set.\n")
		return 3
	}
	helper := len(args) > 0 && args[0] == "helper"
	if helper || fakebin.Params()["stubborn"] != "" {
		signal.Ignore(syscall.SIGHUP, syscall.SIGTERM)
	}
	fakebin.Append(fakebin.Params()["log"], strconv.Itoa(os.Getpid())+" "+strings.Join(args, " "))
	if helper {
		fmt.Println("ready")
		time.Sleep(time.Minute)
		return 0
	}
	if fakebin.Params()["helper"] != "" {
		cmd := exec.Command(os.Args[0], "helper")
		out, err := cmd.StdoutPipe()
		if err != nil || cmd.Start() != nil {
			return 4
		}
		if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
			return 5
		}
	}
	fmt.Printf("\x1b[31mDéjà vu\x1b[0m\n\x1b[32mOpen\x1b[0m https://example.com/link-%s\nCode? ", fakebin.Params()["mark"])
	in := bufio.NewReader(os.Stdin)
	line, err := in.ReadString('\n')
	if err != nil && fakebin.Params()["stubborn"] != "" {
		time.Sleep(time.Minute)
	}
	if err != nil || !strings.Contains(line, "code-"+fakebin.Params()["mark"]) {
		fmt.Print("That code is wrong.\n")
		return 7
	}
	if err := errors.Join(os.WriteFile(signed, nil, 0o600), os.WriteFile(filepath.Join(folder, ".claude.json"), []byte(`{"hasCompletedOnboarding":true}`), 0o600)); err != nil {
		return 1
	}
	fmt.Print("Signed in. Press Enter.\n")
	_, _ = in.ReadString('\n')
	return 0
}

type signInRig struct {
	h            *harness
	id, log, bin string
	mark         string
}

func newSignInRig(t *testing.T, params map[string]string) signInRig {
	t.Helper()
	if os.Getenv("HAND_LUVUS_IT") != "1" {
		t.Skip("set HAND_LUVUS_IT=1 to run against the installed luvus")
	}
	h := newHarness(t)
	h.inheritEnv()
	rig := signInRig{h: h, log: filepath.Join(t.TempDir(), "calls"), mark: "M4RK" + strconv.Itoa(os.Getpid())}
	tools := t.TempDir()
	given := map[string]string{"var": "CLAUDE_CONFIG_DIR", "log": rig.log, "mark": rig.mark}
	for k, v := range params {
		given[k] = v
	}
	fakebin.Install(t, tools, "claude", "signin", given)
	h.vars["PATH"] = tools + string(os.PathListSeparator) + os.Getenv("PATH")
	h.vars["HOME"], h.vars["LUVUS_HOME"] = t.TempDir(), t.TempDir()
	h.vars["USERPROFILE"] = h.vars["HOME"]
	h.vars["HAND_TEST_AS_HAND"] = "1"
	h.vars["ANTHROPIC_API_KEY"] = "not-a-key"
	bin, err := exec.LookPath("luvus")
	if err != nil {
		t.Fatal(err)
	}
	rig.bin, rig.id = bin, field(h.ok("init"), "id")
	rig.stopAfter(t)
	return rig
}

func (r signInRig) stopAfter(t *testing.T) {
	t.Cleanup(func() {
		stop := exec.Command(r.bin, "--session", fleet.Session(r.id)+"-sign-in", "server", "stop")
		stop.Env = r.h.env(nil, nil).Environ()
		_ = stop.Run()
	})
}

func (r signInRig) calls(t *testing.T) (pids []int, args []string) {
	t.Helper()
	b, _ := os.ReadFile(r.log)
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		pid, rest, _ := strings.Cut(line, " ")
		n, _ := strconv.Atoi(pid)
		pids, args = append(pids, n), append(args, rest)
	}
	return pids, args
}

func (r signInRig) keptNothing(t *testing.T, marks ...string) {
	t.Helper()
	for _, root := range []string{r.h.home, r.h.vars["LUVUS_HOME"], r.h.vars["SECONDHAND_HOME"], r.h.vars["HOME"]} {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			for _, mark := range marks {
				if strings.Contains(string(b), mark) {
					t.Errorf("%s holds %q", path, mark)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func (r signInRig) gone(t *testing.T) {
	t.Helper()
	for _, left := range r.left(t) {
		t.Error(left + " still runs")
	}
}

func (r signInRig) left(t *testing.T) (left []string) {
	t.Helper()
	pids, args := r.calls(t)
	for i, pid := range pids {
		if _, err := luvus.ProcStartMarker(pid); err == nil {
			left = append(left, fmt.Sprintf("program %d %q", pid, args[i]))
		}
	}
	env := r.h.env(nil, nil)
	if _, dir, err := luvus.Address(context.Background(), r.bin, fleet.Session(r.id)+"-sign-in", env.Environ()); err == nil {
		if _, err := os.Stat(filepath.Join(dir, "server.pid")); err == nil {
			left = append(left, "the Luvus server of the sign-in")
		}
	}
	return left
}

func screenWith(t *testing.T, term cli.SignInTerminal, want string) string {
	t.Helper()
	late := time.AfterFunc(20*time.Second, func() { _ = term.Close() })
	defer late.Stop()
	last := ""
	for {
		f, err := term.Next()
		if err != nil {
			t.Fatalf("no %q on the screen: %v\n%s", want, err, last)
		}
		if last = f.Text; strings.Contains(last, want) {
			return last
		}
	}
}

func TestLiveASignInTakesKeysAndLeavesNothing(t *testing.T) {
	rig := newSignInRig(t, nil)
	s := cli.NewSignIns(rig.h.env(nil, nil), rig.h.home, rig.id)
	a := hh.Account{Harness: "claude", Name: "work", Folder: filepath.Join(rig.h.vars["SECONDHAND_HOME"], "accounts", "claude-work")}
	ctx := context.Background()
	if err := os.MkdirAll(a.Folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.Folder, ".claude.json"), []byte(`{"machineID":"left by the status command"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	term, err := s.Start(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	screenWith(t, term, "Code?")
	typed := "typed-" + rig.mark
	if err := term.Type(ctx, typed+"\x15"); err != nil {
		t.Fatal(err)
	}
	if err := term.Paste(ctx, "code-"+rig.mark); err != nil {
		t.Fatal(err)
	}
	screenWith(t, term, "code-"+rig.mark)
	if err := term.Key(ctx, "enter"); err != nil {
		t.Fatal(err)
	}
	screenWith(t, term, "Signed in.")
	if err := term.Close(); err != nil {
		t.Fatal(err)
	}
	rig.gone(t)
	if term, err = s.Start(ctx, a); err != nil {
		t.Fatal(err)
	}
	screenWith(t, term, "Code?")
	if err := term.Key(ctx, "enter"); err != nil {
		t.Fatal(err)
	}
	screenWith(t, term, "That code is wrong.")
	var exit luvus.Exit
	for err = nil; err == nil; _, err = term.Next() {
	}
	if !errors.As(err, &exit) || exit.Code == nil || *exit.Code != 7 {
		t.Fatalf("the end of the program = %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	rig.gone(t)
	if _, args := rig.calls(t); !slices.Equal(args, []string{"", "auth login"}) {
		t.Fatalf("the program was started as %q", args)
	}
	rig.keptNothing(t, typed, "code-"+rig.mark, "link-"+rig.mark)
}

func TestLiveAStubbornSignInIsEndedByTheNextBoard(t *testing.T) {
	rig := newSignInRig(t, map[string]string{"stubborn": "1"})
	setWait(t, cli.StopGrace, 300*time.Millisecond)
	first := cli.NewSignIns(rig.h.env(nil, nil), rig.h.home, rig.id)
	a := hh.Account{Harness: "claude", Name: "work", Folder: filepath.Join(rig.h.vars["SECONDHAND_HOME"], "accounts", "claude-work")}
	term, err := first.Start(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	screenWith(t, term, "Code?")
	base, _ := startBoard(t, rig.h, "127.0.0.1")
	fleetPage(t, base, rig.h)
	eventually(t, func() bool { return len(rig.left(t)) == 0 })
}

func TestLiveABoardSignsInAndLeavesNothingWhenItStops(t *testing.T) {
	rig := newSignInRig(t, map[string]string{"helper": "1"})
	folder := filepath.Join(rig.h.vars["SECONDHAND_HOME"], "accounts", "claude-work")
	writeAccounts(t, rig.h, map[string]map[string]string{"claude": {"work": folder}})
	base, stop := startBoard(t, rig.h, "127.0.0.1")
	fleetURL, token := fleetPage(t, base, rig.h)
	var now board.APISignIn
	call := func(method, path string, body map[string]any) {
		t.Helper()
		res, _, got := hostAPI(t, method, fleetURL, "/accounts/sign-in"+path, body, token, []*http.Cookie{hostCookie(fleetURL, token)})
		var env struct{ Data board.APISignIns }
		if err := json.Unmarshal([]byte(got), &env); err != nil || res.StatusCode != http.StatusOK || env.Data.SignIn == nil {
			t.Fatalf("%s %s = %d, %v", method, path, res.StatusCode, err)
		}
		now = *env.Data.SignIn
	}
	until := func(ok func() bool) {
		t.Helper()
		eventually(t, func() bool { call("GET", "", nil); return ok() })
	}
	call("POST", "", map[string]any{"harness": "claude", "account": "work"})
	until(func() bool { return strings.Contains(string(now.Screen), "link-"+rig.mark) })
	until(func() bool { return now.Cursor != nil && *now.Cursor == board.SignInCursor{Line: 2, Column: 6} })
	call("POST", "/input", map[string]any{"id": now.ID, "paste": "code-" + rig.mark})
	call("POST", "/input", map[string]any{"id": now.ID, "key": "enter"})
	until(func() bool { return now.SignedIn && now.Running })
	if out := stop(); strings.Contains(out, rig.mark) {
		t.Error("the board printed a text of the sign-in")
	}
	rig.gone(t)
	rig.keptNothing(t, "code-"+rig.mark, "link-"+rig.mark)
}
