package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/proc"
	"github.com/atqamz/hand/internal/toon"
)

const (
	accountOK        = "ok"
	accountSignedOut = "not signed in"
	accountNoFolder  = "no folder"
	accountUnknown   = "unknown"
)

const accountUsage = "usage: hand account\n       hand account default [--project NAME] [HARNESS ACCOUNT | HARNESS --clear]\n       hand account spare claude (ACCOUNT | --clear)\n       hand account fill HARNESS ACCOUNT [--yes]\nLists the accounts of accounts.json and whether each one is signed in, and, with a budget.json, each account's share of its week. `hand account default` shows or sets the account that workers and a new supervisor start on; `--account NAME` of `hand attempt start` or `hand supervisor start` picks one for a single start. `hand account spare` sets the account that a new worker starts on while the fleet's own account is held at your own share; it is off by default. `hand account fill` shows what an account's folder would take from your own folder (~/.claude or ~/.codex): instructions, rules and skills; with --yes it writes that. The lacks column of the list names the parts that an account has none of.\n"

func init() {
	commands["account"] = cmdAccount
}

func cmdAccount(r *runner, args []string) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		return helpError{accountUsage}
	}
	if len(args) > 0 && args[0] == "default" {
		return cmdAccountDefault(r, args[1:])
	}
	if len(args) > 0 && args[0] == "spare" {
		return cmdAccountSpare(r, args[1:])
	}
	if len(args) > 0 && args[0] == "fill" {
		return cmdAccountFill(r, args[1:])
	}
	if _, err := parse(flags("account"), args, 0); err != nil {
		return err
	}
	path, err := harness.AccountsPath(r.env.Getenv)
	if err != nil {
		return err
	}
	accounts, skipped, err := harness.ReadAccounts(r.env.Getenv)
	if err != nil {
		return err
	}
	var d toon.Doc
	var help []string
	if len(accounts) == 0 {
		example, err := json.Marshal(map[string]map[string]string{"claude": {"work": filepath.Join(filepath.Dir(path), "accounts", "claude-work")}})
		if err != nil {
			return err
		}
		d.Field("accounts", "0")
		d.Field("file", path)
		if len(skipped) == 0 {
			help = append(help, "example of the file: "+string(example))
		}
	} else {
		var rows [][]string
		lacking := false
		for i, s := range r.accountStates(r.ctx(), accounts) {
			a := accounts[i]
			lacks := strings.Join(harness.Lacks(r.env.Getenv, a), ", ")
			lacking = lacking || lacks != ""
			rows = append(rows, []string{a.Harness, a.Name, a.Folder, lacks, s.state})
			switch {
			case s.state == accountSignedOut || s.state == accountNoFolder:
				help = append(help, a.Harness+" ("+a.Name+"): run `"+signInCommand(runtime.GOOS, a, s.state)+"`")
			case s.why != "":
				help = append(help, a.Harness+" ("+a.Name+"): "+s.why)
			}
		}
		d.Rows("accounts", []string{"harness", "name", "folder", "lacks", "state"}, rows)
		if lacking {
			help = append(help, "`hand account fill HARNESS NAME` shows what an account that lacks a part would take from your own folder")
		}
	}
	for _, kv := range r.programEnviron() {
		name, value, _ := strings.Cut(kv, "=")
		if a, named := harness.NamedAccount(r.env.Getenv, name, value); named {
			means := "~/." + a.Harness
			if r.env.Getenv(name) != "" {
				means = "the folder that your shell had set"
			}
			help = append(help, name+" here names "+a.Harness+" ("+a.Name+"), so `default` means "+means)
		}
	}
	shares, fault := r.accountShares(&d)
	help = append(help, shares...)
	help = append(help, r.accountSpare(&d)...)
	if len(skipped) > 0 {
		them := "it"
		if len(skipped) > 1 {
			them = "them"
		}
		d.Field("skipped", strings.Join(skipped, ", ")+" (this Hand does not know "+them+")")
	}
	d.Help(help...)
	if err := r.print(&d); err != nil {
		return err
	}
	return fault
}

func (r *runner) accountsRefusal() error {
	if r.env.checked {
		return nil
	}
	return harness.StartRefusal(r.env.Getenv, r.programEnviron())
}

type accountState struct{ state, why string }

var leftChecks sync.Map

func (r *runner) accountStates(ctx context.Context, accounts []harness.Account) []accountState {
	states := make([]accountState, len(accounts))
	var wg sync.WaitGroup
	for i, a := range accounts {
		wg.Go(func() { states[i] = r.accountState(ctx, a) })
	}
	wg.Wait()
	return states
}

func (r *runner) accountState(ctx context.Context, a harness.Account) accountState {
	info, err := os.Stat(a.Folder)
	switch {
	case errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir():
		return accountState{state: accountNoFolder}
	case err != nil:
		return accountState{accountUnknown, errors.Unwrap(err).Error()}
	}
	bin, err := harness.Find(a.Harness, harness.EnvOf(r.env.Getenv))
	if err != nil {
		return accountState{accountUnknown, err.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, signInWait)
	defer cancel()
	status := signInChecks[a.Harness].status
	ran := "`" + bin + " " + strings.Join(status, " ") + "`"
	if gone, ok := leftChecks.Load(a.Folder); ok {
		select {
		case <-gone.(<-chan struct{}):
		case <-ctx.Done():
			return accountState{accountUnknown, ran + " from an earlier check still runs"}
		}
	}
	_, err = r.signInStatus(ctx, a.Folder, bin, status, harness.AccountEnviron(r.env.Environ(), a.Harness, a.Folder))
	var left proc.Left
	if errors.As(err, &left) {
		leftChecks.Store(a.Folder, left.Gone)
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return accountState{state: accountOK}
	case errors.Is(err, context.DeadlineExceeded):
		return accountState{accountUnknown, ran + " did not answer in " + signInWait.String()}
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return accountState{state: accountSignedOut}
	default:
		return accountState{accountUnknown, ran + " could not be run: " + err.Error()}
	}
}

func (r *runner) logins(ctx context.Context, accounts []harness.Account) []board.LoginState {
	states := make([]board.LoginState, len(accounts))
	for i, s := range r.accountStates(ctx, accounts) {
		states[i] = board.LoginState{State: s.state, Why: s.why}
	}
	return states
}

func (r *runner) signOut(ctx context.Context, a harness.Account) error {
	bin, err := harness.Find(a.Harness, harness.EnvOf(r.env.Getenv))
	if err != nil {
		return err
	}
	args := []string{"auth", "logout"}
	if a.Harness == "codex" {
		args = []string{"logout"}
	}
	_, err = r.signInStatus(context.WithoutCancel(ctx), a.Folder, bin, args, harness.AccountEnviron(r.env.Environ(), a.Harness, a.Folder))
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == proc.KeptStopped {
		return errors.New("it did not end in " + proc.Linger.String() + " and was stopped, so read the status again")
	}
	return err
}

var plainFolder = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

func signInCommand(goos string, a harness.Account, state string) string {
	variable, run := harness.AccountVar(a.Harness), "claude"
	if a.Harness == "codex" {
		run = "codex login"
	}
	missing := a.Harness == "codex" && state == accountNoFolder
	if goos == "windows" {
		folder := "'" + strings.ReplaceAll(a.Folder, "'", "''") + "'"
		cmd := "$env:" + variable + "=" + folder + "; " + run
		if missing {
			cmd = "mkdir " + folder + "; " + cmd
		}
		return cmd
	}
	folder := a.Folder
	if !plainFolder.MatchString(folder) {
		folder = "'" + strings.ReplaceAll(folder, "'", `'\''`) + "'"
	}
	cmd := variable + "=" + folder + " " + run
	if missing {
		cmd = "mkdir -p " + folder + " && " + cmd
	}
	return cmd
}
