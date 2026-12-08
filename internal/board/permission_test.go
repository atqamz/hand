package board_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func capture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "harness", "testdata", "claude-2.1.316-"+name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func blockedWorker(t *testing.T, fx *fixture, title string) state.Attempt {
	t.Helper()
	a := workerAttempt(t, fx.st, active(t, fx.st, title).ID)
	if err := fx.st.NoteAttempt(context.Background(), a.ID, "blocked", "Esc to cancel · Tab to amend"); err != nil {
		t.Fatal(err)
	}
	fx.panes = map[string]string{"3": "blocked"}
	return a
}
