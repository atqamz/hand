package cli_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/state"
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
	bases := []string{"Fleet-Hand", "alpha", "project-x", "beta"}
	for i := range bases {
		t.Run(fmt.Sprintf("%02d", i), func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewSource(int64(1604 + i)))
			propFleetMove(t, rng, i, bases[i], parent, template, false)
		})
	}
}

func TestFleetMoveRoundTripRestoresRows(t *testing.T) {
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

func propTemplate(t *testing.T) string {
	t.Helper()
	h := newHarness(t)
	path := filepath.Join(t.TempDir(), "hand.db")
	st, err := state.Open(path, h.clock)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

type propGitfile struct {
	wt, before string
	sibling    bool
}

type propSnap struct {
	table string
	rows  []string
}

func propFleetMove(t *testing.T, rng *rand.Rand, i int, base, parent, template string, roundTrip bool) {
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
	data, err := os.ReadFile(template)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "hand.db"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	id, origName := fmt.Sprintf("f%012x", 1604+i), name
	propReadDB(t, home, func(db *sql.DB) {
		moveExec(t, db, `INSERT INTO fleet(only, id, name, home) VALUES (1, ?, ?, ?)`, id, name, home)
		moveExec(t, db, `INSERT INTO event(at, kind, task_id, detail) VALUES (?, 'fleet.created', 0, ?)`, moveAt, id+" "+name)
	})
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
	propSeed(t, home, id, forms, untouched)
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
			if (i/4+j)%2 == 1 {
				noGit = append(noGit, wt)
				continue
			}
			target := filepath.Join(home, "projects", "app", ".git", "worktrees", name)
			if err := os.MkdirAll(target, 0o755); err != nil {
				t.Fatal(err)
			}
			ts := target
			if runtime.GOOS == "windows" && j == count-1 {
				ts = filepath.ToSlash(target)
			}
			body := "gitdir: " + ts + "\n"
			if rng.Intn(3) == 0 {
				body = "gitdir: " + ts + "\r\n"
			}
			if err := os.WriteFile(filepath.Join(wt, ".git"), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			gits = append(gits, propGitfile{wt: wt, before: body})
		}
	}
	before := propDump(t, home)
	var beforeSnap []propSnap
	if roundTrip {
		beforeSnap = propSnapshot(t, before, home)
	}
	beforeSibling := propCellsWith(t, before, sibling)
	beforeSeq := propMaxSeq(before)
	if len(beforeSibling) == 0 {
		t.Fatal("seed did not store the sibling path")
	}
	dest := filepath.Join(parent, fmt.Sprintf("moved-%d", i))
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
	if renames := propRenames(t, after, beforeSeq); renamed != (renames == 1) {
		t.Fatalf("renamed events = %d, want rename=%v", renames, renamed)
	}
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
	propCheckPlace(t, h, id, home, home)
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

func propSeed(t *testing.T, home, id string, forms, untouched []string) {
	t.Helper()
	db := openMoveDB(t, home)
	defer db.Close()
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
	joined := strings.Join(forms, " | ")
	all := joined + " | " + strings.Join(untouched, " | ")
	title := propBounded("Move "+forms[0], 200)
	note := propBounded(forms[0], 200)
	login := propBounded(forms[0], 254)
	body := propBounded(all, 16384)
	moveExec(t, db, `INSERT INTO project(name, repo, created_at, settings) VALUES ('app', ?, ?, ?)`, forms[0]+"/repo", moveAt, string(settings))
	moveExec(t, db, `INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (1, 'app', ?, ?, 'active', ?, ?)`, title, all, moveAt, moveAt)
	moveExec(t, db, `INSERT INTO plan(task_id, revision, body, created_at) VALUES (1, 1, ?, ?)`, all, moveAt)
	moveExec(t, db, `INSERT INTO decision(id, task_id, question, status, answer, answered_by, created_at, closed_at) VALUES (1, 1, ?, 'answered', ?, ?, ?, ?)`,
		"q "+all, all, forms[0]+"/answered", moveAt, moveAt)
	moveExec(t, db, `INSERT INTO event(at, kind, task_id, detail) VALUES (?, 'test', 1, ?)`, moveAt, all)
	moveExec(t, db, `INSERT INTO attempt(id, task_id, harness, model, effort, argv, worktree, branch, status, reason, created_at, screen, kept) VALUES (1, 1, 'claude', 'sonnet', 'low', ?, ?, ?, 'stopped', ?, ?, ?, ?)`,
		string(allJSON),
		"~/.secondhand/worktrees/"+id+"/t1-a1",
		forms[0]+"/branch",
		forms[0]+"/reason",
		moveAt,
		forms[0]+"/screen",
		forms[0]+"/kept")
	moveExec(t, db, `INSERT INTO report(id, attempt_id, task_id, status, body, created_at) VALUES (1, 1, 1, 'done', ?, ?)`, all, moveAt)
	moveExec(t, db, `INSERT INTO supervisor(id, harness, model, effort, argv, status, created_at) VALUES (1, 'claude', 'sonnet', 'low', ?, 'stopped', ?)`, string(allJSON), moveAt)
	moveExec(t, db, `INSERT INTO supervisor_input(id, body, created_at, delivered_at) VALUES (1, ?, ?, ?)`, body, moveAt, moveAt)
	moveExec(t, db, `INSERT INTO supervisor_reply(id, supervisor_id, session, at, n, body) VALUES (1, 1, ?, ?, 0, ?)`, forms[0]+"/session", moveAt, all)
	moveExec(t, db, `INSERT INTO timer(id, due_at, task_id, note, status, created_at) VALUES (1, ?, 1, ?, 'fired', ?)`, moveAt, note, moveAt)
	moveExec(t, db, `INSERT INTO device(id, name, login, secret_hash, paired_at) VALUES (1, 'phone', ?, ?, ?)`, login, strings.Repeat("a", 64), moveAt)
	moveExec(t, db, `INSERT INTO project_grant(id, project, harness, pattern, created_at) VALUES (1, 'app', 'claude', ?, ?)`, forms[0]+"/bin", moveAt)
	moveExec(t, db, `INSERT INTO alert(at, kind, ref, task_id, text, link) VALUES (?, 'test', ?, 1, ?, ?)`, moveAt, forms[0]+"/ref", all, forms[0]+"/link")
	moveExec(t, db, `INSERT INTO task_file(task_id, name, added_at) VALUES (1, ?, ?)`, forms[0]+"/file", moveAt)
}

func propBounded(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func propReadDB(t *testing.T, home string, fn func(*sql.DB)) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "hand.db")+"?_pragma=busy_timeout=10000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fn(db)
}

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
		d.tables = propSchema(t, db)
		d.rows = make(map[string][][]any, len(d.tables))
		for _, table := range d.tables {
			d.rows[table.name] = propReadRows(t, db, table.name, table.cols)
		}
	})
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
		want := newHome
		if strings.Contains(target, "/") {
			want = filepath.ToSlash(newHome)
		}
		got, wantPrefix := target, want
		if fold {
			got, wantPrefix = propFoldASCII(got), propFoldASCII(wantPrefix)
		}
		if !strings.HasPrefix(got, wantPrefix) {
			t.Fatalf("gitfile %s = %q, want prefix %q", g.wt, target, want)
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
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("worktree %s missing: %v", dir, err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			t.Fatalf("worktree %s gained a .git file", dir)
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
	for _, home := range rec.Homes {
		if stillOld && propNamesBoundary(home, old, fold) && !propSameDir(home, old) {
			t.Fatalf("fleet.home entry %q names %s", home, old)
		}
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
