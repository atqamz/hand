package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

var mcpCommands = map[string]handler{
	"check":   cmdMCPCheck,
	"default": cmdMCPDefault,
	"list":    cmdMCPList,
}

func init() {
	commands["mcp"] = func(r *runner, args []string) error { return sub(r, args, "mcp", mcpCommands) }
}

func cmdMCPDefault(r *runner, args []string) error {
	fs := flags("mcp default")
	project := fs.String("project", "", "set the default of this project instead of the fleet's")
	clear := fs.Bool("clear", false, "remove the default, so the level below applies")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 || *clear && len(pos) > 0 {
		return usageError{"mcp default: give one set name or none, or --clear, not both"}
	}
	if err := r.needHome(); err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := r.ctx()
	var d toon.Doc
	if len(pos) == 0 && !*clear {
		if *project != "" {
			return usageError{"mcp default: --project needs a set name, none or --clear"}
		}
		defaults, err := st.MCPDefaults(ctx)
		if err != nil {
			return err
		}
		sets, _ := harness.ReadMCPSets(r.home)
		rows := make([][]string, 0, len(defaults.Projects))
		for _, p := range defaults.Projects {
			rows = append(rows, []string{p.Name, harness.MCPShown(sets, p.Set)})
		}
		d.Field("default", harness.MCPShown(sets, defaults.Fleet))
		d.Rows("projects", []string{"name", "set"}, rows)
		return r.print(&d)
	}
	set := ""
	if len(pos) == 1 {
		set = pos[0]
	}
	if set != "" {
		if _, err := harness.MCPDefault(r.home, set); err != nil {
			if errors.Is(err, harness.ErrNoSet) {
				err = fmt.Errorf("%w: mcp default %s: no set mcp/%s.json; create it first", state.ErrInvalid, set, set)
			}
			return err
		}
	}
	old, err := st.SetMCPDefault(ctx, *project, set)
	if err != nil {
		return err
	}
	status := "set"
	switch {
	case old == set:
		status = "unchanged"
	case set == "":
		status = "cleared"
	}
	if *project != "" {
		d.Field("project", *project)
	}
	sets, _ := harness.ReadMCPSets(r.home)
	d.Field("default", harness.MCPShown(sets, set))
	d.Field("status", status)
	return r.print(&d)
}

func mcpDefaultRefusal(source, project, set string, err error) error {
	where, fix := "fleet", "hand mcp default --clear"
	if source == "project" {
		where, fix = "project "+project, "hand mcp default --project "+project+" --clear"
	}
	reason := strings.TrimPrefix(err.Error(), state.ErrInvalid.Error()+": ")
	if errors.Is(err, harness.ErrNoSet) {
		reason = "has no mcp/" + set + ".json"
	}
	return fmt.Errorf("%w: %s: default set %q %s; fix: %s", state.ErrInvalid, where, set, reason, fix)
}

func mcpDefaultFor(d state.MCPDefaults, set string) string {
	var where []string
	if d.Fleet == set {
		where = append(where, "fleet")
	}
	for _, p := range d.Projects {
		if p.Set == set {
			where = append(where, "project:"+p.Name)
		}
	}
	return strings.Join(where, ",")
}

func cmdMCPList(r *runner, args []string) error {
	if _, err := parse(flags("mcp list"), args, 0); err != nil {
		return err
	}
	if err := r.needHome(); err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	defaults, err := st.MCPDefaults(r.ctx())
	if err != nil {
		return err
	}
	sets, err := harness.ReadMCPSets(r.home)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(sets))
	for _, s := range sets {
		status := "ok"
		if s.Error != "" {
			status = "invalid"
		}
		rows = append(rows, []string{s.Name, strings.Join(s.Servers, ","), strings.Join(s.Shared, ","), mcpDefaultFor(defaults, s.File), status, s.Error})
	}
	var d toon.Doc
	d.Rows("sets", []string{"set", "servers", "shared", "default_for", "state", "error"}, rows)
	d.Help("`hand mcp check` lists what looks like a literal secret in a set; `hand mcp default` sets a default")
	return r.print(&d)
}

func cmdMCPCheck(r *runner, args []string) error {
	fs := flags("mcp check")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return usageError{"mcp check: give one set name, or none for every set"}
	}
	if err := r.needHome(); err != nil {
		return err
	}
	sets, err := harness.ReadMCPSets(r.home)
	if err != nil {
		return err
	}
	if len(pos) == 1 && pos[0] != "" {
		name := pos[0]
		i := slices.IndexFunc(sets, func(s harness.MCPSetInfo) bool { return s.File == name })
		if i < 0 {
			return fmt.Errorf("%w: no set mcp/%s.json", state.ErrNotFound, name)
		}
		sets = sets[i : i+1]
	}
	var rows [][]string
	for _, s := range sets {
		if s.Error != "" {
			rows = append(rows, []string{s.Name, "", "invalid: " + s.Error})
		}
		for _, f := range s.Findings {
			rows = append(rows, []string{s.Name, f, "looks like a literal secret"})
		}
	}
	missing, err := mcpCheckSecrets(r, sets)
	if err != nil {
		return err
	}
	rows = append(rows, missing...)
	var d toon.Doc
	d.Field("checked", fmt.Sprint(len(sets)))
	d.Rows("findings", []string{"set", "path", "problem"}, rows)
	help := []string{"A finding is a guess from the shape of a value, not proof, and a secret it does not recognise is not listed"}
	if fix := harness.MCPSecretsFix(sets); fix != "" {
		help = append(help, fix)
	}
	d.Help(help...)
	return r.print(&d)
}
