package board

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/state"
)

func (rig *runnerRig) connected(t *testing.T, name string) (state.Runner, *http.Cookie) {
	t.Helper()
	rig.b.o.Control = func(context.Context, ...string) (string, error) { return "", nil }
	rig.b.o.Harness.Getenv = func(string) string { return "" }
	cookie := rig.paired(t, name)
	if rec := rig.call("POST", "/api/v1/runner/batch", `{"items":[]}`, cookie); rec.Code != http.StatusOK {
		t.Fatalf("batch = %d: %s", rec.Code, rec.Body)
	}
	rn, err := rig.st.RunnerNamed(t.Context(), name)
	if err != nil || rn.State != state.RunnerConnected {
		t.Fatalf("runner = %+v, %v", rn, err)
	}
	return rn, cookie
}

func (rig *runnerRig) host(route, body string) *httptest.ResponseRecorder {
	return rig.do(runnerCall{method: "POST", path: "/api/v1/accounts/" + route, body: body, host: true})
}

func (rig *runnerRig) ordered(t *testing.T, rn state.Runner, route, body string, then func(state.Order)) *httptest.ResponseRecorder {
	t.Helper()
	got := make(chan *httptest.ResponseRecorder, 1)
	go func() { got <- rig.host(route, body) }()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case rec := <-got:
			t.Fatalf("%s %s ended before its order = %d: %s", route, body, rec.Code, rec.Body)
		case <-tick.C:
		}
		open, err := rig.st.OpenOrders(t.Context(), rn.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(open) == 1 {
			then(open[0])
			return <-got
		}
	}
}

func TestAMachineThatCannotTakeAnAccountOrderGetsNone(t *testing.T) {
	const check, add, remove = `{"machine":"attic"}`, `{"machine":"attic","harness":"claude","account":"side"}`, `{"machine":"attic","harness":"claude","account":"side","sign_out":true}`
	none := func(*testing.T, *runnerRig, state.Runner) {}
	offline := func(_ *testing.T, rig *runnerRig, _ state.Runner) {
		rig.later.Store(int64(2 * state.RunnerSilentAfter))
	}
	for _, c := range []struct {
		name, route, body string
		before            func(*testing.T, *runnerRig, state.Runner)
		status            int
		want              string
	}{
		{"an unknown machine", "check", `{"machine":"cellar"}`, none, 404, "cellar"},
		{"no machine", "check", `{}`, none, 400, "send one JSON object"},
		{"a check of a machine that is offline", "check", check, offline, 409, "attic is not connected; run `hand runner run` on it"},
		{"an add on a machine that is offline", "add", add, offline, 409, "attic is not connected"},
		{"another version", "add", add, func(t *testing.T, rig *runnerRig, rn state.Runner) {
			if err := rig.st.RefusedRunner(t.Context(), rn.ID, "0.15.0"); err != nil {
				t.Fatal(err)
			}
		}, 409, "attic runs another version of Hand"},
		{"this fleet's choice", "remove", remove, func(t *testing.T, rig *runnerRig, _ state.Runner) {
			if _, err := rig.st.SetAccountDefault(t.Context(), "", "claude", "side"); err != nil {
				t.Fatal(err)
			}
		}, 409, "starts new work on claude (side)"},
		{"a worker of this fleet there", "remove", remove, func(t *testing.T, rig *runnerRig, rn state.Runner) {
			if _, err := rig.st.AddProject(t.Context(), "app", t.TempDir(), ""); err != nil {
				t.Fatal(err)
			}
			task, err := rig.st.AddTask(t.Context(), "app", "Fix login", "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := rig.st.Transition(t.Context(), task.ID, state.StatusActive); err != nil {
				t.Fatal(err)
			}
			if _, err := rig.st.AddAttempt(t.Context(), state.AttemptSpec{TaskID: task.ID, Harness: "claude", Account: "side", Argv: []string{"claude"}, RunnerID: rn.ID}, "/w"); err != nil {
				t.Fatal(err)
			}
		}, 409, "uses claude (side); stop it first"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rig := newRunnerRig(t)
			rn, _ := rig.connected(t, "attic")
			c.before(t, rig, rn)
			if rec := rig.host(c.route, c.body); rec.Code != c.status || !strings.Contains(rec.Body.String(), c.want) {
				t.Fatalf("%s = %d, want %d %q: %s", c.route, rec.Code, c.status, c.want, rec.Body)
			}
			if open, err := rig.st.OpenOrders(t.Context(), rn.ID); err != nil || len(open) != 0 {
				t.Fatalf("orders = %+v, %v", open, err)
			}
		})
	}
}

func TestAnAnswerAboutTheAccountsOfAMachineIsData(t *testing.T) {
	rig := newRunnerRig(t)
	rn, _ := rig.connected(t, "attic")
	if _, err := rig.st.SetAccountDefault(t.Context(), "", "claude", "work"); err != nil {
		t.Fatal(err)
	}
	reply := func(a runner.Answer) func(state.Order) {
		return func(o state.Order) {
			raw, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := rig.st.AnswerOrder(t.Context(), rn.ID, o.ID, o.CreatedAt, string(raw)); err != nil {
				t.Fatal(err)
			}
		}
	}
	out, err := json.Marshal(machineAnswer{
		Accounts: []APILogin{
			{Harness: "claude", Name: "default", State: "ok"},
			{Harness: "claude", Name: "work", State: "ok", Folder: "/srv/\x1b[31mred\u202e", Uses: []APILoginUse{{Fleet: "a\x07b", FleetID: "f0000000000aa"}, {Fleet: "forged", FleetID: rig.fleet, Project: "forged"}, {Fleet: "no id"}}},
			{Harness: "claude", Name: "odd", State: "\x1b]0;title\x07", Why: strings.Repeat("w", 2*machineText)},
			{Harness: "claude", Name: "../up", State: "ok"},
			{Harness: "gemini", Name: "work", State: "ok"},
		},
		Receipt: "claude (work)\r\nis added\x1b[2J",
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := rig.ordered(t, rn, "add", `{"machine":"attic","harness":"claude","account":"work"}`, func(o state.Order) {
		if o.Kind != "accounts.add" || o.Body != `{"harness":"claude","account":"work","sign_out":false}` {
			t.Errorf("order = %s %s", o.Kind, o.Body)
		}
		reply(runner.Answer{Output: string(out)})(o)
	})
	var env struct {
		Receipt string
		Data    APIMachineLogins
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("add = %d, %v: %s", rec.Code, err, rec.Body)
	}
	var rows []string
	for _, l := range env.Data.Accounts {
		rows = append(rows, fmt.Sprintf("%s/%s %s %q %d", l.Harness, l.Name, l.State, l.Folder, len([]rune(l.Why))))
	}
	want := fmt.Sprintf(`claude/default not checked "" 0|claude/work ok "/srv/ [31mred" 0|claude/odd unknown "" %d`, machineText+1)
	if got := strings.Join(rows, "|"); got != want || env.Data.Machine != "attic" || env.Receipt != "claude (work) is added [2J" {
		t.Fatalf("accounts = %s\nwant %s\nreceipt %q", got, want, env.Receipt)
	}
	if uses := env.Data.Accounts[1].Uses; len(uses) != 2 || uses[0].Fleet != "test" || uses[0].Project != "" || uses[1].Fleet != "a b" {
		t.Fatalf("uses = %+v", uses)
	}
	for _, c := range []struct {
		name   string
		then   func(state.Order)
		status int
		want   string
	}{
		{"a refusal", reply(runner.Answer{Error: "claude (work) is listed\x1b[31m already"}), 409, "attic: claude (work) is listed [31m already"},
		{"an interrupted change", reply(runner.Answer{Error: "the runner stopped", Unknown: true}), 504, "may or may not have been made"},
		{"an answer that is no list", reply(runner.Answer{Output: "pong"}), 504, "cannot be read"},
		{"a machine that goes away", func(state.Order) { rig.later.Store(int64(2 * state.RunnerSilentAfter)) }, 504, "attic went away before it answered, so the change may or may not have been made"},
		{"a pairing that is removed", func(state.Order) {
			if _, _, _, err := rig.st.RemoveRunner(t.Context(), rn.ID); err != nil {
				t.Error(err)
			}
		}, 504, "attic is no longer paired"},
	} {
		rec := rig.ordered(t, rn, "add", `{"machine":"attic","harness":"claude","account":"work"}`, c.then)
		if code := errCode(t, rec, c.status); !strings.Contains(rec.Body.String(), c.want) || (code == "no_answer") != (c.status == http.StatusGatewayTimeout) {
			t.Fatalf("%s = %s, want %q", c.name, rec.Body, c.want)
		}
		if rig.later.Swap(0) != 0 {
			open, err := rig.st.OpenOrders(t.Context(), rn.ID)
			if err != nil || len(open) != 1 {
				t.Fatalf("%s left %+v, %v", c.name, open, err)
			}
			reply(runner.Answer{Error: "too old"})(open[0])
		}
	}
}

func TestAMachineThatNeverAnswersIsNotWaitedForWithoutEnd(t *testing.T) {
	old := machineWait
	machineWait = 50 * time.Millisecond
	t.Cleanup(func() { machineWait = old })
	rig := newRunnerRig(t)
	rig.connected(t, "attic")
	rec := rig.host("remove", `{"machine":"attic","harness":"claude","account":"side"}`)
	if code := errCode(t, rec, http.StatusGatewayTimeout); code != "no_answer" || !strings.Contains(rec.Body.String(), "may or may not have been made") {
		t.Fatalf("remove = %s", rec.Body)
	}
	rec = rig.host("check", `{"machine":"attic"}`)
	if code := errCode(t, rec, http.StatusGatewayTimeout); code != "no_answer" || strings.Contains(rec.Body.String(), "may or may not") {
		t.Fatalf("check = %s", rec.Body)
	}
}
