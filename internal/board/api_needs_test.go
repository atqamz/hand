package board_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

func TestAPIBlockedAsk(t *testing.T) {
	for _, c := range []struct {
		name, status, screen string
		want                 *board.APIAsk
	}{
		{"numbered", "blocked", permission, &board.APIAsk{Question: "Do you want to proceed?", Options: []board.APIAskOption{
			{Label: "2 No", Keys: []string{"2"}}, {Label: "1 Yes", Keys: []string{"1"}},
		}}},
		{"circle", "blocked", "Which flavor?\n❯ ◉ Vanilla\n  ◯ Mint\n\n↑/↓ select · enter to confirm · esc cancel", &board.APIAsk{Question: "Which flavor?", Options: []board.APIAskOption{
			{Label: "Vanilla", Keys: []string{"enter"}}, {Label: "Mint", Keys: []string{"down", "enter"}},
		}}},
		{"command line", "blocked", "rm -f id_rsa\n❯ 1. Yes\n  2. No", nil},
		{"token question", "blocked", "Send Bearer sk-abcdef123456 to host?\n❯ 1. Yes\n  2. No", nil},
		{"token label", "blocked", "Proceed?\n❯ 1. Use password=hunter22\n  2. No", nil},
		{"too many options", "blocked", "Pick?\n❯ 1. a\n  2. b\n  3. c\n  4. d\n  5. e\n  6. f\n  7. g\n  8. h\n  9. i", nil},
		{"unparsed", "blocked", "Something is wrong\nPress any key to continue", nil},
		{"unsendable key", "blocked", "Pick one?\n❯ 1. a\n  2. b\n  3. c\n  4. d", nil},
		{"not blocked", "idle", permission, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := apiFixture(t, func() time.Time { return frozen })
			fx.status, fx.screen = c.status, c.screen
			h := fx.handler()
			raw := apiRaw(t, h, "/api/v1/status")
			_, st := apiInto[board.APIStatus](t, h, "/api/v1/status")
			if !reflect.DeepEqual(st.Supervisor.Ask, c.want) {
				t.Fatalf("ask = %+v, want %+v", st.Supervisor.Ask, c.want)
			}
			if c.want == nil && strings.Contains(raw, `"ask"`) {
				t.Fatalf("an absent ask is in the body:\n%s", raw)
			}
		})
	}
}

func TestAPIBlockedItemAlwaysCarriesTheBoardTitle(t *testing.T) {
	for _, c := range []struct{ name, screen, title string }{
		{"parsed", "Allow Bash?\n❯ 1. Yes\n  2. No", "Allow Bash?"},
		{"unparsed", "Something is wrong\nPress any key to continue", "The supervisor's screen needs a key"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := apiFixture(t, func() time.Time { return frozen })
			fx.status, fx.screen = "blocked", c.screen
			_, item := needItem(t, fx.handler(), "blocked")
			if item.Title != c.title {
				t.Fatalf("title = %q, want %q", item.Title, c.title)
			}
			if item.Keys == nil {
				t.Fatal("a blocked item carries no keys")
			}
			if c.name == "unparsed" {
				if len(item.Options) != 0 {
					t.Fatalf("an unparsed screen carries options: %+v", item.Options)
				}
				if got := len(item.Keys.Options); got != len(state.SupervisorKeys) {
					t.Fatalf("the fixed toolbar has %d buttons, want %d", got, len(state.SupervisorKeys))
				}
			}
		})
	}
}

func TestAPIBlockedItemCarriesTheBoardKeys(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.status, fx.screen = "blocked", "Allow Bash?\n❯ 1. Yes\n  2. No"
	st, item := needItem(t, fx.handler(), "blocked")
	want := []board.APIAskOption{{Label: "2 No", Keys: []string{"2"}}, {Label: "Esc", Keys: []string{"esc"}}, {Label: "1 Yes", Keys: []string{"1"}}}
	if !reflect.DeepEqual(item.Options, want) {
		t.Fatalf("options = %+v, want %+v", item.Options, want)
	}
	if item.Keys == nil || !reflect.DeepEqual(item.Keys.Options, want) {
		t.Fatalf("keys = %+v", item.Keys)
	}
	guard := st.Supervisor.Keys
	if guard == nil || item.Keys.Revision != guard.Revision || item.Keys.Digest != guard.Digest || item.Keys.Pressed != guard.Pressed {
		t.Fatalf("item guard = %+v, supervisor guard = %+v", item.Keys, guard)
	}
}

func TestAPIWorkerItemCarriesItsScreenAndKeys(t *testing.T) {
	cases := []struct {
		name, screen, title string
		want                []board.APIAskOption
		toolbar             bool
	}{
		{"numbered", "Bash command\n  rm -f $r/$f\n Do you want to proceed?\n❯ 1. Yes\n  2. No", "Bash: rm -f $r/$f · Do you want to proceed?",
			[]board.APIAskOption{{Label: "2 No", Keys: []string{"2"}}, {Label: "Esc", Keys: []string{"esc"}}, {Label: "1 Yes", Keys: []string{"1"}}}, false},
		{"circle", "Which flavor?\n❯ ◉ Vanilla\n  ◯ Mint\n\n↑/↓ select · enter to confirm · esc cancel", "Which flavor?",
			[]board.APIAskOption{{Label: "Vanilla", Keys: []string{"enter"}}, {Label: "Mint", Keys: []string{"down", "enter"}}}, false},
		{"too many", "Pick one?\n❯ ◉ One\n  ◯ Two\n  ◯ Three\n  ◯ Four\n  ◯ Five\n  ◯ Six\n  ◯ Seven\n  ◯ Eight\n  ◯ Nine\n\n↑/↓ select · enter to confirm · esc cancel", "Pick one?", nil, true},
		{"unparsed", "Press any key to continue", "Esc to cancel · Tab to amend", nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.screen = c.screen
			a := blockedWorker(t, fx, "Fix login")
			_, item := needItem(t, fx.handler(), "worker")
			if item.Ref != state.AttemptRef(a.ID) || item.Title != c.title || item.Excerpt != c.screen {
				t.Fatalf("item = %+v", item)
			}
			if !reflect.DeepEqual(item.Options, c.want) {
				t.Fatalf("options = %+v, want %+v", item.Options, c.want)
			}
			if item.Keys == nil {
				t.Fatal("a worker item carries no keys")
			}
			if c.toolbar {
				if got := len(item.Keys.Options); got != len(state.SupervisorKeys) {
					t.Fatalf("the fixed toolbar has %d buttons, want %d", got, len(state.SupervisorKeys))
				}
			} else if !reflect.DeepEqual(item.Keys.Options, c.want) {
				t.Fatalf("keys = %+v", item.Keys)
			}
			if item.Keys.Revision != 7 || item.Keys.Digest != luvus.ScreenDigest(c.screen) || item.Keys.Pressed != 0 {
				t.Fatalf("guard = %+v", item.Keys)
			}
		})
	}
}

func TestAPIAttemptKeys(t *testing.T) {
	fx := newFixture(t)
	fx.screen = "Bash command\n  rm -f $r/$f\n Do you want to proceed?\n❯ 1. Yes\n  2. No"
	a := blockedWorker(t, fx, "Fix login")
	var args []string
	fx.options.Control = func(ctx context.Context, call ...string) (string, error) {
		args = append([]string(nil), call...)
		return "", fx.st.NoteAttempt(ctx, a.ID, "keys", "enter")
	}
	h := fx.handler()
	_, item := needItem(t, h, "worker")
	if item.Keys == nil {
		t.Fatal("a worker item carries no keys")
	}
	body := map[string]any{"key": "enter", "revision": item.Keys.Revision, "after": item.Keys.Pressed, "screen": item.Keys.Digest}
	env, got := apiBody[board.APIAttemptDetail](t, apiPost(t, h, "/api/v1/attempt/a1/keys", body, token, true))
	if got.Attempt.Ref != "a1" || env.Cursor == "" {
		t.Fatalf("answer = %+v, envelope = %+v", got.Attempt, env)
	}
	want := []string{"attempt", "keys", "--revision", "7", "--screen", item.Keys.Digest, "--after", "0", "a1", "enter"}
	if !slices.Equal(args, want) {
		t.Fatalf("control called %q, want %q", args, want)
	}
	if pressed, err := fx.st.LastKeys(context.Background(), state.AttemptRef(a.ID)); err != nil || pressed <= item.Keys.Pressed {
		t.Fatalf("pressed = %d, err %v; the press did not advance", pressed, err)
	}
}

func TestAPIAttemptKeysRefusals(t *testing.T) {
	fx := newFixture(t)
	fx.screen = "Allow?\n❯ 1. Yes\n  2. No"
	a := blockedWorker(t, fx, "Fix login")
	fx.options.Control = func(context.Context, ...string) (string, error) {
		return "", fmt.Errorf("%w: the screen changed since revision 7; nothing was sent", state.ErrConflict)
	}
	h := fx.handler()
	body := map[string]any{"key": "1", "revision": 7, "after": 0, "screen": "0123456789abcdef0123456789abcdef"}
	conflict := testAPIError(t, apiPost(t, h, "/api/v1/attempt/a1/keys", body, token, true), http.StatusConflict, "conflict")
	if strings.Contains(conflict.Message, "/") {
		t.Fatalf("conflict names a path: %q", conflict.Message)
	}
	testAPIError(t, apiPost(t, h, "/api/v1/attempt/a99/keys", body, token, true), http.StatusNotFound, "not_found")
	for _, bad := range []map[string]any{
		{"revision": 7, "after": 0, "screen": "0123456789abcdef0123456789abcdef"},
		{"key": "", "revision": 7, "after": 0, "screen": "0123456789abcdef0123456789abcdef"},
		{"key": "space", "revision": 7, "after": 0, "screen": "0123456789abcdef0123456789abcdef"},
		{"key": "1", "after": 0, "screen": "0123456789abcdef0123456789abcdef"},
		{"key": "1", "revision": -1, "after": 0, "screen": "0123456789abcdef0123456789abcdef"},
		{"key": "1", "revision": 7, "screen": "0123456789abcdef0123456789abcdef"},
		{"key": "1", "revision": 7, "after": 0, "screen": "short"},
	} {
		testAPIError(t, apiPost(t, h, "/api/v1/attempt/a1/keys", bad, token, true), http.StatusBadRequest, "bad_request")
	}
	testAPIError(t, apiPost(t, h, "/api/v1/attempt/a1/keys", body, "", true), http.StatusForbidden, "csrf_required")
	testAPIError(t, apiPost(t, h, "/api/v1/attempt/a1/keys", body, "", false), http.StatusUnauthorized, "unauthorized")
	forwarded := httptest.NewRequest("POST", "/api/v1/attempt/a1/keys", strings.NewReader(`{}`))
	forwarded.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	forwarded.Header.Set("X-Hand-CSRF", token)
	forwarded.Header.Set("X-Forwarded-For", "203.0.113.9")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, forwarded)
	testAPIError(t, rec, http.StatusForbidden, "forbidden")
	notLoopback := board.New(fx.st, token, board.Options{Now: func() time.Time { return frozen }})
	testAPIError(t, apiPost(t, notLoopback, "/api/v1/attempt/a1/keys", body, token, true), http.StatusForbidden, "forbidden")
	put := httptest.NewRequest("PUT", "/api/v1/attempt/a1/keys", nil)
	put.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, put)
	testAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "POST" {
		t.Fatalf("PUT /api/v1/attempt/a1/keys Allow = %q", got)
	}
	if a.Status != state.AttemptRunning {
		t.Fatalf("the fixture worker is %s", a.Status)
	}
}

func TestANeedCarriesTheOpenItemsSlugData(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	_, st := apiInto[board.APIStatus](t, h, "/api/v1/status")
	byRef := map[string]board.APINeed{}
	for _, n := range st.Needs.Items {
		byRef[n.Ref] = n
	}
	failure, ok := byRef["a2"]
	if !ok {
		t.Fatalf("no failure item on a2 in %+v", st.Needs.Items)
	}
	meta := failure.AttemptMeta
	if meta == nil || meta.Ref != "a2" || meta.Harness != "codex" || meta.Model != "gpt-6-luna" || meta.Status != "failed" {
		t.Fatalf("attempt_meta = %+v", meta)
	}
	if at, err := time.Parse(time.RFC3339Nano, meta.EndedAt); err != nil || at.IsZero() {
		t.Fatalf("ended_at = %q (%v)", meta.EndedAt, err)
	}
	if want := "launch did not finish: the worktree already exists at a path that is not ours"; failure.Reason != want {
		t.Fatalf("reason = %q, want %q", failure.Reason, want)
	}
	if failure.Project != "hand" {
		t.Fatalf("project = %q", failure.Project)
	}
	if failure.Attempt != "a2" {
		t.Fatalf("the attempt ref changed to %q", failure.Attempt)
	}
	decision := byRef["d1"]
	if decision.AttemptMeta != nil || decision.Reason != "" || decision.Project != "hand" {
		t.Fatalf("decision item = %+v", decision)
	}
	report := byRef["r1"]
	if report.Attempt != "a1" || report.AttemptMeta != nil || report.Reason != "" || report.Project != "hand" || report.Status != "done" {
		t.Fatalf("report item = %+v", report)
	}
	rec := request(h, "GET", "/api/v1/status", nil, true)
	var root struct {
		Data struct {
			Needs struct {
				Items []map[string]json.RawMessage `json:"items"`
			} `json:"needs"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &root); err != nil {
		t.Fatal(err)
	}
	for _, item := range root.Data.Needs.Items {
		var ref string
		_ = json.Unmarshal(item["ref"], &ref)
		_, hasMeta := item["attempt_meta"]
		_, hasReason := item["reason"]
		_, hasProject := item["project"]
		if ref == "a2" {
			if !hasMeta || !hasReason || !hasProject {
				t.Fatalf("failure item = %v", item)
			}
			continue
		}
		if hasMeta || hasReason {
			t.Fatalf("%s carries slug data it has none of: %v", ref, item)
		}
		if ref == "d1" && !hasProject {
			t.Fatalf("decision item has no project: %v", item)
		}
	}
}

func TestAFailureSaysWhoWasToldAndWhen(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.options.Zone = time.UTC
	h := fx.handler()
	_, failure := needItem(t, h, "failure")
	if failure.CreatedAt != "2026-11-01T04:40:00Z" {
		t.Fatalf("created_at = %q, want the attempt's ended_at", failure.CreatedAt)
	}
	if want := "No worker runs for t2. s1 has not been told yet."; failure.Next != want {
		t.Fatalf("next before the wake = %q, want %q", failure.Next, want)
	}
	ctx := context.Background()
	events, err := fx.st.EventsAfter(ctx, 0, []string{"attempt.failed"}, 10)
	if err != nil || len(events) == 0 {
		t.Fatalf("no failed event: %v", err)
	}
	var seq int64
	for _, e := range events {
		if strings.HasPrefix(e.Detail, "a2: ") {
			seq = e.Seq
		}
	}
	if seq == 0 {
		t.Fatalf("no a2 failure in %+v", events)
	}
	if err := fx.st.AdvanceWakeCursor(ctx, 1, seq); err != nil {
		t.Fatal(err)
	}
	_, failure = needItem(t, h, "failure")
	if want := "No worker runs for t2. s1 was told at 04:40 and has not started another one."; failure.Next != want {
		t.Fatalf("next after the wake = %q, want %q", failure.Next, want)
	}
	if _, err := fx.st.EndSupervisor(ctx, 1, state.AttemptStopped, "test"); err != nil {
		t.Fatal(err)
	}
	_, failure = needItem(t, h, "failure")
	if want := "No worker runs for t2. s1 was told at 04:40 and is not running."; failure.Next != want {
		t.Fatalf("next after the supervisor ended = %q, want %q", failure.Next, want)
	}
	_, decision := needItem(t, h, "decision")
	if decision.Next != "" {
		t.Fatalf("decision carries next %q", decision.Next)
	}
	ended := apiFixture(t, func() time.Time { return frozen })
	ended.options.Zone = time.UTC
	if _, err := ended.st.EndSupervisor(ctx, 1, state.AttemptStopped, "test"); err != nil {
		t.Fatal(err)
	}
	_, failure = needItem(t, ended.handler(), "failure")
	if want := "No worker runs for t2. No supervisor is running."; failure.Next != want {
		t.Fatalf("next with an ended, untold supervisor = %q, want %q", failure.Next, want)
	}
	noSup := newFixture(t)
	noSup.st = openNow(t, "f00000000e0aa")
	noSup.options.Now = func() time.Time { return frozen }
	noSup.options.Controls = true
	noSup.options.Base = ""
	noSup.options.Tick = apiTick
	apiSeed(t, noSup)
	_, failure = needItem(t, noSup.handler(), "failure")
	if want := "No worker runs for t2. No supervisor is running."; failure.Next != want {
		t.Fatalf("next with no supervisor = %q, want %q", failure.Next, want)
	}
}

func TestAPIStatusCountsWhatClearedToday(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	_, before := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if before.Needs.ClearedToday != 0 {
		t.Fatalf("cleared_today before any answer = %d", before.Needs.ClearedToday)
	}
	apiPost(t, h, "/api/v1/report/r1/ack", nil, token, true)
	apiPost(t, h, "/api/v1/decision/d1/answer", map[string]string{"choice": "1. Yes, keep it"}, token, true)
	_, after := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if after.Needs.ClearedToday != 2 {
		t.Fatalf("cleared_today = %d, want the ack and the answer", after.Needs.ClearedToday)
	}
	ctx := context.Background()
	if err := fx.st.NoteSupervisor(ctx, 1, "keys", "s1: enter"); err != nil {
		t.Fatal(err)
	}
	if err := fx.st.NoteAttempt(ctx, 1, "keys", "enter"); err != nil {
		t.Fatal(err)
	}
	if err := fx.st.NoteAttempt(ctx, 1, "blocked", "Allow Bash?"); err != nil {
		t.Fatal(err)
	}
	_, all := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if all.Needs.ClearedToday != 4 {
		t.Fatalf("cleared_today = %d, want the ack, the answer, a supervisor key press and a worker key press (a blocked note is not a clearing)", all.Needs.ClearedToday)
	}
	nextDay := time.Date(frozen.Year(), frozen.Month(), frozen.Day()+1, 0, 1, 0, 0, frozen.Location())
	fx.options.Now = func() time.Time { return nextDay }
	_, tomorrow := apiInto[board.APIStatus](t, fx.handler(), "/api/v1/status")
	if tomorrow.Needs.ClearedToday != 0 {
		t.Fatalf("cleared_today just after midnight = %d, want 0 though the answers are under 24h old", tomorrow.Needs.ClearedToday)
	}
}

func TestAPIStatusCursorChangesAtLocalMidnight(t *testing.T) {
	now := frozen
	fx := apiFixture(t, func() time.Time { return now })
	h := fx.handler()
	apiPost(t, h, "/api/v1/report/r1/ack", nil, token, true)
	env, today := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if today.Needs.ClearedToday != 1 {
		t.Fatalf("cleared_today = %d, want the ack", today.Needs.ClearedToday)
	}
	if rec := request(h, "GET", "/api/v1/status?since="+env.Cursor, nil, true); rec.Code != http.StatusNotModified {
		t.Fatalf("same day, same data = %d, want 304", rec.Code)
	}
	now = time.Date(frozen.Year(), frozen.Month(), frozen.Day()+1, 0, 1, 0, 0, frozen.Location())
	var rec *httptest.ResponseRecorder
	for range 50 {
		if rec = request(h, "GET", "/api/v1/status?since="+env.Cursor, nil, true); rec.Code == http.StatusOK {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("after midnight the old cursor still answers %d, want the new count", rec.Code)
	}
	_, tomorrow := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if tomorrow.Needs.ClearedToday != 0 {
		t.Fatalf("cleared_today after midnight = %d, want 0", tomorrow.Needs.ClearedToday)
	}
}

func TestARemindedAttemptNeedsYouOnlyWhenTheReminderFailed(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.panes = map[string]string{"3": "idle"}
	ctx := context.Background()
	if _, _, err := fx.st.RecordQuiet(ctx, 3, ""); err != nil {
		t.Fatal(err)
	}
	if err := fx.st.NoteAttempt(ctx, 3, "blocked", "a question"); err != nil {
		t.Fatal(err)
	}
	if _, _, reminded, err := fx.st.RecordTurnEnd(ctx, 3, "", true); err != nil || !reminded {
		t.Fatalf("RecordTurnEnd = %v, %v", reminded, err)
	}
	quiet := func() bool {
		_, st := apiInto[board.APIStatus](t, fx.handler(), "/api/v1/status")
		return slices.ContainsFunc(st.Needs.Items, func(n board.APINeed) bool { return n.Ref == "a3" && n.Kind == "quiet" })
	}
	if quiet() {
		t.Fatal("an attempt with a reminder under way needs you")
	}
	if err := fx.st.EndReminder(ctx, 3, 0, "not sent: Luvus refused it"); err != nil {
		t.Fatal(err)
	}
	if !quiet() {
		t.Fatal("an attempt whose reminder failed does not need you")
	}
}

func TestASilentWorkerOnASpareThatIsOffNeedsYou(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.panes = map[string]string{"spare": "idle"}
	ctx := t.Context()
	task, err := fx.st.AddTask(ctx, "hand", "Round the cart total", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.SetAccountSpare(ctx, "claude", "side"); err != nil {
		t.Fatal(err)
	}
	a, err := fx.st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "claude", Model: "sonnet", Effort: "medium", Account: "side", Spare: true, Argv: []string{"/bin/claude", "brief"}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t1", PaneID: "spare", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.SetAccountSpare(ctx, "claude", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, reminded, err := fx.st.RecordTurnEnd(ctx, a.ID, "", true); err != nil || reminded {
		t.Fatalf("RecordTurnEnd = %v, %v", reminded, err)
	}
	_, st := apiInto[board.APIStatus](t, fx.handler(), "/api/v1/status")
	if !slices.ContainsFunc(st.Needs.Items, func(n board.APINeed) bool { return n.Ref == state.AttemptRef(a.ID) && n.Kind == "quiet" }) {
		t.Fatalf("no quiet item for %s: %+v", state.AttemptRef(a.ID), st.Needs.Items)
	}
}

func TestTheMissingSupervisorStaysListedBehindFiftyFailures(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := t.Context()
	sup, ok, err := fx.st.LatestSupervisor(ctx)
	if err != nil || !ok {
		t.Fatalf("latest supervisor: %v", err)
	}
	if _, err := fx.st.EndSupervisor(ctx, sup.ID, state.AttemptStopped, "test"); err != nil {
		t.Fatal(err)
	}
	for i := range 49 {
		task := active(t, fx.st, fmt.Sprintf("Task %d", i))
		a, err := fx.st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "claude", Model: "sonnet", Argv: []string{"/bin/claude", "brief"}}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fx.st.EndAttempt(ctx, a.ID, state.AttemptFailed, "test"); err != nil {
			t.Fatal(err)
		}
	}
	_, st := apiInto[board.APIStatus](t, fx.handler(), "/api/v1/status")
	n := st.Needs
	if len(n.Items) != 50 || n.More == 0 || n.Waiting != len(n.Items)+n.More {
		t.Fatalf("%d items, %d more, %d waiting: the list is not cut at 50", len(n.Items), n.More, n.Waiting)
	}
	if first, last := n.Items[0].Kind, n.Items[49].Kind; first != "failure" || last != "nosup" {
		t.Errorf("the list runs from %q to %q, want failure to nosup", first, last)
	}
	if n.WorstWord != "failed" || n.WorstCount != 50 {
		t.Errorf("the worst is %d %q, want 50 failed", n.WorstCount, n.WorstWord)
	}
}
