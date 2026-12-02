package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

var mcpCommands = map[string]handler{
	"default": cmdMCPDefault,
}

func init() {
	commands["mcp"] = func(r *runner, args []string) error { return sub(r, args, "mcp", mcpCommands) }
}

func cmdMCPDefault(r *runner, args []string) error {
	fs := flags("mcp default")
	project := fs.String("project", "", "set the default of this project instead of the fleet's")
	clear := fs.Bool("clear", false, "remove the default, so the level below applies")
	if err := fs.Parse(args); err != nil {
		return helpOr(fs, err, usageError{fmt.Sprintf("mcp default: %v", err)})
	}
	if fs.NArg() > 1 || *clear && fs.NArg() > 0 {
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
	if fs.NArg() == 0 && !*clear {
		if *project != "" {
			return usageError{"mcp default: --project needs a set name, none or --clear"}
		}
		defaults, err := st.MCPDefaults(ctx)
		if err != nil {
			return err
		}
		rows := make([][]string, 0, len(defaults.Projects))
		for _, p := range defaults.Projects {
			rows = append(rows, []string{p.Name, p.Set})
		}
		d.Field("default", defaults.Fleet)
		d.Rows("projects", []string{"name", "set"}, rows)
		return r.print(&d)
	}
	set := fs.Arg(0)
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
	d.Field("default", set)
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
