package cli

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/budget"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

type spareAccount struct {
	name, folder, why, from string
	opens                   time.Time
	atShare                 bool
}

func (s spareAccount) label() string { return budget.Harness + " (" + s.name + ")" }

func (s spareAccount) serves() bool { return s.name != "" && s.why == "" }

func (r *runner) spareFor(ctx context.Context, st *state.Store, own budget.Share) (spareAccount, error) {
	name, err := st.AccountSpare(ctx, budget.Harness)
	if err != nil || name == "" {
		return spareAccount{}, err
	}
	s := spareAccount{name: name}
	full, limited, err := st.ActiveLimit(ctx, budget.Harness, own.Account)
	if err != nil {
		return s, err
	}
	if own.Used >= 100 && (!limited || own.Reset.After(full.End())) {
		full, limited = state.Limit{Until: own.Reset}, true
	}
	if limited {
		s.why = "does not serve at the usage limit of " + own.Label() + ", " + limitUntil(full, r.env.Now())
		return s, nil
	}
	if name != state.DefaultAccount {
		a, err := findAccount(r.env.Getenv, budget.Harness, name)
		if err != nil {
			s.why = "cannot serve: " + err.Error()
			return s, nil
		}
		info, err := os.Stat(a.Folder)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			s.why = "cannot serve: " + err.Error()
			return s, nil
		}
		if err != nil || !info.IsDir() {
			s.why = "cannot serve: " + s.label() + " has no folder; `hand account` shows how to sign it in"
			return s, nil
		}
		s.folder = a.Folder
	}
	share, held, err := budget.Held(r.env.Getenv, budget.Harness, name, r.env.Now())
	if err != nil {
		s.why = "cannot serve: " + err.Error()
		return s, nil
	}
	root, err := fleet.LookupRoot(r.env.Getenv)
	if err != nil {
		return s, err
	}
	week, known, err := budget.Read(root, name, r.env.Now())
	if err != nil {
		s.why = "cannot serve: " + err.Error()
		return s, nil
	}
	limit, limited, err := st.ActiveLimit(ctx, budget.Harness, name)
	if err != nil {
		return s, err
	}
	if held {
		s.atShare, s.opens, s.from = true, share.Opens, own.At(share.Opens)
		s.why = "is at its share too, held until " + s.from
	}
	if known && week.Used >= 100 && week.Reset.After(s.opens) {
		s.opens, s.from = week.Reset, week.Reset.UTC().Format(time.RFC3339)
		s.why = "has used up its week, held until " + s.from
	}
	if limited && limit.End().After(s.opens) {
		s.atShare, s.opens, s.from = false, limit.End(), limit.End().UTC().Format(time.RFC3339)
		s.why = "is at its usage limit, held until " + s.from
	}
	return s, nil
}

func (r *runner) spareStart(ctx context.Context, st *state.Store, own budget.Share) (spareAccount, error) {
	s, err := r.spareFor(ctx, st, own)
	if err != nil || !s.serves() || s.folder == "" {
		return s, err
	}
	const verb = "spare"
	if err := r.accountReady(ctx, verb, harness.Account{Harness: budget.Harness, Name: s.name, Folder: s.folder}, false, ""); err != nil {
		s.why = "cannot serve: " + strings.TrimPrefix(err.Error(), state.ErrConflict.Error()+": "+verb+": ")
	}
	return s, nil
}

func (s spareAccount) refusal(own budget.Share) string {
	text := own.Refusal()
	if s.name == "" {
		return text + ". Pass --anyway to go on now"
	}
	text += "; the spare account " + s.label() + " " + s.why
	if !s.opens.IsZero() {
		first := own.At(own.Opens)
		if s.opens.Before(own.Opens) {
			first = s.from
		}
		text += "; a start can go on from " + first
	}
	return text + ". Pass --anyway to go on now on " + own.Label()
}

func (r *runner) accountSpare(d *toon.Doc) (help []string) {
	if r.home == "" {
		return nil
	}
	st, err := r.store()
	if err != nil {
		return []string{"the spare account of this fleet cannot be read: " + err.Error()}
	}
	defer st.Close()
	var s spareAccount
	if s.name, err = st.AccountSpare(r.ctx(), budget.Harness); err != nil {
		return []string{"the spare account of this fleet cannot be read: " + err.Error()}
	}
	if s.name == "" {
		if entries, _ := budget.Load(r.env.Getenv); len(entries) > 0 {
			d.Field("spare", "off")
		}
		return nil
	}
	d.Field("spare", s.label())
	if s.name != state.DefaultAccount {
		if _, err := findAccount(r.env.Getenv, budget.Harness, s.name); err != nil {
			return []string{s.label() + " cannot serve as the spare account: " + err.Error() + "; `hand account spare claude --clear` turns it off"}
		}
	}
	return nil
}

func cmdAccountSpare(r *runner, args []string) error {
	fs := flags("account spare")
	clear := fs.Bool("clear", false, "turn the spare account off")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if *clear && len(pos) != 1 || !*clear && (len(pos) != 2 || pos[1] == "") {
		return usageError{"account spare: give claude ACCOUNT or claude --clear"}
	}
	if pos[0] != budget.Harness {
		return usageError{"account spare: HARNESS is claude, not " + pos[0]}
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	name := ""
	if !*clear {
		name = pos[1]
		r.sayAccountsHeld()
	}
	old, err := budget.SetSpare(r.ctx(), r.env.Getenv, st, pos[0], name)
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
	var d toon.Doc
	d.Field("status", status)
	d.Field("harness", pos[0])
	if name != "" {
		d.Field("spare", name)
	}
	var lacks []string
	if a, err := findAccount(r.env.Getenv, pos[0], name); err == nil {
		lacks = r.lacksHelp(a)
	}
	if err := formerSpareWorkers(r.ctx(), st, &d, lacks); err != nil {
		r.warn("the workers that still run on a former spare cannot be read: " + err.Error())
	}
	r.fieldWarn(&d)
	return r.print(&d)
}

func formerSpareWorkers(ctx context.Context, st *state.Store, d *toon.Doc, help []string) error {
	live, err := st.LiveAttempts(ctx)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, a := range live {
		why, _, err := st.LeftSpare(ctx, a)
		if err != nil {
			return err
		}
		if why != "" {
			rows = append(rows, []string{state.AttemptRef(a.ID), state.TaskRef(a.TaskID), a.Harness + " (" + a.Account + ")"})
		}
	}
	if len(rows) > 0 {
		d.Rows("still_running", []string{"attempt", "task", "account"}, rows)
		help = append(help, "Hand types nothing more to these workers, and their turns go on there. Stop each with `hand attempt stop aN`; `hand attempt send --anyway` first tells one to commit its work")
	}
	d.Help(help...)
	return nil
}
