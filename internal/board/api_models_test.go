package board_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

func TestAPIModelsServesTheBoardsOwnMenu(t *testing.T) {
	r := newModelRig(t)
	r.all(t)
	r.cache(t, "agy", func(m map[string]any) { m["at"] = frozen.Add(-72 * time.Hour).Format(time.RFC3339Nano) })
	r.cache(t, "codex", func(m map[string]any) {
		m["failed"] = map[string]any{"at": frozen.Format(time.RFC3339Nano), "reason": "codex exited 1"}
	})
	r.fx.options.Now = func() time.Time { return frozen }
	ctx := context.Background()
	sup, err := r.fx.st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "opus", Effort: "high", Argv: []string{"/bin/claude", "x"}, Session: claudeSession})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.fx.st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t1", PaneID: "2", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	_, models := apiInto[board.APIModels](t, r.fx.handler(), "/api/v1/models")
	var names []string
	for _, h := range models.Harnesses {
		names = append(names, h.Name)
	}
	if want := []string{"claude", "codex", "opencode", "agy", "omp", "commandcode"}; !slices.Equal(names, want) {
		t.Fatalf("harnesses = %q, want %q", names, want)
	}
	if models.Current != "claude" || models.Model != "opus" || models.Effort != "high" || !models.Switchable || models.Resumable {
		t.Fatalf("models = %+v", models)
	}
	claude := models.Harnesses[0]
	if claude.Model != "opus" || claude.Effort != "high" || !slices.Equal(claude.Efforts, strings.Fields(claudeEfforts)) || len(claude.Accounts) != 0 {
		t.Fatalf("claude = %+v", claude)
	}
	wantGroups := []struct {
		label  string
		models []board.APIModel
	}{
		{"built-in", []board.APIModel{
			{Name: "opus", Text: "Opus 5.5 · opus", Efforts: strings.Fields(claudeEfforts), Selected: true},
			{Name: "haiku", Text: "Haiku 5.5 · haiku"},
		}},
		{"custom, efforts unverified", []board.APIModel{
			{Name: "my-gw/claude-x", Text: "Gateway X · my-gw/claude-x", Efforts: []string{"low", "high"}},
			{Name: "acme-opus", Text: "Acme Opus · acme-opus", Efforts: strings.Fields(claudeEfforts), Unverified: true},
		}},
	}
	if len(claude.Groups) != len(wantGroups) {
		t.Fatalf("claude groups = %+v", claude.Groups)
	}
	for i, g := range wantGroups {
		if claude.Groups[i].Label != g.label || !reflect.DeepEqual(claude.Groups[i].Models, g.models) {
			t.Fatalf("claude group %d = %+v, want %q %+v", i, claude.Groups[i], g.label, g.models)
		}
	}
	codex := models.Harnesses[1]
	if codex.Note != "refresh failed: codex exited 1" {
		t.Fatalf("codex note = %q", codex.Note)
	}
	if len(codex.Groups) != 1 || len(codex.Groups[0].Models) != 3 || codex.Groups[0].Models[2].Efforts != nil {
		t.Fatalf("codex groups = %+v", codex.Groups)
	}
	agy := models.Harnesses[3]
	if agy.Note != "listed 3 d ago" {
		t.Fatalf("agy note = %q", agy.Note)
	}
	omp := models.Harnesses[4]
	if omp.Missing != "omp not found on the board's PATH; restart the board after installing it" || len(omp.Groups) != 0 || omp.Efforts != nil {
		t.Fatalf("omp = %+v", omp)
	}
	if n := strings.Count(string(apiRaw(t, r.fx.handler(), "/api/v1/models")), `"copilot"`); n != 0 {
		t.Fatalf("the menu offers copilot: %d", n)
	}
}

func TestAPIModelsCarriesTheNoteThePendingSwitchAndTheDrop(t *testing.T) {
	r := newModelRig(t)
	r.all(t)
	ctx := context.Background()
	sup, err := r.fx.st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "opencode", Model: "local/m2", Effort: "deep", Argv: []string{"/bin/opencode", "x"}, Session: "ses_hand0123456789abcdef01234567"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.fx.st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t1", PaneID: "2", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
	if err := r.fx.st.SetSupervisorModel(ctx, sup.ID, "local/m9", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.fx.st.SetSupervisorSwitch(ctx, sup.ID, "local/m3", "fast"); err != nil {
		t.Fatal(err)
	}
	read := func() board.APIModels {
		t.Helper()
		_, models := apiInto[board.APIModels](t, r.fx.handler(), "/api/v1/models")
		return models
	}
	old := state.SupervisorRef(sup.ID)
	if models := read(); models.ModelNote != "Asked for local/m2 deep, running local/m9 default." || models.Switching != "local/m3 fast" || models.Drop != "" || models.DropRef != "" || !models.Switchable {
		t.Fatalf("live: note %q, switching %q, drop %q, drop ref %q, switchable %v", models.ModelNote, models.Switching, models.Drop, models.DropRef, models.Switchable)
	}
	if _, err := r.fx.st.EndSupervisor(ctx, sup.ID, state.AttemptStopped, "stopped from the Board"); err != nil {
		t.Fatal(err)
	}
	if models := read(); models.Drop != "local/m3 fast" || models.DropRef != old || models.ModelNote != "" || models.Switchable {
		t.Fatalf("ended: note %q, switching %q, drop %q, drop ref %q, switchable %v", models.ModelNote, models.Switching, models.Drop, models.DropRef, models.Switchable)
	}
	failed, err := r.fx.st.AddSupervisor(ctx, state.SupervisorSpec{Harness: "claude", Model: "opus", Effort: "high", Argv: []string{"/bin/claude", "x"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.fx.st.EndSupervisor(ctx, failed.ID, state.AttemptFailed, "no pty"); err != nil {
		t.Fatal(err)
	}
	if models := read(); models.Drop != "local/m3 fast" || models.DropRef != old {
		t.Fatalf("failed replacement: drop %q, drop ref %q", models.Drop, models.DropRef)
	}
}

func TestAPIStartWithAHarnessModelAndEffort(t *testing.T) {
	r := newModelRig(t)
	r.all(t)
	var calls [][]string
	r.fx.options.Control = func(_ context.Context, call ...string) (string, error) {
		calls = append(calls, append([]string(nil), call...))
		return "", nil
	}
	h := r.fx.handler()
	env, st := apiBody[board.APIStatus](t, apiPost(t, h, "/api/v1/supervisor/start", map[string]string{"harness": "claude", "model": "opus", "effort": "high"}, token, true))
	if want := []string{"supervisor", "start", "--harness", "claude", "--model", "opus", "--effort", "high"}; !slices.Equal(calls[len(calls)-1], want) {
		t.Fatalf("start called %q, want %q", calls[len(calls)-1], want)
	}
	if env.Receipt != "Starting the supervisor…" || env.Warn != "" {
		t.Fatalf("receipt %q, warn %q", env.Receipt, env.Warn)
	}
	for _, c := range []struct {
		body map[string]string
		argv []string
	}{
		{map[string]string{"harness": "claude", "model": "opus"}, []string{"supervisor", "start", "--harness", "claude", "--model", "opus"}},
		{map[string]string{"harness": "codex", "model": "gpt-6-luna"}, []string{"supervisor", "start", "--harness", "codex", "--model", "gpt-6-luna"}},
		{map[string]string{"harness": "opencode"}, []string{"supervisor", "start", "--harness", "opencode"}},
		{map[string]string{"harness": "claude", "model": "opus", "account": "work"}, []string{"supervisor", "start", "--harness", "claude", "--model", "opus", "--account", "work"}},
	} {
		env, _ := apiBody[board.APIStatus](t, apiPost(t, h, "/api/v1/supervisor/start", c.body, token, true))
		if !slices.Equal(calls[len(calls)-1], c.argv) || env.Warn != "" {
			t.Fatalf("%v: start called %q, want %q; warn %q", c.body, calls[len(calls)-1], c.argv, env.Warn)
		}
	}
	_, again := apiInto[board.APIStatus](t, h, "/api/v1/status")
	a, _ := json.Marshal(st)
	b, _ := json.Marshal(again)
	if !bytes.Equal(a, b) {
		t.Fatalf("start and the GET disagree:\n%s\n%s", a, b)
	}

	refuse := func(body any, want string) {
		t.Helper()
		before := len(calls)
		err := testAPIError(t, apiPost(t, h, "/api/v1/supervisor/start", body, token, true), http.StatusBadRequest, "bad_request")
		if err.Message != want {
			t.Fatalf("message = %q, want %q", err.Message, want)
		}
		if len(calls) != before {
			t.Fatalf("a refused start ran %q", calls[before:])
		}
	}
	refuse(map[string]string{"model": "opus"}, "give a harness to start with a model or an effort")
	refuse(map[string]string{"harness": "gemini"}, `harness "gemini" must be one of claude, codex, opencode, agy, copilot, omp, commandcode`)
	refuse(map[string]string{"harness": "copilot", "model": "gpt-6-luna"}, "copilot starts workers only; run the supervisor on claude, codex, opencode, agy, omp or commandcode")
	refuse(map[string]string{"harness": "claude", "model": "nope", "effort": "high"}, "claude model nope is not an alias (opus, sonnet, haiku, fable), a claude-* name or in Claude Code's model list")
	refuse(map[string]string{"harness": "claude", "model": "opus", "effort": "ultra"}, "claude model opus: effort ultra is not one of low, medium, high, xhigh, max")
	refuse(map[string]string{"harness": "claude", "model": "opus", "effort": "Very High"}, `claude effort "Very High" must be 1 to 32 lowercase letters, digits, _ or -, starting with a letter`)
	refuse(map[string]string{"harness": "codex", "effort": "high"}, `codex model "" must be 1 to 200 characters of letters, digits and . _ : / @ [ ] # + -, starting with a letter or digit`)
	refuse(map[string]string{"harness": "claude"}, `claude model "" must be 1 to 200 characters of letters, digits and . _ : / @ [ ] # + -, starting with a letter or digit`)
	refuse(map[string]string{"harness": "claude", "model": "a b"}, `claude model "a b" must be 1 to 200 characters of letters, digits and . _ : / @ [ ] # + -, starting with a letter or digit`)
	testAPIError(t, apiPostRaw(t, h, "/api/v1/supervisor/start", `{"harness":"claude"} {}`, token, true), http.StatusBadRequest, "bad_request")
	testAPIError(t, apiPostRaw(t, h, "/api/v1/supervisor/start", `{"harness":1}`, token, true), http.StatusBadRequest, "bad_request")
	testAPIError(t, apiPostRaw(t, h, "/api/v1/supervisor/start", `{"harness":"claude","model":"opus","made_up":true}`, token, true), http.StatusBadRequest, "bad_request")

	if err := os.Remove(filepath.Join(r.home, "models", "codex.json")); err != nil {
		t.Fatal(err)
	}
	env, _ = apiBody[board.APIStatus](t, apiPost(t, h, "/api/v1/supervisor/start", map[string]string{"harness": "codex", "model": "gpt-6-luna", "effort": "low"}, token, true))
	if want := "codex model gpt-6-luna could not be checked: no model list yet; run `hand models --refresh codex`; starting anyway"; env.Warn != want {
		t.Fatalf("warn = %q, want %q", env.Warn, want)
	}
	if want := []string{"supervisor", "start", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low"}; !slices.Equal(calls[len(calls)-1], want) {
		t.Fatalf("start called %q, want %q", calls[len(calls)-1], want)
	}

	if err := os.Remove(filepath.Join(r.home, "models", "claude.json")); err != nil {
		t.Fatal(err)
	}
	env, _ = apiBody[board.APIStatus](t, apiPost(t, h, "/api/v1/supervisor/start", map[string]string{"harness": "claude", "model": "gpt-6-luna"}, token, true))
	if want := "claude model gpt-6-luna is not an alias (opus, sonnet, haiku, fable), a claude-* name or in Claude Code's model list; starting anyway"; env.Warn != want {
		t.Fatalf("warn = %q, want %q", env.Warn, want)
	}
	if want := []string{"supervisor", "start", "--harness", "claude", "--model", "gpt-6-luna"}; !slices.Equal(calls[len(calls)-1], want) {
		t.Fatalf("start called %q, want %q", calls[len(calls)-1], want)
	}
}

func TestAPIModelsOffersAccountNamesNeverFolders(t *testing.T) {
	r := newModelRig(t)
	r.all(t)
	work, personal := t.TempDir(), t.TempDir()
	file, err := json.Marshal(map[string]map[string]string{"claude": {"work": work, "personal": personal}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.home, "accounts.json"), file, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := r.fx.st.SetAccountDefault(ctx, "", "claude", "personal"); err != nil {
		t.Fatal(err)
	}
	h := r.fx.handler()
	raw := apiRaw(t, h, "/api/v1/models")
	if strings.Contains(raw, work) || strings.Contains(raw, personal) {
		t.Fatalf("the models answer carries an account folder: %s", raw)
	}
	_, models := apiInto[board.APIModels](t, h, "/api/v1/models")
	var offers []string
	for _, h := range models.Harnesses {
		if h.Name == "claude" {
			offers = h.Accounts
		} else if len(h.Accounts) != 0 {
			t.Fatalf("%s offers accounts: %q", h.Name, h.Accounts)
		}
	}
	if want := []string{"personal", "default", "work"}; !slices.Equal(offers, want) {
		t.Fatalf("claude accounts = %q, want %q", offers, want)
	}
}

func TestAPIStartWithoutABodyCopiesTheLastSupervisor(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	var calls [][]string
	fx.options.Control = func(_ context.Context, call ...string) (string, error) {
		calls = append(calls, append([]string(nil), call...))
		return "", nil
	}
	h := fx.handler()
	env, _ := apiBody[board.APIStatus](t, apiPost(t, h, "/api/v1/supervisor/start", nil, token, true))
	if want := []string{"supervisor", "start"}; !slices.Equal(calls[len(calls)-1], want) || env.Receipt != "Starting the supervisor…" {
		t.Fatalf("start called %q, receipt %q", calls[len(calls)-1], env.Receipt)
	}
	apiBody[board.APIStatus](t, apiPost(t, h, "/api/v1/supervisor/start", map[string]string{"account": "work"}, token, true))
	if want := []string{"supervisor", "start", "--account", "work"}; !slices.Equal(calls[len(calls)-1], want) {
		t.Fatalf("start with only an account called %q, want %q", calls[len(calls)-1], want)
	}
	fresh := newFixture(t)
	err := testAPIError(t, apiPost(t, fresh.handler(), "/api/v1/supervisor/start", nil, token, true), http.StatusConflict, "conflict")
	if err.Message != "there is no earlier supervisor to copy; give a harness, model and effort" {
		t.Fatalf("conflict = %q", err.Message)
	}
}

func TestAPISwitchModelOrHarness(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	var calls [][]string
	fx.options.Control = func(_ context.Context, call ...string) (string, error) {
		calls = append(calls, append([]string(nil), call...))
		return fx.warn, fx.fail
	}
	h := fx.handler()
	post := func(body any, want []string, receipt string) board.APIEnvelope {
		t.Helper()
		rec := apiPost(t, h, "/api/v1/supervisor/switch", body, token, true)
		env, _ := apiBody[board.APIStatus](t, rec)
		if len(calls) == 0 || !slices.Equal(calls[len(calls)-1], want) {
			t.Fatalf("switch called %q, want %q", calls[len(calls)-1], want)
		}
		if env.Receipt != receipt {
			t.Fatalf("receipt = %q, want %q", env.Receipt, receipt)
		}
		if header := apiUnescape(t, rec, "X-Hand-Receipt"); header != receipt {
			t.Fatalf("X-Hand-Receipt = %q, receipt = %q", header, receipt)
		}
		return env
	}
	env := post(map[string]any{"ref": "s1", "cancel": true}, []string{"supervisor", "switch", "--expect", "s1", "--cancel"}, "Switch canceled")
	if _, st := apiInto[board.APIStatus](t, h, "/api/v1/status"); env.Cursor == "" || st.Supervisor == nil {
		t.Fatalf("a switch answered no status: %+v", env)
	}
	post(map[string]string{"ref": "s1", "model": "opus", "effort": "high"}, []string{"supervisor", "switch", "--expect", "s1", "--model", "opus", "--effort", "high"}, "Switch applied")
	post(map[string]string{"ref": "s1", "harness": "codex"}, []string{"supervisor", "switch", "--expect", "s1", "--harness", "codex"}, "Switching to codex…")

	ctx := context.Background()
	if _, err := fx.st.SetSupervisorSwitch(ctx, 1, "opus", "high"); err != nil {
		t.Fatal(err)
	}
	post(map[string]string{"ref": "s1", "model": "opus"}, []string{"supervisor", "switch", "--expect", "s1", "--model", "opus"}, "Switch set for after this turn")
	if _, err := fx.st.CancelSupervisorSwitch(ctx, 1); err != nil {
		t.Fatal(err)
	}
	fx.warn = state.NoteLost + ": is m available?"
	post(map[string]string{"ref": "s1", "effort": "high"}, []string{"supervisor", "switch", "--expect", "s1", "--effort", "high"}, "Switch applied, not answered")

	fx.fail = fmt.Errorf("%w: s1 is working; switch harness when its turn ends, or interrupt it first", state.ErrConflict)
	before := len(calls)
	err := testAPIError(t, apiPost(t, h, "/api/v1/supervisor/switch", map[string]string{"ref": "s1", "harness": "codex"}, token, true), http.StatusConflict, "conflict")
	if err.Message != "conflict: s1 is working; switch harness when its turn ends, or interrupt it first" || err.Warn != fx.warn {
		t.Fatalf("conflict = %+v", err)
	}
	if len(calls) != before+1 {
		t.Fatalf("a refused switch ran %q", calls[before:])
	}
	fx.fail = nil

	for _, c := range []struct {
		body any
		want string
	}{
		{map[string]any{}, "give the supervisor the status showed, as ref"},
		{map[string]string{"ref": "nope"}, "give the supervisor the status showed, as ref"},
		{map[string]string{"ref": "s1"}, "give a model or effort"},
		{map[string]string{"ref": "s1", "harness": "gemini"}, `harness "gemini" must be one of claude, codex, opencode, agy, copilot, omp, commandcode`},
		{map[string]string{"ref": "s1", "harness": "copilot", "model": "gpt-6-luna"}, "copilot starts workers only; run the supervisor on claude, codex, opencode, agy, omp or commandcode"},
	} {
		before := len(calls)
		got := testAPIError(t, apiPost(t, h, "/api/v1/supervisor/switch", c.body, token, true), http.StatusBadRequest, "bad_request")
		if got.Message != c.want {
			t.Fatalf("message = %q, want %q", got.Message, c.want)
		}
		if len(calls) != before {
			t.Fatalf("a refused switch ran %q", calls[before:])
		}
	}
	testAPIError(t, apiPostRaw(t, h, "/api/v1/supervisor/switch", `{"ref":"s1","model":"opus"} trailing`, token, true), http.StatusBadRequest, "bad_request")
	testAPIError(t, apiPost(t, h, "/api/v1/supervisor/switch", map[string]string{"ref": "s1", "model": "opus"}, "", true), http.StatusForbidden, "csrf_required")

	ctx2, cancel := context.WithCancel(context.Background())
	defer cancel()
	fx.options.Control = func(context.Context, ...string) (string, error) {
		cancel()
		return "", nil
	}
	req := httptest.NewRequest("POST", "/api/v1/supervisor/switch", strings.NewReader(`{"ref":"s1","model":"opus"}`))
	req = req.WithContext(ctx2)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Hand-CSRF", token)
	req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	rec := httptest.NewRecorder()
	fx.handler().ServeHTTP(rec, req)
	env2, accepted := apiBody[struct {
		Accepted bool `json:"accepted"`
	}](t, rec)
	if !accepted.Accepted || !strings.HasPrefix(env2.Warn, "the action went through, but the status could not be read: ") || env2.Receipt != "Switch applied" {
		t.Fatalf("accepted = %+v, warn %q, receipt %q", accepted, env2.Warn, env2.Receipt)
	}
}

func TestAPIRefreshModels(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	env, models := apiBody[board.APIModels](t, apiPost(t, h, "/api/v1/models/refresh", map[string]string{"harness": "copilot"}, token, true))
	if env.Receipt != "Refreshing models…" || env.Warn != "" || len(models.Harnesses) != 6 {
		t.Fatalf("refresh = %+v, models = %+v", env, models)
	}
	deadline := time.Now().Add(10 * time.Second)
	var cooled board.APIError
	for {
		rec := apiPost(t, h, "/api/v1/models/refresh", map[string]string{"harness": "copilot"}, token, true)
		cooled = testAPIError(t, rec, http.StatusTooManyRequests, "rate_limited")
		if !strings.Contains(cooled.Message, "already refreshing") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a refused refresh never reached the cooldown")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if cooled.Message != "copilot models were refreshed 0 s ago; try again in a moment" {
		t.Fatalf("cooldown = %q", cooled.Message)
	}
	bad := testAPIError(t, apiPost(t, h, "/api/v1/models/refresh", map[string]string{"harness": "opencode"}, token, true), http.StatusBadRequest, "bad_request")
	if bad.Message != "refresh the models of claude, codex, agy, copilot, omp or commandcode" {
		t.Fatalf("unknown harness = %q", bad.Message)
	}
	testAPIError(t, apiPostRaw(t, h, "/api/v1/models/refresh", `{"harness":"copilot"} x`, token, true), http.StatusBadRequest, "bad_request")
	testAPIError(t, apiPost(t, h, "/api/v1/models/refresh", nil, "", true), http.StatusForbidden, "csrf_required")
	testAPIError(t, request(h, "GET", "/api/v1/models/refresh", nil, true), http.StatusNotFound, "not_found")
}

func TestAPairedPhoneCannotRefreshModels(t *testing.T) {
	r := newPeerRig(t, "alpha")
	f := r.fleets[0]
	c := r.as(peerA)
	companion := r.mustPair(c, f)
	csrf := r.csrfOf(c, f, companion)
	rep := r.post(c, f, "models/refresh", `{"harness":"claude"}`, csrf, companion)
	if rep.Code != http.StatusForbidden || !strings.Contains(rep.Body, `"code":"forbidden"`) || !strings.Contains(rep.Body, "a paired Companion cannot refresh model lists; use the Hand window on the host") {
		t.Fatalf("a phone's refresh = %d:\n%s", rep.Code, rep.Body)
	}
}
