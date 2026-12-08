package board_test

import (
	"context"
	"testing"
)

func sendInput(t *testing.T, fx *fixture, body string) int64 {
	t.Helper()
	in, err := fx.st.AddSupervisorInput(context.Background(), body)
	if err != nil {
		t.Fatal(err)
	}
	return in.ID
}
