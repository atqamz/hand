package board_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/state"
)

const loginsPath = "/api/v1/accounts/"

func (r accountsRig) otherFleet(t *testing.T, name string) (*state.Store, string) {
	t.Helper()
	home := t.TempDir()
	st, err := state.Open(filepath.Join(home, "hand.db"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f, err := st.CreateFleet(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fleet.Register(r.root, f.ID, home); err != nil {
		t.Fatal(err)
	}
	return st, home
}

func startOn(t *testing.T, st *state.Store, project, account string) {
	t.Helper()
	task, err := st.AddTask(t.Context(), project, "Fix login", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Transition(t.Context(), task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAttempt(t.Context(), state.AttemptSpec{TaskID: task.ID, Harness: "claude", Account: account, Argv: []string{"claude"}}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func loginRows(d board.APILogins) string {
	var out []string
	for _, a := range d.Accounts {
		row := a.Harness + "/" + a.Name + "=" + a.State
		if a.Unlisted {
			row += " unlisted"
		}
		for _, u := range a.Uses {
			row += " " + u.Fleet + ":" + u.Project
			if u.Spare {
				row += "spare"
			}
		}
		out = append(out, row)
	}
	return strings.Join(out, "\n")
}

func TestAPILoginsListsStatusAndUseOverTheFleets(t *testing.T) {
	r, _ := accountsFixture(t, "studio", "side")
	r.fx.options.Logins = func(_ context.Context, listed []harness.Account) []board.LoginState {
		out := make([]board.LoginState, len(listed))
		for i, a := range listed {
			out[i] = board.LoginState{State: "ok"}
			if a.Name == "side" {
				out[i] = board.LoginState{State: "unknown", Why: "`/secret/place/claude auth status` did not answer in 10s"}
			}
		}
		return out
	}
	h := r.fx.handler()
	other, _ := r.otherFleet(t, "kiln")
	ctx := t.Context()
	for _, set := range []func() (string, error){
		func() (string, error) { return r.fx.st.SetAccountDefault(ctx, "hand", "claude", "side") },
		func() (string, error) { return r.fx.st.SetAccountSpare(ctx, "claude", "studio") },
		func() (string, error) { return other.SetAccountDefault(ctx, "", "claude", "studio") },
	} {
		if _, err := set(); err != nil {
			t.Fatal(err)
		}
	}
	_, got := apiInto[board.APILogins](t, h, loginsPath+"logins")
	want := strings.Join([]string{
		"claude/default=not checked golden:",
		"claude/side=unknown golden:hand",
		"claude/studio=ok golden:spare kiln:",
		"codex/default=not checked golden: kiln:",
	}, "\n")
	if loginRows(got) != want {
		t.Fatalf("accounts =\n%s\nwant\n%s", loginRows(got), want)
	}
	if got.Accounts[1].Why != "`claude auth status` did not answer in 10s" || got.Accounts[1].Folder != filepath.Join(r.root, "side") || got.Problem != "" {
		t.Fatalf("side = %+v, problem %q", got.Accounts[1], got.Problem)
	}
	if fmt.Sprint(got.Projects, got.Defaults) != "[hand] [{claude hand side}]" {
		t.Fatalf("projects %v, defaults %v", got.Projects, got.Defaults)
	}
	if kiln, err := other.Fleet(ctx); err != nil || got.Accounts[2].Uses[1].FleetID != kiln.ID {
		t.Fatalf("studio = %+v, want the id of %+v, %v", got.Accounts[2], kiln, err)
	}
	if _, err := other.SetAccountDefault(ctx, "", "codex", "desk"); err != nil {
		t.Fatal(err)
	}
	r.write(t, "accounts.json", `{}`)
	want = strings.Join([]string{
		"claude/default=not checked golden:",
		"claude/side=not checked unlisted golden:hand",
		"claude/studio=not checked unlisted golden:spare kiln:",
		"codex/default=not checked golden:",
		"codex/desk=not checked unlisted kiln:",
	}, "\n")
	if _, got := apiInto[board.APILogins](t, h, loginsPath+"logins"); loginRows(got) != want || got.Problem != "" {
		t.Fatalf("names that left the file =\n%s\nwant\n%s\nproblem %q", loginRows(got), want, got.Problem)
	}
	lost, lostID := t.TempDir(), "f"+strings.Repeat("a", 12)
	if err := os.WriteFile(filepath.Join(lost, "hand.db"), []byte("made up: no database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := fleet.Register(r.root, lostID, lost); err != nil {
		t.Fatal(err)
	}
	unread := "fleet " + lostID + " cannot be read, so what it uses is not shown"
	r.write(t, "accounts.json", `{"claude":`)
	if _, got := apiInto[board.APILogins](t, h, loginsPath+"logins"); !strings.Contains(got.Problem, unread) || !strings.Contains(got.Problem, "; accounts.json: ") || strings.Contains(got.Problem, r.root) || strings.Contains(loginRows(got), "unlisted") {
		t.Fatalf("a broken file and a fleet that cannot be read = %+v", got)
	}
}

func TestAPILoginsShareOneCheckThatAChangeDoesNotRepeat(t *testing.T) {
	r, _ := accountsFixture(t, "side")
	var checks atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	r.fx.options.Logins = func(ctx context.Context, listed []harness.Account) []board.LoginState {
		if checks.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return slices.Repeat([]board.LoginState{{State: "ok"}}, len(listed))
	}
	h := r.fx.handler()
	left, leave := context.WithCancel(t.Context())
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		req := httptest.NewRequestWithContext(left, "GET", loginsPath+"logins", nil)
		req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
		h.ServeHTTP(httptest.NewRecorder(), req)
	}()
	<-entered
	leave()
	_, got := apiBody[board.APILogins](t, apiPostRaw(t, h, loginsPath+"default", `{"harness":"claude","account":"side","project":"hand"}`, token, true))
	if row := "claude/side=not checked golden:hand"; !strings.Contains(loginRows(got), row) {
		t.Fatalf("a change before the first status =\n%s\nwant %s", loginRows(got), row)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { request(h, "GET", loginsPath+"logins", nil, true) })
	}
	close(release)
	wg.Wait()
	<-gone
	_, got = apiBody[board.APILogins](t, apiPostRaw(t, h, loginsPath+"default", `{"harness":"claude","account":"side"}`, token, true))
	if row := "claude/side=ok golden: golden:hand"; !strings.Contains(loginRows(got), row) {
		t.Fatalf("a change after the status =\n%s\nwant %s", loginRows(got), row)
	}
	if n := checks.Load(); n != 1 {
		t.Fatalf("%d status checks, want one that the callers share and a change does not repeat", n)
	}
	apiPostRaw(t, h, loginsPath+"add", `{"harness":"claude","account":"work"}`, token, true)
	_, got = apiBody[board.APILogins](t, request(h, "GET", loginsPath+"logins", nil, true))
	if row := "claude/work=ok"; !strings.Contains(loginRows(got), row) {
		t.Fatalf("a read after the list changed =\n%s\nwant %s", loginRows(got), row)
	}
}

func TestAPILoginsChoosesAnAccount(t *testing.T) {
	r, h := accountsFixture(t, "side", "work")
	for _, c := range []struct{ body, receipt, row string }{
		{`{"harness":"claude","account":"work"}`, "New work of this fleet uses claude (work)", "claude/work=not checked golden:"},
		{`{"harness":"claude","account":"work","project":"hand"}`, "New work of project hand uses claude (work)", "claude/work=not checked golden: golden:hand"},
		{`{"harness":"claude","account":"","project":"hand"}`, "No claude account is chosen for project hand now", "claude/work=not checked golden:"},
		{`{"harness":"claude","account":"default"}`, "New work of this fleet uses claude (default)", "claude/default=not checked golden:"},
	} {
		env, got := apiBody[board.APILogins](t, apiPostRaw(t, h, loginsPath+"default", c.body, token, true))
		if env.Receipt != c.receipt || !strings.Contains(loginRows(got)+"\n", c.row+"\n") {
			t.Fatalf("%s = %q\n%s", c.body, env.Receipt, loginRows(got))
		}
	}
	if _, err := r.fx.st.SetAccountSpare(t.Context(), "claude", "side"); err != nil {
		t.Fatal(err)
	}
	before, err := r.fx.st.AccountDefaults(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, body string
		code       int
		want       string
	}{
		{"an unlisted account", `{"harness":"claude","account":"gone"}`, 404, `no claude account "gone"`},
		{"an unknown project", `{"harness":"claude","account":"work","project":"gone"}`, 404, "project gone"},
		{"no account", `{"harness":"claude"}`, 400, "send one JSON object"},
		{"no harness", `{"account":"work"}`, 400, "send one JSON object"},
		{"a harness it does not know", `{"harness":"omp","account":"work"}`, 400, "this Hand does not know omp accounts"},
		{"the spare", `{"harness":"claude","account":"side"}`, 409, "is the spare account of this fleet"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := testAPIError(t, apiPostRaw(t, h, loginsPath+"default", c.body, token, true), c.code, map[int]string{400: "bad_request", 404: "not_found", 409: "conflict"}[c.code])
			if !strings.Contains(e.Message, c.want) {
				t.Errorf("message = %q, want %q", e.Message, c.want)
			}
			if after, err := r.fx.st.AccountDefaults(t.Context()); err != nil || fmt.Sprint(after) != fmt.Sprint(before) {
				t.Errorf("a refused choice was stored: %v, %v", after, err)
			}
		})
	}
	r.write(t, "accounts.json", `{"claude":{}}`)
	e := testAPIError(t, apiPostRaw(t, h, loginsPath+"default", `{"harness":"claude","account":"side"}`, token, true), http.StatusConflict, "conflict")
	if !strings.Contains(e.Message, "is the spare account of this fleet") {
		t.Errorf("a spare that is not listed: %q", e.Message)
	}
	testAPIError(t, apiPostRaw(t, h, loginsPath+"default", `{"harness":"claude","account":"side","project":"hand"}`, token, true), http.StatusNotFound, "not_found")
	const body = `{"harness":"claude","account":"work"}`
	testAPIError(t, apiPostRaw(t, h, loginsPath+"default", body, "", true), http.StatusForbidden, "csrf_required")
	r.fx.options.Control = nil
	testAPIError(t, apiPostRaw(t, r.fx.handler(), loginsPath+"default", body, token, true), http.StatusForbidden, "forbidden")
}

func TestAPILoginsAddsAndRemovesAnAccount(t *testing.T) {
	r, h := accountsFixture(t)
	var signedOut []string
	r.fx.options.SignOut = func(_ context.Context, a harness.Account) error {
		signedOut = append(signedOut, a.Folder)
		return nil
	}
	h = r.fx.handler()
	folder := filepath.Join(r.root, "accounts", "claude-work")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path, body, receipt, row string
	}{
		{"add", `{"harness":"claude","account":"work"}`, "claude (work) is added", "claude/work=not checked"},
		{"default", `{"harness":"claude","account":"work"}`, "New work of this fleet uses claude (work)", "claude/work=not checked golden:"},
		{"default", `{"harness":"claude","account":"default"}`, "New work of this fleet uses claude (default)", "claude/default=not checked golden:"},
		{"spare", `{"harness":"claude","account":"work"}`, "The spare account of this fleet is claude (work)", ""},
		{"share", `{"harness":"claude","account":"work","daily":20}`, "claude (work) opens 20% of its week each workday", ""},
	} {
		env, got := apiBody[board.APILogins](t, apiPostRaw(t, h, loginsPath+c.path, c.body, token, true))
		if env.Receipt != c.receipt || c.row != "" && !strings.Contains(loginRows(got)+"\n", c.row+"\n") {
			t.Fatalf("%s %s = %q\n%s", c.path, c.body, env.Receipt, loginRows(got))
		}
	}
	env, got := apiBody[board.APILogins](t, apiPostRaw(t, h, loginsPath+"remove", `{"harness":"claude","account":"work","sign_out":true}`, token, true))
	if env.Receipt != "claude (work) is signed out and removed; its folder stays" || strings.Contains(loginRows(got), "work") || fmt.Sprint(signedOut) != "["+folder+"]" {
		t.Fatalf("remove = %q, signed out %q\n%s", env.Receipt, signedOut, loginRows(got))
	}
	if _, err := os.Stat(folder); err != nil {
		t.Fatalf("the folder went: %v", err)
	}
	if spare, err := r.fx.st.AccountSpare(t.Context(), "claude"); err != nil || spare != "" || strings.Contains(r.read(t, "budget.json"), "work") {
		t.Fatalf("spare %q, %v, budget %s", spare, err, r.read(t, "budget.json"))
	}
}

func TestAPILoginsFinishesARemovalWhoseCallerLeft(t *testing.T) {
	r, _ := accountsFixture(t)
	r.write(t, "accounts.json", fmt.Sprintf(`{"claude":{"work":%q}}`, filepath.Join(r.root, "accounts", "claude-work")))
	if err := os.MkdirAll(filepath.Join(r.root, "accounts", "claude-work"), 0o700); err != nil {
		t.Fatal(err)
	}
	st, home := r.otherFleet(t, "kiln")
	kiln, err := st.Fleet(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	if err := os.Rename(home, home+"-moved"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.fx.st.SetAccountSpare(t.Context(), "claude", "work"); err != nil {
		t.Fatal(err)
	}
	ctx, leave := context.WithCancel(t.Context())
	signedIn := "ok"
	r.fx.options.Logins = func(context.Context, []harness.Account) []board.LoginState {
		return []board.LoginState{{State: signedIn}}
	}
	r.fx.options.SignOut = func(context.Context, harness.Account) error {
		signedIn = "not signed in"
		leave()
		return nil
	}
	h := r.fx.handler()
	if _, got := apiInto[board.APILogins](t, h, loginsPath+"logins"); !strings.Contains(loginRows(got), "claude/work=ok") {
		t.Fatalf("before the removal:\n%s", loginRows(got))
	}
	req := httptest.NewRequestWithContext(ctx, "POST", loginsPath+"remove", strings.NewReader(`{"harness":"claude","account":"work","sign_out":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Hand-CSRF", token)
	req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if env, _ := apiBody[board.APILogins](t, rec); !strings.Contains(env.Warn, "missing or moved: fleet "+kiln.ID) {
		t.Errorf("warn = %q, want the fleet %s that was not read", env.Warn, kiln.ID)
	}
	if spare, err := r.fx.st.AccountSpare(t.Context(), "claude"); err != nil || spare != "" {
		t.Errorf("spare %q, %v: the account it names is gone", spare, err)
	}
	if _, got := apiBody[board.APILogins](t, apiPostRaw(t, h, loginsPath+"add", `{"harness":"claude","account":"work"}`, token, true)); !strings.Contains(loginRows(got), "claude/work=not checked") {
		t.Errorf("added again after a sign-out:\n%s", loginRows(got))
	}
	if _, got := apiInto[board.APILogins](t, h, loginsPath+"logins"); !strings.Contains(loginRows(got), "claude/work=not signed in") {
		t.Errorf("read again after a sign-out:\n%s", loginRows(got))
	}
}

func TestAPILoginsRefusesToAddOrRemove(t *testing.T) {
	const removeSide, signOutSide = `{"harness":"claude","account":"side"}`, `{"harness":"claude","account":"side","sign_out":true}`
	none := func(*testing.T, accountsRig) {}
	loginVariable := func(program, variable string) func(*testing.T, accountsRig) {
		return func(t *testing.T, r accountsRig) {
			folder, getenv := filepath.Join(r.root, "side"), r.fx.options.Harness.Getenv
			file, err := json.Marshal(map[string]map[string]string{program: {"side": folder}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			r.write(t, "accounts.json", string(file))
			r.fx.options.Harness.Getenv, _ = harness.DefaultEnv(func(k string) string {
				if k == variable {
					return folder
				}
				return getenv(k)
			}, func() []string { return nil })
		}
	}
	for _, c := range []struct {
		name, path, body string
		before           func(*testing.T, accountsRig)
		code             int
		want             string
	}{
		{"a name that leaves the home folder", "add", `{"harness":"claude","account":"../x"}`, none, 400, "cannot name an account"},
		{"a listed name", "add", removeSide, none, 409, "listed already"},
		{"no name", "add", `{"harness":"claude"}`, none, 400, "send one JSON object"},
		{"a folder of the caller's choice", "add", `{"harness":"claude","account":"new","folder":"/etc"}`, none, 400, "send one JSON object"},
		{"a broken file", "add", `{"harness":"claude","account":"new"}`, func(t *testing.T, r accountsRig) { r.write(t, "accounts.json", `{"claude":`) }, 400, "accounts.json"},
		{"an unlisted account", "remove", `{"harness":"claude","account":"gone"}`, none, 404, `no claude account "gone"`},
		{"a worker's account", "remove", removeSide, func(t *testing.T, r accountsRig) { startOn(t, r.fx.st, "hand", "side") }, 409, "of fleet golden uses claude (side)"},
		{"a worker's account in another fleet", "remove", removeSide, func(t *testing.T, r accountsRig) {
			st, _ := r.otherFleet(t, "kiln")
			if _, err := st.AddProject(t.Context(), "glaze", t.TempDir(), ""); err != nil {
				t.Fatal(err)
			}
			startOn(t, st, "glaze", "side")
		}, 409, "of fleet kiln uses claude (side)"},
		{"a worker of a host that this computer runs for", "remove", removeSide, func(t *testing.T, r accountsRig) {
			st, home := r.otherFleet(t, "kiln")
			f, err := st.Fleet(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.AddProject(t.Context(), "glaze", t.TempDir(), ""); err != nil {
				t.Fatal(err)
			}
			startOn(t, st, "glaze", "side")
			_ = st.Close()
			cache := filepath.Join(runner.Dir(r.root, f.ID), "home")
			if err := os.MkdirAll(cache, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(home, "hand.db"), filepath.Join(cache, "hand.db")); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(r.root, "index", f.ID)); err != nil {
				t.Fatal(err)
			}
		}, 409, "uses claude (side); stop it first"},
		{"a supervisor's account", "remove", removeSide, func(t *testing.T, r accountsRig) {
			st, _ := r.otherFleet(t, "kiln")
			if _, err := st.AddSupervisor(t.Context(), state.SupervisorSpec{Harness: "claude", Account: "side", Argv: []string{"claude"}}); err != nil {
				t.Fatal(err)
			}
		}, 409, "supervisor s1 of fleet kiln uses claude (side)"},
		{"a fleet's choice", "remove", removeSide, func(t *testing.T, r accountsRig) {
			if _, err := r.fx.st.SetAccountDefault(t.Context(), "", "claude", "side"); err != nil {
				t.Fatal(err)
			}
		}, 409, "fleet golden starts new work on claude (side)"},
		{"a project's choice", "remove", removeSide, func(t *testing.T, r accountsRig) {
			if _, err := r.fx.st.SetAccountDefault(t.Context(), "hand", "claude", "side"); err != nil {
				t.Fatal(err)
			}
		}, 409, "project hand of fleet golden starts new work on claude (side)"},
		{"another fleet's spare", "remove", removeSide, func(t *testing.T, r accountsRig) {
			st, _ := r.otherFleet(t, "kiln")
			if _, err := st.SetAccountSpare(t.Context(), "claude", "side"); err != nil {
				t.Fatal(err)
			}
		}, 409, "spare account of fleet kiln"},
		{"a fleet that cannot be read", "remove", removeSide, func(t *testing.T, r accountsRig) {
			st, home := r.otherFleet(t, "kiln")
			_ = st.Close()
			if err := os.WriteFile(filepath.Join(home, "hand.db"), []byte("not a database, and long enough to be read as one"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, 409, "cannot be read"},
		{"a worker that starts when the account leaves the file", "remove", signOutSide, func(t *testing.T, r accountsRig) {
			getenv, started := r.fx.options.Harness.Getenv, false
			r.fx.options.Harness.Getenv = func(k string) string {
				if !started && !strings.Contains(r.read(t, "accounts.json"), "side") {
					started = true
					startOn(t, r.fx.st, "hand", "side")
				}
				return getenv(k)
			}
			r.fx.options.SignOut = func(context.Context, harness.Account) error {
				t.Error("the account of a worker was signed out")
				return nil
			}
		}, 409, "of fleet golden uses claude (side)"},
		{"the default login that a variable names", "remove", removeSide, loginVariable("claude", "CLAUDE_CONFIG_DIR"), 409, "CLAUDE_CONFIG_DIR names the folder of claude (side)"},
		{"the default login that a variable names, signed out", "remove", signOutSide, loginVariable("claude", "CLAUDE_CONFIG_DIR"), 409, "CLAUDE_CONFIG_DIR names the folder of claude (side)"},
		{"Codex's default login that a variable names, signed out", "remove", `{"harness":"codex","account":"side","sign_out":true}`, loginVariable("codex", "CODEX_HOME"), 409, "CODEX_HOME names the folder of codex (side)"},
		{"a sign-out that fails", "remove", signOutSide, func(t *testing.T, r accountsRig) {
			if err := os.Mkdir(filepath.Join(r.root, "side"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, 409, "could not be signed out, so it is not removed: no network"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, _ := accountsFixture(t, "side")
			r.fx.options.SignOut = func(context.Context, harness.Account) error { return errors.New("no network") }
			c.before(t, r)
			file := r.read(t, "accounts.json")
			defaults, err := r.fx.st.AccountDefaults(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			e := testAPIError(t, apiPostRaw(t, r.fx.handler(), loginsPath+c.path, c.body, token, true), c.code, map[int]string{400: "bad_request", 404: "not_found", 409: "conflict"}[c.code])
			if !strings.Contains(e.Message, c.want) || strings.Contains(e.Message, r.root) {
				t.Errorf("message = %q, want %q", e.Message, c.want)
			}
			if after, err := r.fx.st.AccountDefaults(t.Context()); err != nil || fmt.Sprint(after) != fmt.Sprint(defaults) || r.read(t, "accounts.json") != file {
				t.Errorf("a refused change was written: %v, %v, %s", after, err, r.read(t, "accounts.json"))
			}
		})
	}
	r, _ := accountsFixture(t, "side")
	r.fx.options.Control = nil
	for _, path := range []string{"add", "remove"} {
		testAPIError(t, apiPostRaw(t, r.fx.handler(), loginsPath+path, removeSide, token, true), http.StatusForbidden, "forbidden")
		testAPIError(t, apiPostRaw(t, r.fx.handler(), loginsPath+path, removeSide, "", true), http.StatusForbidden, "csrf_required")
	}
}

func TestAPILoginsAChoiceAndARemovalDoNotCross(t *testing.T) {
	for _, c := range []struct {
		name, route, body string
		removal           int
	}{
		{"the fleet's choice", "default", `{"harness":"claude","account":"work"}`, http.StatusConflict},
		{"a project's choice", "default", `{"harness":"claude","account":"work","project":"hand"}`, http.StatusConflict},
		{"the spare", "spare", `{"harness":"claude","account":"work"}`, http.StatusOK},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, _ := accountsFixture(t, "work")
			var h http.Handler
			var chosen atomic.Bool
			removed := make(chan *httptest.ResponseRecorder, 1)
			remove := func() {
				removed <- apiPostRaw(t, h, loginsPath+"remove", `{"harness":"claude","account":"work"}`, token, true)
			}
			plain := r.fx.options.Harness.Getenv
			r.fx.options.Harness.Getenv = func(name string) string {
				if name == "HOME" && chosen.CompareAndSwap(false, true) {
					if held, err := flock.Held(filepath.Join(r.root, "accounts.json.lock")); err != nil {
						t.Error(err)
					} else if held {
						go remove()
					} else {
						remove()
					}
				}
				return plain(name)
			}
			h = r.fx.handler()
			if rec := apiPostRaw(t, h, loginsPath+c.route, c.body, token, true); rec.Code != http.StatusOK {
				t.Fatalf("choice = %d: %s", rec.Code, rec.Body)
			}
			if rec := <-removed; rec.Code != c.removal {
				t.Errorf("removal = %d, want %d: %s", rec.Code, c.removal, rec.Body)
			}
			defaults, err := r.fx.st.AccountDefaults(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			spare, err := r.fx.st.AccountSpare(t.Context(), "claude")
			if err != nil {
				t.Fatal(err)
			}
			if listed := strings.Contains(r.read(t, "accounts.json"), `"work"`); !listed && (len(defaults) > 0 || spare != "") {
				t.Errorf("choices %v and spare %q name an account that is gone", defaults, spare)
			}
		})
	}
}
