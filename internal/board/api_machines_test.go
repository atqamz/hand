package board

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func TestTheStatusAndTheAttemptsNameTheirMachinesOnlyWithAPairedRunner(t *testing.T) {
	rig := newRunnerRig(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := rig.st.AddProject(ctx, "hand", t.TempDir(), "")
	must(err)
	start := func(title string, runner int64) {
		t.Helper()
		task, err := rig.st.AddTask(ctx, "hand", title, "")
		must(err)
		_, err = rig.st.Transition(ctx, task.ID, state.StatusActive)
		must(err)
		spec := state.AttemptSpec{TaskID: task.ID, Harness: "claude", Argv: []string{"/bin/claude"}, RunnerID: runner}
		if runner != 0 {
			spec.StartBody = func(state.Attempt) (string, error) { return `{}`, nil }
			spec.Started = &state.Order{}
		}
		a, err := rig.st.AddAttempt(ctx, spec, "/w")
		must(err)
		_, err = rig.st.AttemptRunning(ctx, a.ID, state.Terminal{PID: 1})
		must(err)
	}
	secret := strings.Repeat("d", 64)
	d, err := rig.st.AddDevice(ctx, "Pixel", "iroh:"+rig.peer, rig.b.secretHash(secret), "0123456789abcdef")
	must(err)
	phone := &http.Cookie{Name: companionCookieName(rig.fleet, false), Value: itoa(d.ID) + "." + secret}
	read := func(path string) (string, []map[string]any) {
		t.Helper()
		rec := rig.do(runnerCall{method: "GET", path: "/api/v1/" + path, peer: rig.peer, cookie: phone})
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", path, rec.Code, rec.Body)
		}
		var env struct {
			Data struct {
				Machines []map[string]any `json:"machines"`
			}
		}
		must(json.Unmarshal(rec.Body.Bytes(), &env))
		return rec.Body.String(), env.Data.Machines
	}
	attemptPaths := []string{"tasks", "tasks/search?q=Fix", "task/t1", "attempt/a1"}

	start("Fix login", 0)
	for _, path := range append([]string{"status"}, attemptPaths...) {
		if body, _ := read(path); strings.Contains(body, `"machine`) {
			t.Errorf("GET %s with one machine names a machine: %s", path, body)
		}
	}

	rig.paired(t, "attic")
	runners, err := rig.st.Runners(ctx)
	must(err)
	attic := runners[0].ID
	_, err = rig.st.SetRunnerState(ctx, attic, state.RunnerConnected, runnerBuild)
	must(err)
	start("Fix logout", attic)
	name, err := os.Hostname()
	must(err)

	here := map[string]any{"name": name, "state": "connected", "working": 1.0, "open_orders": 0.0}
	there := map[string]any{"name": "attic", "state": "connected", "working": 1.0, "open_orders": 1.0}
	check := func(what string) {
		t.Helper()
		_, got := read("status")
		if want := []map[string]any{here, there}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: machines = %v, want %v", what, got, want)
		}
	}
	check("connected")

	for _, path := range attemptPaths {
		if body, _ := read(path); !strings.Contains(body, `"machine":"`+name+`"`) {
			t.Errorf("GET %s does not name the host: %s", path, body)
		}
	}
	for _, path := range []string{"tasks", "tasks/search?q=Fix", "task/t2", "attempt/a2"} {
		if body, _ := read(path); !strings.Contains(body, `"machine":"attic"`) {
			t.Errorf("GET %s does not name the runner: %s", path, body)
		}
	}
	if body, _ := read("attempt/a2"); !strings.Contains(body, `"note":"This worker runs on a paired machine. Its conversation is not shown yet."`) {
		t.Errorf("an attempt on a runner does not say that its conversation is not shown: %s", body)
	}

	rig.later.Store(int64(state.RunnerSilentAfter))
	rn, err := rig.st.Runner(ctx, attic)
	must(err)
	there["state"], there["last_seen"] = "unreachable", rn.LastSeen
	check("silent")

	must(rig.st.RefusedRunner(ctx, attic, "0.15.0+000000000000"))
	there["needs_update"] = true
	check("silent on another build")
}
