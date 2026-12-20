package cli_test

import (
	"crypto/sha256"
	"encoding/hex"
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

func writeProjectRules(t *testing.T, home, project, body string) string {
	t.Helper()
	dir := filepath.Join(home, "projects", project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "brief.md")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAttemptStartAddsProjectRulesAfterTheBrief(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	rules := "Use the shared test slot.\nCommit attribution: plain.\n"
	writeProjectRules(t, fx.h.home, "app", rules)

	fx.startDefault()

	prompt := startPrompt(fx)
	brief := "Fix the login bug, commit, then stop."
	iBrief := strings.Index(prompt, brief)
	iRules := strings.Index(prompt, rules)
	iFooter := strings.Index(prompt, "When you finish, report to Hand")
	if iBrief < 0 || iRules < 0 || iFooter < 0 || !(iBrief < iRules && iRules < iFooter) {
		t.Fatalf("rules are not between the brief and the footer:\n%s", prompt)
	}
	sum := sha256.Sum256([]byte(rules))
	hash := hex.EncodeToString(sum[:])
	for _, want := range []string{"projects/app/brief.md", hash} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt lacks %q:\n%s", want, prompt)
		}
	}
	show := fx.h.ok("attempt", "show", "a1")
	for _, want := range []string{"rules: projects/app/brief.md", "rules_sha256: " + hash} {
		if !strings.Contains(show, want) {
			t.Fatalf("attempt show lacks %q:\n%s", want, show)
		}
	}
}

func TestAttemptStartLeavesABriefWithoutProjectRulesUnchanged(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)

	fx.startDefault()

	prompt := startPrompt(fx)
	if strings.Contains(prompt, "Project standing rules") || strings.Contains(prompt, "projects/app/brief.md") {
		t.Fatalf("prompt has rules without a file:\n%s", prompt)
	}
	if !strings.HasPrefix(prompt, "Fix the login bug, commit, then stop.\n\n---\nWhen you finish, report to Hand") {
		t.Fatalf("prompt changed without a rules file:\n%s", prompt)
	}
	show := fx.h.ok("attempt", "show", "a1")
	if strings.Contains(show, "rules:") || strings.Contains(show, "rules_sha256") {
		t.Fatalf("attempt show has rules without a file:\n%s", show)
	}
}

func TestAttemptStartRefusesProjectRulesOverBudget(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	body := strings.Repeat("x", 4097)
	writeProjectRules(t, fx.h.home, "app", body)

	_, errOut, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1")
	if code != 2 {
		t.Fatalf("code = %d, want 2; stderr = %q", code, errOut)
	}
	for _, want := range []string{"projects/app/brief.md", "4097", "4096", "budget"} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("stderr lacks %q: %q", want, errOut)
		}
	}
	if out := fx.h.ok("attempt", "list"); strings.Contains(out, "a1") {
		t.Fatalf("the refused rules left an attempt:\n%s", out)
	}
	if _, err := os.Stat(fx.h.worktree("t1-a1")); !os.IsNotExist(err) {
		t.Fatalf("the refused rules left a worktree: %v", err)
	}
}

func TestAttemptStartAcceptsProjectRulesAtBudget(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	body := strings.Repeat("x", 4096)
	writeProjectRules(t, fx.h.home, "app", body)

	fx.startDefault()

	if prompt := startPrompt(fx); !strings.Contains(prompt, body) {
		t.Fatalf("prompt lacks the 4096-byte rules")
	}
}
