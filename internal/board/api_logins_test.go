package board_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

const loginsPath = "/api/v1/accounts/"

func (r accountsRig) otherFleet(t *testing.T, name string) *state.Store {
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
	return st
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
	other := r.otherFleet(t, "kiln")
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
	r.fx.options.Logins = func(ctx context.Context, _ []harness.Account) []board.LoginState {
		if checks.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return []board.LoginState{{State: "ok"}}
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
		{"another harness", `{"harness":"gemini","account":"work"}`, 400, "send one JSON object"},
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
	const body = `{"harness":"claude","account":"work"}`
	testAPIError(t, apiPostRaw(t, h, loginsPath+"default", body, "", true), http.StatusForbidden, "csrf_required")
	r.fx.options.Control = nil
	testAPIError(t, apiPostRaw(t, r.fx.handler(), loginsPath+"default", body, token, true), http.StatusForbidden, "forbidden")
}
