package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/atqamz/hand/internal/gitcfg"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

var projectCommands = map[string]handler{
	"add":     cmdProjectAdd,
	"list":    cmdProjectList,
	"move":    cmdProjectMove,
	"restore": cmdProjectRestore,
	"retire":  cmdProjectRetire,
	"trust":   cmdProjectTrust,
	"scripts": cmdProjectScripts,
}

func init() {
	commands["project"] = func(r *runner, args []string) error { return sub(r, args, "project", projectCommands) }
}

func cmdProjectAdd(r *runner, args []string) error {
	pos, err := parse(flags("project add"), args, 2)
	if err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := r.ctx()
	settings := ""
	if repo := filepath.Clean(pos[1]); filepath.IsAbs(repo) {
		if err := gitcfg.Repository(ctx, repo); err != nil {
			return err
		}
		now, err := gitcfg.Read(ctx, repo)
		if err != nil {
			return err
		}
		if err := gitcfg.Startable(ctx, repo); err != nil {
			return err
		}
		settings = now.Digest()
	}
	p, err := st.AddProject(ctx, pos[0], pos[1], settings)
	if err != nil {
		return err
	}
	var d toon.Doc
	d.Field("project", p.Name)
	d.Field("repo", p.Repo)
	d.Help("Capture work: `hand task add --goal TEXT " + p.Name + " TITLE`")
	return r.print(&d)
}

func cmdProjectList(r *runner, args []string) error {
	if _, err := parse(flags("project list"), args, 0); err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	ps, err := st.Projects(context.Background())
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(ps))
	for _, p := range ps {
		rows = append(rows, []string{p.Name, p.Repo})
	}
	var d toon.Doc
	d.Rows("projects", []string{"name", "repo"}, rows)
	return r.print(&d)
}

func cmdProjectTrust(r *runner, args []string) error {
	pos, err := parse(flags("project trust"), args, 1)
	if err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := r.ctx()
	p, err := st.Project(ctx, pos[0])
	if err != nil {
		return err
	}
	now, err := gitcfg.Read(ctx, p.Repo)
	if err != nil {
		return err
	}
	status := "unchanged"
	if now.Digest() != p.Settings {
		if err := st.TrustProject(ctx, p.Name, now.Digest()); err != nil {
			return err
		}
		status = "accepted"
	}
	var rows [][]string
	for _, setting := range now {
		for _, v := range setting.Values {
			rows = append(rows, []string{printable(setting.Name), printable(v)})
		}
	}
	var d toon.Doc
	d.Field("project", p.Name)
	d.Field("status", status)
	d.Rows("settings", []string{"setting", "value"}, rows)
	return r.print(&d)
}

func cmdProjectScripts(r *runner, args []string) error {
	fs := flags("project scripts")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return usageError{fmt.Sprintf("project scripts: want at most 1 argument, got %d", len(pos))}
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := r.ctx()
	var entries []state.ScriptEntry
	if len(pos) == 1 {
		name := pos[0]
		if name == "" {
			return usageError{"project scripts: the project name is empty"}
		}
		p, err := projectByName(ctx, st, name)
		if err != nil {
			return err
		}
		if entries, err = st.ProjectScripts(ctx, p.Name); err != nil {
			return err
		}
	} else {
		entries, err = st.AllProjectScripts(ctx)
		if err != nil {
			return err
		}
	}
	var d toon.Doc
	if len(entries) == 0 {
		d.Field("scripts", "no reusable scripts")
		return r.print(&d)
	}
	rows := make([][]string, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, []string{e.Project, e.Path, e.Usage, state.TaskRef(e.TaskID), state.ReportRef(e.ReportID), e.State})
	}
	d.Rows("scripts", []string{"project", "path", "usage", "task", "report", "state"}, rows)
	return r.print(&d)
}

func projectByName(ctx context.Context, st *state.Store, name string) (state.Project, error) {
	p, err := st.Project(ctx, name)
	if !errors.Is(err, state.ErrNotFound) {
		return p, err
	}
	ps, err := st.Projects(ctx)
	if err != nil {
		return state.Project{}, err
	}
	names := make([]string, 0, len(ps))
	for _, known := range ps {
		names = append(names, known.Name)
	}
	if len(names) == 0 {
		return state.Project{}, fmt.Errorf("%w: project %s; no projects are registered", state.ErrNotFound, name)
	}
	return state.Project{}, fmt.Errorf("%w: project %s; known projects: %s", state.ErrNotFound, name, strings.Join(names, ", "))
}

func printable(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsPrint(r) {
			b.WriteRune(r)
			continue
		}
		q := strconv.QuoteToASCII(string(r))
		b.WriteString(q[1 : len(q)-1])
	}
	return b.String()
}
