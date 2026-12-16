package cli_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/update"
)

func TestFleetMoveProperty(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", parent)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", parent)
	}
	template := propTemplate(t)
	for _, c := range []struct {
		i    int
		base string
	}{{0, "Fleet-Hand"}, {1, "alpha"}, {3, "beta"}} {
		t.Run(fmt.Sprintf("%02d", c.i), func(t *testing.T) {
			rng := rand.New(rand.NewSource(int64(1604 + c.i)))
			propFleetMove(t, rng, c.i, c.base, parent, template, false)
		})
	}
}

func TestFleetMovePropertyRoundTripRestoresRows(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", parent)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", parent)
	}
	propFleetMove(t, rand.New(rand.NewSource(1606)), 2, "project-x", parent, propTemplate(t), true)
}

var propTemplateOnce = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "hand-fleet-move-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "hand.db")
	st, err := state.Open(path, func() time.Time { return time.Date(2026, 9, 26, 0, 0, 0, 0, time.UTC) })
	if err != nil {
		return nil, err
	}
	if err := st.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", moveDBURI(path)+"?_pragma=busy_timeout=10000")
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT 0, 'DROP TRIGGER IF EXISTS "' || replace(name, '"', '""') || '"' FROM sqlite_master WHERE type = 'trigger' AND name LIKE '%\_fts\_%' ESCAPE '\' UNION ALL SELECT 1, 'DROP TABLE IF EXISTS "' || replace(name, '"', '""') || '"' FROM sqlite_master WHERE type = 'table' AND lower(sql) LIKE 'create virtual table%using fts5%' ORDER BY 1`)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	var drops []string
	for rows.Next() {
		var order int
		var stmt string
		if err := rows.Scan(&order, &stmt); err != nil {
			_ = rows.Close()
			_ = db.Close()
			return nil, err
		}
		drops = append(drops, stmt)
	}
	if err := rows.Close(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := rows.Err(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if len(drops) > 0 {
		if _, err := db.Exec("BEGIN;\n" + strings.Join(drops, ";\n") + ";\nCOMMIT"); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	if err := db.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

func propTemplate(t *testing.T) []byte {
	t.Helper()
	b, err := propTemplateOnce()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type propGitfile struct {
	wt, before, rel string
	sibling, slash  bool
}

type propSnap struct {
	table string
	rows  []string
}

func propFleetMove(t *testing.T, rng *rand.Rand, i int, base, parent string, template []byte, roundTrip bool) {
	t.Helper()
	h := newHarness(t)
	h.vars["HOME"] = parent
	home := filepath.Join(parent, base)
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	h.cwd = home
	name := base
	if i%2 == 1 {
		name = fmt.Sprintf("Custom %d fleet", i)
	}
	if err := os.WriteFile(filepath.Join(home, "hand.db"), template, 0o600); err != nil {
		t.Fatal(err)
	}
	id, origName := fmt.Sprintf("f%012x", 1604+i), name
	root, err := fleet.Root(func(k string) string { return h.vars[k] })
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fleet.IndexDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fleet.IndexDir(root), id), []byte(home+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := fleet.WriteHomes(home, home); err != nil {
		t.Fatal(err)
	}
	h.home = home
	sibling := home + "2"
	if err := os.MkdirAll(filepath.Join(sibling, "projects", "app", ".git", "worktrees"), 0o755); err != nil {
		t.Fatal(err)
	}
	markerPath := filepath.Join(sibling, "marker.txt")
	marker := fmt.Sprintf("sibling %d %s", i, base)
	if err := os.WriteFile(markerPath, []byte(marker), 0o600); err != nil {
		t.Fatal(err)
	}
	forms := propHomeForms(home)
	untouched := []string{sibling, filepath.Join(sibling, "work"), "pre" + home, home + "x", "~/" + filepath.Base(home) + "x"}
	dest := filepath.Join(parent, fmt.Sprintf("moved-%d", i))
	db := propSeed(t, home, dest, id, name, forms, untouched)
	before := propDumpDB(t, db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	count := i % 4
	var gits []propGitfile
	var noGit []string
	if count > 0 {
		dir := moveWorktreesDir(t, h, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < count; j++ {
			name := fmt.Sprintf("t1-a%d", j+1)
			wt := filepath.Join(dir, name)
			if err := os.MkdirAll(wt, 0o755); err != nil {
				t.Fatal(err)
			}
			if j == 0 {
				target := filepath.Join(sibling, "projects", "app", ".git", "worktrees", name)
				if err := os.MkdirAll(target, 0o755); err != nil {
					t.Fatal(err)
				}
				body := "gitdir: " + target + "\n"
				if err := os.WriteFile(filepath.Join(wt, ".git"), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
				gits = append(gits, propGitfile{wt: wt, before: body, sibling: true})
				continue
			}
			if !roundTrip && (i/4+j)%2 == 1 {
				noGit = append(noGit, wt)
				continue
			}
			rel := filepath.Join("projects", "app", ".git", "worktrees", name)
			target := filepath.Join(home, rel)
			if err := os.MkdirAll(target, 0o755); err != nil {
				t.Fatal(err)
			}
			ts := target
			slash := false
			if runtime.GOOS == "windows" && j == count-1 {
				ts = filepath.ToSlash(target)
				slash = true
			}
			body := "gitdir: " + ts + "\n"
			if rng.Intn(3) == 0 {
				body = "gitdir: " + ts + "\r\n"
			}
			if err := os.WriteFile(filepath.Join(wt, ".git"), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			gits = append(gits, propGitfile{wt: wt, before: body, rel: rel, slash: slash})
		}
	}
	var beforeSnap []propSnap
	if roundTrip {
		beforeSnap = propSnapshot(t, before, home)
	}
	beforeSibling := propCellsWith(t, before, sibling)
	beforeSeq := propMaxSeq(before)
	if len(beforeSibling) == 0 {
		t.Fatal("seed did not store the sibling path")
	}
	out, errOut, code := h.run("fleet", "move", "--yes", dest)
	wantCode := 0
	if len(noGit) > 0 {
		wantCode = 3
	}
	if code != wantCode || !strings.Contains(out, "move: moved") {
		t.Fatalf("move: code=%d want %d stdout=%q stderr=%q", code, wantCode, out, errOut)
	}
	if wantCode == 3 && !strings.Contains(errOut, "worktree verification") {
		t.Fatalf("move stderr = %q, want the worktree verification failure", errOut)
	}
	rewritten := 0
	for _, g := range gits {
		if !g.sibling {
			rewritten++
		}
	}
	correct := len(gits) - rewritten
	for _, want := range []string{
		fmt.Sprintf("worktrees_rewritten: %d", rewritten),
		fmt.Sprintf("worktrees_correct: %d", correct),
		fmt.Sprintf("worktrees_broken: %d", len(noGit)),
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("move missing %q:\n%s", want, out)
		}
	}
	h.home, h.cwd = dest, dest
	fold := runtime.GOOS == "windows"
	renamed := propNameEqual(origName, filepath.Base(home), fold)
	wantName := origName
	if renamed {
		wantName = filepath.Base(dest)
	}
	after := propDump(t, dest)
	gotName, gotHome := propFleetRow(t, after)
	if gotName != wantName || !propSameDir(gotHome, dest) {
		t.Fatalf("fleet row = %q at %q, want %q at %q", gotName, gotHome, wantName, dest)
	}
	wantRenames := 0
	if renamed {
		wantRenames = 1
	}
	if renames := propRenames(t, after, beforeSeq); renames != wantRenames {
		t.Fatalf("renamed events = %d, want %d", renames, wantRenames)
	}
	propCheckCells(t, after, id, home, dest, forms, untouched)
	propCheckNoBoundary(t, after, home)
	afterSibling := propCellsWith(t, after, sibling)
	if len(afterSibling) != len(beforeSibling) {
		t.Fatalf("sibling cells = %d, want %d", len(afterSibling), len(beforeSibling))
	}
	for key, want := range beforeSibling {
		got, ok := afterSibling[key]
		if !ok {
			t.Fatalf("sibling cell %s disappeared: %q", key, want)
		}
		if strings.Count(got, sibling) != strings.Count(want, sibling) {
			t.Fatalf("sibling cell %s changed: %q, want %d occurrences of %s", key, got, strings.Count(want, sibling), sibling)
		}
	}
	goal := propTaskGoal(t, after)
	for _, u := range untouched {
		if !strings.Contains(goal, u) {
			t.Fatalf("goal lost untouched path %q: %q", u, goal)
		}
	}
	propCheckWorktrees(t, gits, home, dest)
	propCheckNoGit(t, noGit)
	propCheckSibling(t, sibling, markerPath, marker)
	propCheckPlace(t, h, id, dest, home)
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("moved home missing: %v", err)
	}
	if _, err := os.Stat(home); err == nil {
		t.Fatalf("the old home still exists: %s", home)
	}
	if !roundTrip {
		return
	}
	out, errOut, code = h.run("fleet", "move", "--yes", home)
	if code != wantCode || !strings.Contains(out, "move: moved") {
		t.Fatalf("move back: code=%d want %d stdout=%q stderr=%q", code, wantCode, out, errOut)
	}
	h.home, h.cwd = home, home
	propCheckWorktrees(t, gits, dest, home)
	propCheckNoGit(t, noGit)
	propCheckSibling(t, sibling, markerPath, marker)
	propCheckPlace(t, h, id, home, dest)
	back := propDump(t, home)
	propCompareSnapshots(t, beforeSnap, propSnapshot(t, back, home))
	if _, err := os.Stat(dest); err == nil {
		t.Fatalf("the old destination still exists: %s", dest)
	}
}

func propHomeForms(home string) []string {
	slash := filepath.ToSlash(home)
	base := filepath.Base(home)
	forms := []string{
		home,
		filepath.Join(home, "a"),
		"~/" + base,
		"~/" + base + "/a",
		strings.ReplaceAll(slash+"/j", "/", `\/`),
		strings.ReplaceAll(slash+"/j", "/", `\u002f`),
		strings.ReplaceAll("~/"+base+"/k", "/", `\/`),
		strings.ReplaceAll("~/"+base+"/k", "/", `\u002f`),
	}
	if runtime.GOOS == "windows" {
		forms = append(forms,
			propFoldCase(home)+`\c`,
			slash+"/d",
			strings.ReplaceAll(home, `\`, `\\`)+`\\e`,
		)
	}
	return forms
}

func propDestForms(dest string) []string {
	slash := filepath.ToSlash(dest)
	base := filepath.Base(dest)
	forms := []string{
		dest,
		filepath.Join(dest, "a"),
		"~/" + base,
		"~/" + base + "/a",
		strings.ReplaceAll(slash+"/j", "/", `\/`),
		strings.ReplaceAll(slash+"/j", "/", `\u002f`),
		strings.ReplaceAll("~/"+base+"/k", "/", `\/`),
		strings.ReplaceAll("~/"+base+"/k", "/", `\u002f`),
	}
	if runtime.GOOS == "windows" {
		forms = append(forms,
			dest+`\c`,
			slash+"/d",
			strings.ReplaceAll(dest, `\`, `\\`)+`\\e`,
		)
	}
	return forms
}

func propSeedAll(forms, untouched []string) string {
	return strings.Join(forms, "\n") + "\n" + strings.Join(untouched, "\n")
}

func propSeed(t *testing.T, home, dest, id, name string, forms, untouched []string) *sql.DB {
	t.Helper()
	db := openMoveDB(t, home)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	moveExec(t, tx, `INSERT INTO fleet(only, id, name, home) VALUES (1, ?, ?, ?)`, id, name, home)
	moveExec(t, tx, `INSERT INTO event(at, kind, task_id, detail) VALUES (?, 'fleet.created', 0, ?)`, moveAt, id+" "+name)
	base := filepath.Base(home)
	jsonForms := []string{home, filepath.Join(home, "j"), "~/" + base, "~/" + base + "/j"}
	allJSON, err := json.Marshal(append(jsonForms, untouched...))
	if err != nil {
		t.Fatal(err)
	}
	settings, err := json.Marshal(map[string]string{"repo": forms[0]})
	if err != nil {
		t.Fatal(err)
	}
	all := propSeedAll(forms, untouched)
	wantAll := propSeedAll(propDestForms(dest), untouched)
	title, _ := propBoundedPair("Move "+forms[0], "Move "+dest, "Move fixture", 200)
	note, _ := propBoundedPair(forms[0], dest, "fixture note", 200)
	login, _ := propBoundedPair(forms[0], dest, "fixture login", 254)
	body, _ := propBoundedPair(all, wantAll, "fixture body", 16384)
	moveExec(t, tx, `INSERT INTO project(name, repo, created_at, settings) VALUES ('app', ?, ?, ?)`, forms[0]+"/repo", moveAt, string(settings))
	moveExec(t, tx, `INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (1, 'app', ?, ?, 'active', ?, ?)`, title, all, moveAt, moveAt)
	moveExec(t, tx, `INSERT INTO plan(task_id, revision, body, created_at) VALUES (1, 1, ?, ?)`, all, moveAt)
	moveExec(t, tx, `INSERT INTO decision(id, task_id, question, status, answer, answered_by, created_at, closed_at) VALUES (1, 1, ?, 'answered', ?, ?, ?, ?)`,
		"q "+all, all, forms[0]+"/answered", moveAt, moveAt)
	moveExec(t, tx, `INSERT INTO event(at, kind, task_id, detail) VALUES (?, 'test', 1, ?)`, moveAt, all)
	moveExec(t, tx, `INSERT INTO attempt(id, task_id, harness, model, effort, argv, worktree, branch, status, reason, created_at, screen, kept) VALUES (1, 1, 'claude', 'sonnet', 'low', ?, ?, ?, 'stopped', ?, ?, ?, ?)`,
		string(allJSON),
		"~/.secondhand/worktrees/"+id+"/t1-a1",
		forms[0]+"/branch",
		forms[0]+"/reason",
		moveAt,
		forms[0]+"/screen",
		forms[0]+"/kept")
	moveExec(t, tx, `INSERT INTO report(id, attempt_id, task_id, status, body, created_at) VALUES (1, 1, 1, 'done', ?, ?)`, all, moveAt)
	moveExec(t, tx, `INSERT INTO supervisor(id, harness, model, effort, argv, status, created_at) VALUES (1, 'claude', 'sonnet', 'low', ?, 'stopped', ?)`, string(allJSON), moveAt)
	moveExec(t, tx, `INSERT INTO supervisor_input(id, body, created_at, delivered_at) VALUES (1, ?, ?, ?)`, body, moveAt, moveAt)
	moveExec(t, tx, `INSERT INTO supervisor_reply(id, supervisor_id, session, at, n, body) VALUES (1, 1, ?, ?, 0, ?)`, forms[0]+"/session", moveAt, all)
	moveExec(t, tx, `INSERT INTO timer(id, due_at, task_id, note, status, created_at) VALUES (1, ?, 1, ?, 'fired', ?)`, moveAt, note, moveAt)
	moveExec(t, tx, `INSERT INTO device(id, name, login, secret_hash, paired_at) VALUES (1, 'phone', ?, ?, ?)`, login, strings.Repeat("a", 64), moveAt)
	moveExec(t, tx, `INSERT INTO project_grant(id, project, harness, pattern, created_at) VALUES (1, 'app', 'claude', ?, ?)`, forms[0]+"/bin", moveAt)
	moveExec(t, tx, `INSERT INTO alert(at, kind, ref, task_id, text, link) VALUES (?, 'test', ?, 1, ?, ?)`, moveAt, forms[0]+"/ref", all, forms[0]+"/link")
	moveExec(t, tx, `INSERT INTO task_file(task_id, name, added_at) VALUES (1, ?, ?)`, forms[0]+"/file", moveAt)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return db
}

func propCheckCells(t *testing.T, d propData, id, home, dest string, forms, untouched []string) {
	t.Helper()
	wantForms := propDestForms(dest)
	if len(wantForms) != len(forms) {
		t.Fatalf("destination forms = %d, want %d", len(wantForms), len(forms))
	}
	wantAll := propSeedAll(wantForms, untouched)
	_, wantTitle := propBoundedPair("Move "+forms[0], "Move "+dest, "Move fixture", 200)
	_, wantNote := propBoundedPair(forms[0], dest, "fixture note", 200)
	_, wantLogin := propBoundedPair(forms[0], dest, "fixture login", 254)
	_, wantBody := propBoundedPair(propSeedAll(forms, untouched), wantAll, "fixture body", 16384)
	wantBase := filepath.Base(dest)
	wantJSONForms := []string{dest, filepath.Join(dest, "j"), "~/" + wantBase, "~/" + wantBase + "/j"}
	wantAllJSON, err := json.Marshal(append(wantJSONForms, untouched...))
	if err != nil {
		t.Fatal(err)
	}
	wantSettings, err := json.Marshal(map[string]string{"repo": dest})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ table, keyCol, keyVal, col, want string }{
		{"project", "name", "app", "repo", dest + "/repo"},
		{"project", "name", "app", "settings", string(wantSettings)},
		{"task", "id", "1", "title", wantTitle},
		{"task", "id", "1", "goal", wantAll},
		{"plan", "task_id", "1", "body", wantAll},
		{"decision", "id", "1", "question", "q " + wantAll},
		{"decision", "id", "1", "answer", wantAll},
		{"decision", "id", "1", "answered_by", dest + "/answered"},
		{"event", "kind", "test", "detail", wantAll},
		{"attempt", "id", "1", "argv", string(wantAllJSON)},
		{"attempt", "id", "1", "worktree", "~/.secondhand/worktrees/" + id + "/t1-a1"},
		{"attempt", "id", "1", "branch", dest + "/branch"},
		{"attempt", "id", "1", "reason", dest + "/reason"},
		{"attempt", "id", "1", "screen", dest + "/screen"},
		{"attempt", "id", "1", "kept", dest + "/kept"},
		{"report", "id", "1", "body", wantAll},
		{"supervisor", "id", "1", "argv", string(wantAllJSON)},
		{"supervisor_input", "id", "1", "body", wantBody},
		{"supervisor_reply", "id", "1", "session", dest + "/session"},
		{"supervisor_reply", "id", "1", "body", wantAll},
		{"timer", "id", "1", "note", wantNote},
		{"device", "id", "1", "login", wantLogin},
		{"project_grant", "id", "1", "pattern", dest + "/bin"},
		{"alert", "kind", "test", "ref", dest + "/ref"},
		{"alert", "kind", "test", "text", wantAll},
		{"alert", "kind", "test", "link", dest + "/link"},
		{"task_file", "added_at", moveAt, "name", dest + "/file"},
	} {
		got, ok := propCell(d, c.table, c.keyCol, c.keyVal, c.col)
		if !ok {
			t.Fatalf("%s row %s=%q missing", c.table, c.keyCol, c.keyVal)
		}
		if got != c.want {
			t.Fatalf("%s.%s row %s=%q = %q, want %q", c.table, c.col, c.keyCol, c.keyVal, got, c.want)
		}
	}
}

func propCell(d propData, table, keyCol, keyVal, col string) (string, bool) {
	for _, tb := range d.tables {
		if tb.name != table {
			continue
		}
		ki, vi := propColIndex(tb, keyCol), propColIndex(tb, col)
		if ki < 0 || vi < 0 {
			return "", false
		}
		for _, row := range d.rows[table] {
			if propRender(row[ki]) == keyVal {
				return propRender(row[vi]), true
			}
		}
		return "", false
	}
	return "", false
}

func propBoundedPair(old, next, fallback string, max int) (string, string) {
	if len(old) <= max && len(next) <= max {
		return old, next
	}
	v := propBounded(fallback, max)
	return v, v
}

func propBounded(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func propReadDB(t *testing.T, home string, fn func(*sql.DB)) {
	t.Helper()
	db, err := sql.Open("sqlite", moveDBURI(filepath.Join(home, "hand.db"))+"?_pragma=busy_timeout=10000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fn(db)
}

var propSchemaOnce sync.Once
var propSchemaTables []propTable

type propCol struct{ name, typ string }

type propTable struct {
	name string
	cols []propCol
}

func propSchema(t *testing.T, db *sql.DB) []propTable {
	t.Helper()
	rows, err := db.Query(`SELECT m.name, p.name, p.type FROM sqlite_master AS m, pragma_table_info(m.name) AS p WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%' ORDER BY m.name, p.cid`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type raw struct{ table, name, typ string }
	var all []raw
	text := map[string]bool{}
	for rows.Next() {
		var r raw
		if err := rows.Scan(&r.table, &r.name, &r.typ); err != nil {
			t.Fatal(err)
		}
		all = append(all, r)
		if strings.EqualFold(r.typ, "TEXT") {
			text[r.table] = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	var out []propTable
	for _, r := range all {
		if !text[r.table] {
			continue
		}
		if len(out) == 0 || out[len(out)-1].name != r.table {
			out = append(out, propTable{name: r.table})
		}
		last := &out[len(out)-1]
		last.cols = append(last.cols, propCol{name: r.name, typ: r.typ})
	}
	return out
}

func propReadRows(t *testing.T, db *sql.DB, table string, cols []propCol) [][]any {
	t.Helper()
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = propQuote(c.name)
	}
	rows, err := db.Query(`SELECT ` + strings.Join(names, ", ") + ` FROM ` + propQuote(table) + ` ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out [][]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		out = append(out, vals)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func propQuote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func propText(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", false
	case string:
		return x, true
	case []byte:
		return string(x), true
	default:
		return fmt.Sprint(x), false
	}
}

func propRender(v any) string {
	if v == nil {
		return "<nil>"
	}
	if s, ok := propText(v); ok {
		return s
	}
	return fmt.Sprint(v)
}

type propData struct {
	tables []propTable
	rows   map[string][][]any
}

func propDump(t *testing.T, home string) propData {
	t.Helper()
	var d propData
	propReadDB(t, home, func(db *sql.DB) {
		d = propDumpDB(t, db)
	})
	return d
}

func propDumpDB(t *testing.T, db *sql.DB) propData {
	t.Helper()
	var d propData
	propSchemaOnce.Do(func() { propSchemaTables = propSchema(t, db) })
	d.tables = propSchemaTables
	d.rows = make(map[string][][]any, len(d.tables))
	for _, table := range d.tables {
		d.rows[table.name] = propReadRows(t, db, table.name, table.cols)
	}
	return d
}

func propInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	}
	return 0
}

func propColIndex(table propTable, name string) int {
	for i, c := range table.cols {
		if c.name == name {
			return i
		}
	}
	return -1
}

func propMaxSeq(d propData) int64 {
	var max int64
	for _, table := range d.tables {
		if table.name != "event" {
			continue
		}
		si := propColIndex(table, "seq")
		if si < 0 {
			return 0
		}
		for _, row := range d.rows[table.name] {
			if seq := propInt(row[si]); seq > max {
				max = seq
			}
		}
	}
	return max
}

func propFleetRow(t *testing.T, d propData) (string, string) {
	t.Helper()
	for _, table := range d.tables {
		if table.name != "fleet" {
			continue
		}
		ni, hi := propColIndex(table, "name"), propColIndex(table, "home")
		if ni < 0 || hi < 0 {
			t.Fatal("fleet table missing name or home")
		}
		rows := d.rows[table.name]
		if len(rows) != 1 {
			t.Fatalf("fleet rows = %d, want 1", len(rows))
		}
		name, _ := propText(rows[0][ni])
		home, _ := propText(rows[0][hi])
		return name, home
	}
	t.Fatal("fleet table missing")
	return "", ""
}

func propRenames(t *testing.T, d propData, after int64) int {
	t.Helper()
	for _, table := range d.tables {
		if table.name != "event" {
			continue
		}
		ki, si := propColIndex(table, "kind"), propColIndex(table, "seq")
		if ki < 0 || si < 0 {
			t.Fatal("event table missing kind or seq")
		}
		n := 0
		for _, row := range d.rows[table.name] {
			kind, _ := propText(row[ki])
			if kind == "fleet.renamed" && propInt(row[si]) > after {
				n++
			}
		}
		return n
	}
	t.Fatal("event table missing")
	return 0
}

func propTaskGoal(t *testing.T, d propData) string {
	t.Helper()
	for _, table := range d.tables {
		if table.name != "task" {
			continue
		}
		ii, gi := propColIndex(table, "id"), propColIndex(table, "goal")
		if ii < 0 || gi < 0 {
			t.Fatal("task table missing id or goal")
		}
		for _, row := range d.rows[table.name] {
			if propInt(row[ii]) == 1 {
				goal, _ := propText(row[gi])
				return goal
			}
		}
		t.Fatal("task 1 missing")
	}
	t.Fatal("task table missing")
	return ""
}

func propCheckNoBoundary(t *testing.T, d propData, old string) {
	t.Helper()
	fold := runtime.GOOS == "windows"
	forms := propOldForms(old)
	for _, table := range d.tables {
		rows := d.rows[table.name]
		kindIdx := -1
		if table.name == "event" {
			for i, c := range table.cols {
				if c.name == "kind" {
					kindIdx = i
				}
			}
		}
		for ri, row := range rows {
			if kindIdx >= 0 {
				if kind, ok := propText(row[kindIdx]); ok && (kind == "fleet.moved" || kind == "fleet.moving" || kind == "fleet.adopted") {
					continue
				}
			}
			for ci, col := range table.cols {
				if !strings.EqualFold(col.typ, "TEXT") {
					continue
				}
				s, ok := propText(row[ci])
				if !ok {
					continue
				}
				for _, form := range forms {
					if propNamesBoundary(s, form, fold) {
						t.Fatalf("%s.%s row %d still names %s: %q", table.name, col.name, ri, form, s)
					}
				}
			}
		}
	}
}

func propOldForms(old string) []string {
	base := filepath.Base(old)
	slash := filepath.ToSlash(old)
	var out []string
	add := func(s string) {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	add(old)
	add(slash)
	add("~/" + base)
	add(`~\/` + base)
	add(`~\u002f` + base)
	add(`~\u002F` + base)
	if runtime.GOOS == "windows" {
		add(`~\` + base)
		add(`~\\` + base)
	}
	for _, p := range []string{old, slash} {
		if strings.Contains(p, "/") {
			add(strings.ReplaceAll(p, "/", `\/`))
			add(strings.ReplaceAll(p, "/", `\u002f`))
			add(strings.ReplaceAll(p, "/", `\u002F`))
		}
		if strings.Contains(p, `\`) {
			add(strings.ReplaceAll(p, `\`, `\\`))
		}
	}
	return out
}

func propCellsWith(t *testing.T, d propData, needle string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, table := range d.tables {
		rows := d.rows[table.name]
		for ri, row := range rows {
			for ci, col := range table.cols {
				if !strings.EqualFold(col.typ, "TEXT") {
					continue
				}
				s, ok := propText(row[ci])
				if ok && strings.Contains(s, needle) {
					out[fmt.Sprintf("%s.%s#%d", table.name, col.name, ri)] = s
				}
			}
		}
	}
	return out
}

func propSnapshot(t *testing.T, d propData, oldHome string) []propSnap {
	t.Helper()
	var out []propSnap
	for _, table := range d.tables {
		if table.name == "event" {
			continue
		}
		var keep []int
		for ci, col := range table.cols {
			if col.name == "at" || strings.HasSuffix(col.name, "_at") {
				continue
			}
			keep = append(keep, ci)
		}
		rows := d.rows[table.name]
		var lines []string
		for _, row := range rows {
			var b strings.Builder
			for _, ci := range keep {
				col := table.cols[ci]
				v := propRender(row[ci])
				if runtime.GOOS == "windows" && strings.EqualFold(col.typ, "TEXT") {
					v = propNormalizeHomeCase(v, oldHome)
				}
				fmt.Fprintf(&b, "%s=%q\x1f", col.name, v)
			}
			lines = append(lines, b.String())
		}
		out = append(out, propSnap{table: table.name, rows: lines})
	}
	return out
}

func propCompareSnapshots(t *testing.T, before, after []propSnap) {
	t.Helper()
	if len(before) != len(after) {
		t.Fatalf("table count = %d, want %d", len(after), len(before))
	}
	for i := range before {
		b, a := before[i], after[i]
		if b.table != a.table || len(b.rows) != len(a.rows) {
			t.Fatalf("round trip changed table %s: %d rows, want %d", b.table, len(a.rows), len(b.rows))
		}
		if slices.Equal(b.rows, a.rows) {
			continue
		}
		for ri := range b.rows {
			if b.rows[ri] != a.rows[ri] {
				t.Fatalf("round trip changed %s row %d:\nbefore: %s\nafter:  %s", b.table, ri, b.rows[ri], a.rows[ri])
			}
		}
	}
}

func propCheckWorktrees(t *testing.T, gits []propGitfile, oldHome, newHome string) {
	t.Helper()
	fold := runtime.GOOS == "windows"
	for _, g := range gits {
		body, err := os.ReadFile(filepath.Join(g.wt, ".git"))
		if err != nil {
			t.Fatal(err)
		}
		if g.sibling {
			if string(body) != g.before {
				t.Fatalf("sibling gitfile changed: %q, want %q", body, g.before)
			}
			target := propGitdir(t, g.wt)
			if !propTargetExists(g.wt, target) {
				t.Fatalf("sibling gitdir target missing: %q", target)
			}
			continue
		}
		target := propGitdir(t, g.wt)
		if propNamesBoundary(target, oldHome, fold) {
			t.Fatalf("gitfile %s still names %s: %q", g.wt, oldHome, target)
		}
		want := filepath.Join(newHome, g.rel)
		if g.slash {
			want = filepath.ToSlash(want)
		}
		if !propNameEqual(target, want, fold) {
			t.Fatalf("gitfile %s = %q, want %q", g.wt, target, want)
		}
		if !propTargetExists(g.wt, target) {
			t.Fatalf("gitfile %s target missing: %q", g.wt, target)
		}
	}
}

func propGitdir(t *testing.T, wt string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(wt, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSuffix(strings.SplitN(string(b), "\n", 2)[0], "\r")
	const prefix = "gitdir: "
	if !strings.HasPrefix(line, prefix) {
		t.Fatalf("%s/.git = %q", wt, b)
	}
	return strings.TrimPrefix(line, prefix)
}

func propTargetExists(wt, target string) bool {
	if !filepath.IsAbs(target) {
		target = filepath.Join(wt, target)
	}
	_, err := os.Stat(target)
	return err == nil
}

func propCheckNoGit(t *testing.T, dirs []string) {
	t.Helper()
	for _, dir := range dirs {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Fatalf("worktree %s is not a folder: %v", dir, err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("worktree %s .git = %v, want absent", dir, err)
		}
	}
}

func propCheckSibling(t *testing.T, sibling, markerPath, marker string) {
	t.Helper()
	info, err := os.Stat(sibling)
	if err != nil || !info.IsDir() {
		t.Fatalf("sibling folder %s: %v", sibling, err)
	}
	b, err := os.ReadFile(markerPath)
	if err != nil || string(b) != marker {
		t.Fatalf("sibling marker = %q, %v; want %q", b, err, marker)
	}
}

func propCheckPlace(t *testing.T, h *harness, id, want, old string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(h.vars["SECONDHAND_HOME"])
	if err != nil {
		t.Fatal(err)
	}
	got, err := fleet.Home(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if !propSameDir(got, want) {
		t.Fatalf("bookmark = %q, want %q", got, want)
	}
	fold := runtime.GOOS == "windows"
	stillOld := !propSameDir(old, want)
	entries, err := os.ReadDir(fleet.IndexDir(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(fleet.IndexDir(root), e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		val := strings.TrimSpace(string(b))
		if stillOld && propNamesBoundary(val, old, fold) {
			t.Fatalf("bookmark %s names %s: %q", e.Name(), old, val)
		}
	}
	rec, err := fleet.ReadHomes(want)
	if err != nil {
		t.Fatal(err)
	}
	if !propSameDir(rec.Current, want) {
		t.Fatalf("fleet.home current = %q, want %q", rec.Current, want)
	}
	hasOld, hasWant := false, false
	for _, home := range rec.Homes {
		if propSameDir(home, old) {
			hasOld = true
		}
		if propSameDir(home, want) {
			hasWant = true
		}
		if stillOld && propNamesBoundary(home, old, fold) && !propSameDir(home, old) {
			t.Fatalf("fleet.home entry %q names %s", home, old)
		}
	}
	if !hasOld || !hasWant {
		t.Fatalf("fleet.home homes = %q, want both %q and %q", rec.Homes, old, want)
	}
	list, err := fleet.List(root)
	if err != nil {
		t.Fatal(err)
	}
	plan := map[string]string{}
	for _, e := range list {
		if e.State == "ok" {
			plan[fleet.WatchUnit(e.ID)+".service"] = e.Home
		}
	}
	unit := fleet.WatchUnit(id) + ".service"
	if !propSameDir(plan[unit], want) {
		t.Fatalf("watcher-unit plan %s = %q, want %q", unit, plan[unit], want)
	}
	for u, home := range plan {
		if stillOld && propNamesBoundary(home, old, fold) {
			t.Fatalf("watcher-unit plan %s names %s: %q", u, old, home)
		}
	}
	propCheckWatchUnits(t, root, id, want)
}

func propCheckWatchUnits(t *testing.T, root, id, want string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		return
	}
	base := t.TempDir()
	bin, run := filepath.Join(base, "bin"), filepath.Join(base, "run")
	if err := os.MkdirAll(filepath.Join(run, "systemd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(run, "systemd", "private"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := fakebin.WriteExecutable(filepath.Join(bin, "systemd-run"), []byte("#!/bin/sh\nexit 0\n")); err != nil {
		t.Fatal(err)
	}
	unit := "secondhand-watch-probe.service"
	show := filepath.Join(base, "show")
	body := fmt.Sprintf("Id=%s\nLoadState=loaded\nTransient=no\nFragmentPath=%s\nExecStart={ path=/bin/sh ; argv[]=/bin/sh watch ; ignore_errors=no }\nEnvironment=HAND_HOME=\"%s\"\nDescription=watch probe\n\n",
		unit, filepath.Join(base, unit), want)
	if err := os.WriteFile(show, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncase \"$*\" in\n*list-unit-files*) printf '%s\\n' \"$PROP_FILES\";;\n*list-units*) printf '%s\\n' \"$PROP_UNITS\";;\n*show*) /bin/cat \"$PROP_SHOW\";;\nesac\n"
	if err := fakebin.WriteExecutable(filepath.Join(bin, "systemctl"), []byte(script)); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"XDG_RUNTIME_DIR=" + run,
		"PROP_FILES=" + unit + " enabled",
		"PROP_UNITS=" + fleet.WatchUnit(id) + ".service loaded active running",
		"PROP_SHOW=" + show,
	}
	problems, err := update.StaleWatchUnits(context.Background(), env, "/bin/sh", root)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		if p.Name == unit {
			if p.Reason != "replaced" {
				t.Fatalf("watch unit %s reason = %q, want replaced", p.Name, p.Reason)
			}
			return
		}
	}
	t.Fatalf("production watcher mapping did not mark %s replaced: %+v", unit, problems)
}

func propSameDir(a, b string) bool {
	a, b = filepath.ToSlash(a), filepath.ToSlash(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func propNameEqual(a, b string, fold bool) bool {
	if fold {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func propNamesBoundary(s, path string, fold bool) bool {
	if s == "" || path == "" {
		return false
	}
	hay, needle := s, path
	if fold {
		hay, needle = propFoldASCII(s), propFoldASCII(path)
	}
	for i := 0; ; {
		j := strings.Index(hay[i:], needle)
		if j < 0 {
			return false
		}
		j += i
		end := j + len(needle)
		if (j == 0 || !propLead(s[j-1])) && propPathEnd(s, end) {
			return true
		}
		i = end
	}
}

func propNormalizeHomeCase(s, old string) string {
	if s == "" || old == "" {
		return s
	}
	hay, needle := propFoldASCII(s), propFoldASCII(old)
	var b strings.Builder
	last := 0
	for i := 0; ; {
		j := strings.Index(hay[i:], needle)
		if j < 0 {
			break
		}
		j += i
		end := j + len(needle)
		if (j == 0 || !propLead(s[j-1])) && propPathEnd(s, end) {
			b.WriteString(s[last:j])
			b.WriteString(old)
			last = end
		}
		i = end
	}
	b.WriteString(s[last:])
	return b.String()
}

func propFoldASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func propFoldCase(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	return string(b)
}

func propMoveName(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '_' || c == '-' || c == '.' || c == '+':
		return true
	}
	return c >= 0x80
}

func propPathEnd(s string, end int) bool {
	if end == len(s) {
		return true
	}
	if c := s[end]; c != '.' {
		return !propMoveName(c) && c != ' '
	}
	if end+1 == len(s) {
		return true
	}
	switch s[end+1] {
	case ' ', '\t', '\n', '\r':
		return true
	}
	c := s[end+1]
	return !propMoveName(c) && c != ' ' && c != '/' && c != '\\'
}

func propLead(c byte) bool {
	return propMoveName(c) || c == '/' || c == '\\' || c == '~'
}
