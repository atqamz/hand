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
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/state"
)

func TestAPISession(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	env, sess := apiInto[board.APISession](t, h, "/api/v1/session")
	if sess.CSRF != token || env.Cursor == "" {
		t.Fatalf("session = %+v, cursor %q", sess, env.Cursor)
	}
	testAPIError(t, request(h, "GET", "/api/v1/session", nil, false), http.StatusUnauthorized, "unauthorized")
}

func TestAPIAnswerDecision(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	rec := apiPost(t, h, "/api/v1/decision/d1/answer",
		map[string]string{"choice": "1. Yes, keep it", "note": "the docs keep the old name"}, token, true)
	env, got := apiBody[board.APIDecisionDetail](t, rec)
	if env.Cursor == "" || env.Version != 1 || env.Fleet.Name != "golden" {
		t.Fatalf("envelope = %+v", env)
	}
	if got.Decision.Status != "answered" || got.Decision.Answer != "1. Yes, keep it\n\nthe docs keep the old name" ||
		got.Decision.AnsweredBy != "operator (desktop)" || got.Decision.ClosedAt == "" {
		t.Fatalf("decision = %+v", got.Decision)
	}
	if len(got.Options) != 2 || got.Task.Ref != "t1" || got.Body == "" {
		t.Fatalf("detail = %+v", got)
	}
	_, again := apiInto[board.APIDecisionDetail](t, h, "/api/v1/decision/d1")
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(again)
	if !bytes.Equal(a, b) {
		t.Fatalf("the mutation and the GET disagree:\n%s\n%s", a, b)
	}
}

func TestAPIAnswerMultiDecision(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	ctx := context.Background()
	d, err := fx.st.AskMulti(ctx, 1, "Pick any?\n\n1. First — one\n2. Second — two\n3. Other — write one")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/decision/" + state.DecisionRef(d.ID) + "/answer"
	_, detail := apiInto[board.APIDecisionDetail](t, h, "/api/v1/decision/"+state.DecisionRef(d.ID))
	if !detail.Decision.Multi {
		t.Fatalf("multi decision = %+v", detail.Decision)
	}
	testAPIError(t, apiPost(t, h, path, map[string]any{"choices": []string{}}, token, true), http.StatusBadRequest, "bad_request")
	testAPIError(t, apiPost(t, h, path, map[string]any{"choices": []string{"9. Missing"}}, token, true), http.StatusBadRequest, "bad_request")
	testAPIError(t, apiPost(t, h, path, map[string]any{"choices": []string{"3. Other"}}, token, true), http.StatusBadRequest, "bad_request")
	gotRes := apiPost(t, h, path, map[string]any{"choices": []string{"2. Second", "1. First", "2. Second"}, "note": "both"}, token, true)
	_, got := apiBody[board.APIDecisionDetail](t, gotRes)
	if got.Decision.Status != "answered" || got.Decision.Answer != "2. Second; 1. First\n\nboth" || !got.Decision.Multi {
		t.Fatalf("decision = %+v", got.Decision)
	}

	noNote, err := fx.st.AskMulti(ctx, 1, "Pick any?\n\n1. First\n2. Second")
	if err != nil {
		t.Fatal(err)
	}
	_, bare := apiBody[board.APIDecisionDetail](t, apiPost(t, h, "/api/v1/decision/"+state.DecisionRef(noNote.ID)+"/answer", map[string]any{"choices": []string{"1. First"}}, token, true))
	if bare.Decision.Answer != "1. First" {
		t.Fatalf("a multi answer without a note = %q", bare.Decision.Answer)
	}

	testAPIError(t, apiPost(t, h, "/api/v1/decision/d1/answer", map[string]any{"choice": "", "note": ""}, token, true), http.StatusBadRequest, "bad_request")
	testAPIError(t, apiPost(t, h, "/api/v1/decision/d1/answer", map[string]any{"choices": []string{"1. Yes, keep it", "2. No, rename it"}}, token, true), http.StatusBadRequest, "bad_request")
	testAPIError(t, apiPost(t, h, "/api/v1/decision/d1/answer", map[string]any{"choices": []string{"9. Missing"}}, token, true), http.StatusBadRequest, "bad_request")
	_, single := apiBody[board.APIDecisionDetail](t, apiPost(t, h, "/api/v1/decision/d1/answer", map[string]any{"choices": []string{"1. Yes, keep it"}}, token, true))
	if single.Decision.Status != "answered" || single.Decision.Answer != "1. Yes, keep it" || single.Decision.Multi {
		t.Fatalf("single decision = %+v", single.Decision)
	}
}

func TestAPIDecisionCarriesItsMergeApproval(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	head := "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d"
	pr := state.PRApproval{URL: "https://github.com/acme/app/pull/7", Head: head, Checks: state.ChecksRed, Approve: "1", Override: true}
	if _, err := fx.st.AskPR(context.Background(), 1, "Merge #7?\n\n1. Merge\n2. Hold", pr); err != nil {
		t.Fatal(err)
	}
	_, got := apiInto[board.APIDecisionDetail](t, h, "/api/v1/decision/d2")
	want := &board.APIPR{URL: pr.URL, Commit: head[:7], Checks: "red", Approve: "1", Override: true}
	if got.Decision.PR == nil || *got.Decision.PR != *want {
		t.Fatalf("pr = %+v, want %+v", got.Decision.PR, want)
	}
	rec := request(h, "GET", "/api/v1/decision/d1", nil, true)
	if strings.Contains(rec.Body.String(), `"pr"`) {
		t.Fatalf("a decision with no merge approval carries a pr: %s", rec.Body.String())
	}
	env, done := apiBody[board.APIDecisionDetail](t, apiPost(t, h, "/api/v1/decision/d2/answer", map[string]any{"note": "yes"}, token, true))
	if done.Decision.Answer != "yes" || !strings.Contains(env.Warn, `approves no merge: the answer "1. Merge" would`) {
		t.Fatalf("answer = %q, warn = %q", done.Decision.Answer, env.Warn)
	}
}

func TestAPIATappedOptionApprovesItsMerge(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	pr := state.PRApproval{URL: "https://github.com/acme/app/pull/7", Head: "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d", Checks: state.ChecksGreen, Approve: "1"}
	for name, line := range map[string]string{
		"markdown":               "1. **Merge** `#7` — land it",
		"a long line":            "1. Merge " + strings.Repeat("the change that the review found clean ", 6),
		"recommended":            "1. Merge (recommended)",
		"recommended in capital": "1) Merge - land it (Recommended)",
		"windows line ends":      "1. Merge (recommended)\r\n2. Hold\r",
		"no-break spaces":        "1. Merge\u00a0#7\u00a0—\u00a0land it",
		"no-break space at end":  "1. Merge\u00a0 — land it",
		"narrow space":           "1. Merge\u202f#7",
		"en dash":                "1. Merge – land it",
		"other dashes":           "1. Merge ‑ land ― it",
		"quotes and backslashes": `1. Merge "#7" \o/ <b>&amp;`,
	} {
		d, err := fx.st.AskPR(context.Background(), 1, "Merge #7?\n\n"+line+"\n2. Hold", pr)
		if err != nil {
			t.Fatal(err)
		}
		path := "/api/v1/decision/" + state.DecisionRef(d.ID)
		_, shown := apiInto[board.APIDecisionDetail](t, h, path)
		env, done := apiBody[board.APIDecisionDetail](t, apiPost(t, h, path+"/answer", map[string]any{"choice": shown.Options[0].Value, "note": ""}, token, true))
		stored, err := fx.st.Decision(context.Background(), d.ID)
		if err != nil {
			t.Fatal(err)
		}
		if env.Warn != "" || !stored.Approves() {
			t.Errorf("%s: tapped %q, stored %q, warn = %q", name, shown.Options[0].Value, done.Decision.Answer, env.Warn)
		}
	}
}

func TestAPIANoteApprovesNoMerge(t *testing.T) {
	fx := apiInboxFixture(t)
	h := fx.handler()
	rec := apiUpload(h, "file", "do not merge.png", pngBytes, token, true)
	_, file := apiBody[board.APIInboxFile](t, rec)
	files := []string{file.Name}
	pr := state.PRApproval{URL: "https://github.com/acme/app/pull/7", Head: "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d", Checks: state.ChecksGreen, Approve: "1"}
	for name, c := range map[string]struct {
		choice, note    string
		files           []string
		approves, noted bool
	}{
		"the pick alone":               {choice: "1. Merge", approves: true},
		"a note":                       {choice: "1. Merge", note: "not yet", noted: true},
		"a blank note":                 {choice: "1. Merge", note: " \u00a0\n ", approves: true},
		"a file alone":                 {choice: "1. Merge", files: files, approves: true},
		"a file and words":             {choice: "1. Merge", note: "not yet", files: files, noted: true},
		"a file and its typed marker":  {choice: "1. Merge", note: "[attachment 1]", files: files, noted: true},
		"a file line typed by hand":    {choice: "1. Merge", note: "[image 1: /fleet/inbox/shot.png]", noted: true},
		"words inside the choice":      {choice: "1. Merge\nnot yet", noted: true},
		"words in the choice, a file":  {choice: "1. Merge\nnot yet", files: files, noted: true},
		"the other option with a note": {choice: "2. Hold", note: "until CI"},
		"words without a pick":         {note: "1. Merge\nnot yet", noted: true},
		"a file without a pick":        {files: files},
	} {
		d, err := fx.st.AskPR(context.Background(), 1, "Merge #7?\n\n1. Merge\n2. Hold", pr)
		if err != nil {
			t.Fatal(err)
		}
		path := "/api/v1/decision/" + state.DecisionRef(d.ID)
		env, done := apiBody[board.APIDecisionDetail](t, apiPost(t, h, path+"/answer", map[string]any{"choice": c.choice, "note": c.note, "attachments": c.files}, token, true))
		stored, err := fx.st.Decision(context.Background(), d.ID)
		if err != nil {
			t.Fatal(err)
		}
		if stored.Approves() != c.approves || (env.Warn == "") != c.approves || done.Decision.PR.NoteBelow != c.noted {
			t.Errorf("%s: stored %q, approves %v, note_below %v, warn %q", name, stored.Answer, stored.Approves(), done.Decision.PR.NoteBelow, env.Warn)
		}
		if c.noted && !strings.Contains(env.Warn, `a note is below the picked option: the answer "1. Merge" with no note would`) {
			t.Errorf("%s: warn = %q", name, env.Warn)
		}
	}
}

func TestAPIAnswerRefusals(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	path := "/api/v1/decision/d1/answer"
	body := map[string]string{"choice": "1. Yes, keep it"}
	testAPIError(t, apiPost(t, h, path, body, "", false), http.StatusUnauthorized, "unauthorized")
	csrf := testAPIError(t, apiPost(t, h, path, body, "", true), http.StatusForbidden, "csrf_required")
	if strings.Contains(csrf.Message, "/") {
		t.Fatalf("the CSRF refusal names a path: %q", csrf.Message)
	}
	testAPIError(t, apiPost(t, h, path, body, "wrong", true), http.StatusForbidden, "csrf_required")
	testAPIError(t, apiPost(t, h, "/api/v1/decision/d999/answer", body, token, true), http.StatusNotFound, "not_found")
	testAPIError(t, apiPost(t, h, path, map[string]string{"choice": " ", "note": " "}, token, true), http.StatusBadRequest, "bad_request")

	for _, raw := range []string{
		"{",
		`{"choice":"1. Yes, keep it"} {}`,
		`{"choice":"1. Yes, keep it"} trailing`,
		`{"choice":"1. Yes, keep it","note":"` + strings.Repeat("x", 70<<10) + `"}`,
	} {
		testAPIError(t, apiPostRaw(t, h, path, raw, token, true), http.StatusBadRequest, "bad_request")
	}
	_, still := apiInto[board.APIDecisionDetail](t, h, "/api/v1/decision/d1")
	if still.Decision.Status != "open" {
		t.Fatalf("a refused body changed the decision: %s", still.Decision.Status)
	}

	d, err := fx.st.Ask(context.Background(), 1, "Which name?\n\n1. Yes\n2. Other — write it")
	if err != nil {
		t.Fatal(err)
	}
	other := "/api/v1/decision/" + state.DecisionRef(d.ID) + "/answer"
	testAPIError(t, apiPost(t, h, other, map[string]string{"choice": "2. Other"}, token, true), http.StatusBadRequest, "bad_request")
	if got := apiPost(t, h, other, map[string]string{"choice": "2. Other", "note": "mine"}, token, true); got.Code != http.StatusOK {
		t.Fatalf("an other answer with a note = %d:\n%s", got.Code, got.Body.String())
	}

	if got := apiPost(t, h, path, body, token, true); got.Code != http.StatusOK {
		t.Fatalf("the first answer = %d:\n%s", got.Code, got.Body.String())
	}
	conflict := testAPIError(t, apiPost(t, h, path, body, token, true), http.StatusConflict, "conflict")
	if strings.Contains(conflict.Message, "/") {
		t.Fatalf("the conflict names a path: %q", conflict.Message)
	}

	method := apiPost(t, h, "/api/v1/status", nil, token, true)
	testAPIError(t, method, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := method.Header().Get("Allow"); got != "GET, HEAD" {
		t.Fatalf("405 Allow = %q", got)
	}
	put := httptest.NewRequest("PUT", "/api/v1/status", nil)
	put.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, put)
	testAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
		t.Fatalf("PUT /api/v1/status Allow = %q", got)
	}
	putAction := httptest.NewRequest("PUT", path, nil)
	putAction.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, putAction)
	testAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "POST" {
		t.Fatalf("PUT %s Allow = %q", path, got)
	}
}

func TestAPIAllowsOnlyTheMethodsEachPathTakes(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	var paths []string
	takes := map[string][]string{}
	static := map[string]bool{}
	listed := map[string]bool{}
	for _, rt := range board.APIRoutes() {
		listed[rt.Method+" /api/v1"+rt.Path] = true
		if rt.Fallback {
			continue
		}
		path := "/api/v1" + strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(rt.Path, "{id}", "x1"), "{ref}", "x1"), "{name}", "x1"), "{path...}", "reports/x1")
		if _, ok := takes[path]; !ok {
			paths = append(paths, path)
		}
		takes[path] = append(takes[path], rt.Method)
		if rt.Path != "" && !strings.Contains(rt.Path, "{id}") && !strings.Contains(rt.Path, "{ref}") && !strings.Contains(rt.Path, "{name}") && !strings.Contains(rt.Path, "{path...}") {
			static[path] = true
		}
	}
	if len(paths) < 20 {
		t.Fatalf("the API lists %d paths: %q", len(paths), paths)
	}
	patterns, ok := h.(interface{ APIPatterns() []string })
	if !ok {
		t.Fatalf("the board does not report the API patterns it registers")
	}
	for _, pattern := range patterns.APIPatterns() {
		if !listed[pattern] {
			t.Fatalf("the board registers %q, which the API table lacks", pattern)
		}
	}
	slices.Sort(paths)
	for _, path := range paths {
		allow := "GET, HEAD"
		switch {
		case slices.Contains(takes[path], "POST") && slices.Contains(takes[path], "GET"):
			allow = "GET, HEAD, POST"
		case slices.Contains(takes[path], "POST"):
			allow = "POST"
		}
		for _, m := range []string{"GET", "HEAD", "POST", "PUT", "DELETE"} {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			req := httptest.NewRequest(m, path, nil).WithContext(ctx)
			req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			cancel()
			switch taken := slices.Contains(takes[path], m) || m == "HEAD" && slices.Contains(takes[path], "GET"); {
			case taken && rec.Code == http.StatusMethodNotAllowed:
				t.Fatalf("%s %s = 405: the router takes it, Allow = %q", m, path, rec.Header().Get("Allow"))
			case taken && static[path] && (m == "GET" || m == "HEAD") && rec.Code == http.StatusNotFound:
				t.Fatalf("%s %s = 404: the API table lists it, so the mux answers it", m, path)
			case taken:
			case m == "GET" || m == "HEAD":
				if rec.Code != http.StatusNotFound {
					t.Fatalf("%s %s = %d: the router answers it, but %q takes only %q", m, path, rec.Code, path, takes[path])
				}
			case rec.Code != http.StatusMethodNotAllowed:
				t.Fatalf("%s %s = %d: the router takes it, Allow = %q", m, path, rec.Code, allow)
			case rec.Header().Get("Allow") != allow:
				t.Fatalf("%s %s Allow = %q, want %q", m, path, rec.Header().Get("Allow"), allow)
			}
		}
	}
}

func TestAPIAckReport(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	rec := apiPost(t, h, "/api/v1/report/r1/ack", nil, token, true)
	env, got := apiBody[board.APIReportDetail](t, rec)
	if env.Cursor == "" || got.Report.AckedAt == "" || got.Report.AckedBy != "operator (desktop)" {
		t.Fatalf("report = %+v, cursor %q", got.Report, env.Cursor)
	}
	_, again := apiInto[board.APIReportDetail](t, h, "/api/v1/report/r1")
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(again)
	if !bytes.Equal(a, b) {
		t.Fatalf("the ack and the GET disagree:\n%s\n%s", a, b)
	}
	testAPIError(t, apiPost(t, h, "/api/v1/report/r1/ack", nil, "", false), http.StatusUnauthorized, "unauthorized")
	testAPIError(t, apiPost(t, h, "/api/v1/report/r1/ack", nil, "", true), http.StatusForbidden, "csrf_required")
	testAPIError(t, apiPost(t, h, "/api/v1/report/r999/ack", nil, token, true), http.StatusNotFound, "not_found")
	testAPIError(t, apiPost(t, h, "/api/v1/report/r1/ack", nil, token, true), http.StatusConflict, "conflict")
}

func TestAPIAReportWithoutAnAttemptHasNoAttemptRef(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := context.Background()
	task, err := fx.st.AddTask(ctx, "hand", "Paperwork", "")
	if err != nil {
		t.Fatal(err)
	}
	r, err := fx.st.AddTaskReport(ctx, task.ID, state.ReportDone, "Drafted")
	if err != nil {
		t.Fatal(err)
	}
	h := fx.handler()
	_, got := apiInto[board.APIReportDetail](t, h, "/api/v1/report/"+state.ReportRef(r.ID))
	if got.Report.Attempt != "" || got.Report.Task != state.TaskRef(task.ID) || got.Report.Summary != "Drafted" {
		t.Fatalf("report = %+v", got.Report)
	}
	_, status := apiInto[board.APIStatus](t, h, "/api/v1/status")
	found := false
	for _, it := range status.Needs.Items {
		if it.Report == state.ReportRef(r.ID) {
			found = true
			if it.Attempt != "" || it.Task != state.TaskRef(task.ID) {
				t.Fatalf("need = %+v", it)
			}
		}
	}
	if !found {
		t.Fatalf("no report need in %+v", status.Needs.Items)
	}
	rec := apiPost(t, h, "/api/v1/report/"+state.ReportRef(r.ID)+"/ack", nil, token, true)
	if _, acked := apiBody[board.APIReportDetail](t, rec); acked.Report.AckedAt == "" {
		t.Fatalf("ack = %+v", acked.Report)
	}
}

func TestAPISendMessage(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	var args []string
	fx.options.Control = func(ctx context.Context, call ...string) (string, error) {
		args = append([]string(nil), call...)
		if len(call) != 4 || call[0] != "supervisor" || call[1] != "send" || call[2] != "--text" {
			return "", fmt.Errorf("unexpected control call %q", call)
		}
		_, err := fx.st.AddSupervisorInput(ctx, call[3])
		return "", err
	}
	h := fx.handler()
	rec := apiPost(t, h, "/api/v1/message", map[string]string{"text": "hello\nworld"}, token, true)
	env, got := apiBody[board.APITimeline](t, rec)
	if want := []string{"supervisor", "send", "--text", "hello\nworld"}; !slices.Equal(args, want) {
		t.Fatalf("control called %q, want %q", args, want)
	}
	if env.Cursor == "" || env.Version != 1 || env.Fleet.Name != "golden" {
		t.Fatalf("envelope = %+v", env)
	}
	found := false
	for _, e := range got.Entries {
		if e.Role == "operator" && e.Text == "hello\nworld" && e.Queued {
			found = true
		}
	}
	if !found {
		t.Fatalf("the returned timeline has no queued message:\n%+v", got.Entries)
	}
	_, again := apiInto[board.APITimeline](t, h, "/api/v1/timeline")
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(again)
	if !bytes.Equal(a, b) {
		t.Fatalf("the mutation and the GET disagree:\n%s\n%s", a, b)
	}
}

func TestAPISendMessageRefusals(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	path := "/api/v1/message"
	body := map[string]string{"text": "hello"}
	testAPIError(t, apiPost(t, h, path, body, "", false), http.StatusUnauthorized, "unauthorized")
	csrf := testAPIError(t, apiPost(t, h, path, body, "", true), http.StatusForbidden, "csrf_required")
	if strings.Contains(csrf.Message, "/") {
		t.Fatalf("the CSRF refusal names a path: %q", csrf.Message)
	}
	testAPIError(t, apiPost(t, h, path, body, "wrong", true), http.StatusForbidden, "csrf_required")
	testAPIError(t, apiPost(t, h, path, map[string]string{"text": "   "}, token, true), http.StatusBadRequest, "bad_request")
	testAPIError(t, apiPost(t, h, path, map[string]string{"text": "\x1b[31mred"}, token, true), http.StatusBadRequest, "bad_request")
	for _, raw := range []string{
		"",
		"{",
		`{"text":"hello"} {}`,
		`{"text":"hello"} trailing`,
		`{"text":"` + strings.Repeat("x", 70<<10) + `"}`,
		"{\"text\":\"a\xffb\"}",
		`{"text":"\ud800"}`,
		`{"text":"\udc00"}`,
		`{"text":"\ud800x"}`,
		`{"text":5}`,
	} {
		testAPIError(t, apiPostRaw(t, h, path, raw, token, true), http.StatusBadRequest, "bad_request")
	}
	if got := fx.called(); len(got) != 0 {
		t.Fatalf("a refused message reached the supervisor: %q", got)
	}

	fx.options.Control = func(context.Context, ...string) (string, error) {
		return "", fmt.Errorf("cannot send from /home/me/fleet: the supervisor is gone")
	}
	h = fx.handler()
	err := testAPIError(t, apiPost(t, h, path, body, token, true), http.StatusInternalServerError, "internal")
	if strings.Contains(err.Message, "/") {
		t.Fatalf("the send error names a path: %q", err.Message)
	}
	if !strings.Contains(err.Message, "the supervisor is gone") {
		t.Fatalf("the send error dropped its message: %q", err.Message)
	}

	ctl := board.New(fx.st, token, board.Options{Controls: true})
	testAPIError(t, apiPost(t, ctl, path, body, token, true), http.StatusForbidden, "forbidden")

	put := httptest.NewRequest("PUT", path, nil)
	put.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, put)
	testAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "POST" {
		t.Fatalf("PUT %s Allow = %q", path, got)
	}
}

func TestAPISendMessageKeepsAValidSurrogatePair(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	var got string
	fx.options.Control = func(ctx context.Context, call ...string) (string, error) {
		got = call[3]
		_, err := fx.st.AddSupervisorInput(ctx, call[3])
		return "", err
	}
	h := fx.handler()
	apiBody[board.APITimeline](t, apiPostRaw(t, h, "/api/v1/message", `{"text":"\ud83d\ude00 hi"}`, token, true))
	if got != "😀 hi" {
		t.Fatalf("the supervisor got %q", got)
	}
	apiBody[board.APITimeline](t, apiPostRaw(t, h, "/api/v1/message", `{"text":"\\ud800"}`, token, true))
	if got != `\ud800` {
		t.Fatalf("the supervisor got %q for an escaped backslash", got)
	}
}

func TestAPISendMessageIsAcceptedWhenTheTimelineCannotBeRead(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fx.options.Control = func(_ context.Context, call ...string) (string, error) {
		if _, err := fx.st.AddSupervisorInput(context.Background(), call[3]); err != nil {
			return "", err
		}
		cancel()
		return "", nil
	}
	req := httptest.NewRequest("POST", "/api/v1/message", strings.NewReader(`{"text":"hello"}`))
	req = req.WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Hand-CSRF", token)
	req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	rec := httptest.NewRecorder()
	fx.handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/message = %d:\n%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Version int             `json:"version"`
		Fleet   board.APIFleet  `json:"fleet"`
		Cursor  string          `json:"cursor"`
		Warn    string          `json:"warn"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	var data struct {
		Accepted bool `json:"accepted"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil || !data.Accepted {
		t.Fatalf("data = %s, err %v", env.Data, err)
	}
	if env.Cursor == "" || env.Fleet.Name != "golden" {
		t.Fatalf("envelope = %+v", env)
	}
	if !strings.HasPrefix(env.Warn, "the message was sent, but the conversation could not be read: ") || !strings.HasSuffix(env.Warn, "; refresh to see it") {
		t.Fatalf("warn = %q", env.Warn)
	}
	if header := apiUnescape(t, rec, "X-Hand-Warn"); header != env.Warn {
		t.Fatalf("X-Hand-Warn = %q, JSON warn = %q", header, env.Warn)
	}
	pending, err := fx.st.PendingSupervisorInputs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Body != "hello" {
		t.Fatalf("pending = %+v", pending)
	}
}

func TestAPISupervisorControls(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	var calls [][]string
	fx.options.Control = func(_ context.Context, call ...string) (string, error) {
		calls = append(calls, append([]string(nil), call...))
		return "", nil
	}
	h := fx.handler()
	for _, c := range []struct {
		action string
		body   any
		want   []string
	}{
		{"start", nil, []string{"supervisor", "start"}},
		{"resume", nil, []string{"supervisor", "resume"}},
		{"stop", map[string]string{"ref": "s1"}, []string{"supervisor", "stop", "--expect", "s1"}},
		{"interrupt", map[string]string{"ref": "s1"}, []string{"supervisor", "interrupt", "--expect", "s1"}},
		{"force", map[string]string{"ref": "s1"}, []string{"supervisor", "force", "--expect", "s1"}},
	} {
		rec := apiPost(t, h, "/api/v1/supervisor/"+c.action, c.body, token, true)
		env, got := apiBody[board.APIStatus](t, rec)
		if env.Cursor == "" || env.Version != 1 || env.Fleet.Name != "golden" {
			t.Fatalf("%s envelope = %+v", c.action, env)
		}
		if len(calls) == 0 || !slices.Equal(calls[len(calls)-1], c.want) {
			t.Fatalf("%s called %q, want %q", c.action, calls, c.want)
		}
		_, again := apiInto[board.APIStatus](t, h, "/api/v1/status")
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(again)
		if !bytes.Equal(a, b) {
			t.Fatalf("%s and the GET disagree:\n%s\n%s", c.action, a, b)
		}
	}
	if len(calls) != 5 {
		t.Fatalf("controls called %q", calls)
	}
}

func TestAPISupervisorControlIsAcceptedWhenTheStatusCannotBeRead(t *testing.T) {
	for _, c := range []struct {
		name, path, body string
	}{
		{"interrupt", "/api/v1/supervisor/interrupt", `{"ref":"s1"}`},
		{"keys", "/api/v1/supervisor/keys", `{"keys":["enter"],"revision":7,"digest":"0123456789abcdef0123456789abcdef","after":0,"ref":"s1"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := apiFixture(t, func() time.Time { return frozen })
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			fx.options.Control = func(context.Context, ...string) (string, error) {
				cancel()
				return "", nil
			}
			req := httptest.NewRequest("POST", c.path, strings.NewReader(c.body))
			req = req.WithContext(ctx)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Hand-CSRF", token)
			req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
			rec := httptest.NewRecorder()
			fx.handler().ServeHTTP(rec, req)
			env, got := apiBody[struct {
				Accepted bool `json:"accepted"`
			}](t, rec)
			if !got.Accepted || env.Cursor == "" || env.Fleet.Name != "golden" {
				t.Fatalf("answer = %+v, envelope = %+v", got, env)
			}
			if !strings.HasPrefix(env.Warn, "the action went through, but the status could not be read: ") || !strings.HasSuffix(env.Warn, "; refresh to see it") {
				t.Fatalf("warn = %q", env.Warn)
			}
			if env.Receipt == "" {
				t.Fatal("an applied control carries no receipt")
			}
			if header := apiUnescape(t, rec, "X-Hand-Warn"); header != env.Warn {
				t.Fatalf("X-Hand-Warn = %q, JSON warn = %q", header, env.Warn)
			}
		})
	}
}

func TestAControlsWarningStaysAheadOfTheUnreadCaveat(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	warn := "claude model acme-opus is not an alias (opus, sonnet, haiku, fable) or a claude-* name, and Claude Code lists no models; starting anyway"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fx.options.Control = func(context.Context, ...string) (string, error) {
		cancel()
		return warn, nil
	}
	req := httptest.NewRequest("POST", "/api/v1/supervisor/interrupt", strings.NewReader(`{"ref":"s1"}`))
	req = req.WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Hand-CSRF", token)
	req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	rec := httptest.NewRecorder()
	fx.handler().ServeHTTP(rec, req)
	env, got := apiBody[struct {
		Accepted bool `json:"accepted"`
	}](t, rec)
	if !got.Accepted {
		t.Fatalf("answer = %+v", got)
	}
	if want := warn + "; the action went through, but the status could not be read: "; !strings.HasPrefix(env.Warn, want) || !strings.HasSuffix(env.Warn, "; refresh to see it") {
		t.Fatalf("warn = %q, want %q…", env.Warn, want)
	}
	if header := apiUnescape(t, rec, "X-Hand-Warn"); header != env.Warn {
		t.Fatalf("X-Hand-Warn = %q, JSON warn = %q", header, env.Warn)
	}
}

func TestAResumeItemsSupervisorCarriesItsEndTime(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	ctx := context.Background()
	sup, ok, err := fx.st.LatestSupervisor(ctx)
	if err != nil || !ok {
		t.Fatalf("latest supervisor: %v", err)
	}
	ended, err := fx.st.EndSupervisor(ctx, sup.ID, state.AttemptInterrupted, "test")
	if err != nil {
		t.Fatal(err)
	}
	h := fx.handler()
	_, st := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if st.Supervisor == nil || st.Supervisor.EndedAt != ended.EndedAt || st.Supervisor.EndedAt == "" {
		t.Fatalf("supervisor = %+v, want ended_at %q", st.Supervisor, ended.EndedAt)
	}
	var resume *board.APINeed
	for i := range st.Needs.Items {
		if st.Needs.Items[i].Kind == "resume" {
			resume = &st.Needs.Items[i]
		}
	}
	if resume == nil || resume.Ref != st.Supervisor.Ref {
		t.Fatalf("resume item = %+v, supervisor = %+v", resume, st.Supervisor)
	}
	var root struct {
		Data struct {
			Supervisor map[string]json.RawMessage `json:"supervisor"`
		} `json:"data"`
	}
	rec := request(h, "GET", "/api/v1/status", nil, true)
	if err := json.Unmarshal(rec.Body.Bytes(), &root); err != nil {
		t.Fatal(err)
	}
	if _, ok := root.Data.Supervisor["ended_at"]; !ok {
		t.Fatalf("a resume item's supervisor has no ended_at: %s", rec.Body.String())
	}
	running := apiFixture(t, func() time.Time { return frozen })
	rec = request(running.handler(), "GET", "/api/v1/status", nil, true)
	var plain struct {
		Data struct {
			Supervisor map[string]json.RawMessage `json:"supervisor"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &plain); err != nil {
		t.Fatal(err)
	}
	if _, ok := plain.Data.Supervisor["ended_at"]; ok {
		t.Fatalf("a running supervisor carries ended_at: %s", rec.Body.String())
	}
}

func TestAPISupervisorControlRefusals(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	h := fx.handler()
	body := func(action string) any {
		if action == "stop" || action == "interrupt" || action == "force" {
			return map[string]string{"ref": "s1"}
		}
		return nil
	}
	for _, action := range []string{"start", "resume", "stop", "interrupt", "force"} {
		path := "/api/v1/supervisor/" + action
		testAPIError(t, apiPost(t, h, path, body(action), "", false), http.StatusUnauthorized, "unauthorized")
		csrf := testAPIError(t, apiPost(t, h, path, body(action), "", true), http.StatusForbidden, "csrf_required")
		if strings.Contains(csrf.Message, "/") {
			t.Fatalf("%s CSRF refusal names a path: %q", action, csrf.Message)
		}
		testAPIError(t, apiPost(t, h, path, body(action), "wrong", true), http.StatusForbidden, "csrf_required")
		if got := apiPost(t, h, path, body(action), token, true); got.Code != http.StatusOK {
			t.Fatalf("%s = %d:\n%s", action, got.Code, got.Body.String())
		}
	}
	for _, action := range []string{"stop", "interrupt", "force"} {
		path := "/api/v1/supervisor/" + action
		before := len(fx.called())
		for _, bad := range []any{
			nil,
			map[string]string{},
			map[string]string{"ref": ""},
			map[string]string{"ref": "s0"},
			map[string]string{"ref": "1"},
			map[string]string{"ref": "s1x"},
		} {
			testAPIError(t, apiPost(t, h, path, bad, token, true), http.StatusBadRequest, "bad_request")
		}
		for _, raw := range []string{`{"ref":"s1"} {}`, `{"ref":"s1"} trailing`} {
			testAPIError(t, apiPostRaw(t, h, path, raw, token, true), http.StatusBadRequest, "bad_request")
		}
		if got := len(fx.called()); got != before {
			t.Fatalf("%s ran a refused request: %q", action, fx.called())
		}
	}

	fx.fail = fmt.Errorf("%w: supervisor s1 is not running", state.ErrConflict)
	for _, action := range []string{"stop", "interrupt", "force"} {
		conflict := testAPIError(t, apiPost(t, h, "/api/v1/supervisor/"+action, body(action), token, true), http.StatusConflict, "conflict")
		if strings.Contains(conflict.Message, "/") {
			t.Fatalf("%s conflict names a path: %q", action, conflict.Message)
		}
	}
	fx.fail = fmt.Errorf("%w: there is no supervisor to resume", state.ErrNotFound)
	testAPIError(t, apiPost(t, h, "/api/v1/supervisor/resume", nil, token, true), http.StatusNotFound, "not_found")
	fx.fail = fmt.Errorf("cannot stop from /home/me/fleet: the supervisor is gone")
	err := testAPIError(t, apiPost(t, h, "/api/v1/supervisor/stop", body("stop"), token, true), http.StatusInternalServerError, "internal")
	if strings.Contains(err.Message, "/") || !strings.Contains(err.Message, "the supervisor is gone") {
		t.Fatalf("control error = %q", err.Message)
	}
	testAPIError(t, request(h, "GET", "/api/v1/supervisor/nope", nil, true), http.StatusNotFound, "not_found")
	testAPIError(t, apiPost(t, h, "/api/v1/supervisor/nope", nil, token, true), http.StatusMethodNotAllowed, "method_not_allowed")
	put := httptest.NewRequest("PUT", "/api/v1/supervisor/stop", nil)
	put.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, put)
	testAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "POST" {
		t.Fatalf("PUT /api/v1/supervisor/stop Allow = %q", got)
	}

	ctl := board.New(fx.st, token, board.Options{Controls: true})
	testAPIError(t, apiPost(t, ctl, "/api/v1/supervisor/stop", body("stop"), token, true), http.StatusForbidden, "forbidden")

	fresh := newFixture(t)
	testAPIError(t, apiPost(t, fresh.handler(), "/api/v1/supervisor/start", nil, token, true), http.StatusConflict, "conflict")
}

func TestAPISupervisorKeys(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.status = "blocked"
	fx.screen = "Allow Bash?\n❯ 1. Yes\n  2. No"
	var args []string
	var callErr error
	fx.options.Control = func(_ context.Context, call ...string) (string, error) {
		args = append([]string(nil), call...)
		return "", callErr
	}
	h := fx.handler()
	_, st := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if st.Supervisor == nil || !st.Supervisor.Blocked || st.Supervisor.Keys == nil {
		t.Fatalf("supervisor = %+v", st.Supervisor)
	}
	keys := st.Supervisor.Keys
	if keys.Revision != 7 || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(keys.Digest) || keys.Pressed != 0 {
		t.Fatalf("keys = %+v", keys)
	}
	body := map[string]any{"keys": []string{"down", "enter"}, "revision": keys.Revision, "digest": keys.Digest, "after": keys.Pressed, "ref": "s1"}
	rec := apiPost(t, h, "/api/v1/supervisor/keys", body, token, true)
	env, got := apiBody[board.APIStatus](t, rec)
	if env.Cursor == "" || got.Supervisor == nil || !got.Supervisor.Blocked {
		t.Fatalf("keys status = %+v", got.Supervisor)
	}
	want := []string{"supervisor", "keys", "--revision", "7", "--screen", keys.Digest, "--after", "0", "--expect", "s1", "down", "enter"}
	if !slices.Equal(args, want) {
		t.Fatalf("control called %q, want %q", args, want)
	}
	_, again := apiInto[board.APIStatus](t, h, "/api/v1/status")
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(again)
	if !bytes.Equal(a, b) {
		t.Fatalf("the keys answer and the GET disagree:\n%s\n%s", a, b)
	}

	for _, bad := range []map[string]any{
		{"keys": []string{}, "revision": 7, "digest": keys.Digest, "after": 0, "ref": "s1"},
		{"keys": []string{"space"}, "revision": 7, "digest": keys.Digest, "after": 0, "ref": "s1"},
		{"keys": []string{"enter"}, "digest": keys.Digest, "after": 0, "ref": "s1"},
		{"keys": []string{"enter"}, "revision": -1, "digest": keys.Digest, "after": 0, "ref": "s1"},
		{"keys": []string{"enter"}, "revision": 7, "after": 0, "ref": "s1"},
		{"keys": []string{"enter"}, "revision": 7, "digest": "short", "after": 0, "ref": "s1"},
		{"keys": []string{"enter"}, "revision": 7, "digest": keys.Digest, "ref": "s1"},
		{"keys": []string{"enter"}, "revision": 7, "digest": keys.Digest, "after": 0},
		{"keys": []string{"enter"}, "revision": 7, "digest": keys.Digest, "after": 0, "ref": "s0"},
	} {
		testAPIError(t, apiPost(t, h, "/api/v1/supervisor/keys", bad, token, true), http.StatusBadRequest, "bad_request")
	}
	if !slices.Equal(args, want) {
		t.Fatalf("a refused keys body reached the supervisor: %q", args)
	}
	callErr = fmt.Errorf("%w: the screen changed since revision 7; nothing was sent", state.ErrConflict)
	conflict := testAPIError(t, apiPost(t, h, "/api/v1/supervisor/keys", body, token, true), http.StatusConflict, "conflict")
	if strings.Contains(conflict.Message, "/") {
		t.Fatalf("keys conflict names a path: %q", conflict.Message)
	}
	testAPIError(t, apiPost(t, h, "/api/v1/supervisor/keys", body, "", true), http.StatusForbidden, "csrf_required")
	testAPIError(t, apiPost(t, h, "/api/v1/supervisor/keys", body, "", false), http.StatusUnauthorized, "unauthorized")
	testAPIError(t, apiPost(t, h, "/api/v1/supervisor/keys", body, "wrong", true), http.StatusForbidden, "csrf_required")
}

func TestEveryActionAnswersWithTheBoardsReceipt(t *testing.T) {
	for _, c := range []struct {
		name, path string
		body       any
		want       string
	}{
		{"answer", "/api/v1/decision/d1/answer", map[string]string{"choice": "1. Yes, keep it", "note": "the docs keep the old name"}, "d1 answered · s1 reads it now"},
		{"a plain answer for a worker", "", map[string]string{"choice": "2. blue"}, "Hand sends it to a1"},
		{"a note alone for a worker", "", map[string]string{"note": "2"}, "s1 reads it now"},
		{"a plain answer with no watcher", "unwatched", map[string]string{"choice": "2. blue"}, "s1 reads it now"},
		{"ack", "/api/v1/report/r1/ack", nil, "r1 marked read"},
		{"start", "/api/v1/supervisor/start", nil, "Starting the supervisor…"},
		{"resume", "/api/v1/supervisor/resume", nil, "Starting the supervisor…"},
		{"stop", "/api/v1/supervisor/stop", map[string]string{"ref": "s1"}, "s1 stopping"},
		{"interrupt", "/api/v1/supervisor/interrupt", map[string]string{"ref": "s1"}, "Interrupt sent to s1"},
		{"force", "/api/v1/supervisor/force", map[string]string{"ref": "s1"}, "Typed into s1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := apiFixture(t, func() time.Time { return frozen })
			routed := c.path == "" || c.path == "unwatched"
			if routed {
				d, err := fx.st.AskTo(context.Background(), 1, "Which colour?\n\n1. red\n2. blue", false, 1)
				if err != nil {
					t.Fatal(err)
				}
				if c.path == "" {
					lock, err := os.OpenFile(filepath.Join(fx.options.Home, "watch.lock"), os.O_CREATE|os.O_RDWR, 0o600)
					if err != nil {
						t.Fatal(err)
					}
					if ok, err := flock.Lock(lock, false); !ok || err != nil {
						t.Fatalf("lock = %v, %v", ok, err)
					}
					t.Cleanup(func() { _ = flock.Release(lock); _ = lock.Close() })
				}
				ref := state.DecisionRef(d.ID)
				c.path, c.want = "/api/v1/decision/"+ref+"/answer", ref+" answered · "+c.want
			}
			rec := apiPost(t, fx.handler(), c.path, c.body, token, true)
			env, _ := apiBody[any](t, rec)
			if env.Receipt != c.want {
				t.Fatalf("receipt = %q, want %q", env.Receipt, c.want)
			}
			if got := apiUnescape(t, rec, "X-Hand-Receipt"); got != env.Receipt {
				t.Fatalf("X-Hand-Receipt = %q, JSON receipt = %q", got, env.Receipt)
			}
			if env.Warn != "" || rec.Header().Get("X-Hand-Warn") != "" {
				t.Fatalf("warn = %q, header %q", env.Warn, rec.Header().Get("X-Hand-Warn"))
			}
			if routed {
				e, _, err := fx.st.LatestEvent(context.Background(), "decision.answered")
				if err != nil {
					t.Fatal(err)
				}
				if woken := e.Wakes(); woken == strings.Contains(c.want, "Hand sends it") {
					t.Fatalf("supervisor woken = %v", woken)
				}
			}
		})
	}
}

func TestAKeysAnswerCarriesTheBoardsReceipt(t *testing.T) {
	t.Run("supervisor", func(t *testing.T) {
		fx := apiFixture(t, func() time.Time { return frozen })
		fx.status, fx.screen = "blocked", "Allow Bash?\n❯ 1. Yes\n  2. No"
		h := fx.handler()
		_, st := apiInto[board.APIStatus](t, h, "/api/v1/status")
		keys := st.Supervisor.Keys
		rec := apiPost(t, h, "/api/v1/supervisor/keys",
			map[string]any{"keys": []string{"down", "enter"}, "revision": keys.Revision, "digest": keys.Digest, "after": keys.Pressed, "ref": "s1"}, token, true)
		env, _ := apiBody[any](t, rec)
		if want := "Sent down enter to s1"; env.Receipt != want {
			t.Fatalf("receipt = %q, want %q", env.Receipt, want)
		}
		if got := apiUnescape(t, rec, "X-Hand-Receipt"); got != env.Receipt {
			t.Fatalf("X-Hand-Receipt = %q, JSON receipt = %q", got, env.Receipt)
		}
	})
	t.Run("worker", func(t *testing.T) {
		fx := newFixture(t)
		fx.screen = "Allow?\n❯ 1. Yes\n  2. No"
		blockedWorker(t, fx, "Fix login")
		h := fx.handler()
		_, item := needItem(t, h, "worker")
		rec := apiPost(t, h, "/api/v1/attempt/a1/keys",
			map[string]any{"key": "enter", "revision": item.Keys.Revision, "after": item.Keys.Pressed, "screen": item.Keys.Digest}, token, true)
		env, _ := apiBody[any](t, rec)
		if want := "Sent enter to a1"; env.Receipt != want {
			t.Fatalf("receipt = %q, want %q", env.Receipt, want)
		}
		if got := apiUnescape(t, rec, "X-Hand-Receipt"); got != env.Receipt {
			t.Fatalf("X-Hand-Receipt = %q, JSON receipt = %q", got, env.Receipt)
		}
	})
}

func TestAnActionsAnswerCarriesTheBoardsWarning(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.warn = "claude model acme-opus is not an alias (opus, sonnet, haiku, fable) or a claude-* name, and Claude Code lists no models; starting anyway"
	rec := apiPost(t, fx.handler(), "/api/v1/supervisor/start", nil, token, true)
	env, _ := apiBody[board.APIStatus](t, rec)
	if env.Warn != fx.warn {
		t.Fatalf("warn = %q, want %q", env.Warn, fx.warn)
	}
	if env.Receipt != "Starting the supervisor…" {
		t.Fatalf("receipt = %q", env.Receipt)
	}
	if got := apiUnescape(t, rec, "X-Hand-Warn"); got != env.Warn {
		t.Fatalf("X-Hand-Warn = %q, JSON warn = %q", got, env.Warn)
	}
}

func TestAFailedActionStillCarriesItsWarning(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.warn = "the screen moved under the press; nothing was sent"
	fx.fail = fmt.Errorf("%w: the screen changed since revision 7; nothing was sent", state.ErrConflict)
	rec := apiPost(t, fx.handler(), "/api/v1/supervisor/interrupt", map[string]string{"ref": "s1"}, token, true)
	got := testAPIError(t, rec, http.StatusConflict, "conflict")
	if got.Warn != fx.warn {
		t.Fatalf("error warn = %q, want %q", got.Warn, fx.warn)
	}
	if header := apiUnescape(t, rec, "X-Hand-Warn"); header != got.Warn {
		t.Fatalf("X-Hand-Warn = %q, JSON warn = %q", header, got.Warn)
	}
	if rec.Header().Get("X-Hand-Receipt") != "" {
		t.Fatalf("a failed action carries a receipt: %q", rec.Header().Get("X-Hand-Receipt"))
	}
}

func TestASentMessageCarriesNoReceipt(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.options.Control = func(ctx context.Context, call ...string) (string, error) {
		_, err := fx.st.AddSupervisorInput(ctx, call[3])
		return "", err
	}
	rec := apiPost(t, fx.handler(), "/api/v1/message", map[string]string{"text": "hello"}, token, true)
	env, _ := apiBody[board.APITimeline](t, rec)
	if env.Receipt != "" || rec.Header().Get("X-Hand-Receipt") != "" {
		t.Fatalf("message receipt = %q, header %q", env.Receipt, rec.Header().Get("X-Hand-Receipt"))
	}
}
