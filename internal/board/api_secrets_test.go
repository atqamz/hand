package board_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/vault"
)

const madeUpValue = "made up/value+Zq7Kd2=&x"

func secretsFixture(t *testing.T) (*fixture, http.Handler) {
	t.Helper()
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.options.Root = t.TempDir()
	return fx, fx.handler()
}

func storedValue(t *testing.T, fx *fixture, name string) string {
	t.Helper()
	secrets, err := fx.st.Secrets(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	v, err := vault.On(t.Context(), fx.st, fx.options.Root)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range secrets {
		if s.Name == name {
			value, err := v.Open(name, s.Value)
			if err != nil {
				t.Fatal(err)
			}
			return value
		}
	}
	return ""
}

func noValue(t *testing.T, where, text string) {
	t.Helper()
	for _, mark := range []string{madeUpValue, "made up/value", "Zq7Kd2"} {
		if strings.Contains(text, mark) {
			t.Fatalf("%s holds a value", where)
		}
	}
}

func secretNames(d board.APISecrets) string {
	var out []string
	for _, s := range d.Secrets {
		out = append(out, s.Name+" "+s.Value+" "+s.Permission+" "+s.Note)
	}
	return strings.Join(out, "; ")
}

func TestAPISecretsAddSetAllowRemove(t *testing.T) {
	fx, h := secretsFixture(t)
	if _, d := apiInto[board.APISecrets](t, h, "/api/v1/secrets"); d.Secrets == nil || len(d.Secrets) != 0 || d.Problem != "" {
		t.Fatalf("fresh = %+v", d)
	}
	for _, c := range []struct {
		path    string
		body    map[string]string
		receipt string
		want    string
		value   string
	}{
		{"/secrets", map[string]string{"name": "staging-api", "note": "the staging API", "value": madeUpValue + "\n"}, "staging-api added", "staging-api set ask the staging API", madeUpValue},
		{"/secret/staging-api/value", map[string]string{"value": madeUpValue + "-next\r\n"}, "staging-api has a new value", "staging-api set ask the staging API", madeUpValue + "-next"},
		{"/secret/staging-api/allow", map[string]string{"permission": "always"}, "staging-api is at always", "staging-api set always the staging API", madeUpValue + "-next"},
		{"/secret/staging-api/remove", map[string]string{}, "staging-api removed", "", ""},
	} {
		rec := apiPost(t, h, "/api/v1"+c.path, c.body, token, true)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", c.path, rec.Code, rec.Body)
		}
		noValue(t, c.path, rec.Body.String())
		env, d := apiBody[board.APISecrets](t, rec)
		if env.Receipt != c.receipt || secretNames(d) != c.want {
			t.Fatalf("%s = %q, %q; want %q, %q", c.path, env.Receipt, secretNames(d), c.receipt, c.want)
		}
		if got := storedValue(t, fx, "staging-api"); got != c.value {
			t.Fatalf("%s stored %d bytes, want %d", c.path, len(got), len(c.value))
		}
	}
}

func TestAPISecretsRefuseWhatTheCommandRefuses(t *testing.T) {
	fx, h := secretsFixture(t)
	if rec := apiPost(t, h, "/api/v1/secrets", map[string]string{"name": "one", "note": "first", "value": madeUpValue}, token, true); rec.Code != http.StatusOK {
		t.Fatalf("add = %d", rec.Code)
	}
	const namelike = "zq-made-up-value-7"
	if rec := apiPost(t, h, "/api/v1/secrets", map[string]string{"name": "held", "note": "", "value": namelike}, token, true); rec.Code != http.StatusOK {
		t.Fatalf("add = %d", rec.Code)
	}
	add := func(name, note, value string) []byte {
		raw, err := json.Marshal(map[string]string{"name": name, "note": note, "value": value})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	set := func(value string) []byte {
		raw, err := json.Marshal(map[string]string{"value": value})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for _, c := range []struct {
		what   string
		path   string
		body   []byte
		status int
	}{
		{"empty", "/secret/one/value", set(""), 400},
		{"only a newline", "/secret/one/value", set("\n"), 400},
		{"NUL", "/secret/one/value", set(madeUpValue + "\x00"), 400},
		{"too long", "/secret/one/value", set(madeUpValue + strings.Repeat("a", vault.MaxValue)), 400},
		{"not UTF-8", "/secret/one/value", []byte(`{"value":"` + madeUpValue + "\xff" + `"}`), 400},
		{"over the body limit", "/secret/one/value", set(strings.Repeat("\x01", 60<<10)), 400},
		{"not JSON", "/secret/one/value", []byte(madeUpValue), 400},
		{"an unknown field", "/secret/one/value", []byte(`{"value":"x","` + madeUpValue + `":1}`), 400},
		{"two objects", "/secret/one/value", []byte(`{"value":"x"}{"value":"y"}`), 400},
		{"a bad name", "/secrets", add("Two Words", "", "x1234567"), 400},
		{"a name that is a value", "/secrets", add(madeUpValue, "", "x1234567"), 400},
		{"a name that is another secret's value", "/secrets", add(namelike, "", "x1234567"), 400},
		{"a name that is its own value", "/secrets", add("same-as-its-value", "", "same-as-its-value"), 400},
		{"a note that holds another value", "/secrets", add("two", "was "+madeUpValue, "x1234567"), 400},
		{"a name that exists", "/secrets", add("one", "", "x1234567"), 409},
		{"a secret that is gone", "/secret/two/value", set("x1234567"), 404},
		{"a permission that is a value", "/secret/one/allow", []byte(`{"permission":"` + madeUpValue + `"}`), 400},
	} {
		req := httptest.NewRequest("POST", "/api/v1"+c.path, bytes.NewReader(c.body))
		req.Header.Set("X-Hand-CSRF", token)
		req.AddCookie(&http.Cookie{Name: "hand_board", Value: token})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.status {
			t.Errorf("%s = %d, want %d", c.what, rec.Code, c.status)
		}
		noValue(t, c.what, rec.Body.String())
		if got := storedValue(t, fx, "one"); got != madeUpValue {
			t.Fatalf("%s changed the value", c.what)
		}
		if _, d := apiInto[board.APISecrets](t, h, "/api/v1/secrets"); secretNames(d) != "held set ask ; one set ask first" {
			t.Fatalf("%s: %q", c.what, secretNames(d))
		}
	}
	over := apiPost(t, h, "/api/v1/secret/one/value", map[string]string{"value": strings.Repeat("\x01", 60<<10)}, token, true)
	if msg := testAPIError(t, over, http.StatusBadRequest, "bad_request").Message; !strings.Contains(msg, "1 to 32768 bytes") {
		t.Errorf("a body over the limit says %q", msg)
	}
	const later = "zq-made-up-later-value"
	apiPost(t, h, "/api/v1/secrets", map[string]string{"name": "noted", "note": "becomes " + later, "value": "x1234567"}, token, true)
	noted := apiPost(t, h, "/api/v1/secret/noted/value", map[string]string{"value": later}, token, true)
	if msg := testAPIError(t, noted, http.StatusBadRequest, "bad_request").Message; !strings.Contains(msg, "remove the secret and add it with another note") || strings.Contains(msg, later) {
		t.Errorf("a value that the note holds says %d bytes without what to do", len(msg))
	}
}

func secretCard(t *testing.T, fx *fixture, name string) string {
	t.Helper()
	u, works, err := fx.st.RequestSecretAsk(t.Context(), state.SecretUse{TaskID: 1, Who: "worker", Secrets: []state.SecretRef{{Name: name}}, Purpose: "a test"},
		state.SecretRequest{Card: func(state.SecretUse) string { return "t1 needs a secret: " + name + "\n\n1. Not now" }})
	if err != nil || works || u.DecisionID == 0 {
		t.Fatalf("ask: %v %t %+v", err, works, u)
	}
	return state.DecisionRef(u.DecisionID)
}

func TestAPISecretValueAnswersItsCard(t *testing.T) {
	fx, h := secretsFixture(t)
	card := secretCard(t, fx, "missing-api")
	_, open := apiInto[board.APIDecisionDetail](t, h, "/api/v1/decision/"+card)
	if open.Secret == nil || open.Secret.Name != "missing-api" {
		t.Fatalf("card = %+v", open)
	}
	_, other := apiInto[board.APIDecisionDetail](t, h, "/api/v1/decision/d1")
	if other.Secret != nil {
		t.Fatalf("an ordinary card asks for a value: %+v", other.Secret)
	}
	testAPIError(t, apiPost(t, h, "/api/v1/decision/d1/secret", map[string]string{"value": madeUpValue}, token, true), http.StatusConflict, "conflict")
	apiPost(t, h, "/api/v1/secrets", map[string]string{"name": "held-api", "note": "", "value": "x1234567"}, token, true)
	use, _, err := fx.st.RequestSecretUse(t.Context(), state.SecretUse{TaskID: 1, Who: "worker", Secrets: []state.SecretRef{{Name: "held-api"}}, Purpose: "a test"},
		state.SecretRequest{Open: func(string, []byte) (string, error) { return "x1234567", nil }, Card: func(state.SecretUse) string { return "t1 wants to use held-api\n\n1. Not now" }})
	if err != nil || use.DecisionID == 0 {
		t.Fatalf("a run card: %v %+v", err, use)
	}
	testAPIError(t, apiPost(t, h, "/api/v1/decision/"+state.DecisionRef(use.DecisionID)+"/secret", map[string]string{"value": madeUpValue}, token, true), http.StatusConflict, "conflict")
	if storedValue(t, fx, "held-api") != "x1234567" {
		t.Fatal("a card that asks to use a secret set its value")
	}
	rec := apiPost(t, h, "/api/v1/decision/"+card+"/secret", map[string]string{"value": madeUpValue}, token, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("card = %d %s", rec.Code, rec.Body)
	}
	noValue(t, "the card's answer", rec.Body.String())
	_, done := apiBody[board.APIDecisionDetail](t, rec)
	if done.Secret != nil || done.Decision.Status != state.DecisionAnswered || done.Decision.Answer != "missing-api now has a value." {
		t.Fatalf("answered = %+v", done)
	}
	if got := storedValue(t, fx, "missing-api"); got != madeUpValue {
		t.Fatalf("stored %d bytes", len(got))
	}
	testAPIError(t, apiPost(t, h, "/api/v1/decision/"+card+"/secret", map[string]string{"value": "x1234567"}, token, true), http.StatusConflict, "conflict")
	if got := storedValue(t, fx, "missing-api"); got != madeUpValue {
		t.Fatal("an answered card set a value")
	}
	for _, path := range []string{"secrets", "secret/missing-api/history", "decision/" + card, "task/t1", "tasks", "timeline", "status"} {
		rec := request(h, "GET", "/api/v1/"+path, nil, true)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, rec.Code)
		}
		noValue(t, path, rec.Body.String())
	}
	_, uses := apiInto[board.APISecretUses](t, h, "/api/v1/secret/missing-api/history")
	if len(uses.Uses) != 1 || uses.Uses[0].Kind != state.UseAsk || uses.Uses[0].Why != "a test" || uses.Uses[0].Output {
		t.Fatalf("history = %+v", uses)
	}
	events, err := fx.st.EventsAfter(t.Context(), 0, nil, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		noValue(t, "event "+e.Kind, e.Detail)
	}
}

func TestAPISecretsOnlyTheHostChangesThem(t *testing.T) {
	p := newCompanionHost(t, true, "alpha")
	a := p.fleets[0]
	phone := p.pair(a, nil)
	if err := a.st.SetSecret(t.Context(), "one", []byte("sealed"), nil); err != nil {
		t.Fatal(err)
	}
	_, sess := apiBody[board.APISession](t, p.papi(a, "GET", "/session", nil, []*http.Cookie{phone}))
	call := func(path string, csrf string) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"value": madeUpValue})
		var body io.Reader = bytes.NewReader(raw)
		req := httptest.NewRequest("POST", "/"+a.id+"/api/v1"+path, body)
		req.Header.Set("X-Hand-CSRF", csrf)
		req.AddCookie(phone)
		out := httptest.NewRecorder()
		p.h.ServeHTTP(out, req)
		return out
	}
	for _, path := range []string{"/secrets", "/secret/one/value", "/secret/one/allow", "/secret/one/remove", "/use/u1/output", "/decision/d1/secret"} {
		rec := call(path, sess.CSRF)
		body := testAPIError(t, rec, http.StatusForbidden, "forbidden")
		if !strings.Contains(body.Message, "paired Companion cannot") {
			t.Fatalf("%s = %q", path, body.Message)
		}
	}
	if rec := p.papi(a, "GET", "/secrets", nil, []*http.Cookie{phone}); rec.Code != http.StatusOK {
		t.Fatalf("a phone reads the names: %d", rec.Code)
	}
	secrets, err := a.st.Secrets(t.Context())
	if err != nil || len(secrets) != 1 || string(secrets[0].Value) != "sealed" || secrets[0].Permission != "ask" {
		t.Fatalf("a phone changed the secrets: %v %d", err, len(secrets))
	}
}

func TestAPISecretsNeedTheSessionToken(t *testing.T) {
	_, h := secretsFixture(t)
	for i, path := range []string{"/secrets", "/secret/one/value", "/secret/one/allow", "/secret/one/remove", "/use/u1/output", "/decision/d1/secret"} {
		body := map[string]string{"value": madeUpValue}
		if rec := apiPost(t, h, "/api/v1"+path, body, "", true); rec.Code != http.StatusForbidden {
			t.Errorf("%d without the CSRF token = %d", i, rec.Code)
		}
		if rec := apiPost(t, h, "/api/v1"+path, body, token, false); rec.Code != http.StatusUnauthorized {
			t.Errorf("%d without a session = %d", i, rec.Code)
		}
	}
	for _, path := range []string{"/api/v1/secrets", "/api/v1/secret/one/history"} {
		testAPIError(t, request(h, "GET", path, nil, false), http.StatusUnauthorized, "unauthorized")
	}
}

func TestAPISecretOutputAndKeyProblems(t *testing.T) {
	fx, h := secretsFixture(t)
	if rec := apiPost(t, h, "/api/v1/secrets", map[string]string{"name": "one", "note": "", "value": madeUpValue}, token, true); rec.Code != http.StatusOK {
		t.Fatalf("add = %d", rec.Code)
	}
	testAPIError(t, apiPost(t, h, "/api/v1/use/u99/output", nil, token, true), http.StatusNotFound, "not_found")
	if err := fx.st.AllowSecret(t.Context(), "one", state.GrantAlways); err != nil {
		t.Fatal(err)
	}
	v, err := vault.On(t.Context(), fx.st, fx.options.Root)
	if err != nil {
		t.Fatal(err)
	}
	run := func() state.SecretUse {
		t.Helper()
		u, _, err := fx.st.RequestSecretUse(t.Context(), state.SecretUse{TaskID: 1, Who: "worker", Command: []string{"deploy"}, Secrets: []state.SecretRef{{Name: "one", Env: "TOKEN"}}},
			state.SecretRequest{Open: v.Open, Hold: func(int64) error { return nil }})
		if err != nil || u.State != state.UseRunning {
			t.Fatalf("run: %v %s %s", err, u.State, u.Reason)
		}
		return u
	}
	finished := run()
	sealed, err := v.Key.Seal([]byte("deployed\n"), v.Fleet, "output", state.SecretUseRef(finished.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.st.FinishSecretUse(t.Context(), finished.ID, "exit", nil, sealed); err != nil {
		t.Fatal(err)
	}
	if _, out := apiBody[board.APISecretOutput](t, apiPost(t, h, "/api/v1/use/"+state.SecretUseRef(finished.ID)+"/output", nil, token, true)); out.Output != "deployed\n" {
		t.Fatalf("output = %q", out.Output)
	}
	gone := run()
	_, uses := apiInto[board.APISecretUses](t, h, "/api/v1/secret/one/history")
	var lines []string
	for _, u := range uses.Uses {
		lines = append(lines, fmt.Sprint(u.Ref, " ", u.State, " ", u.Reason, " ", u.Output, " ", strings.Join(u.Secrets, ",")))
	}
	want := state.SecretUseRef(finished.ID) + " finished exit true TOKEN=one; " + state.SecretUseRef(gone.ID) + " unknown lost false TOKEN=one"
	if got := strings.Join(lines, "; "); got != want {
		t.Fatalf("history = %q, want %q", got, want)
	}
	fx.options.Root = t.TempDir()
	lost := fx.handler()
	_, d := apiInto[board.APISecrets](t, lost, "/api/v1/secrets")
	if secretNames(d) != "one unreadable always " || d.Problem == "" {
		t.Fatalf("without the key: %q, problem %t", secretNames(d), d.Problem != "")
	}
	noValue(t, "problem", d.Problem)
}
