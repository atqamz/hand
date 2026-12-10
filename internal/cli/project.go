package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/gitcfg"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

var projectCommands = map[string]handler{
	"add":     cmdProjectAdd,
	"list":    cmdProjectList,
	"trust":   cmdProjectTrust,
	"note":    cmdProjectNote,
	"notes":   cmdProjectNotes,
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
	switch now, err := gitcfg.Read(ctx, pos[1]); {
	case err == nil:
		settings = now.Digest()
	case gitcfg.Initialised(pos[1]):
		return err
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

func cmdProjectNote(r *runner, args []string) error {
	pos, err := parse(flags("project note"), args, 2)
	if err != nil {
		return err
	}
	text := pos[1]
	if strings.TrimSpace(text) == "" {
		return usageError{"project note: the note is empty"}
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := r.ctx()
	p, err := projectByName(ctx, st, pos[0])
	if err != nil {
		return err
	}
	now := r.env.Now()
	file, err := appendProjectNote(r.home, p.Name, now, text)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(r.home, file)
	if err != nil {
		rel = filepath.Join("notes", p.Name+".md")
	}
	var d toon.Doc
	d.Field("project", p.Name)
	d.Field("date", now.Format("2006-01-02"))
	d.Field("file", filepath.ToSlash(rel))
	return r.print(&d)
}

func cmdProjectNotes(r *runner, args []string) error {
	pos, err := parse(flags("project notes"), args, 1)
	if err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	p, err := projectByName(r.ctx(), st, pos[0])
	if err != nil {
		return err
	}
	file, err := projectNotePath(r.home, p.Name)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		var d toon.Doc
		d.Field("notes", "no notes")
		return r.print(&d)
	}
	if err != nil {
		return err
	}
	var d toon.Doc
	d.Text("notes", string(b))
	return r.print(&d)
}

func cmdProjectScripts(r *runner, args []string) error {
	fs := flags("project scripts")
	if err := fs.Parse(args); err != nil {
		return helpOr(fs, err, usageError{fmt.Sprintf("project scripts: %v", err)})
	}
	if fs.NArg() > 1 {
		return usageError{fmt.Sprintf("project scripts: want at most 1 argument, got %d", fs.NArg())}
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := r.ctx()
	var entries []state.ScriptEntry
	if name := fs.Arg(0); name != "" {
		p, err := projectByName(ctx, st, name)
		if errors.Is(err, state.ErrNotFound) {
			return usageError{err.Error()}
		}
		if err != nil {
			return err
		}
		if entries, err = st.ProjectScripts(ctx, p.Name); err != nil {
			return err
		}
	} else {
		ps, err := st.Projects(ctx)
		if err != nil {
			return err
		}
		for _, p := range ps {
			more, err := st.ProjectScripts(ctx, p.Name)
			if err != nil {
				return err
			}
			entries = append(entries, more...)
		}
		slices.SortFunc(entries, func(a, b state.ScriptEntry) int {
			if c := strings.Compare(a.Project, b.Project); c != 0 {
				return c
			}
			return strings.Compare(a.Path, b.Path)
		})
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

func projectNotePath(home, project string) (string, error) {
	if !state.ValidProjectName(project) {
		return "", fmt.Errorf("%w: project %q is not a plain note name", state.ErrInvalid, project)
	}
	return filepath.Join(home, "notes", project+".md"), nil
}

func appendProjectNote(home, project string, now time.Time, text string) (string, error) {
	file, err := projectNotePath(home, project)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "notes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	f, err := os.OpenFile(file, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return "", err
	}
	ok, err := flock.Lock(f, true)
	if err != nil || !ok {
		_ = f.Close()
		if err == nil {
			err = fmt.Errorf("project note: could not lock %s", filepath.Base(file))
		}
		return "", err
	}
	info, err := f.Stat()
	if err != nil {
		_ = flock.Release(f)
		return "", err
	}
	var b strings.Builder
	if info.Size() == 0 {
		b.WriteString("# " + project + " — notes\n")
	}
	b.WriteString("\n## " + now.Format("2006-01-02") + "\n\n")
	b.WriteString(strings.TrimRight(text, "\r\n"))
	b.WriteString("\n\n")
	if _, err := f.WriteString(b.String()); err != nil {
		_ = flock.Release(f)
		return "", err
	}
	if err := flock.Release(f); err != nil {
		return "", err
	}
	return file, nil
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
