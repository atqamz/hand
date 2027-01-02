package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
	"github.com/atqamz/hand/internal/transcript"
)

type accountChoice struct {
	name, source, folder string
	listed, movable      bool
	spare                bool
}

func (c accountChoice) receipt() string {
	switch {
	case c.name == "" || c.name == state.DefaultAccount && !c.listed:
		return ""
	case c.source == "":
		return c.name
	}
	return c.name + " (" + c.source + ")"
}

const fleetDefault = "fleet default"

func fleetsOwn(source string) bool { return source == "" || source == fleetDefault }

func pickAccount(defaults state.AccountDefaults, project, harnessName, given string, prev state.Attempt) (string, string) {
	switch {
	case harness.AccountVar(harnessName) == "":
		return "", ""
	case given != "":
		return given, "--account"
	case prev.Harness == harnessName && prev.Account != "":
		return prev.Account, "continued " + state.AttemptRef(prev.ID)
	}
	if name := defaults.Named(project, harnessName); name != "" && project != "" {
		return name, "project default"
	}
	if name := defaults.Named("", harnessName); name != "" {
		return name, fleetDefault
	}
	return state.DefaultAccount, ""
}

func unknownChoice(defaults state.AccountDefaults, verb, project, harnessName string, prev state.Attempt) error {
	unknown := harness.UnknownAccounts(harnessName)
	if unknown == nil {
		return nil
	}
	if prev.Harness == harnessName {
		if prev.Account == "" || prev.Account == state.DefaultAccount {
			return nil
		}
		return fmt.Errorf("%w: %s: %s ran on %s and %v; update Hand, or start without --continue", state.ErrConflict, verb, state.AttemptRef(prev.ID), state.AccountLabel(harnessName, prev.Account), unknown)
	}
	name, clear := defaults.Named(project, harnessName), "--project "+project+" "
	if name == "" || project == "" {
		name, clear = defaults.Named("", harnessName), ""
	}
	if name == "" || name == state.DefaultAccount {
		return nil
	}
	return fmt.Errorf("%w: %s: the chosen account is %s and %v; update Hand, or run `hand account default %s%s --clear`", state.ErrConflict, verb, state.AccountLabel(harnessName, name), unknown, clear, harnessName)
}

func findAccount(getenv func(string) string, harnessName, name string) (harness.Account, error) {
	if err := harness.UnknownAccounts(harnessName); err != nil {
		return harness.Account{}, err
	}
	accounts, err := harness.LoadAccounts(getenv)
	if err != nil {
		return harness.Account{}, errors.New(strings.TrimPrefix(err.Error(), state.ErrInvalid.Error()+": "))
	}
	known := []string{state.DefaultAccount}
	for _, a := range accounts {
		if a.Harness == harnessName {
			if a.Name == name {
				return a, nil
			}
			known = append(known, a.Name)
		}
	}
	return harness.Account{}, fmt.Errorf("accounts.json has no %s account %q; known: %s", harnessName, name, strings.Join(known, ", "))
}

func (r *runner) accountReady(ctx context.Context, verb string, a harness.Account, anyway bool, orElse string) error {
	label := state.AccountLabel(a.Harness, a.Name)
	const signIn = "`hand account` shows how to sign it in"
	switch s := r.accountState(ctx, a); s.state {
	case accountNoFolder:
		return fmt.Errorf("%w: %s: %s has no folder; %s", state.ErrConflict, verb, label, signIn)
	case accountSignedOut:
		if !anyway {
			return fmt.Errorf("%w: %s: %s is not signed in; %s%s", state.ErrConflict, verb, label, signIn, orElse)
		}
		r.warn(label + " is not signed in")
	case accountUnknown:
		r.warn("could not check the sign-in of " + label + ": " + s.why)
	}
	return nil
}

func (r *runner) chooseAccount(ctx context.Context, st *state.Store, verb, project, harnessName, given string, prev state.Attempt, anyway bool) (accountChoice, error) {
	unknown := harness.AccountVar(harnessName) == ""
	if unknown && given != "" {
		return accountChoice{}, usageError{verb + ": --account is only for claude and codex, not " + harnessName}
	}
	defaults, err := st.AccountDefaults(ctx)
	if err != nil {
		return accountChoice{}, err
	}
	if unknown {
		return accountChoice{}, unknownChoice(defaults, verb, project, harnessName, prev)
	}
	var c accountChoice
	c.name, c.source = pickAccount(defaults, project, harnessName, given, prev)
	c.movable = prev.ID == 0 && fleetsOwn(c.source)
	if given == "" && prev.Harness == harnessName && prev.Account != "" {
		why, own, err := st.LeftSpare(ctx, prev)
		if err != nil {
			return c, err
		}
		if why != "" {
			return c, fmt.Errorf("%w: %s: %s, so Hand does not continue %s there and that conversation is lost. Start the work fresh on %s (%s), the account that the fleet uses for it: after you stop %[4]s, commit its changes and clean it, the same command with `--account %[6]s` starts a new worker there, on the branch of %[4]s. When the operator wants the work on %[5]s (%[7]s) all the same, pass `--account %[7]s`", state.ErrConflict, verb, why, state.AttemptRef(prev.ID), harnessName, own, prev.Account)
		}
		c.spare = prev.Spare
	}
	if c.name == state.DefaultAccount {
		accounts, _ := harness.LoadAccounts(r.env.Getenv)
		c.listed = slices.ContainsFunc(accounts, func(a harness.Account) bool { return a.Harness == harnessName })
		return c, nil
	}
	a, err := findAccount(r.env.Getenv, harnessName, c.name)
	if err != nil {
		way := ""
		if own, _ := pickAccount(defaults, project, harnessName, "", state.Attempt{}); c.spare && own != c.name {
			way = fmt.Sprintf(". It is the spare account of this fleet: pass `--account %s` to start the work fresh there, or turn the spare off with `hand account spare %s --clear`", own, harnessName)
		}
		return c, fmt.Errorf("%w: %s: account %s (%s): %v%s", state.ErrInvalid, verb, c.name, c.source, err, way)
	}
	c.folder, c.listed = a.Folder, true
	return c, r.accountReady(ctx, verb, a, anyway, orAnyway)
}

const (
	switchVerb   = "supervisor switch"
	rolloverVerb = "supervisor rollover"
	orAnyway     = ", or pass --anyway"
)

func (r *runner) keptAccount(ctx context.Context, verb, harnessName, name, session string, anyway bool) (accountChoice, error) {
	c := accountChoice{name: name}
	if name == "" || name == state.DefaultAccount {
		return c, nil
	}
	if _, err := harness.LoadAccounts(r.env.Getenv); err != nil {
		return c, fmt.Errorf("%w: %s: account %s: accounts.json has a fault, which `hand account` shows", state.ErrInvalid, verb, name)
	}
	a, err := findAccount(r.env.Getenv, harnessName, name)
	if err != nil {
		return c, fmt.Errorf("%w: %s: account %s: %v", state.ErrInvalid, verb, name, err)
	}
	orElse := orAnyway
	if verb == rolloverVerb {
		orElse = ""
	}
	if err := r.accountReady(ctx, verb, a, anyway, orElse); err != nil {
		return c, err
	}
	if session != "" && !accountHolds(ctx, a, session, r.home) {
		fresh := ""
		if verb == switchVerb {
			fresh = "stop it first, then "
		}
		return c, fmt.Errorf("%w: %s: the folder of %s holds no session %s, so Hand does not resume it; point %q in accounts.json back at the folder that holds it, or %sstart a new conversation with `hand supervisor start`", state.ErrConflict, verb, state.AccountLabel(harnessName, name), session, name, fresh)
	}
	c.folder, c.listed = a.Folder, true
	return c, nil
}

func accountHolds(ctx context.Context, a harness.Account, session, dir string) bool {
	rd := &transcript.Reader{Paths: transcript.Paths{Claude: a.Folder, Codex: a.Folder}}
	_, err := rd.Read(ctx, a.Harness, session, dir)
	return !errors.Is(err, transcript.ErrNoSession) && !errors.Is(err, filepath.ErrBadPattern)
}

func (r *runner) rowAccount(harnessName, account, source string) string {
	if harness.AccountVar(harnessName) == "" {
		return ""
	}
	c := accountChoice{name: cmp.Or(account, state.DefaultAccount), source: source}
	accounts, _ := harness.LoadAccounts(r.env.Getenv)
	c.listed = slices.ContainsFunc(accounts, func(a harness.Account) bool { return a.Harness == harnessName })
	return c.receipt()
}

func (r *runner) sayAccountsHeld() {
	if harness.AccountsHeld(r.env.Getenv) {
		fmt.Fprintln(r.env.Stderr, "hand: waiting for another change of the accounts; a removal that signs out can take 1m30s")
	}
}

func cmdAccountDefault(r *runner, args []string) error {
	fs := flags("account default")
	project := fs.String("project", "", "set the default of this project instead of the fleet's")
	clear := fs.Bool("clear", false, "remove the default, so the level below applies")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	show := len(pos) == 0 && !*clear && *project == ""
	if !show && (*clear && len(pos) != 1 || !*clear && len(pos) != 2) {
		return usageError{"account default: give HARNESS ACCOUNT, HARNESS --clear, or nothing"}
	}
	if !show && harness.AccountVar(pos[0]) == "" && (!*clear || !state.ValidProjectName(pos[0])) {
		return usageError{"account default: HARNESS is claude or codex, not " + pos[0]}
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := r.ctx()
	var d toon.Doc
	if show {
		defaults, err := st.AccountDefaults(ctx)
		if err != nil {
			return err
		}
		for _, h := range []string{"claude", "codex"} {
			name, _ := pickAccount(defaults, "", h, "", state.Attempt{})
			d.Field(h, name)
		}
		var rows [][]string
		for _, c := range defaults {
			if c.Project != "" {
				rows = append(rows, []string{c.Project, c.Harness, c.Name})
			} else if harness.UnknownAccounts(c.Harness) != nil {
				d.Field(c.Harness, c.Name)
			}
		}
		d.Rows("projects", []string{"name", "harness", "account"}, rows)
		return r.print(&d)
	}
	name := ""
	var warn []string
	if !*clear {
		if name = pos[1]; name != state.DefaultAccount {
			r.sayAccountsHeld()
			release, err := harness.HoldAccounts(r.env.Getenv)
			if err != nil {
				return err
			}
			defer release()
			a, err := findAccount(r.env.Getenv, pos[0], name)
			if err != nil {
				return fmt.Errorf("%w: account default: %v", state.ErrInvalid, err)
			}
			warn = r.lacksHelp(a)
		}
	}
	old, err := st.SetAccountDefault(ctx, *project, pos[0], name)
	if err != nil {
		return err
	}
	status := "set"
	switch {
	case old == name:
		status = "unchanged"
	case name == "":
		status = "cleared"
	}
	d.Field("status", status)
	if *project != "" {
		d.Field("project", *project)
	}
	d.Field("harness", pos[0])
	if name != "" {
		d.Field("account", name)
	}
	d.Help(warn...)
	return r.print(&d)
}
