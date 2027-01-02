package cli

import (
	"path/filepath"
	"strings"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

func (r *runner) lacksHelp(a harness.Account) []string {
	lacks := harness.Lacks(r.env.Getenv, a)
	if len(lacks) == 0 {
		return nil
	}
	return []string{state.AccountLabel(a.Harness, a.Name) + " lacks " + strings.Join(lacks, ", ") + " of your own folder; `hand account fill " + a.Harness + " " + a.Name + "` shows what Hand would take from it"}
}

func cmdAccountFill(r *runner, args []string) error {
	fs := flags("account fill")
	yes := fs.Bool("yes", false, "write what the plan marks as new")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 || harness.AccountVar(pos[0]) == "" {
		return usageError{"account fill: give HARNESS (claude or codex) and ACCOUNT"}
	}
	if pos[1] == state.DefaultAccount {
		return usageError{"account fill: default is your own login, so there is nothing to fill"}
	}
	r.sayAccountsHeld()
	a, release, err := harness.HoldSignIn(r.env.Getenv, pos[0], pos[1])
	if err != nil {
		return err
	}
	defer release()
	f, err := harness.PlanFill(r.env.Getenv, a)
	if err != nil {
		return err
	}
	status, failed := "planned", error(nil)
	switch {
	case len(f.Files) == 0:
		status = "nothing to take"
	case !f.New():
		status = "nothing to add"
	case *yes:
		status = "filled"
		if failed = f.Apply(); failed != nil {
			status = "not filled"
			if f.Made() {
				status = "partly filled"
			}
		}
	}
	var d toon.Doc
	d.Field("status", status)
	d.Field("account", state.AccountLabel(a.Harness, a.Name))
	d.Field("folder", a.Folder)
	d.Field("from", f.From)
	printFill(&d, f)
	switch {
	case status == "planned":
		d.Help("nothing is written yet; `hand account fill "+a.Harness+" "+a.Name+" --yes` writes what is marked new", "nothing that is there is overwritten or removed")
	case f.Made():
		d.Help("restart a running session of " + state.AccountLabel(a.Harness, a.Name) + " so that it loads all of it; a resume keeps the conversation")
	}
	if err := r.print(&d); err != nil {
		return err
	}
	return failed
}

func printFill(d *toon.Doc, f harness.Fill) {
	var files [][]string
	for _, row := range f.Files {
		from, _ := filepath.Rel(f.From, row.From)
		files = append(files, []string{row.Part, harness.Shown(row.File), harness.Shown(filepath.ToSlash(from)), row.State, harness.Shown(row.Why)})
	}
	if len(files) > 0 {
		d.Rows("files", []string{"part", "file", "from", "state", "why"}, files)
	}
	for _, list := range []struct {
		name string
		rows []harness.FillRule
	}{{"deny", f.Deny}, {"ask", f.Ask}} {
		var rows [][]string
		for _, row := range list.rows {
			rows = append(rows, []string{row.Rule, row.State})
		}
		if len(rows) > 0 {
			d.Rows(list.name, []string{"rule", "state"}, rows)
		}
	}
	var hooks [][]string
	for _, h := range f.Hooks {
		hooks = append(hooks, []string{h.Event, h.Matcher, h.Command, h.State})
	}
	if len(hooks) > 0 {
		d.Rows("hooks", []string{"event", "matcher", "command", "state"}, hooks)
	}
	if f.Attribution.Rule != "" {
		d.Rows("attribution", []string{"text", "state"}, [][]string{{f.Attribution.Rule, f.Attribution.State}})
	}
	if len(f.LeftOut) > 0 {
		d.Field("left_out", strings.Join(f.LeftOut, ", "))
	}
}
