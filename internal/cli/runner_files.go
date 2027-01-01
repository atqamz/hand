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
	"unicode"

	"github.com/atqamz/hand/internal/fsx"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
	"github.com/atqamz/hand/internal/transfer"
)

const outgoing = "outgoing"

func keptCopy(attempt int64, sum string) string {
	return outgoing + "/" + state.AttemptRef(attempt) + "/" + sum
}

func filesNote(home string, task int64) string {
	ref := state.TaskRef(task)
	return fmt.Sprintf("\n\nThis is not the operator's machine. Hand copies to the operator only files that your report names and that lie in %s or %s: a file on a `Delivered:` line, a picture anywhere in the text. At most %d files, %d MiB each.",
		filepath.Join(home, "reports", ref), filepath.Join(home, "shots", ref), state.MaxReportFiles, state.MaxReportFile>>20)
}

func makeFileFolders(home string, task int64) error {
	for _, dir := range []string{"reports", "shots"} {
		if err := fsx.MkdirBelow(home, filepath.Join(home, dir, state.TaskRef(task)), 0o700); err != nil {
			return err
		}
	}
	return nil
}

func fromFolders(home, source string, task int64) (rel string, ok bool) {
	if slices.Contains(strings.FieldsFunc(source, func(c rune) bool { return c == '/' || c == '\\' }), "..") {
		return "", false
	}
	rel, err := filepath.Rel(home, source)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	parts := strings.Split(rel, "/")
	return rel, len(parts) > 2 && (parts[0] == "reports" || parts[0] == "shots") && parts[1] == state.TaskRef(task)
}

func (r *runner) keepNamedFiles(ctx context.Context, st *state.Store, a state.Attempt, body string) ([]state.ReportFile, error) {
	if cached, err := st.Cached(ctx); err != nil || !cached {
		return nil, err
	}
	have := func(p string) bool {
		_, err := os.Lstat(p)
		return err == nil
	}
	named, unclear := state.NamedFiles(body, have)
	for _, text := range unclear {
		r.warn(fmt.Sprintf("nothing goes to the host for %q: no file has this path; if it is meant as one, correct it and report again", text))
	}
	budget, err := st.FileBudget(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	var out []state.ReportFile
	for i, source := range named {
		if i == state.MaxReportFiles {
			out = append(out, state.ReportFile{State: state.FileLeftOut, Why: fmt.Sprintf("%d more files are left out, because a report carries at most %d", len(named)-i, state.MaxReportFiles)})
			break
		}
		f := state.ReportFile{Source: source, State: state.FileWaiting}
		if err := r.keepFile(&f, a, budget); errors.Is(err, transfer.ErrRefused) {
			f.State, f.Why, f.Size, f.SHA256 = state.FileLeftOut, transfer.Reason(err), 0, ""
		} else if err != nil {
			f.State, f.Why, f.Size, f.SHA256 = state.FileLeftOut, "it could not be copied", 0, ""
			r.warn(fmt.Sprintf("%s could not be copied: %v", source, err))
		}
		out = append(out, f)
	}
	return out, nil
}

func (r *runner) keepFile(f *state.ReportFile, a state.Attempt, budget *state.FileBudget) error {
	rel, ok := fromFolders(r.home, f.Source, a.TaskID)
	if !ok {
		ref := state.TaskRef(a.TaskID)
		return fmt.Errorf("%w: it is not in reports/%s or shots/%s of the runner", transfer.ErrRefused, ref, ref)
	}
	if slices.ContainsFunc(strings.Split(rel, "/"), func(p string) bool { return strings.HasPrefix(p, ".") }) {
		return fmt.Errorf("%w: its path has a dot name", transfer.ErrRefused)
	}
	if strings.ContainsFunc(f.Source, unicode.IsControl) {
		return fmt.Errorf("%w: its path has a control character; rename it", transfer.ErrRefused)
	}
	src, err := transfer.Open(r.home, rel)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if why := budget.Fits(info.Size()); why != "" {
		return fmt.Errorf("%w: %s", transfer.ErrRefused, why)
	}
	dir := filepath.Join(r.home, outgoing, state.AttemptRef(a.ID))
	if err := fsx.MkdirBelow(r.home, dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".keep-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	f.SHA256, f.Size, err = transfer.Read(src, state.MaxReportFile, tmp)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if why := budget.Take(f.Size, f.SHA256); why != "" {
		return fmt.Errorf("%w: %s", transfer.ErrRefused, why)
	}
	return fsx.Rename(tmp.Name(), filepath.Join(r.home, filepath.FromSlash(keptCopy(a.ID, f.SHA256))))
}

func namedFileRows(d *toon.Doc, files []state.ReportFile) {
	rows := make([][]string, 0, len(files))
	for _, f := range files {
		goes := "yes"
		if f.State == state.FileLeftOut {
			goes = "no: " + f.Why
		}
		rows = append(rows, []string{f.Source, goes})
	}
	if len(rows) > 0 {
		d.Rows("files", []string{"file", "goes_to_host"}, rows)
	}
}

func waitingRows(d *toon.Doc, name string, files []state.ReportFile) {
	rows := make([][]string, 0, len(files))
	for _, f := range files {
		place := f.Place
		if place == "" {
			place = f.Source
		}
		rows = append(rows, []string{state.ReportRef(f.Report), place, strconv.FormatInt(f.Size, 10)})
	}
	if len(rows) > 0 {
		d.Rows(name, []string{"report", "file", "bytes"}, rows)
	}
}

func (r *runner) sweepKept(ctx context.Context, st *state.Store, attempt int64) error {
	waiting, err := st.WaitingFiles(ctx, attempt)
	if err != nil {
		return err
	}
	dir := filepath.Join(r.home, outgoing, state.AttemptRef(attempt))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if !slices.ContainsFunc(waiting, func(f state.ReportFile) bool { return f.SHA256 == e.Name() }) {
			errs = append(errs, os.Remove(filepath.Join(dir, e.Name())))
		}
	}
	if len(waiting) == 0 {
		errs = append(errs, os.Remove(dir))
	}
	return errors.Join(errs...)
}

func (c *runnerCache) Files(ctx context.Context) (files []state.ReportFile, err error) {
	err = c.with(func(st *state.Store) error {
		var err error
		files, err = st.SendableFiles(ctx)
		return err
	})
	return files, err
}

func (c *runnerCache) OpenFile(f state.ReportFile) (*os.File, error) {
	return transfer.Open(c.home, keptCopy(f.Attempt, f.SHA256))
}

func (c *runnerCache) SettleFile(ctx context.Context, f state.ReportFile, why string) error {
	err := c.with(func(st *state.Store) error {
		_, err := st.SettleFile(ctx, f.Attempt, f.SHA256, why)
		return err
	})
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(c.home, filepath.FromSlash(keptCopy(f.Attempt, f.SHA256)))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(c.warn, "warning: the copy of a sent file could not be removed: %v\n", err)
	}
	return nil
}
