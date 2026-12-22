package board_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

func checkFileRefs(t *testing.T, what string, ds []board.APIDeliverable) {
	t.Helper()
	for _, d := range ds {
		if d.Kind != "file" {
			continue
		}
		if strings.ContainsAny(d.Ref, `/\`) || strings.Contains(d.Ref, ":") {
			t.Fatalf("%s file deliverable names a path: %q", what, d.Ref)
		}
	}
}

func TestAPIStatusShowsABlockedScreensLastLines(t *testing.T) {
	wantOptions := []board.APIAskOption{{Label: "2 No", Keys: []string{"2"}}, {Label: "Esc", Keys: []string{"esc"}}, {Label: "1 Yes", Keys: []string{"1"}}}
	wantTitle := "Bash: rm -f $r/$f · Do you want to proceed?"
	deny := frozen.Add(119 * time.Second).Format(time.RFC3339)
	long := strings.Repeat("noise\n", 30) + permission

	fx := apiFixture(t, func() time.Time { return frozen })
	fx.status, fx.screen = "blocked", long
	fx.panes = map[string]string{"3": "blocked"}
	fx.screens = map[string]string{"3": long}
	if err := fx.st.NoteAttempt(context.Background(), 1, "blocked", "Esc to cancel · Tab to amend"); err != nil {
		t.Fatal(err)
	}
	raw := apiRaw(t, fx.handler(), "/api/v1/status")
	var env struct{ Data board.APIStatus }
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatal(err)
	}
	seen := map[string]board.APINeed{}
	for _, n := range env.Data.Needs.Items {
		seen[n.Kind] = n
	}
	excerpt := strings.Repeat("noise\n", 12) + permission
	for _, kind := range []string{"blocked", "worker"} {
		n, ok := seen[kind]
		if !ok {
			t.Fatalf("no %s item in %+v", kind, env.Data.Needs.Items)
		}
		if n.Excerpt != excerpt || n.Title != wantTitle || n.DenyAt != deny || !reflect.DeepEqual(n.Options, wantOptions) {
			t.Fatalf("%s item = %+v", kind, n)
		}
	}
	if n := strings.Count(raw, "rm -f"); n != 4 {
		t.Fatalf("a screen line outside the two items' title and excerpt, %d matches:\n%s", n, raw)
	}
}

func TestAPIStatusHasNoExcerptWhenNothingIsBlocked(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.status, fx.screen = "idle", permission
	raw := apiRaw(t, fx.handler(), "/api/v1/status")
	var env struct{ Data board.APIStatus }
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatal(err)
	}
	for _, n := range env.Data.Needs.Items {
		if n.Kind == "blocked" || n.Kind == "worker" || n.Options != nil || n.DenyAt != "" || (n.Kind != "report" && n.Excerpt != "") {
			t.Fatalf("an unblocked fleet shows a screen on %+v", n)
		}
	}
}

func TestAPIRefusedPeerGetsNoBlockedScreen(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.status, fx.screen = "blocked", permission
	forwarded := httptest.NewRequest("GET", "/api/v1/status", nil)
	forwarded.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	forwarded.Header.Set("X-Forwarded-For", "203.0.113.9")
	rec := httptest.NewRecorder()
	fx.handler().ServeHTTP(rec, forwarded)
	testAPIError(t, rec, http.StatusForbidden, "forbidden")
	if strings.Contains(rec.Body.String(), "rm -f") {
		t.Fatalf("a refused request got the screen:\n%s", rec.Body.String())
	}
}

func TestAPINeverReturnsScreenText(t *testing.T) {
	t.Run("fixture", func(t *testing.T) {
		fx := apiFixture(t, func() time.Time { return frozen })
		fx.panes = map[string]string{"2": "blocked"}
		fx.status = "blocked"
		fx.hint = "Esc to cancel · Tab to amend"
		fx.screen = permission
		ctx := context.Background()
		if err := fx.st.NoteAttempt(ctx, 1, "blocked", "Bash command"); err != nil {
			t.Fatal(err)
		}
		if err := fx.st.NoteAttempt(ctx, 1, "limited", "You've hit your limit · resets 3pm"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := fx.st.RecordQuiet(ctx, 1, state.Refused+"SECRET-SCREEN-TEXT"); err != nil {
			t.Fatal(err)
		}
		if err := fx.st.NoteSupervisor(ctx, 1, "blocked", `copilot does not have model "SECRET-SCREEN-TEXT" and runs on auto instead; check the screen`); err != nil {
			t.Fatal(err)
		}
		if err := fx.st.NoteSupervisor(ctx, 1, "note_unknown", "the resume note may not have arrived"); err != nil {
			t.Fatal(err)
		}
		claudeLog(t, fx, []string{
			rec("user", ago(20), "status?", 0),
			rec("assistant", ago(19), "All good.", 0),
			rec("user", ago(2), "Please investigate api error: timeout", 0),
			rec("user", ago(1), "[hand v1 wake]\nattempt.limited a1: SECRET-SCREEN-TEXT; leaked-after-semicolon", 0),
			rec("user", ago(1), "[hand v1 wake]\nattempt.quiet a1: turn ended without a new report: will not clear by itself: SECRET-SCREEN-TEXT; leaked-quiet-tail", 0),
			rec("user", ago(1), "[hand v1 wake]\nattempt.quiet a1: turn ended; reported r1 progress: will not clear by itself: SECRET-SCREEN-TEXT; leaked-reported-tail", 0),
			rec("user", ago(1), "[hand v1 wake]\nattempt.quiet a1: turn ended; reported r1 progress: will not clear by itself: SECRET-SCREEN-TEXT; attempt.done a1: kept-event-after-refusal", 0),
			rec("user", ago(1), "[hand v1 wake]\nattempt.quiet a1: turn ended; reported r1 progress; task.created t9: kept-plain-progress", 0),
		})
		h := fx.handler()
		for _, c := range []string{
			"/api/v1/status", "/api/v1/timeline", "/api/v1/tasks",
			"/api/v1/task/t1", "/api/v1/attempt/a1", "/api/v1/decision/d1", "/api/v1/report/r1",
		} {
			rec := request(h, "GET", c, nil, true)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d:\n%s", c, rec.Code, rec.Body.String())
			}
			scanAPIBody(t, c, rec.Body.String())
			scanScreenText(t, c, withoutScreens(t, c, rec.Body.String()))
		}
		_, status := apiInto[board.APIStatus](t, h, "/api/v1/status")
		blocked := 0
		for _, item := range status.Needs.Items {
			if item.Kind != "blocked" && item.Kind != "worker" && item.Kind != "limited" {
				continue
			}
			blocked++
			if item.Kind == "limited" && item.Title != "" {
				t.Fatalf("%s item carries screen text: %+v", item.Kind, item)
			}
		}
		if blocked == 0 {
			t.Fatal("the fixture has no blocked item")
		}
		_, timeline := apiInto[board.APITimeline](t, h, "/api/v1/timeline")
		var conversation bool
		for _, e := range timeline.Entries {
			if e.Role == "operator" && strings.Contains(e.Text, "api error: timeout") {
				conversation = true
			}
		}
		if !conversation {
			t.Fatal("the timeline dropped conversation text that names an API error")
		}
		if raw := apiRaw(t, h, "/api/v1/timeline"); strings.Contains(raw, "leaked-quiet-tail") {
			t.Fatalf("the timeline kept a repeated refusal after a semicolon:\n%s", raw)
		}
		raw := apiRaw(t, h, "/api/v1/timeline")
		for _, leak := range []string{"leaked-reported-tail", "SECRET-SCREEN-TEXT"} {
			if strings.Contains(raw, leak) {
				t.Fatalf("the timeline kept %q of a refusal after a progress report:\n%s", leak, raw)
			}
		}
		for _, kept := range []string{"attempt.done a1: kept-event-after-refusal", "attempt.quiet a1: turn ended; reported r1 progress; task.created t9: kept-plain-progress", "s1: the resume note may not have arrived"} {
			if !strings.Contains(raw, kept) {
				t.Fatalf("the timeline lost %q:\n%s", kept, raw)
			}
		}
		if raw := apiRaw(t, h, "/api/v1/timeline"); strings.Contains(raw, "leaked-after-semicolon") {
			t.Fatalf("the timeline kept a screen detail after a semicolon:\n%s", raw)
		}
	})
	t.Run("dialog without a question", func(t *testing.T) {
		fx := apiFixture(t, func() time.Time { return frozen })
		fx.status, fx.screen, fx.hint = "blocked", "rm -f id_rsa\n❯ 1. Yes\n  2. No", "Esc to cancel"
		raw := apiRaw(t, fx.handler(), "/api/v1/status")
		if strings.Contains(raw, `"ask"`) {
			t.Fatalf("status carries an ask:\n%s", raw)
		}
		_, st := apiInto[board.APIStatus](t, fx.handler(), "/api/v1/status")
		if st.Needs.Items[0].Title != "Esc to cancel" {
			t.Fatalf("a screen without a question has the title %q", st.Needs.Items[0].Title)
		}
		if !strings.Contains(raw, `"excerpt":"rm -f id_rsa`) {
			t.Fatalf("status lacks the screen's lines:\n%s", raw)
		}
	})
	for _, sc := range scenes() {
		t.Run(sc.name, func(t *testing.T) {
			fx, h := sceneHandler(t, sc)
			if !fx.options.Controls {
				return
			}
			apiRaw(t, h, "/api/v1/status")
			apiRaw(t, h, "/api/v1/timeline")
			apiRaw(t, h, "/api/v1/tasks")
			_, tasks := apiInto[board.APITasks](t, h, "/api/v1/tasks")
			for _, g := range tasks.Groups {
				for _, row := range g.Tasks {
					apiRaw(t, h, "/api/v1/task/"+row.Ref)
					_, detail := apiInto[board.APITaskDetail](t, h, "/api/v1/task/"+row.Ref)
					checkFileRefs(t, "task "+row.Ref, detail.Delivered)
					for _, e := range detail.Events {
						scanScreenText(t, "/api/v1/task/"+row.Ref+" events", e.Detail)
						if apiScreenKinds[e.Kind] && e.Detail != "" {
							t.Fatalf("%s event carries screen text: %q", e.Kind, e.Detail)
						}
					}
					for _, a := range detail.Attempts {
						body := apiRaw(t, h, "/api/v1/attempt/"+a.Ref)
						if strings.Contains(body, `"worktree":`) || strings.Contains(body, `"launch":`) || strings.Contains(body, "/w/") {
							t.Fatalf("GET /api/v1/attempt/%s returns a host path:\n%s", a.Ref, body)
						}
						_, attempt := apiInto[board.APIAttemptDetail](t, h, "/api/v1/attempt/"+a.Ref)
						checkFileRefs(t, "attempt "+a.Ref, attempt.Delivered)
						for _, e := range attempt.Events {
							scanScreenText(t, "/api/v1/attempt/"+a.Ref+" events", e.Detail)
							if apiScreenKinds[e.Kind] && e.Detail != "" {
								t.Fatalf("%s event carries screen text: %q", e.Kind, e.Detail)
							}
						}
					}
				}
			}
		})
	}
}

func TestAPIComposedTextLosesHostPaths(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := context.Background()
	if _, _, err := fx.st.Deliver(ctx, 1, "/very/long/path/reports/t1/design.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.EndAttempt(ctx, 1, state.AttemptStopped, "launch did not finish at /very/long/path/worktrees/t1-a1"); err != nil {
		t.Fatal(err)
	}
	h := fx.handler()
	_, detail := apiInto[board.APITaskDetail](t, h, "/api/v1/task/t1")
	var delivered bool
	for _, e := range detail.Events {
		if strings.Contains(e.Detail, "/very/long") {
			t.Fatalf("%s event names a host path: %q", e.Kind, e.Detail)
		}
		if e.Kind == "task.delivered" {
			delivered = true
			if e.Detail != "design.md" {
				t.Fatalf("delivered event detail = %q, want the file name", e.Detail)
			}
		}
	}
	if !delivered {
		t.Fatal("the fixture has no delivered event")
	}
	_, attempt := apiInto[board.APIAttemptDetail](t, h, "/api/v1/attempt/a1")
	if strings.Contains(attempt.Attempt.Reason, "/very/long") || !strings.Contains(attempt.Attempt.Reason, "t1-a1") {
		t.Fatalf("attempt reason = %q", attempt.Attempt.Reason)
	}
	if _, err := fx.st.EndSupervisor(ctx, 1, state.AttemptInterrupted, "launch failed at /very/long/path/supervisor.log"); err != nil {
		t.Fatal(err)
	}
	_, status := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if status.Supervisor == nil {
		t.Fatal("the status has no supervisor")
	}
	if strings.Contains(status.Supervisor.Reason, "/very/long") || !strings.Contains(status.Supervisor.Reason, "supervisor.log") {
		t.Fatalf("supervisor reason = %q", status.Supervisor.Reason)
	}
	if body := apiRaw(t, h, "/api/v1/timeline"); strings.Contains(body, "/very/long") {
		t.Fatalf("the timeline names a supervisor end path:\n%s", body)
	}
}
