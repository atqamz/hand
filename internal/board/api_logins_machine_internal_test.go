package board

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
			if _, held := rig.b.ordered.Load(open[0].ID); held {
				then(open[0])
				return <-got
			}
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
	for harnessName, account := range map[string]string{"claude": "work", "codex": "gone"} {
		if _, err := rig.st.SetAccountDefault(t.Context(), "", harnessName, account); err != nil {
			t.Fatal(err)
		}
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
			{Harness: "claude", Name: "default", State: "ok", Folder: "/srv/daily"},
			{Harness: "claude", Name: "work", State: "ok", Folder: "/srv/\x1b[31mred\u202e", Uses: []APILoginUse{{Fleet: "a\x07b", FleetID: "f0000000000aa"}, {Fleet: "forged", FleetID: rig.fleet, Project: "forged"}, {Fleet: "no id"}}},
			{Harness: "claude", Name: "work", State: "unknown"},
			{Harness: "codex", Name: "many", State: "ok", Uses: slices.Repeat([]APILoginUse{{FleetID: "f0000000000aa"}}, 2*machineUses)},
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
		rows = append(rows, fmt.Sprintf("%s/%s %s %q %d %d %t", l.Harness, l.Name, l.State, l.Folder, len([]rune(l.Why)), len(l.Uses), l.Unlisted))
	}
	want := fmt.Sprintf(`claude/default not checked "" 0 0 false|claude/odd unknown "" %d 0 false|claude/work ok "/srv/ [31mred" 0 2 false|codex/gone not checked "" 0 1 true|codex/many ok "" 0 %d false`, machineText+1, machineUses)
	if got := strings.Join(rows, "|"); got != want || env.Data.Machine != "attic" || env.Receipt != "claude (work) is added [2J" {
		t.Fatalf("accounts = %s\nwant %s\nreceipt %q", got, want, env.Receipt)
	}
	if uses := env.Data.Accounts[2].Uses; uses[0].Fleet != "test" || uses[0].Project != "" || uses[1].Fleet != "a b" {
		t.Fatalf("uses = %+v", uses)
	}
	rec = rig.ordered(t, rn, "check", `{"machine":"attic"}`, reply(runner.Answer{Output: `{"problem":"accounts.json cannot be read"}`}))
	if got := rec.Body.String(); strings.Contains(got, "unlisted") || !strings.Contains(got, `"name":"gone"`) {
		t.Fatalf("a list that cannot be read = %s", got)
	}
	var stop context.CancelFunc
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
		{"a Board that stops", func(state.Order) { stop() }, 504, "attic did not answer, so the change may or may not have been made"},
		{"a pairing that is removed", func(state.Order) {
			if _, _, _, err := rig.st.RemoveRunner(t.Context(), rn.ID); err != nil {
				t.Error(err)
			}
		}, 504, "attic is no longer paired"},
	} {
		rig.b.o.Lifetime, stop = context.WithCancel(t.Context())
		rec := rig.ordered(t, rn, "add", `{"machine":"attic","harness":"claude","account":"work"}`, c.then)
		stop()
		if code := errCode(t, rec, c.status); !strings.Contains(rec.Body.String(), c.want) || (code == "no_answer") != (c.status == http.StatusGatewayTimeout) {
			t.Fatalf("%s = %s, want %q", c.name, rec.Body, c.want)
		}
		rig.later.Store(0)
		open, err := rig.st.OpenOrders(t.Context(), rn.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range open {
			reply(runner.Answer{Error: "too old"})(o)
		}
	}
}

func TestAnAccountOrderSaysHowLongTheHostHeldIt(t *testing.T) {
	rig := newRunnerRig(t)
	var clock atomic.Pointer[runner.Moment]
	rig.b.clock = func() runner.Moment { return *clock.Load() }
	clock.Store(&runner.Moment{})
	rn, cookie := rig.connected(t, "attic")
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), peerKey{}, &peerConn{id: rig.peer}))
	req := httptest.NewRequest("GET", "/api/v1/runner/orders", nil).WithContext(ctx)
	req.AddCookie(cookie)
	req.Header.Set(runnerVersionHead, runnerBuild)
	w := &syncWriter{head: http.Header{}}
	var open sync.WaitGroup
	defer open.Wait()
	defer cancel()
	sent := func(o state.Order, want string) {
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		late := time.After(10 * time.Second)
		for !slices.ContainsFunc(strings.Split(w.text(), "\n"), func(line string) bool {
			return strings.Contains(line, `"created_at":"`+o.CreatedAt+`"`) && strings.Contains(line, want)
		}) {
			select {
			case <-tick.C:
			case <-late:
				t.Errorf("no order with %s in the stream:\n%s", want, w.text())
				return
			}
		}
	}
	answer := func(o state.Order) {
		if _, _, err := rig.st.AnswerOrder(t.Context(), rn.ID, o.ID, o.CreatedAt, `{"error":"no"}`); err != nil {
			t.Error(err)
		}
	}
	const body = `{"machine":"attic","harness":"claude","account":"side"}`
	rig.ordered(t, rn, "remove", body, func(o state.Order) {
		defer answer(o)
		rig.later.Store(int64(-time.Hour))
		for name, now := range map[string]runner.Moment{
			"a steady clock that stood still": {Wall: time.Minute},
			"a wall clock that was set back":  {Steady: time.Minute, Wall: -time.Hour},
		} {
			clock.Store(&now)
			if age := rig.b.orderAge(o); age != time.Minute {
				t.Errorf("%s makes the order %s old, want a minute", name, age)
			}
		}
		clock.Store(&runner.Moment{Steady: time.Minute, Wall: time.Minute})
		open.Go(func() { rig.b.ServeHTTP(w, req) })
		sent(o, `"age_ms":60000,"since_ms":0`)
	})
	clock.Store(&runner.Moment{Steady: 3 * time.Minute, Wall: time.Hour})
	rig.ordered(t, rn, "remove", body, func(o state.Order) {
		defer answer(o)
		sent(o, `"since_ms":120000`)
	})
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
