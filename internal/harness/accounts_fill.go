package harness

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/atqamz/hand/internal/redact"
	"github.com/atqamz/hand/internal/state"
)

const (
	FillNew    = "new"
	FillMade   = "made"
	FillKept   = "kept"
	FillFailed = "failed"
)

const ownInstructions = "@~/.claude/CLAUDE.md"

type Fill struct {
	Account Account
	From    string
	Files   []FillFile
}

type FillFile struct{ Part, File, From, State, Why string }

var instructionFiles = map[string][]string{"claude": {"CLAUDE.md"}, "codex": {"AGENTS.md", "AGENTS.override.md"}}

func Lacks(getenv func(string) string, a Account) []string {
	f, err := PlanFill(getenv, a)
	if err != nil {
		return nil
	}
	theirs := fillParts(a.Folder, a.Harness)
	var out []string
	for _, row := range f.Files {
		if row.State == FillNew && !theirs[row.Part] && !slices.Contains(out, row.Part) {
			out = append(out, row.Part)
		}
	}
	return out
}

func ownFolder(getenv func(string) string, harness string) string {
	home := getenv("HOME")
	if !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, "."+harness)
}

func fillParts(folder, harness string) map[string]bool {
	has := map[string]bool{"skills": len(skillNames(folder)) > 0}
	for _, name := range instructionFiles[harness] {
		if info, err := os.Stat(filepath.Join(folder, name)); err == nil && info.Mode().IsRegular() {
			has["instructions"] = true
		}
	}
	if harness != "claude" {
		return has
	}
	rules, _ := os.ReadDir(filepath.Join(folder, "rules"))
	has["rules"] = len(rules) > 0
	return has
}

func skillNames(folder string) []string {
	entries, _ := os.ReadDir(filepath.Join(folder, "skills"))
	var names []string
	for _, e := range entries {
		if name := e.Name(); name != "synced" && !strings.HasPrefix(name, ".") {
			if info, err := os.Stat(filepath.Join(folder, "skills", name)); err == nil && info.IsDir() {
				names = append(names, name)
			}
		}
	}
	return names
}

func PlanFill(getenv func(string) string, a Account) (Fill, error) {
	f := Fill{Account: a, From: ownFolder(getenv, a.Harness)}
	if f.From == "" {
		return f, fmt.Errorf("%w: set HOME to an absolute path", state.ErrInvalid)
	}
	label := state.AccountLabel(a.Harness, a.Name)
	if info, err := os.Stat(a.Folder); err != nil || !info.IsDir() {
		return f, fmt.Errorf("%w: %s has no folder; `hand account` shows how to sign it in", state.ErrConflict, label)
	}
	if SameFolder(a.Folder, f.From) {
		return f, fmt.Errorf("%w: the folder of %s is your own folder %s", state.ErrConflict, label, f.From)
	}
	has := fillParts(f.From, a.Harness)
	for _, name := range instructionFiles[a.Harness] {
		if info, err := os.Stat(filepath.Join(f.From, name)); err == nil && info.Mode().IsRegular() {
			f.file("instructions", name)
		}
	}
	if has["rules"] {
		f.file("rules", "rules")
	}
	for _, name := range skillNames(f.From) {
		f.file("skills", filepath.Join("skills", name))
	}
	return f, nil
}

func (f *Fill) file(part, name string) {
	row := FillFile{Part: part, File: name, From: filepath.Join(f.From, name), State: FillNew}
	if _, err := os.Lstat(filepath.Join(f.Account.Folder, name)); err == nil {
		row.State = FillKept
	}
	if info, err := os.Lstat(filepath.Join(f.Account.Folder, "skills")); part == "skills" && err == nil && !info.IsDir() {
		row.State, row.Why = FillKept, "skills is not a folder of its own"
	}
	switch {
	case row.State != FillNew || part != "instructions":
	case f.Account.Harness == "claude":
		row.Why = "one line: " + ownInstructions
	case name == "AGENTS.override.md" && f.hasOtherInstructions():
		row.State, row.Why = FillKept, "Codex would read it instead of the account's own AGENTS.md"
	}
	f.Files = append(f.Files, row)
}

func (f *Fill) hasOtherInstructions() bool {
	theirs, err := os.Stat(filepath.Join(f.Account.Folder, "AGENTS.md"))
	if err != nil {
		return false
	}
	mine, err := os.Stat(filepath.Join(f.From, "AGENTS.md"))
	return err != nil || !os.SameFile(mine, theirs)
}

func (f *Fill) New() bool {
	return slices.ContainsFunc(f.Files, func(r FillFile) bool { return r.State == FillNew })
}

func (f *Fill) Made() bool {
	return slices.ContainsFunc(f.Files, func(r FillFile) bool { return r.State == FillMade })
}

func (f *Fill) Apply() error {
	var failed []string
	made := func(err error) (string, string) {
		switch {
		case err == nil:
			return FillMade, ""
		case errors.Is(err, fs.ErrExist):
			return FillKept, ""
		}
		failed = append(failed, err.Error())
		return FillFailed, err.Error()
	}
	for i, row := range f.Files {
		if row.State != FillNew {
			continue
		}
		target := filepath.Join(f.Account.Folder, row.File)
		err := os.MkdirAll(filepath.Dir(target), 0o700)
		switch {
		case err != nil:
		case f.Account.Harness == "claude" && row.Part == "instructions":
			err = writeNew(target, ownInstructions+"\n")
		default:
			err = os.Symlink(row.From, target)
		}
		f.Files[i].State, f.Files[i].Why = made(err)
	}
	if len(failed) > 0 {
		done := "nothing was made"
		if f.Made() {
			done = "not all of it was made, the rest is done"
		}
		return fmt.Errorf("%w: %s: %s", state.ErrConflict, done, Shown(strings.Join(failed, "; ")))
	}
	return nil
}

func writeNew(path, text string) error {
	w, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = w.WriteString(text)
	if err = errors.Join(err, w.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func Shown(s string) string {
	var b strings.Builder
	for _, r := range redact.Text(s) {
		if unicode.IsPrint(r) || r == '\n' || r == '\t' {
			b.WriteRune(r)
		} else {
			quoted := strconv.QuoteRuneToASCII(r)
			b.WriteString(quoted[1 : len(quoted)-1])
		}
	}
	return b.String()
}
