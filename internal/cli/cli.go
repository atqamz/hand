package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/buildstamp"
	"github.com/atqamz/hand/internal/gitcfg"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/sidecar"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
	"github.com/atqamz/hand/internal/transcript"
)

var Version = "0.16.0"

var Channel = "source"

var Commit = ""

type Env struct {
	Name           string
	Stdin          io.Reader
	Stdout         io.Writer
	Stderr         io.Writer
	Getenv         func(string) string
	Environ        func() []string
	Now            func() time.Time
	Context        context.Context
	Getwd          func() (string, error)
	Exec           func(argv0 string, argv, envv []string) error
	Terminal       func() bool
	StderrTerminal func() bool
	Board          bool
	Warned         func(string)
	given          func() []string
	checked        bool
}

type handler func(*runner, []string) error

type runner struct {
	env        Env
	home       string
	homeErr    error
	named      string
	root       string
	fleet      state.Fleet
	addrs      sync.Map
	exits      *exitLog
	slice      *sliceWatch
	screens    *screenLog
	proofs     *transcript.Reader
	noLimit    int64
	warnMu     sync.Mutex
	warns      []string
	noteLost   string
	trust      trustReport
	caller     string
	generation string
	genMu      sync.Mutex
	refused    string
	migrated   bool
	noAdopt    bool
	fromHost   bool
	fetches    fetchCache
	scopeArg   string
	guards     []gitcfg.Repo
	rec        skillsRec
	starting   int64
	supAgain   string
}

type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

type helpError struct{ text string }

func (e helpError) Error() string { return e.text }

var arguments = map[string]string{
	"account default":    "[HARNESS ACCOUNT|HARNESS --clear]",
	"account spare":      "claude ACCOUNT|claude --clear",
	"attach":             "[supervisor|aN]",
	"attempt clean":      "aN",
	"attempt keys":       "aN KEY...",
	"attempt read":       "aN",
	"attempt send":       "aN",
	"attempt show":       "aN",
	"attempt start":      "tN",
	"attempt stop":       "aN",
	"attempt switch":     "aN",
	"board":              "| start | stop",
	"decision answer":    "dN ANSWER",
	"decision ask":       "tN [QUESTION]",
	"decision check":     "dN",
	"decision show":      "dN",
	"decision withdraw":  "dN",
	"fleet import":       "SRC INTO DST",
	"fleet move":         "PATH | --rewrite-only [PATH]",
	"gc":                 "[SCOPE...]",
	"history search":     "[QUERY...]",
	"init":               "[DIR]",
	"luvus pin":          "[BIN]",
	"mcp _run":           "NAME",
	"mcp _serve":         "NAME",
	"mcp check":          "[SET]",
	"mcp default":        "[SET|none]",
	"mcp stop":           "NAME",
	"models":             "[HARNESS]",
	"open":               "[supervisor|companion|phone|tasks [QUERY]|tN|dN|rN|aN]",
	"pr check":           "URL",
	"project add":        "NAME PATH",
	"project move":       "NAME PATH",
	"project restore":    "NAME",
	"project retire":     "NAME",
	"project scripts":    "[NAME]",
	"project trust":      "NAME",
	"report ack":         "rN",
	"report show":        "rN",
	"run":                "-- COMMAND...",
	"runner join":        "LINK|-",
	"runner project add": "NAME PATH",
	"runner remove":      "NAME",
	"secret add":         "NAME",
	"secret allow":       "NAME " + strings.Join(state.SecretPermissions, "|"),
	"secret ask":         "NAME",
	"secret check":       "-- PROGRAM [ARG...]",
	"secret history":     "[NAME]",
	"secret output":      "uN",
	"secret remove":      "NAME",
	"secret run":         "-- PROGRAM [ARG...] | uN",
	"skills add":         "NAME|PATH|URL",
	"skills propose":     "NAME",
	"skills remove":      "[NAME]",
	"skills sync":        "[NAME]",
	"skills update":      "[NAME]",
	"supervisor keys":    "KEY...",
	"task abandon":       "tN",
	"task add":           "PROJECT TITLE",
	"task attach":        "tN FILE...",
	"task deliver":       "tN PATH_OR_URL...",
	"task detach":        "tN FILE...",
	"task done":          "tN",
	"task edit":          "tN",
	"task parent":        "tN",
	"task park":          "tN",
	"task show":          "tN",
	"task start":         "tN",
	"unit":               "board",
	"usage":              "[tN]",
	"wake":               "| list | cancel wN",
	"wake cancel":        "wN",
	"watch":              "| stop",
}

func helpWord(args []string) []string {
	if len(args) == 1 && args[0] == "help" {
		return []string{"-h"}
	}
	return args
}

func helpOr(fs *flag.FlagSet, err, otherwise error) error {
	var help helpError
	if errors.As(err, &help) {
		return help
	}
	if !errors.Is(err, flag.ErrHelp) {
		return otherwise
	}
	var b strings.Builder
	usage := []string{"usage: hand", fs.Name(), "[flags]"}
	if a := arguments[fs.Name()]; a != "" {
		usage = append(usage, a)
	}
	fmt.Fprintln(&b, strings.Join(usage, " "))
	fs.SetOutput(&b)
	fs.PrintDefaults()
	return helpError{b.String()}
}

var commands = map[string]handler{
	"version": func(r *runner, _ []string) error {
		var d toon.Doc
		d.Field("version", Version)
		d.Field("channel", Channel)
		d.Field("commit", commit())
		d.Field("schema", strconv.Itoa(state.SchemaVersion))
		d.Field("luvus", luvus.Tested)
		d.Field("iroh", sidecar.Version)
		return r.print(&d)
	},
}

func Run(args []string, env Env) int {
	err := dispatch(args, env)
	if err == nil {
		return 0
	}
	var status exitStatus
	if errors.As(err, &status) {
		return status.code
	}
	named := strings.NewReplacer("`hand ", "`"+env.command()+" ", "usage: hand ", "usage: "+env.command()+" ")
	var h helpError
	if errors.As(err, &h) {
		fmt.Fprint(env.Stdout, named.Replace(h.text))
		return 0
	}
	fmt.Fprintf(env.Stderr, "error: %s\n", named.Replace(state.Explain(err).Error()))
	return exitCode(err)
}

func CommandName(executable string) string {
	if base := filepath.Base(executable); base == "hand" || strings.HasPrefix(base, "hand-") {
		return base
	}
	return "hand"
}

func (e Env) command() string {
	if e.Name == "" {
		return "hand"
	}
	return e.Name
}

func exitCode(err error) int {
	var u usageError
	var h holdError
	switch {
	case errors.As(err, &u), errors.As(err, &h), errors.Is(err, state.ErrInvalid):
		return 2
	case errors.Is(err, state.ErrNotFound), errors.Is(err, state.ErrConflict), errors.Is(err, luvus.ErrPinChanged):
		return 3
	}
	return 1
}

var homeless = map[string]bool{"version": true, "skills": true, "fleet": true, "board": true, "unit": true, "update": true, "uninstall": true, "doctor": true, "models": true, "account": true}

func dispatch(args []string, env Env) error {
	flagHome := ""
	if len(args) >= 2 && args[0] == "--home" {
		flagHome, args = args[1], args[2:]
	}
	environ := env.Environ
	if environ == nil {
		environ = os.Environ
	}
	if env.given == nil {
		env.given = environ
	}
	env.Getenv, env.Environ = harness.DefaultEnv(env.Getenv, environ)
	if len(args) >= 2 && args[0] == "attempt" && args[1] == "_exec" {
		return cmdAttemptExec(&runner{env: env}, args[2:])
	}
	if len(args) >= 2 && args[0] == "supervisor" && args[1] == "_exec" {
		return cmdSupervisorExec(&runner{env: env}, args[2:])
	}
	if len(args) >= 2 && args[0] == "account" && args[1] == "_exec" {
		return cmdAccountExec(&runner{env: env}, args[2:])
	}
	if len(args) >= 2 && args[0] == "account" && args[1] == "_statusline" {
		return cmdAccountStatusLine(&runner{env: env}, args[2:])
	}
	usage := "usage: hand [--home DIR] COMMAND; commands: " + names(commands)
	if len(args) == 0 {
		return usageError{usage}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		return helpError{usage + "\n"}
	}
	if len(args) == 1 && args[0] == "--version" {
		args[0] = "version"
	}
	h, ok := commands[args[0]]
	if !ok {
		return usageError{fmt.Sprintf("unknown command %q; commands: %s", args[0], names(commands))}
	}
	r := &runner{env: env, named: flagHome}
	r.caller = callerName(env.command(), args)
	r.generation = env.Getenv("HAND_GENERATION")
	if args[0] == "init" {
		r.home = flagHome
		return h(r, args[1:])
	}
	if args[0] == "fleet" {
		r.home = flagHome
		return r.namingBackup(h(r, args[1:]))
	}
	home, err := resolveHome(env, flagHome, r.getwd)
	if err != nil && !homeless[args[0]] {
		return err
	}
	r.home, r.homeErr = home, err
	if len(args) >= 2 && args[0] == "attempt" && args[1] == "_read" {
		return cmdAttemptReading(r, args[2:])
	}
	return r.namingBackup(h(r, args[1:]))
}

func sub(r *runner, args []string, name string, table map[string]handler) error {
	if len(args) == 0 {
		return usageError{fmt.Sprintf("usage: hand %s SUBCOMMAND; subcommands: %s", name, names(table))}
	}
	if args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		return helpError{fmt.Sprintf("usage: hand %s SUBCOMMAND; subcommands: %s\n", name, names(table))}
	}
	h, ok := table[args[0]]
	if !ok {
		return usageError{fmt.Sprintf("unknown %s subcommand %q; subcommands: %s", name, args[0], names(table))}
	}
	return h(r, args[1:])
}

func names(table map[string]handler) string {
	keys := make([]string, 0, len(table))
	for k := range table {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return strings.Join(keys, ", ")
}

func callerName(name string, args []string) string {
	parts := []string{name}
	for _, arg := range args {
		if len(parts) == 3 || strings.HasPrefix(arg, "-") {
			break
		}
		parts = append(parts, arg)
	}
	return strings.Join(parts, " ")
}

func flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func parse(fs *flag.FlagSet, args []string, want int) ([]string, error) {
	pos, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if len(pos) != want {
		return nil, usageError{fmt.Sprintf("%s: want %d argument(s) after flags, got %d", fs.Name(), want, len(pos))}
	}
	return pos, nil
}

func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	bare := -1
	needsValue := false
	for i, arg := range args {
		if needsValue {
			needsValue = false
			continue
		}
		if arg == "--" {
			bare = i
			break
		}
		if len(arg) < 2 || arg[0] != '-' {
			continue
		}
		name := arg[1:]
		if strings.HasPrefix(name, "-") {
			name = name[1:]
		}
		if name == "" || name[0] == '-' || name[0] == '=' || strings.IndexByte(name, '=') >= 0 {
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			continue
		}
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !bf.IsBoolFlag() {
			needsValue = true
		}
	}
	var tail []string
	if bare >= 0 {
		args, tail = args[:bare], args[bare+1:]
	}
	pos := make([]string, 0, len(args))
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, helpOr(fs, err, usageError{fmt.Sprintf("%s: %v", fs.Name(), err)})
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
	pos = append(pos, tail...)
	return pos, nil
}

func (r *runner) print(d *toon.Doc) error {
	d.ReplaceHints("`hand ", "`"+r.env.command()+" ")
	return d.Render(r.env.Stdout)
}

func (r *runner) ctx() context.Context {
	if r.env.Context != nil {
		return r.env.Context
	}
	return context.Background()
}

func (r *runner) getwd() (string, error) {
	if r.env.Getwd != nil {
		return r.env.Getwd()
	}
	return os.Getwd()
}

func commit() string {
	return buildstamp.Commit(Commit)
}
