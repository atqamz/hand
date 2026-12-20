package orient

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

func TestOrientListsAUsageLimitInFullAndShortForm(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	_, _ = st.AddProject(ctx, "hand", handRepo, "")
	task, _ := st.AddTask(ctx, "hand", "Fix login", "")
	_, _ = st.Transition(ctx, task.ID, state.StatusActive)
	full := func() string {
		t.Helper()
		doc, err := Build(ctx, st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	short := func() string {
		t.Helper()
		doc, err := Short(ctx, st, 0, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		return doc.String()
	}
	if out := full(); strings.Contains(out, "limits") {
		t.Fatalf("orient without a limit =\n%s", out)
	}
	until := time.Date(2026, 9, 26, 3, 30, 0, 0, time.UTC)
	if _, err := st.NoteSupervisorLimited(ctx, 7, "claude", "anthropic", "You've hit your session limit · resets 3:30am (UTC)", until); err != nil {
		t.Fatal(err)
	}
	want := "limits[1]{harness,provider,since,until,stopped}:\n  claude,anthropic,\"2026-09-26T00:00:00Z\",\"2026-09-26T03:30:00Z\",\"\"\n"
	if out := full(); !strings.Contains(out, want) {
		t.Fatalf("orient =\n%s", out)
	}
	if out := short(); !strings.Contains(out, want) {
		t.Fatalf("short orient =\n%s", out)
	}
}
