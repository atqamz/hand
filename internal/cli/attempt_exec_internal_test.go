package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func TestScratchEnvironmentReplacesEveryTempVariable(t *testing.T) {
	t.Parallel()
	got := scratchEnvironment([]string{"A=1", "TMPDIR=/tmp", "TMP=/tmp", "TEMP=/tmp", "GOTMPDIR=/tmp", "CLAUDE_CODE_TMPDIR=/tmp", "B=2"}, "/scratch", 0, false)
	want := []string{"A=1", "B=2", "TMPDIR=/scratch", "TMP=/scratch", "TEMP=/scratch", "GOTMPDIR=/scratch", "CLAUDE_CODE_TMPDIR=/scratch"}
	if !slices.Equal(got, want) {
		t.Fatalf("environment = %q, want %q", got, want)
	}
}

func TestScratchSocketWarningCoversTheSunPathLimit(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("sun_path is a Unix limit")
	}
	for _, tc := range []struct {
		length int
		warn   bool
	}{{96, false}, {97, true}, {116, true}} {
		got := scratchSocketWarning(strings.Repeat("d", tc.length))
		if (got != "") != tc.warn {
			t.Errorf("%d bytes: warning = %q, want a warning: %v", tc.length, got, tc.warn)
		}
	}
}

func TestProcessExitCodeTranslatesANonzeroExit(t *testing.T) {
	t.Parallel()
	name, args := "/bin/sh", []string{"-c", "exit 7"}
	if runtime.GOOS == "windows" {
		name = os.Getenv("ComSpec")
		if name == "" {
			t.Skip("no ComSpec")
		}
		args = []string{"/c", "exit 7"}
	}
	err := exec.Command(name, args...).Run()
	if code, ok := processExitCode(err); !ok || code != 7 {
		t.Fatalf("processExitCode(%v) = %d, %v; want 7, true", err, code, ok)
	}
	if code, ok := processExitCode(errors.New("not a process exit")); ok {
		t.Fatalf("processExitCode of a plain error = %d, true; want false", code)
	}
}

func TestScratchEnvironmentSetsTheCompactPercentOnlyWhenGiven(t *testing.T) {
	old := envNamesFold
	envNamesFold = false
	t.Cleanup(func() { envNamesFold = old })
	inherited := []string{"A=1", "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE=90", "claude_autocompact_pct_override=80"}
	want0 := []string{"A=1", "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE=90", "claude_autocompact_pct_override=80", "TMPDIR=/scratch", "TMP=/scratch", "TEMP=/scratch", "GOTMPDIR=/scratch", "CLAUDE_CODE_TMPDIR=/scratch"}
	if got := scratchEnvironment(inherited, "/scratch", 0, false); !slices.Equal(got, want0) {
		t.Fatalf("environment without a percent = %q, want %q", got, want0)
	}
	got := scratchEnvironment(inherited, "/scratch", 60, false)
	var found []string
	for _, kv := range got {
		if strings.EqualFold(strings.SplitN(kv, "=", 2)[0], "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE") {
			found = append(found, kv)
		}
	}
	if want := []string{"claude_autocompact_pct_override=80", "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE=60"}; !slices.Equal(found, want) {
		t.Fatalf("percent entries = %q, want %q (an exact-case inherited value replaced, a differently cased one kept on a case-sensitive system)", found, want)
	}
}

func TestScratchEnvironmentReplacesTheCompactPercentInAnyCaseOnWindows(t *testing.T) {
	old := envNamesFold
	envNamesFold = true
	t.Cleanup(func() { envNamesFold = old })
	got := scratchEnvironment([]string{"Claude_Autocompact_Pct_Override=90", "A=1"}, "/scratch", 60, false)
	want := []string{"A=1", "TMPDIR=/scratch", "TMP=/scratch", "TEMP=/scratch", "GOTMPDIR=/scratch", "CLAUDE_CODE_TMPDIR=/scratch", "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE=60"}
	if !slices.Equal(got, want) {
		t.Fatalf("environment = %q, want %q", got, want)
	}
}

func TestScratchEnvironmentStripsTheDisplayOnlyWhenDisabled(t *testing.T) {
	t.Parallel()
	in := []string{"A=1", "DISPLAY=:1", "WAYLAND_DISPLAY=wayland-1"}
	kept := []string{"A=1", "DISPLAY=:1", "WAYLAND_DISPLAY=wayland-1", "TMPDIR=/scratch", "TMP=/scratch", "TEMP=/scratch", "GOTMPDIR=/scratch", "CLAUDE_CODE_TMPDIR=/scratch"}
	if got := scratchEnvironment(in, "/scratch", 0, false); !slices.Equal(got, kept) {
		t.Fatalf("default environment = %q, want %q", got, kept)
	}
	stripped := []string{"A=1", "TMPDIR=/scratch", "TMP=/scratch", "TEMP=/scratch", "GOTMPDIR=/scratch", "CLAUDE_CODE_TMPDIR=/scratch"}
	if got := scratchEnvironment(in, "/scratch", 0, true); !slices.Equal(got, stripped) {
		t.Fatalf("display-stripped environment = %q, want %q", got, stripped)
	}
}

func TestStartNoteNeedsAScratchDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, startNoteName), []byte(`{"why":"exec-denied"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if got := (&runner{}).startFailureNote(state.Attempt{Harness: "claude"}); got != "" {
		t.Fatalf("note = %q", got)
	}
}
