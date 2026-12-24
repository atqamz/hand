package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/redact"
	"github.com/atqamz/hand/internal/secret"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

const (
	maxSecretValue   = 32 << 10
	maxSecretLine    = 200
	maxSecretCommand = 2000
	maxSecretOutput  = 64 << 10
)

var (
	secretWaitDelay  = 5 * time.Second
	errSecretAborted = errors.New("aborted; nothing was stored")
	errMoreLines     = errors.New("more than one line was pasted; nothing was stored; pipe a value with several lines into this command")
	errSecretName    = fmt.Errorf("%w: a secret's name is 1 to 64 of a-z, 0-9 and -, and never a value", state.ErrInvalid)
)

var envVarName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

var refusedVars = []string{
	"SHELL", "IFS", "ENV", "PWD", "OLDPWD", "CDPATH", "COMSPEC", "PSMODULEPATH",
	"BASH_ENV", "PROMPT_COMMAND", "SHELLOPTS", "BASHOPTS", "PS4", "ZDOTDIR", "FPATH",
	"NODE_OPTIONS", "NODE_PATH", "PYTHONPATH", "PYTHONHOME", "PYTHONSTARTUP", "PYTHONINSPECT", "PERL5LIB", "PERL5OPT", "PERL5DB", "PERLLIB", "RUBYLIB", "RUBYOPT",
	"JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS", "JDK_JAVA_OPTIONS", "CLASSPATH", "GIT_SSH", "GIT_SSH_COMMAND", "GIT_EXEC_PATH", "GIT_EXTERNAL_DIFF",
	"GCONV_PATH", "LOCPATH", "NLSPATH", "HOSTALIASES", "RES_OPTIONS", "GLIBC_TUNABLES", "OPENSSL_CONF",
}

var refusedVarPrefixes = []string{"LD_", "DYLD_", "LC_", "BASH_FUNC_", "GIT_CONFIG", "HAND_"}

var shortEnv = []string{"PATH", "HOME", "USER", "LOGNAME", "LANG", "LANGUAGE", "TZ", "TMPDIR", "TEMP", "TMP", "TERM"}

var shortEnvWindows = []string{"USERNAME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA", "SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "PATHEXT"}

var scriptShells = []string{"sh", "bash", "dash", "zsh", "ksh", "mksh", "ash", "csh", "tcsh", "fish", "rbash"}

func init() {
	commands["secret"] = cmdSecret
}

func cmdSecret(r *runner, args []string) error {
	table := map[string]handler{
		"add":     cmdSecretAdd,
		"allow":   cmdSecretAllow,
		"ask":     cmdSecretAsk,
		"check":   cmdSecretCheck,
		"history": cmdSecretHistory,
		"list":    cmdSecretList,
		"output":  cmdSecretOutput,
		"remove":  cmdSecretRemove,
		"run":     cmdSecretRun,
	}
	usage := "usage: hand secret SUBCOMMAND; subcommands: " + names(table)
	if len(args) > 0 {
		if h, ok := table[args[0]]; ok {
			return h(r, args[1:])
		}
		if args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
			return helpError{usage + "\n"}
		}
	}
	return usageError{usage}
}

func secretArgs(fs *flag.FlagSet, args []string, least, most int, usage string) ([]string, error) {
	pos, err := parseArgs(fs, args)
	var help helpError
	if errors.As(err, &help) {
		return nil, help
	}
	if err != nil || len(pos) < least || len(pos) > most {
		return nil, usageError{"usage: hand " + usage}
	}
	return pos, nil
}

func (r *runner) needTerminal(command string, ok bool) error {
	if !ok {
		return fmt.Errorf("%w: `hand %s` needs a terminal: the operator runs it, not an agent", state.ErrConflict, command)
	}
	return nil
}

func (r *runner) stderrTerminal() bool {
	if r.env.StderrTerminal != nil {
		return r.env.StderrTerminal()
	}
	return fileTerminal(os.Stderr)
}

type vault struct {
	st     *state.Store
	fleet  string
	key    secret.Key
	keyErr error
}

func (r *runner) vault(ctx context.Context) (*vault, error) {
	st, err := r.store()
	if err != nil {
		return nil, err
	}
	v, err := r.vaultOn(ctx, st)
	if err != nil {
		st.Close()
	}
	return v, err
}

func (r *runner) vaultOn(ctx context.Context, st *state.Store) (*vault, error) {
	f, err := st.Fleet(ctx)
	if err != nil {
		return nil, err
	}
	v := &vault{st: st, fleet: f.ID}
	v.key, v.keyErr = secret.Load(r.root)
	return v, nil
}

func (v *vault) unseal(kind, name string, sealed []byte) (string, error) {
	if v.keyErr != nil {
		return "", v.keyErr
	}
	plain, err := v.key.Open(sealed, v.fleet, kind, name)
	return string(plain), err
}

func (v *vault) open(name string, sealed []byte) (string, error) {
	return v.unseal("value", name, sealed)
}

func (v *vault) values(ctx context.Context) ([]string, error) {
	secrets, err := v.st.Secrets(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range secrets {
		if s.Value == nil {
			continue
		}
		if value, err := v.open(s.Name, s.Value); err == nil {
			out = append(out, value)
		}
	}
	return out, nil
}

func holds(text string, values []string) bool {
	return secret.Contains(text, values) || slices.Contains(values, text)
}

func literal(text string, values []string) bool {
	return redact.Text(text) != text || holds(text, values)
}

func cmdSecretAdd(r *runner, args []string) error {
	fs := flags("secret add")
	var note *string
	fs.Func("note", "what the secret is for; never the value", func(s string) error {
		note = &s
		return nil
	})
	pos, err := secretArgs(fs, args, 1, 1, "secret add NAME [--note TEXT]; the value is asked for and is never an argument")
	if err != nil {
		return err
	}
	name := pos[0]
	if !state.ValidProjectName(name) {
		return errSecretName
	}
	typed := r.terminal()
	if err := r.needTerminal("secret add", typed || r.stderrTerminal()); err != nil {
		return err
	}
	ctx := r.ctx()
	v, err := r.vault(ctx)
	if err != nil {
		return err
	}
	defer v.st.Close()
	secrets, err := v.st.Secrets(ctx)
	if err != nil {
		return err
	}
	valuesExist := slices.ContainsFunc(secrets, func(s state.Secret) bool { return s.Value != nil })
	if errors.Is(v.keyErr, secret.ErrNoKey) {
		v.key, v.keyErr = secret.Create(r.root, valuesExist)
	}
	if v.keyErr != nil {
		return fmt.Errorf("%w: %w", state.ErrConflict, v.keyErr)
	}
	others, err := v.values(ctx)
	if err != nil {
		return err
	}
	if literal(name, others) {
		return errSecretName
	}
	value, err := r.readSecret(name, typed)
	if err != nil {
		return err
	}
	if literal(name, []string{value}) {
		return errSecretName
	}
	kept := ""
	if note != nil {
		kept = *note
	} else if i := slices.IndexFunc(secrets, func(s state.Secret) bool { return s.Name == name }); i >= 0 {
		kept = secrets[i].Note
	}
	if !oneShortLine(kept) || literal(kept, append(others, value)) {
		return fmt.Errorf("%w: a note is one line of at most %d characters and never a value; replace it with --note", state.ErrInvalid, maxSecretLine)
	}
	sealed, err := v.key.Seal([]byte(value), v.fleet, "value", name)
	if err != nil {
		return err
	}
	if err := v.st.SetSecret(ctx, name, sealed, note); err != nil {
		return err
	}
	var d toon.Doc
	d.Field("secret", name)
	d.Field("value", "set")
	return r.print(&d)
}

func (r *runner) readSecret(name string, typed bool) (string, error) {
	var data []byte
	var err error
	prompt := "Value of " + name + " (not shown): "
	if f, ok := r.env.Stdin.(*os.File); typed && ok {
		data, err = readHidden(f, r.env.Stderr, prompt, maxSecretValue)
	} else {
		data, err = io.ReadAll(io.LimitReader(r.env.Stdin, maxSecretValue+3))
		if n := len(data); n > 0 && data[n-1] == '\n' {
			data = data[:n-1]
			if n > 1 && data[n-2] == '\r' {
				data = data[:n-2]
			}
		}
	}
	if err != nil {
		return "", err
	}
	if len(data) == 0 || len(data) > maxSecretValue || !utf8.Valid(data) || slices.Contains(data, 0) {
		return "", fmt.Errorf("%w: a value is 1 to %d bytes of UTF-8 text without NUL; nothing was stored", state.ErrInvalid, maxSecretValue)
	}
	return string(data), nil
}

func unprintable(c rune) bool { return !unicode.IsPrint(c) }

func oneShortLine(s string) bool {
	return utf8.RuneCountInString(s) <= maxSecretLine && !strings.ContainsFunc(s, unprintable)
}

func cmdSecretList(r *runner, args []string) error {
	if _, err := secretArgs(flags("secret list"), args, 0, 0, "secret list"); err != nil {
		return err
	}
	ctx := r.ctx()
	v, err := r.vault(ctx)
	if err != nil {
		return err
	}
	defer v.st.Close()
	secrets, err := v.st.Secrets(ctx)
	if err != nil {
		return err
	}
	var rows [][]string
	var help []string
	for _, s := range secrets {
		value := "not set"
		if s.Value != nil {
			value = "set"
			if _, err := v.open(s.Name, s.Value); err != nil {
				value = "unreadable"
				help = []string{err.Error() + "; restore the key, or add the value again"}
			}
		}
		rows = append(rows, []string{s.Name, s.Note, value, s.Permission, s.LastUsed})
	}
	var d toon.Doc
	d.Rows("secrets", []string{"name", "note", "value", "permission", "last_use"}, rows)
	d.Help(help...)
	return r.print(&d)
}

func cmdSecretAllow(r *runner, args []string) error {
	pos, err := secretArgs(flags("secret allow"), args, 2, 2, "secret allow NAME "+strings.Join(state.SecretPermissions, "|"))
	if err != nil {
		return err
	}
	if err := r.needTerminal("secret allow", r.terminal()); err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.AllowSecret(r.ctx(), pos[0], pos[1]); err != nil {
		return err
	}
	var d toon.Doc
	d.Field("secret", pos[0])
	d.Field("permission", pos[1])
	return r.print(&d)
}

func cmdSecretRemove(r *runner, args []string) error {
	pos, err := secretArgs(flags("secret remove"), args, 1, 1, "secret remove NAME")
	if err != nil {
		return err
	}
	if err := r.needTerminal("secret remove", r.terminal()); err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.RemoveSecret(r.ctx(), pos[0]); err != nil {
		return err
	}
	var d toon.Doc
	d.Field("removed", pos[0])
	return r.print(&d)
}

type envRefs []state.SecretRef

func (e *envRefs) String() string { return "" }

func (e *envRefs) Set(s string) error {
	variable, name, ok := strings.Cut(s, "=")
	if !ok || !envVarName.MatchString(variable) || !state.ValidProjectName(name) || slices.ContainsFunc(*e, func(r state.SecretRef) bool { return strings.EqualFold(r.Env, variable) }) {
		return errors.New("bad")
	}
	*e = append(*e, state.SecretRef{Env: variable, Name: name})
	return nil
}

const (
	secretRunUsage   = `secret run --env VAR=NAME [--env VAR=NAME] --reason TEXT -- PROGRAM [ARG...], or secret run uN; VAR is a variable name used once, NAME a secret's name, TEXT one line of at most 200 characters`
	secretCheckUsage = `secret check --env VAR=NAME [--env VAR=NAME] [--reason TEXT] -- PROGRAM [ARG...]`
	secretAskUsage   = `secret ask NAME --reason TEXT --where TEXT; TEXT is one line of at most 200 characters and never a value`
)

func useID(ref string) (int64, bool) {
	digits, ok := strings.CutPrefix(ref, "u")
	id, err := strconv.ParseInt(digits, 10, 64)
	return id, ok && err == nil && id > 0
}

func cmdSecretRun(r *runner, args []string) error {
	return r.secretCommand(args, secretRunUsage, false)
}

func cmdSecretCheck(r *runner, args []string) error {
	return r.secretCommand(args, secretCheckUsage, true)
}

func (r *runner) secretCommand(args []string, usage string, check bool) error {
	name := "secret run"
	if check {
		name = "secret check"
	}
	fs := flags(name)
	var refs envRefs
	fs.Var(&refs, "env", "VAR=NAME: put secret NAME in the variable VAR; repeatable")
	purpose := fs.String("reason", "", "why the run is needed, one line")
	cut := slices.Index(args, "--")
	if cut < 0 {
		pos, err := secretArgs(fs, args, 1, 1, usage)
		if err != nil {
			return err
		}
		id, ok := useID(pos[0])
		if !ok || fs.NFlag() > 0 || check {
			return usageError{"usage: hand " + usage}
		}
		return r.startSecretUse(id)
	}
	if _, err := secretArgs(fs, args[:cut], 0, 0, usage); err != nil {
		return err
	}
	argv := args[cut+1:]
	if len(refs) == 0 || len(argv) == 0 || argv[0] == "" || !check && strings.TrimSpace(*purpose) == "" || !oneShortLine(*purpose) ||
		slices.ContainsFunc(argv, func(a string) bool { return !utf8.ValidString(a) }) {
		return usageError{"usage: hand " + usage}
	}
	return r.runSecret(refs, *purpose, argv, check)
}

func cmdSecretAsk(r *runner, args []string) error {
	fs := flags("secret ask")
	purpose := fs.String("reason", "", "why the secret is needed, one line")
	place := fs.String("where", "", "where the operator finds the value, one line")
	pos, err := secretArgs(fs, args, 1, 1, secretAskUsage)
	if err != nil {
		return err
	}
	name := pos[0]
	if !state.ValidProjectName(name) {
		return errSecretName
	}
	if strings.TrimSpace(*purpose) == "" || strings.TrimSpace(*place) == "" || !oneShortLine(*purpose) || !oneShortLine(*place) {
		return usageError{"usage: hand " + secretAskUsage}
	}
	ctx := context.WithoutCancel(r.ctx())
	attempt, top, hereErr := r.attemptHere(ctx)
	if errors.Is(hereErr, state.ErrConflict) {
		return hereErr
	}
	v, err := r.vault(ctx)
	if err != nil {
		return err
	}
	defer v.st.Close()
	u, err := r.secretCaller(ctx, v.st, attempt, top, hereErr)
	if err != nil {
		return err
	}
	if u.TaskID == 0 {
		return fmt.Errorf("%w: `hand secret ask` puts a card on a task, so a worker runs it in its worktree; the operator adds a value with `hand secret add NAME`", state.ErrConflict)
	}
	values, err := v.values(ctx)
	if err != nil {
		return err
	}
	u.Secrets, u.Purpose, u.Place = []state.SecretRef{{Name: name}}, *purpose, *place
	for _, text := range []*string{&u.Secrets[0].Name, &u.Purpose, &u.Place} {
		if literal(*text, values) {
			*text, u.Reason = "[redacted]", "literal-secret"
		}
	}
	if u.Reason == "" {
		cache, err := v.st.RunnerCache(ctx)
		if err != nil {
			return err
		}
		if cache {
			u.Reason = "on-runner"
		}
	}
	u, works, err := v.st.RequestSecretAsk(ctx, u, state.SecretRequest{Open: v.open, Card: secretAskCard})
	if err != nil {
		return err
	}
	if works {
		var d toon.Doc
		d.Field("secret", name)
		d.Field("value", "set")
		return r.print(&d)
	}
	return r.printSecretUse(u, v.keyErr)
}

func (r *runner) secretCaller(ctx context.Context, st *state.Store, attempt int64, top string, hereErr error) (state.SecretUse, error) {
	u := state.SecretUse{Who: "agent"}
	switch {
	case hereErr == nil:
		a, err := st.Attempt(ctx, attempt)
		if err != nil {
			return u, err
		}
		if real, err := filepath.EvalSymlinks(a.Worktree); err != nil || real != top {
			return u, fmt.Errorf("%w: %s is not the worktree of attempt %s", state.ErrConflict, top, state.AttemptRef(attempt))
		}
		u.Who, u.TaskID, u.AttemptID = state.AttemptRef(a.ID), a.TaskID, a.ID
	case r.terminal():
		u.Who = "operator"
	case r.generation != "":
		u.Who = "supervisor"
	}
	return u, nil
}

func (r *runner) secretLock(id int64) string {
	return filepath.Join(r.home, "locks", "secret-"+state.SecretUseRef(id)+".lock")
}

func (r *runner) loseSecretUses(ctx context.Context, st *state.Store) error {
	return st.LoseSecretUses(ctx, func(id int64) (bool, error) { return flock.Held(r.secretLock(id)) })
}

func (r *runner) secretHold(release *func()) func(int64) error {
	return func(id int64) error {
		unlock, ok, err := r.lock("secret-"+state.SecretUseRef(id), false)
		if err == nil && !ok {
			err = fmt.Errorf("%w: use %s is already running", state.ErrConflict, state.SecretUseRef(id))
		}
		*release = unlock
		return err
	}
}

func (r *runner) releaseSecretLock(release func(), id int64) {
	if release != nil {
		release()
		_ = os.Remove(r.secretLock(id))
	}
}

func realFolder(dir string) string {
	real, err := filepath.EvalSymlinks(dir)
	if info, statErr := os.Stat(real); err != nil || statErr != nil || !info.IsDir() {
		return ""
	}
	return real
}

func secretFiles(program, folder, search string, argv []string) ([]secret.File, error) {
	return secret.Files(program, folder, argv[1:], func(name string) string { return findProgram(name, folder, search) })
}

func (r *runner) runSecret(refs []state.SecretRef, purpose string, argv []string, check bool) error {
	ctx := context.WithoutCancel(r.ctx())
	attempt, top, hereErr := r.attemptHere(ctx)
	if errors.Is(hereErr, state.ErrConflict) {
		return hereErr
	}
	v, err := r.vault(ctx)
	if err != nil {
		return err
	}
	defer v.st.Close()
	u, err := r.secretCaller(ctx, v.st, attempt, top, hereErr)
	if err != nil {
		return err
	}
	wd, err := r.getwd()
	if err != nil {
		return err
	}
	u.Secrets, u.Command, u.Purpose = refs, argv, purpose
	values, err := v.values(ctx)
	if err != nil {
		return err
	}
	if u.Folder = realFolder(wd); u.Folder == "" {
		u.Folder = wd
	}
	u.SearchPath = absoluteSearch(r.env.Getenv("PATH"))
	program := findProgram(argv[0], u.Folder, u.SearchPath)
	if u.Reason, err = r.refuseSecretRun(ctx, v.st, &u, program, values); err != nil {
		return err
	}
	var filesErr error
	if u.Reason == "" {
		u.Checked.Files, filesErr = secretFiles(program, u.Folder, u.SearchPath, argv)
		if holds(u.Folder, values) || holds(u.SearchPath, values) || slices.ContainsFunc(u.Checked.Files, func(f secret.File) bool { return holds(f.Path, values) || holds(f.Real, values) }) {
			u.Command, u.Folder, u.SearchPath, u.Checked.Files, u.Reason = []string{"[redacted]"}, "[redacted]", "[redacted]", nil, "literal-secret"
		}
		var script secret.Unnamed
		if errors.As(filesErr, &script) && !holds(string(script), values) {
			filesErr = fmt.Errorf("%w; it stopped at the `#!` line of %s", filesErr, visible(string(script)))
		}
	}
	var release func()
	u, given, err := v.st.RequestSecretUse(ctx, u, state.SecretRequest{Open: v.open, Hold: r.secretHold(&release), Card: secretRunCard(program), Unchecked: filesErr, DryRun: check})
	defer func() { r.releaseSecretLock(release, u.ID) }()
	if err != nil {
		return err
	}
	switch {
	case check:
		return r.printSecretCheck(u, v.keyErr)
	case u.State == state.UseWaiting && u.Answer != "":
		return r.startSecretUse(u.ID)
	case u.State != state.UseRunning:
		return r.printSecretUse(u, v.keyErr)
	}
	return r.execSecret(ctx, v, u, program, r.secretEnviron(u), values, given)
}

func (r *runner) execSecret(ctx context.Context, v *vault, u state.SecretUse, program string, env, values, given []string) error {
	for i, ref := range u.Secrets {
		env = append(env, ref.Env+"="+given[i])
	}
	masker := secret.NewMasker(maxSecretOutput, append(values, given...))
	cmd := &exec.Cmd{Path: program, Args: u.Command, Env: env, Dir: u.Folder, Stdout: masker, Stderr: masker, WaitDelay: secretWaitDelay}
	reason, code := startSecretProgram(cmd)
	var sealed []byte
	if reason != "not-started" {
		var err error
		if sealed, err = v.key.Seal(masker.End(redact.Text), v.fleet, "output", state.SecretUseRef(u.ID)); err != nil {
			return err
		}
	}
	if err := v.st.FinishSecretUse(ctx, u.ID, reason, code, sealed); err != nil {
		return err
	}
	u.State, u.Reason, u.ExitCode = state.UseFinished, reason, code
	return r.printSecretUse(u, nil)
}

func (r *runner) startSecretUse(id int64) error {
	ctx := context.WithoutCancel(r.ctx())
	attempt, top, hereErr := r.attemptHere(ctx)
	if errors.Is(hereErr, state.ErrConflict) {
		return hereErr
	}
	v, err := r.vault(ctx)
	if err != nil {
		return err
	}
	defer v.st.Close()
	if err := r.loseSecretUses(ctx, v.st); err != nil {
		return err
	}
	u, err := v.st.SecretUse(ctx, id)
	if err != nil {
		return err
	}
	if u.State != state.UseWaiting || u.Answer == "" {
		return r.printSecretUse(u, v.keyErr)
	}
	caller, err := r.secretCaller(ctx, v.st, attempt, top, hereErr)
	if err != nil {
		return err
	}
	values, err := v.values(ctx)
	if err != nil {
		return err
	}
	folder, program := realFolder(u.Folder), ""
	var files []secret.File
	if folder != "" {
		program = findProgram(u.Command[0], u.Folder, u.SearchPath)
		if files, err = secretFiles(program, u.Folder, u.SearchPath, u.Command); err != nil && !errors.Is(err, secret.ErrUnnamed) {
			return err
		}
	}
	var release func()
	u, given, err := v.st.StartSecretUse(ctx, id, caller.TaskID, folder, files, state.SecretRequest{Open: v.open, Hold: r.secretHold(&release)})
	defer func() { r.releaseSecretLock(release, id) }()
	if err != nil {
		return err
	}
	if u.State != state.UseRunning || given == nil {
		return r.printSecretUse(u, v.keyErr)
	}
	return r.execSecret(ctx, v, u, program, r.secretEnviron(u), values, given)
}

func (r *runner) secretEnviron(u state.SecretUse) []string {
	env := slices.DeleteFunc(shortEnviron(r.environ()), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return sameEnvName(name, "PATH")
	})
	return append(env, "PATH="+u.SearchPath)
}

func absoluteSearch(path string) string {
	var dirs []string
	for _, dir := range filepath.SplitList(path) {
		if filepath.IsAbs(dir) && !strings.ContainsRune(dir, os.PathListSeparator) {
			dirs = append(dirs, filepath.Clean(dir))
		}
	}
	if len(dirs) == 0 {
		return os.DevNull
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

func startSecretProgram(cmd *exec.Cmd) (string, *int) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, runSignals()...)
	defer signal.Stop(sig)
	if err := cmd.Start(); err != nil {
		return "not-started", nil
	}
	waited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waited)
	}()
	for {
		select {
		case s := <-sig:
			if forward, _ := runSignalAction(s); forward {
				_ = cmd.Process.Signal(s)
			}
		case <-waited:
			code, ok := waitExitCode(cmd.ProcessState)
			if !ok {
				return "signal", nil
			}
			if cmd.ProcessState.ExitCode() < 0 {
				return "signal", &code
			}
			return "exit", &code
		}
	}
}

func (r *runner) refuseSecretRun(ctx context.Context, st *state.Store, u *state.SecretUse, program string, values []string) (string, error) {
	hit := false
	hide := func(s *string) {
		if literal(*s, values) {
			*s, hit = "[redacted]", true
		}
	}
	command := strings.Join(u.Command, " ")
	argvHit := literal(command, values) || slices.ContainsFunc(u.Command, func(a string) bool { return literal(a, values) })
	if argvHit {
		u.Command, hit = []string{"[redacted]"}, true
	}
	hide(&u.Purpose)
	for i := range u.Secrets {
		hide(&u.Secrets[i].Env)
		hide(&u.Secrets[i].Name)
	}
	if hit {
		return "literal-secret", nil
	}
	runner, err := st.RunnerCache(ctx)
	if err != nil || runner {
		return "on-runner", err
	}
	if utf8.RuneCountInString(command) > maxSecretCommand {
		u.Command = []string{string([]rune(command)[:maxSecretCommand]) + "..."}
		return "too-long", nil
	}
	for _, ref := range u.Secrets {
		if refusedVariable(ref.Env) {
			return "variable", nil
		}
	}
	if program == "" {
		return "program", nil
	}
	if shellText(u.Command, program) {
		return "shell-text", nil
	}
	return "", nil
}

func refusedVariable(name string) bool {
	name = strings.ToUpper(name)
	return slices.Contains(slices.Concat(refusedVars, shortEnv, shortEnvWindows), name) || slices.ContainsFunc(refusedVarPrefixes, func(p string) bool { return strings.HasPrefix(name, p) })
}

func findProgram(name, dir, search string) string {
	if filepath.Base(name) != name {
		if !filepath.IsAbs(name) {
			name = filepath.Join(dir, name)
		}
		search, name = filepath.Dir(name), filepath.Base(name)
	}
	p, err := harness.LookPath(name, search)
	if err != nil {
		return ""
	}
	return p
}

func shellText(argv []string, program string) bool {
	found := []string{program}
	if real, err := filepath.EvalSymlinks(program); err == nil {
		found = append(found, real)
	}
	for _, p := range found {
		base := strings.TrimSuffix(strings.ToLower(filepath.Base(p)), ".exe")
		switch {
		case base == "env" || base == "cmd":
			return true
		case slices.Contains(scriptShells, base) && (len(argv) < 2 || strings.HasPrefix(argv[1], "-") || strings.HasPrefix(argv[1], "+")):
			return true
		case (base == "powershell" || base == "pwsh") && !powershellFile(argv[1:]):
			return true
		}
	}
	return false
}

func powershellFile(args []string) bool {
	for i := 0; i < len(args); i++ {
		switch strings.ToLower(args[i]) {
		case "-file", "-f":
			return true
		case "-noprofile", "-nop", "-nologo", "-noninteractive":
		case "-executionpolicy", "-ep":
			i++
		default:
			return false
		}
	}
	return false
}

func shortEnviron(environ []string) []string {
	keep := shortEnv
	if runtime.GOOS == "windows" {
		keep = append(slices.Clone(keep), shortEnvWindows...)
	}
	out := []string{}
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if slices.ContainsFunc(keep, func(k string) bool { return sameEnvName(name, k) }) || strings.HasPrefix(name, "LC_") {
			out = append(out, kv)
		}
	}
	return out
}

const (
	secretAddHelp    = "nothing ran: `hand secret list` shows the names and which have a value; ask for a missing one with `hand secret ask NAME --reason TEXT --where TEXT`, or the operator adds it with `hand secret add NAME` in a terminal"
	secretScriptHelp = "nothing ran: put the commands in a script file and run that file; Hand runs no command text, no `env` wrapper, no shell option and no command over 2000 characters"
	secretWaitHelp   = "; do other work, or report progress with `--next operator` and stop"
)

var secretHelps = map[string]string{
	"needs-answer":   "nothing ran: only a worker's run makes a card for the operator; anywhere else each secret must be at `always`, which the operator sets with `hand secret allow NAME always` in a terminal",
	"unknown-name":   secretAddHelp,
	"no-value":       secretAddHelp,
	"shell-text":     secretScriptHelp,
	"too-long":       secretScriptHelp,
	"variable":       "nothing ran: programs read that variable on their own; choose a name such as API_TOKEN",
	"program":        "nothing ran: no such program file in this folder or on PATH; Hand does not start batch files",
	"literal-secret": "nothing ran: something in the request looks like a secret; leave values out and name secrets with --env",
	"on-runner":      "nothing ran: secrets stay on the host; the supervisor starts this task on the host",
	"not-now":        "nothing ran: the operator said not now; ask again only when something has changed",
	"never":          "nothing ran: the operator set a secret of this run to never",
	"not-started":    "the file could not be started; does it have a `#!` line, and may you run it?",
	"lost":           "Hand or the machine stopped during this run, so its result is unknown, the program may still be running and Hand does not run it again; check what it did before you ask again",
}

func secretHelp(u state.SecretUse, keyErr error) string {
	switch {
	case u.State == state.UseWaiting && u.Answer != "":
		return "the operator answered: `hand secret run " + state.SecretUseRef(u.ID) + "` in a worktree of " + state.TaskRef(u.TaskID) + " starts it"
	case u.State == state.UseWaiting && u.Kind == state.UseAsk:
		return "the operator types `hand secret add " + u.Secrets[0].Name + "` in a terminal, which answers the card" + secretWaitHelp
	case u.State == state.UseWaiting:
		return "nothing ran yet: the operator answers the card" + secretWaitHelp + "; after the answer run `hand secret run " + state.SecretUseRef(u.ID) + "`"
	case u.State == state.UseRunning:
		return "nothing more was started: use " + state.SecretUseRef(u.ID) + " already runs; `hand secret history` shows how it ends"
	case u.State == state.UseChanged:
		return "nothing ran: the " + u.Reason + " changed since the card; to ask again, run the full command"
	case u.Reason == "no-value" && keyErr != nil:
		return "nothing ran: " + keyErr.Error()
	}
	return secretHelps[u.Reason]
}

func (r *runner) printSecretUse(u state.SecretUse, keyErr error) error {
	var d toon.Doc
	d.Field("use", state.SecretUseRef(u.ID))
	d.Field("state", u.State)
	if u.Reason != "" {
		d.Field("reason", u.Reason)
	}
	if u.ExitCode != nil {
		d.Field("exit", strconv.Itoa(*u.ExitCode))
	}
	if u.State == state.UseWaiting {
		d.Field("decision", state.DecisionRef(u.DecisionID))
	}
	if help := secretHelp(u, keyErr); help != "" {
		d.Help(help)
	}
	if err := r.print(&d); err != nil {
		return err
	}
	switch {
	case u.ExitCode != nil && *u.ExitCode == 0:
		return nil
	case u.ExitCode != nil:
		return exitStatus{*u.ExitCode}
	case u.State == state.UseFinished && u.Kind == state.UseAsk:
		return nil
	case u.State == state.UseFinished || u.State == state.UseUnknown:
		return exitStatus{1}
	}
	return exitStatus{3}
}

func (r *runner) printSecretCheck(u state.SecretUse, keyErr error) error {
	var d toon.Doc
	decision := "ask"
	switch {
	case u.State == state.UseRunning || u.State == state.UseWaiting && u.Answer != "":
		decision = "run"
	case u.State != state.UseWaiting:
		decision = "refused"
	}
	d.Field("decision", decision)
	if decision == "refused" {
		d.Field("reason", u.Reason)
		if help := secretHelp(u, keyErr); help != "" {
			d.Help(help)
		}
	}
	if err := r.print(&d); err != nil {
		return err
	}
	if decision == "refused" {
		return exitStatus{3}
	}
	return nil
}

func shownCommand(argv []string) string {
	out := make([]string, len(argv))
	for i, a := range argv {
		switch {
		case strings.ContainsFunc(a, unprintable):
			a = strconv.Quote(a)
		case a == "" || strings.ContainsAny(a, " '\"\\$`;&|<>()*?"):
			a = toon.ShellQuote(a)
		}
		out[i] = a
	}
	return strings.Join(out, " ")
}

func cmdSecretHistory(r *runner, args []string) error {
	fs := flags("secret history")
	pos, err := secretArgs(fs, args, 0, 1, "secret history [NAME]")
	if err != nil {
		return err
	}
	name := ""
	if len(pos) == 1 {
		name = pos[0]
	}
	ctx := r.ctx()
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	if err := r.loseSecretUses(ctx, st); err != nil {
		return err
	}
	uses, err := st.SecretUses(ctx, name)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, u := range uses {
		task, exit := "", ""
		if u.TaskID != 0 {
			task = state.TaskRef(u.TaskID)
		}
		if u.ExitCode != nil {
			exit = strconv.Itoa(*u.ExitCode)
		}
		var refs []string
		for _, ref := range u.Secrets {
			refs = append(refs, strings.TrimPrefix(ref.Env+"="+ref.Name, "="))
		}
		rows = append(rows, []string{state.SecretUseRef(u.ID), u.AskedAt, u.Who, task, strings.Join(refs, " "), shownCommand(u.Command), u.Purpose, u.Answer, u.State, u.Reason, exit, u.StartedAt, u.EndedAt})
	}
	var d toon.Doc
	d.Rows("uses", []string{"use", "asked", "who", "task", "secrets", "command", "why", "answer", "state", "reason", "exit", "started", "ended"}, rows)
	return r.print(&d)
}

func cmdSecretOutput(r *runner, args []string) error {
	pos, err := secretArgs(flags("secret output"), args, 1, 1, "secret output uN")
	if err != nil {
		return err
	}
	id, ok := useID(pos[0])
	if !ok {
		return usageError{"usage: hand secret output uN"}
	}
	if err := r.needTerminal("secret output", r.terminal()); err != nil {
		return err
	}
	ctx := r.ctx()
	v, err := r.vault(ctx)
	if err != nil {
		return err
	}
	defer v.st.Close()
	u, err := v.st.SecretUse(ctx, id)
	if err != nil {
		return err
	}
	if u.Output == nil {
		return fmt.Errorf("%w: no output is kept for %s: it is kept only for a finished run of a task, until the task closes", state.ErrNotFound, pos[0])
	}
	out, err := v.unseal("output", state.SecretUseRef(id), u.Output)
	if err != nil {
		return fmt.Errorf("%w: %w", state.ErrConflict, err)
	}
	var d toon.Doc
	d.Field("use", pos[0])
	d.Text("output", strings.ToValidUTF8(out, "?"))
	return r.print(&d)
}
