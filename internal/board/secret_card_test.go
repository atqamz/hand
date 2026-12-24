package board_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

const secretCardBody = "t1 asks to run probe with staging-api\n\nUse  u1\n\n1. Only this time — runs once\n3. Always for this secret — any command gets it\n4. Not now — nothing runs\n5. Never for this secret — nothing gets it"

func askSecret(t *testing.T, st *state.Store, name, command string) state.SecretUse {
	t.Helper()
	ctx := context.Background()
	if err := st.SetSecret(ctx, name, []byte("sealed"), nil); err != nil {
		t.Fatal(err)
	}
	use, _, err := st.RequestSecretUse(ctx, state.SecretUse{Who: "a1", TaskID: 1, Secrets: []state.SecretRef{{Env: "A", Name: name}}, Command: []string{command}}, state.SecretRequest{
		Open: func(string, []byte) (string, error) { return "made-up value", nil },
		Card: func(state.SecretUse) string { return secretCardBody },
	})
	if err != nil || use.State != state.UseWaiting {
		t.Fatalf("request: %q %q, %v", use.State, use.Reason, err)
	}
	return use
}

func permissionOf(t *testing.T, st *state.Store, name string) string {
	t.Helper()
	all, err := st.Secrets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(all, func(s state.Secret) bool { return s.Name == name })
	if i < 0 {
		t.Fatalf("no secret %s", name)
	}
	return all[i].Permission
}

func TestAPairedCompanionCannotChooseAlwaysForASecret(t *testing.T) {
	r := newPeerRig(t, "alpha")
	f := r.fleets[0]
	seed(t, f.st)
	c := r.as(peerA)
	companion := r.mustPair(c, f)
	csrf := r.csrfOf(c, f, companion)

	use := askSecret(t, f.st, "staging-api", "one")
	path := "decision/" + state.DecisionRef(use.DecisionID) + "/answer"
	for _, body := range []string{
		`{"choice":"3. Always for this secret — any command gets it"}`,
		`{"choice":"3. Always for this secret — any command gets it","note":"go on"}`,
	} {
		rep := r.post(c, f, path, body, csrf, companion)
		if rep.Code != http.StatusForbidden || !strings.Contains(rep.Body, `"forbidden"`) || !strings.Contains(rep.Body, "Always") {
			t.Fatalf("a phone chose Always with %s: %d\n%s", body, rep.Code, rep.Body)
		}
	}
	d, err := f.st.Decision(context.Background(), use.DecisionID)
	if err != nil || d.Status != state.DecisionOpen || permissionOf(t, f.st, "staging-api") != "ask" {
		t.Fatalf("the refusal wrote: %q %q, %v", d.Status, permissionOf(t, f.st, "staging-api"), err)
	}
	if rep := r.post(c, f, path, `{"note":"3"}`, csrf, companion); rep.Code != http.StatusOK || permissionOf(t, f.st, "staging-api") != "ask" {
		t.Fatalf("a note = %d, the secret is at %s:\n%s", rep.Code, permissionOf(t, f.st, "staging-api"), rep.Body)
	}
	got, err := f.st.SecretUse(context.Background(), use.ID)
	if err != nil || got.State != state.UseRefused || got.Reason != state.GrantNotNow {
		t.Fatalf("a note alone is Not now: %q %q, %v", got.State, got.Reason, err)
	}

	for i, step := range []struct{ choice, state, answer, permission string }{
		{"1. Only this time — runs once", state.UseWaiting, state.GrantOnce, "ask"},
		{"5. Never for this secret — nothing gets it", state.UseRefused, state.GrantNever, "never"},
	} {
		name := []string{"other-api", "third-api"}[i]
		use := askSecret(t, f.st, name, name)
		body, err := json.Marshal(map[string]string{"choice": step.choice})
		if err != nil {
			t.Fatal(err)
		}
		rep := r.post(c, f, "decision/"+state.DecisionRef(use.DecisionID)+"/answer", string(body), csrf, companion)
		got, err := f.st.SecretUse(context.Background(), use.ID)
		if rep.Code != http.StatusOK || err != nil || got.State != step.state || got.Answer != step.answer || permissionOf(t, f.st, name) != step.permission {
			t.Fatalf("%s from a phone = %d, %q %q, %v", step.choice, rep.Code, got.State, got.Answer, err)
		}
	}
}

func TestTheHostWindowMayChooseAlwaysForASecret(t *testing.T) {
	fx := apiInboxFixture(t)
	use := askSecret(t, fx.st, "staging-api", "one")
	if rec := apiPost(t, fx.handler(), "/api/v1/decision/"+state.DecisionRef(use.DecisionID)+"/answer", map[string]string{"choice": "3. Always for this secret — any command gets it"}, token, true); rec.Code != http.StatusOK {
		t.Fatalf("answer = %d:\n%s", rec.Code, rec.Body.String())
	}
	after, err := fx.st.SecretUse(context.Background(), use.ID)
	if err != nil || after.Answer != state.GrantAlways || permissionOf(t, fx.st, "staging-api") != "always" {
		t.Fatalf("Always from the host = %q, %q, %v", after.State, after.Answer, err)
	}
}
