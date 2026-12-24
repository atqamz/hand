package cli_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

const (
	cleanScreen  = "● Done\n\n> "
	sessionLimit = "You've hit your session limit · resets 6:10am (Asia/Jakarta)"
	opusLimit    = "You've hit your Opus limit · resets 6:10am (Asia/Jakarta)"
)

func answerClaude(t *testing.T, fx *attemptFixture, session, model string) {
	t.Helper()
	appendClaude(t, fx, session, model, "", "Done")
}

func appendClaude(t *testing.T, fx *attemptFixture, session, model, flags, text string) {
	t.Helper()
	appendClaudeIn(t, fx, fx.h.vars["CLAUDE_CONFIG_DIR"], session, model, flags, text)
}

func appendClaudeIn(t *testing.T, fx *attemptFixture, folder, session, model, flags, text string) {
	t.Helper()
	path := filepath.Join(folder, "projects", "p", session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","timestamp":"` + fx.h.clock().UTC().Format(time.RFC3339Nano) + `",` + flags + `"message":{"model":"` + model + `","content":[{"type":"text","text":"` + text + `"}]}}` + "\n"
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(line); err != nil {
		t.Fatal(err)
	}
}

func publishStates(fx *attemptFixture, pane string, statuses ...string) {
	for _, status := range statuses {
		fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": pane, "status": status, "agent": "claude"})
	}
}

func count(t *testing.T, st *state.Store, kind string) int {
	t.Helper()
	found, err := st.EventsAfter(context.Background(), 0, []string{kind}, 100)
	if err != nil {
		t.Fatal(err)
	}
	return len(found)
}

func attemptAndSession(t *testing.T, st *state.Store, id int64) (state.Attempt, string) {
	t.Helper()
	a, err := st.Attempt(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return a, a.Argv[slices.Index(a.Argv, "--session-id")+1]
}

func resume(t *testing.T, fx *attemptFixture, st *state.Store, pane string) {
	t.Helper()
	want := count(t, st, "attempt.working") + 1
	var before string
	fx.rt.set(func(rt *fakeRuntime) { before, rt.status = rt.status, "working" })
	publishStates(fx, pane, "working")
	eventually(t, func() bool { return count(t, st, "attempt.working") == want })
	fx.rt.set(func(rt *fakeRuntime) { rt.status = before })
	fx.h.advance(time.Minute)
}

func limited(t *testing.T, st *state.Store) bool {
	t.Helper()
	_, ok, err := st.ActiveLimit(context.Background(), "claude", "")
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestWatchEndsALimitOnceATurnAnswersAfterIt(t *testing.T) {
	for _, prover := range []string{"the supervisor", "a worker started with --anyway"} {
		t.Run(prover, func(t *testing.T) {
			fx, _ := stallFleet(t, `,"stall":"off"`)
			fx.h.vars["CLAUDE_CONFIG_DIR"] = t.TempDir()
			fx.start()
			for _, title := range []string{"Second", "Third"} {
				fx.h.ok("task", "add", "app", title)
			}
			fx.h.ok("task", "start", "t2")
			fx.h.ok("task", "start", "t3")
			start := []string{"attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief}
			st := openStore(t, fx.h)
			stalled, _ := attemptAndSession(t, st, 1)
			fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "done", cleanScreen })
			stop := startWatch(t, fx, "--every", "30ms")
			defer stop()
			stallTick(t, fx)
			fx.h.advance(time.Minute)
			fx.rt.set(func(rt *fakeRuntime) { rt.screen = claudeLimit })
			publishStates(fx, stalled.PaneID, "working", "done")
			eventually(t, func() bool { return woken(fx, "attempt.limited") })
			if _, errOut, code := fx.h.run(append(start, "t2")...); code == 0 || !strings.Contains(errOut, "claude is at its usage limit") {
				t.Fatalf("start at the limit: exit %d, %q", code, errOut)
			}
			fx.rt.set(func(rt *fakeRuntime) { rt.screen = cleanScreen })
			var pane, session string
			if prover == "the supervisor" {
				sup, ok, err := st.LiveSupervisor(context.Background())
				if err != nil || !ok {
					t.Fatalf("supervisor: %v, %v", ok, err)
				}
				pane, session = sup.PaneID, sup.Session
			} else {
				fx.h.advance(time.Minute)
				fx.h.ok(append(start, "--anyway", "t2")...)
				var a state.Attempt
				a, session = attemptAndSession(t, st, 2)
				pane = a.PaneID
			}
			fx.h.advance(time.Minute)
			publishStates(fx, pane, "working")
			answerClaude(t, fx, session, "claude-sonnet-5-5")
			publishStates(fx, pane, "done")
			eventually(t, func() bool { return len(limitWakes(fx)) == 1 })
			if got := limitWakes(fx)[0]; !strings.HasSuffix(got, "waiting a1") && !strings.Contains(got, "waiting a1;") || limited(t, st) {
				t.Fatalf("limit wake = %q, still limited = %v", got, limited(t, st))
			}
			if got := fx.h.ok("orient"); strings.Contains(got, "limits[") {
				t.Fatalf("orient still lists a limit: %s", got)
			}
			fx.h.ok(append(start, "t3")...)
			fx.h.advance(24 * time.Hour)
			stallTick(t, fx)
			if len(limitWakes(fx)) != 1 || count(t, st, "limit.reset") != 1 {
				t.Fatalf("limit wakes = %q", limitWakes(fx))
			}
		})
	}
}

func TestWatchRecordsTheSameLimitLineAgainAfterATurnEndedIt(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.h.vars["CLAUDE_CONFIG_DIR"] = t.TempDir()
	fx.start()
	st := openStore(t, fx.h)
	a, session := attemptAndSession(t, st, 1)
	answered := strings.TrimSuffix(claudeLimit, "> ") + "● Carried on\n\n> "
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "done", cleanScreen })
	stop := startWatch(t, fx)
	defer stop()
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
	turn := func(screen string, answers bool) {
		t.Helper()
		fx.h.advance(time.Minute)
		fx.rt.set(func(rt *fakeRuntime) { rt.screen = screen })
		resume(t, fx, st, a.PaneID)
		if answers {
			answerClaude(t, fx, session, "claude-sonnet-5-5")
		}
		seen := len(turnEvents(t, fx)) + count(t, st, "attempt.limited")
		publishStates(fx, a.PaneID, "done")
		eventually(t, func() bool { return len(turnEvents(t, fx))+count(t, st, "attempt.limited") > seen })
	}
	turn(claudeLimit, false)
	if !limited(t, st) {
		t.Fatal("the limit was not stored")
	}
	turn(answered, true)
	if limited(t, st) || count(t, st, "attempt.limited") != 1 {
		t.Fatal("a turn that answered did not end the limit, or the old line stored it again")
	}
	turn(answered+"\n  ⎿  "+sessionLimit+"\n\n> ", false)
	if !limited(t, st) || count(t, st, "attempt.limited") != 2 {
		t.Fatal("a new limit was not stored")
	}
}

func TestWatchKeepsALimitEndedWhileAPaneStillShowsAnOldLine(t *testing.T) {
	fx, _ := stallFleet(t, `,"stall":"off"`)
	fx.h.vars["CLAUDE_CONFIG_DIR"] = t.TempDir()
	fx.start()
	st := openStore(t, fx.h)
	a, _ := attemptAndSession(t, st, 1)
	sup, ok, err := st.LiveSupervisor(context.Background())
	if err != nil || !ok {
		t.Fatalf("supervisor: %v, %v", ok, err)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "done", cleanScreen })
	stop := startWatch(t, fx)
	defer stop()
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
	if err := st.NoteAttemptLimited(context.Background(), 1, "You've hit your weekly limit", "anthropic", fx.h.clock().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return woken(fx, "attempt.limited") })
	fx.h.advance(time.Minute)
	publishStates(fx, sup.PaneID, "working")
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
	publishStates(fx, a.PaneID, "working")
	eventually(t, func() bool { return count(t, st, "attempt.working") == 1 })
	fx.h.advance(time.Minute)
	answerClaude(t, fx, sup.Session, "claude-sonnet-5-5")
	publishStates(fx, sup.PaneID, "done")
	eventually(t, func() bool { return count(t, st, "limit.lifted") == 1 })
	turns := len(turnEvents(t, fx))
	fx.rt.set(func(rt *fakeRuntime) {
		rt.status, rt.screen = "done", strings.TrimSuffix(claudeLimit, "> ")+"● Carried on\n\n> "
	})
	publishStates(fx, a.PaneID, "done")
	eventually(t, func() bool { return len(turnEvents(t, fx)) > turns })
	if limited(t, st) || count(t, st, "limit.lifted") != 1 {
		t.Fatal("an old line on a pane stored the limit again")
	}
}

func TestWatchEndsACodexLimitOnceATurnAnswersAfterIt(t *testing.T) {
	fx := newAttemptFixture(t)
	codexHome := filepath.Join(fx.h.vars["HOME"], ".codex")
	day := filepath.Join(codexHome, "sessions", "2026", "09", "26")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexHome, "models_cache.json"), []byte(`{"models":[{"slug":"gpt-6-luna","supported_reasoning_levels":[{"effort":"low"}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.h.ok("attempt", "start", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low", "--prompt-file", fx.brief, "t1")
	st := openStore(t, fx.h)
	a, err := st.Attempt(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := filepath.EvalSymlinks(a.Worktree)
	if err != nil {
		t.Fatal(err)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "done", cleanScreen })
	stop := startWatch(t, fx)
	defer stop()
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
	fx.h.advance(time.Minute)
	if err := st.NoteAttempt(context.Background(), 1, "turn_started", ""); err != nil {
		t.Fatal(err)
	}
	line := "You’ve hit your usage limit."
	if err := st.NoteAttemptLimited(context.Background(), 1, line, "openai", fx.h.clock().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	screen := "■ " + line + "\n• Carried on\n\n› "
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = screen })
	fx.h.advance(time.Minute)
	resume(t, fx, st, a.PaneID)
	record := func(kind string, payload map[string]any) string {
		b, err := json.Marshal(map[string]any{"timestamp": fx.h.clock().UTC().Format(time.RFC3339Nano), "type": kind, "payload": payload})
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n"
	}
	message := func(role, kind, text string) string {
		return record("response_item", map[string]any{"type": "message", "role": role, "content": []any{map[string]any{"type": kind, "text": text}}})
	}
	rollout := record("session_meta", map[string]any{"id": "codex-w", "cwd": cwd, "timestamp": a.CreatedAt}) +
		message("user", "input_text", a.Argv[len(a.Argv)-1]) + message("assistant", "output_text", "Carried on")
	if err := os.WriteFile(filepath.Join(day, "rollout-codex-w.jsonl"), []byte(rollout), 0o644); err != nil {
		t.Fatal(err)
	}
	publishStates(fx, a.PaneID, "done")
	eventually(t, func() bool { return count(t, st, "limit.lifted") == 1 })
}

func TestWatchEndsALimitOnlyOnProof(t *testing.T) {
	for name, tc := range map[string]struct {
		line, screen, model             string
		running, early, refused, lifted bool
	}{
		"a turn that answered":                           {line: sessionLimit, lifted: true},
		"the limited model answered":                     {line: opusLimit, model: "claude-opus-5-6", lifted: true},
		"another model answered":                         {line: opusLimit},
		"the limited model answered under an older name": {line: "You've hit your Haiku limit", model: "claude-3-5-haiku-20241022", lifted: true},
		"wording Hand does not know":                     {line: "You've hit your monthly spend limit"},
		"a turn older than the limit":                    {line: sessionLimit, running: true},
		"no answer in the transcript":                    {line: sessionLimit, model: "<synthetic>"},
		"the answer is older":                            {line: sessionLimit, early: true},
		"the turn ended on a refusal":                    {line: sessionLimit, refused: true},
		"a limit line still stands":                      {line: sessionLimit, screen: claudeLimit},
		"the turn ended in an API error":                 {line: sessionLimit, screen: "  ⎿  API Error: 500 overloaded\n\n> "},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			fx.h.vars["CLAUDE_CONFIG_DIR"] = t.TempDir()
			fx.start()
			st := openStore(t, fx.h)
			a, session := attemptAndSession(t, st, 1)
			fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "done", cleanScreen })
			stop := startWatch(t, fx)
			defer stop()
			eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
			if tc.model == "" {
				tc.model = "claude-sonnet-5-5"
			}
			if tc.early {
				answerClaude(t, fx, session, tc.model)
			}
			fx.h.advance(time.Minute)
			if err := st.NoteAttempt(context.Background(), 1, "turn_started", ""); err != nil {
				t.Fatal(err)
			}
			if tc.running {
				resume(t, fx, st, a.PaneID)
			}
			if err := st.NoteAttemptLimited(context.Background(), 1, tc.line, "anthropic", fx.h.clock().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			if tc.screen == "" {
				tc.screen = cleanScreen
			}
			fx.rt.set(func(rt *fakeRuntime) { rt.screen = tc.screen })
			fx.h.advance(time.Minute)
			if !tc.running {
				resume(t, fx, st, a.PaneID)
			}
			if !tc.early {
				answerClaude(t, fx, session, tc.model)
			}
			if tc.refused {
				appendClaude(t, fx, session, "<synthetic>", `"isApiErrorMessage":true,`, "You're out of extra usage")
			}
			turns := len(turnEvents(t, fx))
			publishStates(fx, a.PaneID, "done")
			eventually(t, func() bool { return len(turnEvents(t, fx)) > turns })
			if got := !limited(t, st); got != tc.lifted {
				t.Fatalf("limit ended = %v, want %v", got, tc.lifted)
			}
		})
	}
}

func endedLimit(t *testing.T, fx *attemptFixture, st *state.Store) {
	t.Helper()
	fx.h.advance(time.Minute)
	if err := st.LiftLimit(context.Background(), "claude", "anthropic", "a1", "", fx.h.clock()); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return len(limitWakes(fx)) == 1 })
	if limited(t, st) {
		t.Fatal("the limit did not end, or the old line stored it again")
	}
}

func refuseClaude(t *testing.T, fx *attemptFixture, session, line string) {
	t.Helper()
	appendClaude(t, fx, session, "<synthetic>", `"isApiErrorMessage":true,`, line)
}

func TestWatchStoresALimitOfOneModelThatAnotherModelAnswered(t *testing.T) {
	for name, tc := range map[string]struct {
		supervisor, refused, stored bool
		model, account              string
	}{
		"a worker":                              {refused: true, model: "claude-sonnet-5-5", stored: true},
		"a worker on a named account":           {refused: true, model: "claude-sonnet-5-5", account: "work", stored: true},
		"the supervisor":                        {supervisor: true, refused: true, model: "claude-sonnet-5-5", stored: true},
		"a worker, the limited model answered":  {refused: true, model: "claude-opus-5-5"},
		"a worker, an old line and no refusal":  {model: "claude-sonnet-5-5"},
		"the supervisor, the limited answered":  {supervisor: true, refused: true, model: "claude-opus-5-5"},
		"the supervisor, an old line on screen": {supervisor: true, model: "claude-sonnet-5-5"},
	} {
		t.Run(name, func(t *testing.T) {
			fx, _ := stallFleet(t, `,"stall":"off"`)
			own, work := t.TempDir(), t.TempDir()
			fx.h.vars["CLAUDE_CONFIG_DIR"] = own
			if tc.account == "" {
				fx.start()
			} else {
				writeAccounts(t, fx.h, map[string]map[string]string{"claude": {tc.account: work}})
				fx.h.ok(accountStart(fx, "t1", "--account", tc.account)...)
			}
			st := openStore(t, fx.h)
			a, session := attemptAndSession(t, st, 1)
			sup, ok, err := st.LiveSupervisor(context.Background())
			if err != nil || !ok {
				t.Fatalf("supervisor: %v, %v", ok, err)
			}
			fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "done", cleanScreen })
			stop := startWatch(t, fx, "--every", "30ms")
			defer stop()
			eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
			if err := st.NoteAttemptLimited(context.Background(), 1, sessionLimit, "anthropic", fx.h.clock().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			endedLimit(t, fx, st)
			fx.h.advance(time.Minute)
			fx.rt.set(func(rt *fakeRuntime) { rt.screen = "  ⎿  " + opusLimit + "\n\n● Carried on\n\n> " })
			turn := func(pane, session string, refused bool) {
				t.Helper()
				folder := own
				if tc.account != "" {
					refuseClaude(t, fx, session, opusLimit)
					answerClaude(t, fx, session, "claude-opus-5-5")
					folder = work
				}
				if refused {
					appendClaudeIn(t, fx, folder, session, "<synthetic>", `"isApiErrorMessage":true,`, opusLimit)
				}
				appendClaudeIn(t, fx, folder, session, tc.model, "", "Done")
				publishStates(fx, pane, "done")
			}
			if tc.supervisor {
				publishStates(fx, sup.PaneID, "working")
				turn(sup.PaneID, sup.Session, tc.refused)
			}
			resume(t, fx, st, a.PaneID)
			seen := len(turnEvents(t, fx)) + count(t, st, "attempt.limited")
			sent := len(fx.rt.prompts())
			if tc.supervisor {
				publishStates(fx, a.PaneID, "done")
			} else {
				turn(a.PaneID, session, tc.refused)
			}
			eventually(t, func() bool { return len(turnEvents(t, fx))+count(t, st, "attempt.limited") > seen })
			if tc.supervisor {
				eventually(t, func() bool { return limited(t, st) || len(fx.rt.prompts()) > sent })
			}
			if _, got, err := st.ActiveLimit(context.Background(), "claude", tc.account); err != nil || got != tc.stored {
				t.Fatalf("limit stored = %v, %v, want %v", got, err, tc.stored)
			}
			if tc.supervisor {
				eventually(t, func() bool { return len(fx.rt.prompts()) > sent })
			}
		})
	}
}

func TestWatchKeepsTheWakesOfASupervisorThatAnotherModelServes(t *testing.T) {
	fx, _ := stallFleet(t, `,"stall":"off"`)
	fx.h.vars["CLAUDE_CONFIG_DIR"] = t.TempDir()
	fakeNotify(t, fx)
	fx.start()
	st := openStore(t, fx.h)
	sup, ok, err := st.LiveSupervisor(context.Background())
	if err != nil || !ok {
		t.Fatalf("supervisor: %v, %v", ok, err)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "done", cleanScreen })
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
	reported := func() bool {
		return slices.ContainsFunc(fx.rt.prompts(), func(p string) bool { return strings.Contains(p, "\nattempt.reported a1") })
	}
	fx.h.advance(time.Minute)
	refuseClaude(t, fx, sup.Session, opusLimit)
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = "  ⎿  " + opusLimit + "\n\n● Running a command\n\n> " })
	fx.h.ok("report", "add", "--attempt", "a1", "--status", "done", "--text", "Fixed login")
	eventually(t, func() bool { return supervisorLimitedRows(t, fx) == 1 })
	if reported() {
		t.Fatal("a wake was typed to a refused supervisor that no model has answered")
	}
	fx.h.advance(time.Minute)
	answerClaude(t, fx, sup.Session, "claude-sonnet-5-5")
	eventually(t, reported)
	fx.h.advance(time.Minute)
	again := "You've hit your Opus limit · resets 7:10am (Asia/Jakarta)"
	refuseClaude(t, fx, sup.Session, again)
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = "● Carried on\n  ⎿  " + again + "\n\n> " })
	eventually(t, func() bool { return supervisorLimitedRows(t, fx) == 2 })
	stop()
	fx.h.advance(time.Minute)
	answerClaude(t, fx, sup.Session, "claude-sonnet-5-5")
	fx.rt.set(func(rt *fakeRuntime) {
		rt.screen = "  ⎿  " + again + "\n\n● Carried on\n\n> "
		rt.promptFail, rt.promptFails = "content_revision_conflict", 1
	})
	if out := fx.h.ok("supervisor", "send", "--text", "hello"); !strings.Contains(out, "delivered: no") || strings.Contains(out, "supervisor limited") {
		t.Fatalf("send to a supervisor that another model serves: %s", out)
	}
}

func TestWatchTypesTheWakesAfterARefusalWhoseResetTimeHasPassed(t *testing.T) {
	fx, _ := stallFleet(t, `,"stall":"off"`)
	fx.h.vars["CLAUDE_CONFIG_DIR"] = t.TempDir()
	fx.start()
	st := openStore(t, fx.h)
	sup, ok, err := st.LiveSupervisor(context.Background())
	if err != nil || !ok {
		t.Fatalf("supervisor: %v, %v", ok, err)
	}
	past := "You've hit your session limit · resets Sep 1, 2026, 5pm (Asia/Jakarta)"
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "done", cleanScreen })
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
	refuseClaude(t, fx, sup.Session, past)
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = "  ⎿  " + past + "\n\n> " })
	fx.h.ok("report", "add", "--attempt", "a1", "--status", "done", "--text", "Fixed login")
	eventually(t, func() bool {
		return slices.ContainsFunc(fx.rt.prompts(), func(p string) bool { return strings.Contains(p, "\nattempt.reported a1") })
	})
}

func TestWatchHoldsTheSupervisorRefusedAgainWithTheSameLineAfterAnEarlyEnd(t *testing.T) {
	fx, _ := stallFleet(t, `,"stall":"off"`)
	fx.h.vars["CLAUDE_CONFIG_DIR"] = t.TempDir()
	fx.start()
	st := openStore(t, fx.h)
	sup, ok, err := st.LiveSupervisor(context.Background())
	if err != nil || !ok {
		t.Fatalf("supervisor: %v, %v", ok, err)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "done", cleanScreen })
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	eventually(t, func() bool { return len(turnEvents(t, fx)) == 1 })
	refused := func() {
		t.Helper()
		fx.h.advance(time.Minute)
		refuseClaude(t, fx, sup.Session, sessionLimit)
		fx.rt.set(func(rt *fakeRuntime) { rt.screen = claudeLimit })
		publishStates(fx, sup.PaneID, "working", "done")
		eventually(t, func() bool { return limited(t, st) })
	}
	refused()
	if err := st.NoteAttemptLimited(context.Background(), 1, sessionLimit, "anthropic", fx.h.clock().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	endedLimit(t, fx, st)
	refused()
}
