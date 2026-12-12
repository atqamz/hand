package cli_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/cli"
	hh "github.com/atqamz/hand/internal/harness"
)

func briefBudget(t *testing.T) int {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return hh.BriefBytes(len(cli.ReportFooter(exe)), 0, hh.BriefHeadroom)
}

func writeBrief(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Repeat("x", n)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAttemptStartSpendsExactlyItsBriefBudget(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	script := writeScript(t, filepath.Join(fx.repo, "scripts", "ci.sh"))
	seedAttemptScripts(t, fx, "t1", "Reusable: "+script+" — run CI")
	budget := briefBudget(t)
	writeBrief(t, fx.brief, budget)

	fx.startDefault()

	prompt := startPrompt(fx)
	if got := len(prompt); got > hh.MaxPromptBytes {
		t.Fatalf("prompt is %d bytes, over the %d cap", got, hh.MaxPromptBytes)
	}
	if !strings.Contains(prompt, "\n- "+script+" — run CI") {
		t.Fatalf("the budget left no room for the scripts block:\n%s", prompt)
	}
}

func TestAttemptStartRefusesABriefOneByteOverItsBudget(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	budget := briefBudget(t)
	writeBrief(t, fx.brief, budget+1)

	_, errOut, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if code != 2 {
		t.Fatalf("code = %d, want 2; stderr = %q", code, errOut)
	}
	for _, want := range []string{
		fmt.Sprintf("the brief is %d bytes but only %d are left for it", budget+1, budget),
		"write the long text to a file",
	} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("stderr lacks %q: %q", want, errOut)
		}
	}
	if out := fx.h.ok("attempt", "list"); strings.Contains(out, "a1") {
		t.Fatalf("the refused brief left an attempt:\n%s", out)
	}
	if _, err := os.Stat(fx.h.worktree("t1-a1")); !os.IsNotExist(err) {
		t.Fatalf("the refused brief left a worktree: %v", err)
	}
	if out := gitIn(t, fx.repo, "branch", "--list", "*t1-a1*"); strings.TrimSpace(out) != "" {
		t.Fatalf("the refused brief left a branch:\n%s", out)
	}
}
