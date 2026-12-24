package state

import (
	"errors"
	"testing"
)

func TestAnAnsweredSecretCardStoresNoValue(t *testing.T) {
	s, _ := openTest(t)
	seedProject(t, s)
	task, err := s.AddTask(t.Context(), "hand", "Fix login", "")
	if err != nil {
		t.Fatal(err)
	}
	u, _, err := s.RequestSecretAsk(t.Context(), SecretUse{TaskID: task.ID, Who: "worker", Secrets: []SecretRef{{Name: "missing-api"}}, Purpose: "a test"},
		SecretRequest{Card: func(SecretUse) string { return "a secret is needed\n\n1. Not now" }})
	if err != nil || u.DecisionID == 0 {
		t.Fatalf("ask: %v %+v", err, u)
	}
	if _, err := s.AnswerSecret(t.Context(), u.DecisionID, "1. Not now", "operator", GrantNotNow); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAskedSecret(t.Context(), u.DecisionID, "missing-api", []byte("sealed")); !errors.Is(err, ErrConflict) {
		t.Errorf("a value for an answered card = %v, want a conflict", err)
	}
	if secrets, err := s.Secrets(t.Context()); err != nil || len(secrets) != 0 {
		t.Errorf("the answered card stored %d secrets, %v", len(secrets), err)
	}
}
