package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/atqamz/hand/internal/fsx"
	"github.com/atqamz/hand/internal/redact"
	"github.com/atqamz/hand/internal/state"
)

const (
	FillNew    = "new"
	FillMade   = "made"
	FillKept   = "kept"
	FillLeft   = "left"
	FillFailed = "failed"
)

const ownInstructions = "@~/.claude/CLAUDE.md"

type Fill struct {
	Account     Account
	From        string
	Files       []FillFile
	Deny, Ask   []FillRule
	Hooks       []FillHook
	Attribution FillRule
	LeftOut     []string
	settings    []byte
	before      []byte
}

type FillFile struct {
	Part  string `json:"part"`
	File  string `json:"file"`
	From  string `json:"from"`
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
}

type FillRule struct {
	Rule  string `json:"rule"`
	State string `json:"state"`
}

type FillHook struct {
	Event   string `json:"event"`
	Matcher string `json:"matcher"`
	Command string `json:"command"`
	State   string `json:"state"`
}

var instructionFiles = map[string][]string{"claude": {"CLAUDE.md"}, "codex": {"AGENTS.md", "AGENTS.override.md"}}

func Lacks(getenv func(string) string, a Account) []string {
	f, err := planFiles(getenv, a)
	if err != nil {
		return nil
	}
	would := map[string]bool{}
	for _, row := range f.Files {
		would[row.Part] = would[row.Part] || row.State == FillNew
	}
	if a.Harness == "claude" {
		if f.planSettings(getenv("HOME")) == nil {
			would["deny"] = slices.ContainsFunc(f.Deny, func(r FillRule) bool { return r.State == FillNew })
			would["hooks"] = slices.ContainsFunc(f.Hooks, func(r FillHook) bool { return r.State == FillNew })
		} else {
			mine := fillParts(f.From, a.Harness)
			would["deny"], would["hooks"] = mine["deny"], mine["hooks"]
		}
	}
	theirs := fillParts(a.Folder, a.Harness)
	var out []string
	for _, part := range []string{"instructions", "rules", "skills", "deny", "hooks"} {
		if would[part] && !theirs[part] {
			out = append(out, part)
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
	settings, err := readSettings(filepath.Join(folder, "settings.json"))
	if err != nil {
		return has
	}
	permissions, _ := settingsObject(settingsValue(settings, "permissions"))
	deny, _ := settingsArray(settingsValue(permissions, "deny"))
	has["deny"] = len(deny) > 0
	events, _ := settingsObject(settingsValue(settings, "hooks"))
	for _, e := range events {
		groups, _ := settingsArray(settingsValue(events, e.key))
		has["hooks"] = has["hooks"] || len(groups) > 0
	}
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
	f, err := planFiles(getenv, a)
	if err != nil || a.Harness != "claude" {
		return f, err
	}
	return f, f.planSettings(getenv("HOME"))
}

func planFiles(getenv func(string) string, a Account) (Fill, error) {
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
	return f.settings != nil || slices.ContainsFunc(f.Files, func(r FillFile) bool { return r.State == FillNew })
}

func (f *Fill) Made() bool {
	return slices.ContainsFunc(f.Files, func(r FillFile) bool { return r.State == FillMade })
}

func (f *Fill) Run(apply bool) (string, error) {
	switch {
	case len(f.Files) == 0:
		return "nothing to take", nil
	case !f.New():
		return "nothing to add", nil
	case !apply:
		return "planned", nil
	}
	if err := f.Apply(); err != nil {
		if f.Made() {
			return "partly filled", err
		}
		return "not filled", err
	}
	return "filled", nil
}

func (f *Fill) ShownFiles() []FillFile {
	out := make([]FillFile, len(f.Files))
	for i, row := range f.Files {
		from, _ := filepath.Rel(f.From, row.From)
		out[i] = FillFile{row.Part, Shown(row.File), Shown(filepath.ToSlash(from)), row.State, Shown(row.Why)}
	}
	return out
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
		if row.State != FillNew || row.Part == "settings" {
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
	if f.settings != nil {
		state, why := made(f.writeSettings())
		done := func(s *string) {
			if *s == FillNew {
				*s = state
			}
		}
		for i := range f.Files {
			if f.Files[i].Part == "settings" {
				done(&f.Files[i].State)
				f.Files[i].Why = why
			}
		}
		for i := range f.Deny {
			done(&f.Deny[i].State)
		}
		for i := range f.Ask {
			done(&f.Ask[i].State)
		}
		for i := range f.Hooks {
			done(&f.Hooks[i].State)
		}
		done(&f.Attribution.State)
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

func (f *Fill) writeSettings() error {
	path := filepath.Join(f.Account.Folder, "settings.json")
	info, err := os.Lstat(path)
	var now []byte
	if err == nil && info.Mode().IsRegular() {
		now, err = os.ReadFile(path)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if (info != nil && !info.Mode().IsRegular()) || !bytes.Equal(now, f.before) {
		return errors.New("settings.json changed since Hand read it, so it is left as it is; run it again")
	}
	return fsx.WriteFile(path, 0o600, func(w io.Writer) error {
		_, err := w.Write(f.settings)
		return err
	})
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

func readSettings(path string) ([]accountsEntry, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := settingsObject(bytes.TrimPrefix(b, []byte("\ufeff")))
	if err != nil {
		return nil, fmt.Errorf("%w: %s is not a JSON object", state.ErrInvalid, path)
	}
	return entries, nil
}

func settingsObject(raw json.RawMessage) ([]accountsEntry, error) {
	if raw == nil {
		return nil, nil
	}
	return accountsEntries(raw)
}

func settingsArray(raw json.RawMessage) ([]json.RawMessage, error) {
	if raw == nil {
		return nil, nil
	}
	var out []json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return nil, errors.New("not a list")
	}
	return out, nil
}

func settingsString(raw json.RawMessage) (string, bool) {
	var s *string
	if json.Unmarshal(raw, &s) != nil || s == nil {
		return "", false
	}
	return *s, true
}

func settingsValue(entries []accountsEntry, key string) json.RawMessage {
	for _, e := range slices.Backward(entries) {
		if e.key == key {
			return e.value
		}
	}
	return nil
}

func settingsSet(entries []accountsEntry, key string, value json.RawMessage) []accountsEntry {
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].key == key {
			entries[i].value = value
			return entries
		}
	}
	return append(entries, accountsEntry{key, value})
}

func settingsRaw(v any) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

func (f *Fill) planSettings(home string) error {
	source := filepath.Join(f.From, "settings.json")
	mine, err := readSettings(source)
	if err != nil || mine == nil {
		return err
	}
	target := filepath.Join(f.Account.Folder, "settings.json")
	info, err := os.Lstat(target)
	link := err == nil && info.Mode()&fs.ModeSymlink != 0
	f.before, _ = os.ReadFile(target)
	theirs, err := readSettings(target)
	if err != nil && !link {
		return err
	}
	m := settingsMerge{fill: f, mine: source, theirs: target, secrets: settingsSecrets(mine)}
	changed := false
	permissions, err := m.object(source, mine, "permissions")
	if err != nil {
		return err
	}
	have, err := m.object(target, theirs, "permissions")
	if err != nil {
		return err
	}
	for _, list := range []struct {
		name string
		rows *[]FillRule
	}{{"deny", &f.Deny}, {"ask", &f.Ask}} {
		wanted, err := settingsArray(settingsValue(permissions, list.name))
		if err != nil {
			return m.fault(source, "permissions."+list.name)
		}
		there, err := settingsArray(settingsValue(have, list.name))
		if err != nil {
			return m.fault(target, "permissions."+list.name)
		}
		seen := map[string]bool{}
		for _, raw := range there {
			rule, ok := settingsString(raw)
			if !ok {
				return m.fault(target, "permissions."+list.name)
			}
			seen[rule] = true
		}
		listed, added := map[string]bool{}, false
		for _, raw := range wanted {
			rule, ok := settingsString(raw)
			if !ok {
				return m.fault(source, "permissions."+list.name)
			}
			rules := []string{rule}
			if list.name == "deny" {
				rules = denyRules(rule, home, f.Account.Folder)
			}
			for _, rule := range rules {
				if listed[rule] {
					continue
				}
				listed[rule] = true
				row := FillRule{m.shown(rule), FillKept}
				if !seen[rule] {
					row.State, added = FillNew, true
					there = append(there, settingsRaw(rule))
				}
				*list.rows = append(*list.rows, row)
			}
		}
		if added {
			changed = true
			have = settingsSet(have, list.name, settingsRaw(there))
		}
	}
	merged := slices.Clone(theirs)
	if changed {
		b, err := joinAccounts(have)
		if err != nil {
			return err
		}
		merged = settingsSet(merged, "permissions", b)
	}
	var off, added bool
	var events []accountsEntry
	_ = json.Unmarshal(settingsValue(mine, "disableAllHooks"), &off)
	if !off {
		if events, added, err = m.hooks(mine, theirs); err != nil {
			return err
		}
	}
	if added {
		b, err := joinAccounts(events)
		if err != nil {
			return err
		}
		merged, changed = settingsSet(merged, "hooks", b), true
	}
	if attribution := settingsValue(mine, "attribution"); attribution != nil {
		var value map[string]any
		if err := json.Unmarshal(attribution, &value); err != nil || value == nil {
			return m.fault(source, "attribution")
		}
		f.Attribution = FillRule{m.shown(string(settingsRaw(value))), FillKept}
		if settingsValue(theirs, "attribution") == nil {
			f.Attribution.State = FillNew
			merged, changed = settingsSet(merged, "attribution", attribution), true
		}
	}
	f.LeftOut = leftOut(mine)
	if i := slices.Index(f.LeftOut, "disableAllHooks"); off && i >= 0 && settingsValue(mine, "hooks") != nil {
		f.LeftOut[i] = "hooks (disableAllHooks is true in your settings)"
	}
	if len(f.Deny)+len(f.Ask)+len(f.Hooks) == 0 && f.Attribution.Rule == "" {
		return nil
	}
	row := FillFile{Part: "settings", File: "settings.json", From: source, State: FillKept}
	switch {
	case link:
		row.Why = "it is a link, so Hand leaves it alone"
		if changed {
			row.State = FillLeft
		}
		f.leave()
	case changed:
		b, err := joinAccounts(merged)
		if err != nil {
			return err
		}
		var out bytes.Buffer
		if err := json.Indent(&out, b, "", "  "); err != nil {
			return err
		}
		out.WriteByte('\n')
		f.settings, row.State = out.Bytes(), FillNew
	}
	f.Files = append(f.Files, row)
	return nil
}

func (f *Fill) leave() {
	left := func(state *string) {
		if *state == FillNew {
			*state = FillLeft
		}
	}
	for _, rows := range [][]FillRule{f.Deny, f.Ask} {
		for i := range rows {
			left(&rows[i].State)
		}
	}
	for i := range f.Hooks {
		left(&f.Hooks[i].State)
	}
	left(&f.Attribution.State)
}

type settingsMerge struct {
	fill         *Fill
	mine, theirs string
	secrets      []string
}

func (m settingsMerge) fault(path, key string) error {
	return fmt.Errorf("%w: %s: %s is not what Claude Code reads there", state.ErrInvalid, path, Shown(key))
}

func (m settingsMerge) object(path string, entries []accountsEntry, key string) ([]accountsEntry, error) {
	out, err := settingsObject(settingsValue(entries, key))
	if err != nil {
		return nil, m.fault(path, key)
	}
	return out, nil
}

func (m settingsMerge) shown(s string) string {
	for _, secret := range m.secrets {
		quoted := settingsRaw(secret)
		for _, form := range []string{secret, string(quoted[1 : len(quoted)-1])} {
			s = strings.ReplaceAll(s, form, "[redacted:secret]")
		}
	}
	return Shown(s)
}

type hookGroup struct {
	entries []accountsEntry
	matcher string
	hooks   []json.RawMessage
}

func (m settingsMerge) groups(path, event string, raw json.RawMessage) ([]hookGroup, []json.RawMessage, error) {
	list, err := settingsArray(raw)
	if err != nil {
		return nil, nil, m.fault(path, "hooks."+event)
	}
	out := make([]hookGroup, len(list))
	for i, g := range list {
		entries, err := accountsEntries(g)
		if err != nil {
			return nil, nil, m.fault(path, "hooks."+event)
		}
		out[i].entries = entries
		if raw := settingsValue(entries, "matcher"); raw != nil {
			var ok bool
			if out[i].matcher, ok = settingsString(raw); !ok {
				return nil, nil, m.fault(path, "hooks."+event)
			}
		}
		if out[i].hooks, err = settingsArray(settingsValue(entries, "hooks")); err != nil {
			return nil, nil, m.fault(path, "hooks."+event)
		}
		for _, h := range out[i].hooks {
			if _, err := accountsEntries(h); err != nil {
				return nil, nil, m.fault(path, "hooks."+event)
			}
		}
	}
	return out, list, nil
}

func hookCommand(raw json.RawMessage) (shown, identity string) {
	var hook map[string]any
	_ = json.Unmarshal(raw, &hook)
	command, ok := hook["command"].(string)
	if !ok || hook["type"] != "command" && hook["type"] != nil {
		whole := string(settingsRaw(hook))
		return whole, "\x00" + whole
	}
	shown, parts := command, []any{command}
	for _, key := range []string{"args", "if", "shell"} {
		value, set := hook[key]
		parts = append(parts, value)
		if set {
			shown += " " + key + "=" + string(settingsRaw(value))
		}
	}
	return shown, string(settingsRaw(parts))
}

func (m settingsMerge) hooks(mine, theirs []accountsEntry) ([]accountsEntry, bool, error) {
	wanted, err := m.object(m.mine, mine, "hooks")
	if err != nil {
		return nil, false, err
	}
	have, err := m.object(m.theirs, theirs, "hooks")
	if err != nil {
		return nil, false, err
	}
	changed := false
	for i, event := range wanted {
		if slices.ContainsFunc(wanted[i+1:], func(later accountsEntry) bool { return later.key == event.key }) {
			continue
		}
		src, _, err := m.groups(m.mine, event.key, event.value)
		if err != nil {
			return nil, false, err
		}
		dst, list, err := m.groups(m.theirs, event.key, settingsValue(have, event.key))
		if err != nil {
			return nil, false, err
		}
		seen := map[[2]string]bool{}
		for _, g := range dst {
			for _, h := range g.hooks {
				_, id := hookCommand(h)
				seen[[2]string{g.matcher, id}] = true
			}
		}
		listed := map[[2]string]bool{}
		for _, g := range src {
			var missing []json.RawMessage
			for _, h := range g.hooks {
				command, id := hookCommand(h)
				key := [2]string{g.matcher, id}
				if listed[key] {
					continue
				}
				listed[key] = true
				row := FillHook{Shown(event.key), m.shown(g.matcher), m.shown(command), FillKept}
				if !seen[key] {
					row.State = FillNew
					missing = append(missing, h)
				}
				m.fill.Hooks = append(m.fill.Hooks, row)
			}
			if len(missing) == 0 {
				continue
			}
			b, err := joinAccounts(settingsSet(slices.Clone(g.entries), "hooks", settingsRaw(missing)))
			if err != nil {
				return nil, false, err
			}
			list, changed = append(list, b), true
			have = settingsSet(have, event.key, settingsRaw(list))
		}
	}
	return have, changed, nil
}

func denyRules(rule, home, folder string) []string {
	rules := []string{rule}
	if tool, rest, ok := strings.Cut(rule, "(/"); ok && !strings.HasPrefix(rest, "/") && (tool == "Read" || tool == "Edit" || tool == "Write") {
		rules = append(rules, tool+"(~/.claude/"+rest)
	}
	if again := ruleFor(rule, home, folder); again != rule {
		rules = append(rules, again)
	}
	return rules
}

func rootPath(dir string) string {
	if drive, rest, ok := strings.Cut(dir, ":"); ok && len(drive) == 1 {
		dir = strings.ToLower(drive) + rest
	}
	return "//" + strings.TrimPrefix(dir, "/")
}

func ruleFor(rule, home, folder string) string {
	own := filepath.ToSlash(filepath.Join(home, ".claude")) + "/"
	to := filepath.ToSlash(folder) + "/"
	tilde, dollar := rootPath(to), to
	if rel, err := filepath.Rel(home, folder); err == nil && filepath.IsLocal(rel) {
		under := filepath.ToSlash(rel) + "/"
		tilde, dollar = "~/"+under, "$HOME/"+under
	}
	return strings.NewReplacer("~/.claude/", tilde, "$HOME/.claude/", dollar, rootPath(own), rootPath(to), own, to).Replace(rule)
}

func settingsSecrets(mine []accountsEntry) []string {
	var out []string
	add := func(entries []accountsEntry) {
		for _, e := range entries {
			var v string
			if json.Unmarshal(e.value, &v) == nil && len(v) >= 6 {
				out = append(out, v)
			}
		}
	}
	env, _ := settingsObject(settingsValue(mine, "env"))
	add(env)
	events, _ := settingsObject(settingsValue(mine, "hooks"))
	for _, e := range events {
		groups, _ := settingsArray(e.value)
		for _, g := range groups {
			group, _ := settingsObject(g)
			hooks, _ := settingsArray(settingsValue(group, "hooks"))
			for _, h := range hooks {
				hook, _ := settingsObject(h)
				headers, _ := settingsObject(settingsValue(hook, "headers"))
				add(headers)
			}
		}
	}
	slices.SortFunc(out, func(a, b string) int { return len(b) - len(a) })
	return out
}

func leftOut(mine []accountsEntry) []string {
	var out []string
	for _, e := range mine {
		switch e.key {
		case "hooks", "attribution":
		case "permissions":
			sub, _ := settingsObject(e.value)
			for _, s := range sub {
				if s.key != "deny" && s.key != "ask" {
					out = append(out, Shown("permissions."+s.key))
				}
			}
		case "env":
			sub, _ := settingsObject(e.value)
			for _, s := range sub {
				out = append(out, Shown("env."+s.key))
			}
			if len(sub) == 0 {
				out = append(out, "env")
			}
		default:
			out = append(out, Shown(e.key))
		}
	}
	return out
}
