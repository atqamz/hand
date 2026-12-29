package cli

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

var scratchEnvVars = []string{"TMPDIR", "TMP", "TEMP", "GOTMPDIR", "CLAUDE_CODE_TMPDIR"}

const compactEnvVar = "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"

var envNamesFold = runtime.GOOS == "windows"

const (
	unixSocketPathLimit = 104
	unixSocketNameRoom  = 8
)

type exitStatus struct{ code int }

func (e exitStatus) Error() string { return "exit status " + strconv.Itoa(e.code) }

func cmdAttemptExec(r *runner, args []string) error {
	fs := flags("attempt _exec")
	dir := fs.String("dir", "", "")
	root := fs.String("root", "", "")
	compact := fs.Int("compact-percent", 0, "")
	noDisplay := fs.Bool("no-display", false, "")
	codexMCP := fs.Bool("codex-mcp", false, "")
	codexRepo := fs.String("codex-repo", "", "")
	claudeSkip := fs.Bool("claude-skip-bypass-warning", false, "")
	usageAccount := fs.String("usage-account", "", "")
	usageRoot := fs.String("usage-root", "", "")
	ompSkip := fs.Bool("omp-skip-setup", false, "")
	agyTrust := fs.String("agy-trust", "", "")
	accountHarness := fs.String("account-harness", "", "")
	accountFolder := fs.String("account-folder", "", "")
	if err := fs.Parse(args); err != nil {
		return usageError{fmt.Sprintf("attempt _exec: %v", err)}
	}
	if *compact < 0 || *compact > 100 {
		return usageError{fmt.Sprintf("attempt _exec: --compact-percent is %d; give 0 to 100, 0 is off", *compact)}
	}
	refusal := r.accountsRefusal()
	argv := fs.Args()
	scratch, fleetID, err := attemptScratch(*root, *dir, argv)
	if err != nil {
		return cmp.Or(refusal, err)
	}
	if warn := scratchSocketWarning(scratch); warn != "" {
		fmt.Fprintln(r.env.Stderr, "warning: "+warn)
	}
	if err := makePrivate(scratch); err != nil {
		return err
	}
	if refusal != nil {
		writeStartFailure(scratch, startFailure{Why: "accounts"})
		return refusal
	}
	if *accountFolder != "" {
		if info, err := os.Stat(*accountFolder); err != nil || !info.IsDir() {
			writeStartFailure(scratch, startFailure{Why: "account"})
			return fmt.Errorf("%w: attempt _exec: the folder of the chosen account is gone", state.ErrConflict)
		}
	}
	_, attemptID, _ := parseScratchKey(filepath.Base(scratch))
	if err := enterWorkerGroup(r.ctx(), r.environ(), fleetID, attemptID); err != nil {
		fmt.Fprintln(r.env.Stderr, "warning: this worker has no systemd group of its own: "+err.Error())
	} else if err := limitWorkers(r.ctx(), r.environ()); err != nil {
		fmt.Fprintln(r.env.Stderr, "warning: Hand could not set "+err.Error())
	}
	env := withEnv(scratchEnvironment(r.environ(), scratch, *compact, *noDisplay), "CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION=false")
	env = harness.AccountEnviron(env, *accountHarness, *accountFolder)
	if *ompSkip {
		env = append(slices.DeleteFunc(env, func(kv string) bool {
			name, _, _ := strings.Cut(kv, "=")
			return sameEnvName(name, "OMP_SKIP_SETUP")
		}), "OMP_SKIP_SETUP=1")
	}
	if *claudeSkip || *usageAccount != "" {
		statusLine := ""
		if exe, err := os.Executable(); err == nil && *usageAccount != "" {
			statusLine = statusLineCommand(exe, *usageRoot, *usageAccount)
		}
		argv = harness.ClaudeSettings(r.ctx(), argv, env, len(argv)-1, *claudeSkip, statusLine)
	}
	if *agyTrust != "" {
		argv = harness.AgyTrustWorktree(r.ctx(), argv, env, *agyTrust)
	}
	if *codexMCP {
		amended, err := codexMCPStep(argv, env, *codexRepo)
		var failed execFailure
		if errors.As(err, &failed) {
			writeStartFailure(scratch, failed.why)
			fmt.Fprintln(r.env.Stderr, "attempt _exec: "+failed.Error())
			return exitStatus{failed.code}
		}
		if err != nil {
			return err
		}
		argv = amended
	}
	err = replaceProcess(argv, env)
	if code, ok := processExitCode(err); ok {
		return exitStatus{code}
	}
	if err != nil {
		writeStartFailure(scratch, replaceFailure(err))
	}
	return err
}

func cmdSupervisorExec(r *runner, args []string) error {
	fs := flags("supervisor _exec")
	accountHarness := fs.String("account-harness", "", "")
	accountFolder := fs.String("account-folder", "", "")
	if err := fs.Parse(args); err != nil {
		return usageError{fmt.Sprintf("supervisor _exec: %v", err)}
	}
	argv := fs.Args()
	if harness.AccountVar(*accountHarness) == "" || *accountFolder == "" || len(argv) == 0 {
		return usageError{"supervisor _exec: give --account-harness, --account-folder and a command"}
	}
	if info, err := os.Stat(*accountFolder); err != nil || !info.IsDir() {
		return fmt.Errorf("%w: supervisor _exec: the folder of the chosen account is gone", state.ErrConflict)
	}
	err := replaceProcess(argv, harness.AccountEnviron(r.environ(), *accountHarness, *accountFolder))
	if code, ok := processExitCode(err); ok {
		return exitStatus{code}
	}
	return err
}

func scratchShapeUsage(dir string) error {
	return usageError{fmt.Sprintf("attempt _exec: --dir must be the attempt's scratch folder, <fleet home>/scratch/tN-aM, not %s", dir)}
}

func attemptScratch(root, dir string, argv []string) (string, string, error) {
	if dir == "" || !filepath.IsAbs(dir) || len(argv) == 0 {
		return "", "", scratchShapeUsage(dir)
	}
	path := filepath.Clean(dir)
	key := filepath.Base(path)
	if _, _, ok := parseScratchKey(key); !ok {
		return "", "", scratchShapeUsage(dir)
	}
	home := filepath.Dir(filepath.Dir(path))
	if info, err := os.Stat(home); err != nil {
		return "", "", fmt.Errorf("attempt _exec: the fleet home for %s is gone: %w", path, err)
	} else if !info.IsDir() {
		return "", "", scratchShapeUsage(dir)
	}
	if info, err := os.Stat(filepath.Join(home, "hand.db")); err != nil || !info.Mode().IsRegular() {
		return "", "", scratchShapeUsage(dir)
	}
	realHome, id, err := registeredHome(root, home, key, dir)
	if err != nil {
		return "", "", err
	}
	for _, p := range []string{filepath.Join(home, "scratch"), path} {
		info, err := os.Lstat(p)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", "", scratchShapeUsage(dir)
		}
		if err == nil && !info.IsDir() {
			return "", "", scratchShapeUsage(dir)
		}
	}
	expected := filepath.Join(realHome, "scratch", key)
	realPath, err := canonical(path)
	if err != nil {
		return "", "", err
	}
	if !samePath(realPath, expected) {
		return "", "", scratchShapeUsage(dir)
	}
	return expected, id, nil
}

func sharedRoot(given string) (string, error) {
	if given == "" || !filepath.IsAbs(given) {
		return "", fmt.Errorf("%w: --root must be the shared folder's absolute path", state.ErrInvalid)
	}
	return canonical(given)
}

func registeredHome(given, home, key, dir string) (string, string, error) {
	realHome, err := canonical(home)
	if err != nil {
		return "", "", err
	}
	root, err := sharedRoot(given)
	if err != nil {
		return "", "", fmt.Errorf("attempt _exec: %w", err)
	}
	ids, err := fleet.IDs(root)
	if err != nil {
		return "", "", scratchShapeUsage(dir)
	}
	claimed, owner := 0, ""
	for _, id := range ids {
		recorded, err := fleet.Home(root, id)
		if err != nil {
			continue
		}
		real, err := canonical(recorded)
		if err != nil || !samePath(real, realHome) {
			continue
		}
		if info, err := os.Lstat(filepath.Join(root, "worktrees", id, key)); err != nil || !info.IsDir() {
			continue
		}
		claimed, owner = claimed+1, id
	}
	if claimed != 1 {
		return "", "", scratchShapeUsage(dir)
	}
	return realHome, owner, nil
}

func scratchSocketWarning(dir string) string {
	if runtime.GOOS == "windows" || len(dir)+unixSocketNameRoom <= unixSocketPathLimit {
		return ""
	}
	return fmt.Sprintf("the scratch folder path is %d bytes; a Unix socket inside it may fail with \"AF_UNIX path too long\" (sun_path holds 104 bytes on macOS and 108 on Linux, including the socket's own name)", len(dir))
}

func (r *runner) environ() []string {
	if r.env.Environ != nil {
		return r.env.Environ()
	}
	return os.Environ()
}

func (r *runner) programEnviron() []string {
	if r.env.given != nil {
		return r.env.given()
	}
	return r.environ()
}

func scratchEnvironment(environ []string, dir string, compact int, noDisplay bool) []string {
	out := make([]string, 0, len(environ)+len(scratchEnvVars)+1)
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if slices.Contains(scratchEnvVars, name) || compact > 0 && sameEnvName(name, compactEnvVar) || noDisplay && (sameEnvName(name, "DISPLAY") || sameEnvName(name, "WAYLAND_DISPLAY")) {
			continue
		}
		out = append(out, kv)
	}
	for _, name := range scratchEnvVars {
		out = append(out, name+"="+dir)
	}
	if compact > 0 {
		out = append(out, compactEnvVar+"="+strconv.Itoa(compact))
	}
	return out
}

func sameEnvName(a, b string) bool {
	if envNamesFold {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func processExitCode(err error) (int, bool) {
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		return exited.ExitCode(), true
	}
	return 0, false
}
