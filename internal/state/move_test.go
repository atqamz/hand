package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func moveFixture(t *testing.T, s *Store, old, tilde string) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	at := "2026-09-26T00:00:00Z"
	exec(`INSERT INTO project(name, repo, created_at, settings) VALUES ('app', ?, ?, ?)`, old+"/repo", at, `{"repo":"`+old+`"}`)
	exec(`INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (1, 'app', ?, ?, 'active', ?, ?)`,
		"Move "+old, "See "+old+"/a. Keep "+old+"x, pre"+old+", and "+tilde+"/ok", at, at)
	exec(`INSERT INTO plan(task_id, revision, body, created_at) VALUES (1, 1, ?, ?)`, "plan at "+old+"/p, done", at)
	exec(`INSERT INTO decision(id, task_id, question, status, answer, answered_by, created_at, closed_at) VALUES (1, 1, ?, 'answered', ?, ?, ?, ?)`,
		"q "+old+"?", "a "+tilde+"/x and "+old, tilde, at, at)
	exec(`INSERT INTO event(at, kind, task_id, detail) VALUES (?, 'test', 1, ?)`, at, "e "+old+"/reports/t1/x.md. "+tilde)
	argv, _ := json.Marshal([]string{"x", old + "/y"})
	exec(`INSERT INTO attempt(id, task_id, harness, model, effort, argv, worktree, branch, status, reason, created_at, screen, kept) VALUES (1, 1, 'claude', 'sonnet', 'low', ?, ?, ?, 'stopped', ?, ?, ?, ?)`,
		string(argv)+" "+tilde,
		"~/.secondhand/worktrees/f000000000000/t1-a1",
		"hand/f000000000000/t1-a1",
		old,
		at,
		tilde+"/screen",
		old+" kept")
	exec(`INSERT INTO report(id, attempt_id, task_id, status, body, created_at) VALUES (1, 1, 1, 'done', ?, ?)`,
		"Delivered: "+old+"/reports/t1/x.md. and "+old+"/y,", at)
	exec(`INSERT INTO supervisor(id, harness, model, effort, argv, status, created_at) VALUES (1, 'claude', 'sonnet', 'low', ?, 'stopped', ?)`, `["`+old+`"]`, at)
	exec(`INSERT INTO supervisor_input(id, body, created_at, delivered_at) VALUES (1, ?, ?, ?)`, tilde+" input", at, at)
	exec(`INSERT INTO supervisor_reply(id, supervisor_id, session, at, n, body) VALUES (1, 1, 'sess', ?, 0, ?)`, at, "see "+old+"/memory")
	exec(`INSERT INTO timer(id, due_at, task_id, note, status, created_at) VALUES (1, ?, 1, ?, 'fired', ?)`, at, old+" note", at)
	hash := tilde + "/" + strings.Repeat("a", 64-len(tilde)-1)
	exec(`INSERT INTO device(id, name, login, secret_hash, paired_at) VALUES (1, ?, ?, ?, ?)`, tilde, old, hash, at)
	exec(`INSERT INTO project_grant(id, project, harness, pattern, created_at) VALUES (1, 'app', 'claude', ?, ?)`, old+"/bin", at)
}

func setUserHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", dir)
	}
}

func openAt(t *testing.T, home string) *Store {
	t.Helper()
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(home, "hand.db"), clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestMoveHomeRewritesEveryTextColumnAndKeepsBoundaries(t *testing.T) {
	parent := t.TempDir()
	setUserHome(t, parent)
	old := filepath.Join(parent, "fleet-hand")
	s := openAt(t, old)
	to := filepath.Join(parent, "fleet-name")
	tilde := "~/" + filepath.Base(old)
	moveFixture(t, s, old, tilde)
	ctx := context.Background()
	f, err := s.Fleet(ctx)
	if err != nil || f.Home != old {
		t.Fatalf("recorded home = %q, %v; want %q", f.Home, err, old)
	}
	rep, err := s.MoveHome(ctx, old, to)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Absolute != 17 || rep.Tilde != 8 || len(rep.Cells) != 20 || len(rep.Hits) != 0 {
		t.Fatalf("counts = %d absolute, %d tilde, %d cells, %d hits; want 17, 8, 20, 0: %+v", rep.Absolute, rep.Tilde, len(rep.Cells), len(rep.Hits), rep.Cells)
	}
	if rep.AfterAbsolute != 0 || rep.ForeignKeys != 0 || rep.Integrity != "ok" || rep.MarkerSeq == 0 || rep.EventSeq != 0 {
		t.Fatalf("checks = %+v", rep)
	}
	newTilde := "~/" + filepath.Base(to)
	read := func(q string) string {
		t.Helper()
		var v string
		if err := s.db.QueryRowContext(ctx, q).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	wantArgv, _ := json.Marshal([]string{"x", to + "/y"})
	cases := []struct{ q, want string }{
		{`SELECT repo FROM project WHERE name = 'app'`, to + "/repo"},
		{`SELECT settings FROM project WHERE name = 'app'`, `{"repo":"` + to + `"}`},
		{`SELECT title FROM task WHERE id = 1`, "Move " + to},
		{`SELECT goal FROM task WHERE id = 1`, "See " + to + "/a. Keep " + old + "x, pre" + old + ", and " + newTilde + "/ok"},
		{`SELECT body FROM plan WHERE task_id = 1`, "plan at " + to + "/p, done"},
		{`SELECT question FROM decision WHERE id = 1`, "q " + to + "?"},
		{`SELECT answer FROM decision WHERE id = 1`, "a " + newTilde + "/x and " + to},
		{`SELECT answered_by FROM decision WHERE id = 1`, newTilde},
		{`SELECT detail FROM event WHERE kind = 'test'`, "e " + to + "/reports/t1/x.md. " + newTilde},
		{`SELECT argv FROM attempt WHERE id = 1`, string(wantArgv) + " " + newTilde},
		{`SELECT reason FROM attempt WHERE id = 1`, to},
		{`SELECT screen FROM attempt WHERE id = 1`, newTilde + "/screen"},
		{`SELECT kept FROM attempt WHERE id = 1`, old + " kept"},
		{`SELECT body FROM report WHERE id = 1`, "Delivered: " + to + "/reports/t1/x.md. and " + to + "/y,"},
		{`SELECT argv FROM supervisor WHERE id = 1`, `["` + to + `"]`},
		{`SELECT body FROM supervisor_input WHERE id = 1`, tilde + " input"},
		{`SELECT body FROM supervisor_reply WHERE id = 1`, "see " + to + "/memory"},
		{`SELECT note FROM timer WHERE id = 1`, old + " note"},
		{`SELECT name FROM device WHERE id = 1`, newTilde},
		{`SELECT login FROM device WHERE id = 1`, to},
		{`SELECT pattern FROM project_grant WHERE id = 1`, to + "/bin"},
		{`SELECT name FROM fleet`, "fleet"},
		{`SELECT home FROM fleet`, to},
	}
	for _, c := range cases {
		if got := read(c.q); got != c.want {
			t.Fatalf("%s = %q, want %q", c.q, got, c.want)
		}
	}
	if got := read(`SELECT branch FROM attempt WHERE id = 1`); got != "hand/f000000000000/t1-a1" {
		t.Fatalf("branch = %q", got)
	}
	if got := read(`SELECT worktree FROM attempt WHERE id = 1`); got != "~/.secondhand/worktrees/f000000000000/t1-a1" {
		t.Fatalf("worktree = %q", got)
	}
	var hash string
	if err := s.db.QueryRowContext(ctx, `SELECT secret_hash FROM device WHERE id = 1`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if len(hash) != 64 || !strings.HasPrefix(hash, newTilde) {
		t.Fatalf("secret_hash = %q", hash)
	}
	if got := read(`SELECT detail FROM event WHERE kind = 'fleet.moving'`); got != moveDetail(old, to) {
		t.Fatalf("marker = %q", got)
	}
	from, markerTo, pending, err := s.PendingMove(ctx)
	if err != nil || !pending || from != old || markerTo != to {
		t.Fatalf("pending = %q, %q, %v, %v", from, markerTo, pending, err)
	}
	seq, err := s.ConfirmMove(ctx, old, to)
	if err != nil {
		t.Fatal(err)
	}
	if seq == 0 {
		t.Fatal("no fleet.moved event")
	}
	if again, err := s.ConfirmMove(ctx, old, to); err != nil || again != seq {
		t.Fatalf("second confirm = %d, %v; want %d", again, err, seq)
	}
	if _, _, pending, err := s.PendingMove(ctx); err != nil || pending {
		t.Fatalf("still pending: %v, %v", pending, err)
	}
	if got := read(`SELECT detail FROM event WHERE kind = 'fleet.moved'`); got != moveDetail(old, to) {
		t.Fatalf("move event = %q", got)
	}
}

func TestMoveHomeRollsBackACellAddedAfterTheScan(t *testing.T) {
	s, _ := openTest(t)
	old := s.home
	to := filepath.Join(t.TempDir(), "new")
	moveFixture(t, s, old, "~/.secondhand")
	ctx := context.Background()
	_, err := s.moveHome(ctx, old, to, false, func(tx moveWriter) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO event(at, kind, detail) VALUES ('2026-09-26T00:00:00Z', 'late', ?)`, old+"/late")
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "verification found") || !strings.Contains(err.Error(), "event.detail") {
		t.Fatalf("err = %v", err)
	}
	var body string
	if err := s.db.QueryRowContext(ctx, `SELECT body FROM report WHERE id = 1`).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, old) {
		t.Fatalf("the move committed anyway: report body = %q", body)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM event WHERE kind IN ('fleet.moved', 'fleet.moving')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("move event count = %d", n)
	}
}

func TestMoveHomeKeepsTheOldProjectNameRefForLaterColumns(t *testing.T) {
	parent := t.TempDir()
	setUserHome(t, parent)
	old := filepath.Join(parent, "old")
	s := openAt(t, old)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	settings, err := json.Marshal(map[string]string{"repo": old})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO project(name, repo, created_at, settings) VALUES (?, ?, ?, ?)`,
		old+"/proj", old+"/repo", "2026-09-26T00:00:00Z", string(settings)); err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(parent, "new")
	plan, err := s.PlanHome(ctx, old, to)
	if err != nil {
		t.Fatal(err)
	}
	planRefs := map[string]string{}
	for _, c := range plan.Cells {
		if c.Table == "project" {
			planRefs[c.Column] = c.Ref
		}
	}
	for _, column := range []string{"name", "repo", "settings"} {
		if planRefs[column] != old+"/proj" {
			t.Fatalf("dry-run project.%s ref = %q, want %q (cells %+v)", column, planRefs[column], old+"/proj", plan.Cells)
		}
	}
	rep, err := s.MoveHome(ctx, old, to)
	if err != nil {
		t.Fatal(err)
	}
	refs := map[string]string{}
	for _, c := range rep.Cells {
		if c.Table == "project" {
			refs[c.Column] = c.Ref
		}
	}
	for column, want := range map[string]string{
		"name":     old + "/proj",
		"repo":     to + "/proj",
		"settings": to + "/proj",
	} {
		if refs[column] != want {
			t.Fatalf("project.%s ref = %q, want %q (cells %+v)", column, refs[column], want, rep.Cells)
		}
	}
	var name, repo, gotSettings string
	if err := s.db.QueryRowContext(ctx, `SELECT name, repo, settings FROM project`).Scan(&name, &repo, &gotSettings); err != nil {
		t.Fatal(err)
	}
	if name != to+"/proj" || repo != to+"/repo" || gotSettings == "" {
		t.Fatalf("project row = %q %q %q", name, repo, gotSettings)
	}
}

func TestMoveHomeReportsTheFirstConstraintFailureInColumnOrder(t *testing.T) {
	parent := t.TempDir()
	setUserHome(t, parent)
	old := filepath.Join(parent, "fleet")
	s := openAt(t, old)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	to := old + "x"
	limit := utf8.RuneCountInString(old)
	if _, err := s.db.ExecContext(ctx, fmt.Sprintf(`CREATE TABLE c(id INTEGER PRIMARY KEY, a TEXT CHECK(length(a) <= %d), b TEXT CHECK(length(b) <= %d))`, limit, limit)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO c(id, a, b) VALUES (1, 'ok', ?), (2, ?, 'ok')`, old, old); err != nil {
		t.Fatal(err)
	}
	_, err := s.MoveHome(ctx, old, to)
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "rewriting c.a of rowid 2") || !strings.Contains(err.Error(), "length(a)") {
		t.Fatalf("err = %v", err)
	}
	var a1, b1, a2, b2 string
	if err := s.db.QueryRowContext(ctx, `SELECT a, b, (SELECT a FROM c WHERE id = 2), (SELECT b FROM c WHERE id = 2) FROM c WHERE id = 1`).Scan(&a1, &b1, &a2, &b2); err != nil {
		t.Fatal(err)
	}
	if a1 != "ok" || b1 != old || a2 != old || b2 != "ok" {
		t.Fatalf("failed move changed c: (%q,%q) (%q,%q)", a1, b1, a2, b2)
	}
}

func TestReplacePathBoundaries(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "a")
	old := filepath.Join(home, "fleet")
	to := filepath.Join(home, "new")
	upperTilde := `~\u002F` + filepath.Base(to) + `\u002Fx`
	if runtime.GOOS == "windows" {
		upperTilde = `~\u002f` + filepath.Base(to) + `\u002Fx`
	}
	cases := []struct {
		in       string
		want     string
		absolute int
		tilde    int
	}{
		{old, to, 1, 0},
		{old + "/reports/x.md", to + "/reports/x.md", 1, 0},
		{old + ".", to + ".", 1, 0},
		{old + ". ", to + ". ", 1, 0},
		{old + ".bak", old + ".bak", 0, 0},
		{old + ".old/x", old + ".old/x", 0, 0},
		{old + "./x", old + "./x", 0, 0},
		{old + ".1", old + ".1", 0, 0},
		{old + ".12:00", old + ".12:00", 0, 0},
		{old + " ", old + " ", 0, 0},
		{old + "+", old + "+", 0, 0},
		{old + "é", old + "é", 0, 0},
		{old + ",", to + ",", 1, 0},
		{old + "-old", old + "-old", 0, 0},
		{old + "x", old + "x", 0, 0},
		{old + "old", old + "old", 0, 0},
		{"pre" + old, "pre" + old, 0, 0},
		{"~/" + filepath.Base(old), "~/" + filepath.Base(to), 0, 1},
		{"~/" + filepath.Base(old) + "/x", "~/" + filepath.Base(to) + "/x", 0, 1},
		{"~/" + filepath.Base(old) + ".", "~/" + filepath.Base(to) + ".", 0, 1},
		{"~/" + filepath.Base(old) + ".bak", "~/" + filepath.Base(old) + ".bak", 0, 0},
		{"~/" + filepath.Base(old) + "-old", "~/" + filepath.Base(old) + "-old", 0, 0},
		{"~/" + filepath.Base(old) + " ", "~/" + filepath.Base(old) + " ", 0, 0},
		{"~/" + filepath.Base(old) + "+", "~/" + filepath.Base(old) + "+", 0, 0},
		{"~/" + filepath.Base(old) + "é", "~/" + filepath.Base(old) + "é", 0, 0},
		{"pre~/" + filepath.Base(old), "pre~/" + filepath.Base(old), 0, 0},
		{`~\/` + filepath.Base(old) + `/x`, `~\/` + filepath.Base(to) + `/x`, 0, 1},
		{`~\u002f` + filepath.Base(old) + `\u002fx`, `~\u002f` + filepath.Base(to) + `\u002fx`, 0, 1},
		{`~\u002F` + filepath.Base(old) + `\u002Fx`, upperTilde, 0, 1},
		{`\/home\/a\/fleet\/x`, `\/home\/a\/new\/x`, 1, 0},
		{`\u002fhome\u002fa\u002ffleet\u002fx`, `\u002fhome\u002fa\u002fnew\u002fx`, 1, 0},
		{`file:///home/a/fleet/x`, `file:///home/a/new/x`, 1, 0},
	}
	for _, c := range cases {
		got, absolute, tilde := rewriteHome(c.in, old, to, home)
		if got != c.want || absolute != c.absolute || tilde != c.tilde {
			t.Fatalf("rewriteHome(%q) = %q, %d, %d; want %q, %d, %d", c.in, got, absolute, tilde, c.want, c.absolute, c.tilde)
		}
	}
}

func TestReplacePathSepFindsJSONEscapedBackslashes(t *testing.T) {
	from := `C:\Users\a\fleet-hand`
	to := `C:\Users\a\fleet-personal`
	escapedFrom := strings.ReplaceAll(from, `\`, `\\`)
	escapedTo := strings.ReplaceAll(to, `\`, `\\`)
	in := `["--dir","` + escapedFrom + `\\reports","` + escapedFrom + `x"]`
	want := `["--dir","` + escapedTo + `\\reports","` + escapedFrom + `x"]`
	got, n := replacePathSep(in, escapedFrom, escapedTo, false, "")
	if got != want || n != 1 {
		t.Fatalf("replacePathSep(%q, %q, %q, false, \"\") = %q, %d; want %q, 1", in, escapedFrom, escapedTo, got, n, want)
	}
}

func TestMoveHomeRewritesAJSONEscapedBackslashPath(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	from := "/home/a/fleet" + `\` + "hand"
	to := "/home/a/fleet" + `\` + "personal"
	escapedFrom := strings.ReplaceAll(from, `\`, `\\`)
	escapedTo := strings.ReplaceAll(to, `\`, `\\`)
	if _, err := s.db.ExecContext(ctx, `UPDATE fleet SET home = ?`, from); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO event(at, kind, detail) VALUES ('2026-09-26T00:00:00Z', 'test', ?)`, `["`+escapedFrom+`\\reports"]`); err != nil {
		t.Fatal(err)
	}
	rep, err := s.MoveHome(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Absolute != 2 || rep.Tilde != 0 {
		t.Fatalf("counts = %d, %d", rep.Absolute, rep.Tilde)
	}
	var detail string
	if err := s.db.QueryRowContext(ctx, `SELECT detail FROM event WHERE kind = 'test'`).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if detail != `["`+escapedTo+`\\reports"]` {
		t.Fatalf("detail = %q", detail)
	}
}

func TestMoveHomeRewritesTheSameBasenameShorthandToTheAbsoluteDestination(t *testing.T) {
	parent := t.TempDir()
	setUserHome(t, parent)
	old := filepath.Join(parent, "fleet-hand")
	s := openAt(t, old)
	to := filepath.Join(t.TempDir(), filepath.Base(old))
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO event(at, kind, detail) VALUES ('2026-09-26T00:00:00Z', 'test', ?)`, "~/"+filepath.Base(old)+"/x "+old); err != nil {
		t.Fatal(err)
	}
	rep, err := s.MoveHome(ctx, old, to)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Absolute != 2 || rep.Tilde != 1 {
		t.Fatalf("counts = %d, %d", rep.Absolute, rep.Tilde)
	}
	var detail string
	if err := s.db.QueryRowContext(ctx, `SELECT detail FROM event WHERE kind = 'test'`).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if detail != to+"/x "+to {
		t.Fatalf("detail = %q", detail)
	}
}

func TestMoveHomeRewritesTheShorthandWhenBothAreUnderHome(t *testing.T) {
	parent := t.TempDir()
	setUserHome(t, parent)
	old := filepath.Join(parent, "fleet")
	s := openAt(t, old)
	to := filepath.Join(parent, "renamed")
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO event(at, kind, detail) VALUES ('2026-09-26T00:00:00Z', 'test', ?)`, "~/fleet/x "+old); err != nil {
		t.Fatal(err)
	}
	rep, err := s.MoveHome(ctx, old, to)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Absolute != 2 || rep.Tilde != 1 {
		t.Fatalf("counts = %d, %d", rep.Absolute, rep.Tilde)
	}
	var detail string
	if err := s.db.QueryRowContext(ctx, `SELECT detail FROM event WHERE kind = 'test'`).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if detail != "~/renamed/x "+to {
		t.Fatalf("detail = %q", detail)
	}
}

func TestMoveNameEqualFoldsOnlyWithFold(t *testing.T) {
	for _, c := range []struct {
		a, b string
		fold bool
		want bool
	}{
		{"fleet-hand", "fleet-hand", false, true},
		{"Fleet-Hand", "fleet-hand", false, false},
		{"Fleet-Hand", "fleet-hand", true, true},
		{"fleet-hand.bak", "fleet-hand", false, false},
		{"fleet-hand.bak", "fleet-hand", true, false},
		{"fleet-hand", "fleet-hand.bak", true, false},
		{"", "fleet-hand", true, false},
	} {
		if got := moveNameEqual(c.a, c.b, c.fold); got != c.want {
			t.Errorf("moveNameEqual(%q, %q, %v) = %v, want %v", c.a, c.b, c.fold, got, c.want)
		}
	}
}

func TestMoveHomeRefusesTheShorthandWhenTheOldHomeIsNotUnderHome(t *testing.T) {
	setUserHome(t, t.TempDir())
	s, _ := openTest(t)
	ctx := context.Background()
	old := s.home
	name := filepath.Base(old)
	if _, err := s.CreateFleet(ctx, name); err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(t.TempDir(), "new")
	detail := "~/" + filepath.Base(old) + "/x " + old
	if _, err := s.db.ExecContext(ctx, `INSERT INTO event(at, kind, detail) VALUES ('2026-09-26T00:00:00Z', 'test', ?)`, detail); err != nil {
		t.Fatal(err)
	}
	_, err := s.MoveHome(ctx, old, to)
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "verification found 1 old home path(s)") || !strings.Contains(err.Error(), "event.detail") || !strings.Contains(err.Error(), "edit them to name "+to) {
		t.Fatalf("err = %v", err)
	}
	if rep, err := s.PlanHome(ctx, old, to); err != nil || len(rep.Hits) != 1 || rep.Tilde != 0 || rep.Absolute != 2 {
		t.Fatalf("plan = %+v, %v", rep, err)
	}
	var got, home string
	if err := s.db.QueryRowContext(ctx, `SELECT detail FROM event WHERE kind = 'test'`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != detail {
		t.Fatalf("the move committed: detail = %q", got)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT home FROM fleet`).Scan(&home); err != nil {
		t.Fatal(err)
	}
	if home != old {
		t.Fatalf("home = %q", home)
	}
	var gotName string
	if err := s.db.QueryRowContext(ctx, `SELECT name FROM fleet`).Scan(&gotName); err != nil {
		t.Fatal(err)
	}
	if gotName != name {
		t.Fatalf("name = %q, want %q", gotName, name)
	}
	var renamed int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM event WHERE kind = 'fleet.renamed'`).Scan(&renamed); err != nil || renamed != 0 {
		t.Fatalf("renamed events = %d, %v; want 0", renamed, err)
	}
}

func TestMoveHomeAcceptsADestinationWithNameBytes(t *testing.T) {
	for _, suffix := range []string{" 2026", "+2026", "é", "."} {
		t.Run(strconv.Quote(suffix), func(t *testing.T) {
			parent := t.TempDir()
			setUserHome(t, parent)
			old := filepath.Join(parent, "fleet-hand")
			s := openAt(t, old)
			to := filepath.Join(parent, filepath.Base(old)+suffix)
			ctx := context.Background()
			if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
				t.Fatal(err)
			}
			sibling := "see " + old + " backup and " + old + "+old and " + old + "é and " + old + ".bak"
			if _, err := s.db.ExecContext(ctx, `INSERT INTO event(at, kind, detail) VALUES ('2026-09-26T00:00:00Z', 'test', ?)`, sibling); err != nil {
				t.Fatal(err)
			}
			rep, err := s.MoveHome(ctx, old, to)
			if err != nil {
				t.Fatal(err)
			}
			if rep.AfterAbsolute != 0 || len(rep.Hits) != 0 {
				t.Fatalf("verification = %d, hits = %+v", rep.AfterAbsolute, rep.Hits)
			}
			var detail, recorded string
			if err := s.db.QueryRowContext(ctx, `SELECT detail FROM event WHERE kind = 'test'`).Scan(&detail); err != nil {
				t.Fatal(err)
			}
			if detail != sibling {
				t.Fatalf("a sibling with name bytes was rewritten: %q", detail)
			}
			if err := s.db.QueryRowContext(ctx, `SELECT home FROM fleet`).Scan(&recorded); err != nil {
				t.Fatal(err)
			}
			if recorded != to {
				t.Fatalf("home = %q, want %q", recorded, to)
			}
		})
	}
}

func TestMoveHomeSurvivesArrowsInAPath(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	old := s.home
	to := filepath.Join(t.TempDir(), "a -> b")
	if _, err := s.MoveHome(ctx, old, to); err != nil {
		t.Fatal(err)
	}
	from, gotTo, pending, err := s.PendingMove(ctx)
	if err != nil || !pending || from != old || gotTo != to {
		t.Fatalf("pending = %q, %q, %v, %v; want %q, %q", from, gotTo, pending, err, old, to)
	}
	if _, err := s.ConfirmMove(ctx, old, to); err != nil {
		t.Fatal(err)
	}
	if _, _, pending, err := s.PendingMove(ctx); err != nil || pending {
		t.Fatalf("still pending: %v, %v", pending, err)
	}
}

func TestMoveHomeRewritesFormsBeyondThePlainPath(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		run  func(t *testing.T, s *Store, old, to string) (string, string)
	}{
		{"file url", func(t *testing.T, s *Store, old, to string) (string, string) {
			return "file://" + old + "/x", "file://" + to + "/x"
		}},
		{"json slash", func(t *testing.T, s *Store, old, to string) (string, string) {
			return strings.ReplaceAll(filepath.ToSlash(old), "/", `\u002f`) + `\u002fx`,
				strings.ReplaceAll(filepath.ToSlash(to), "/", `\u002f`) + `\u002fx`
		}},
		{"json escaped slash", func(t *testing.T, s *Store, old, to string) (string, string) {
			return strings.ReplaceAll(filepath.ToSlash(old), "/", `\/`) + `\/x`,
				strings.ReplaceAll(filepath.ToSlash(to), "/", `\/`) + `\/x`
		}},
		{"case variant", func(t *testing.T, s *Store, old, to string) (string, string) {
			if runtime.GOOS != "windows" {
				t.Skip("case variants only name the home on Windows")
			}
			return strings.ToUpper(old) + "/x", to + "/x"
		}},
		{"symlinked home", func(t *testing.T, s *Store, old, to string) (string, string) {
			if runtime.GOOS == "windows" {
				t.Skip("symlink creation needs a privilege")
			}
			raw := t.TempDir()
			if err := os.Symlink(filepath.Dir(old), filepath.Join(raw, "link")); err != nil {
				t.Fatal(err)
			}
			setUserHome(t, filepath.Join(raw, "link"))
			return filepath.Join(raw, "link", filepath.Base(old), "x"), to + "/x"
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := openTest(t)
			if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
				t.Fatal(err)
			}
			old := s.home
			to := filepath.Join(t.TempDir(), "new")
			detail, want := c.run(t, s, old, to)
			if _, err := s.db.ExecContext(ctx, `INSERT INTO event(at, kind, detail) VALUES ('2026-09-26T00:00:00Z', 'test', ?)`, detail); err != nil {
				t.Fatal(err)
			}
			rep, err := s.MoveHome(ctx, old, to)
			if err != nil {
				t.Fatal(err)
			}
			if rep.Absolute != 2 || rep.Tilde != 0 || len(rep.Hits) != 0 {
				t.Fatalf("counts = %d absolute, %d tilde, %d hits; cells = %+v", rep.Absolute, rep.Tilde, len(rep.Hits), rep.Cells)
			}
			var got string
			if err := s.db.QueryRowContext(ctx, `SELECT detail FROM event WHERE kind = 'test'`).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("detail = %q, want %q", got, want)
			}
		})
	}
}

func TestMoveHomeKeepsFleetMovedRows(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	old := s.home
	mid := filepath.Join(t.TempDir(), "mid")
	final := filepath.Join(t.TempDir(), "final")
	if _, err := s.RewriteHome(ctx, old, mid); err != nil {
		t.Fatal(err)
	}
	rep, err := s.MoveHome(ctx, mid, final)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range rep.Cells {
		if c.Table == "event" && c.Column == "detail" {
			t.Fatalf("the move rewrote an event detail: %+v", c)
		}
	}
	var first string
	if err := s.db.QueryRowContext(ctx, `SELECT detail FROM event WHERE kind = 'fleet.moved' ORDER BY seq LIMIT 1`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if first != moveDetail(old, mid) {
		t.Fatalf("history = %q", first)
	}
	if _, err := s.ConfirmMove(ctx, mid, final); err != nil {
		t.Fatal(err)
	}
	var last string
	if err := s.db.QueryRowContext(ctx, `SELECT detail FROM event WHERE kind = 'fleet.moved' ORDER BY seq DESC LIMIT 1`).Scan(&last); err != nil {
		t.Fatal(err)
	}
	if last != moveDetail(mid, final) {
		t.Fatalf("last = %q", last)
	}
}

func TestMoveHomeRefusesAFromThatTheDatabaseDoesNotRecord(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	_, err := s.MoveHome(ctx, filepath.Join(t.TempDir(), "elsewhere"), filepath.Join(t.TempDir(), "new"))
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "records this fleet's home") {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenReadRefusesANewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hand.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = OpenRead(path)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "newer than this hand") {
		t.Fatalf("OpenRead = %v", err)
	}
}

func TestOpenReadRefusesANewerSchemaInTheWAL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hand.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE wal_only(x)`); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path + "-wal")
	if err != nil || info.Size() == 0 {
		t.Fatalf("the test did not leave a nonempty WAL: %v, %v", info, err)
	}
	if _, err := OpenRead(path); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "newer than this hand") {
		t.Fatalf("OpenRead with the version in the WAL = %v", err)
	}
}

func TestMoveHomeConfirmMoveNeedsAPendingMarker(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConfirmMove(ctx, s.home, filepath.Join(t.TempDir(), "new")); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "no move is pending") {
		t.Fatalf("err = %v", err)
	}
}

func TestMovedSinceNamesTheMoveAfterATime(t *testing.T) {
	parent := t.TempDir()
	setUserHome(t, parent)
	old := filepath.Join(parent, "fleet-hand")
	s := openAt(t, old)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	if _, _, moved, err := s.MovedSince(ctx, time.Time{}); err != nil || moved {
		t.Fatalf("moved before any move = %v, %v", moved, err)
	}
	to := filepath.Join(parent, "fleet-personal")
	if _, err := s.MoveHome(ctx, old, to); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConfirmMove(ctx, old, to); err != nil {
		t.Fatal(err)
	}
	from, dest, moved, err := s.MovedSince(ctx, clock().Add(-time.Second))
	if err != nil || !moved || from != old || dest != to {
		t.Fatalf("moved since = %q, %q, %v, %v; want %q, %q", from, dest, moved, err, old, to)
	}
	if _, _, moved, err := s.MovedSince(ctx, clock()); err != nil || moved {
		t.Fatalf("a supervisor that started at the move is not before it: moved = %v, %v", moved, err)
	}
}

func TestMoveHomeEventSeqIsNotTheMarker(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	old := s.home
	to := filepath.Join(t.TempDir(), "new")
	rep, err := s.MoveHome(ctx, old, to)
	if err != nil {
		t.Fatal(err)
	}
	var seq int64
	if err := s.db.QueryRowContext(ctx, `SELECT seq FROM event WHERE kind = 'fleet.moving'`).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	if rep.MarkerSeq != seq {
		t.Fatalf("marker = %d, want %d", rep.MarkerSeq, seq)
	}
	if got := strconv.FormatInt(rep.EventSeq, 10); got != "0" {
		t.Fatalf("event = %s", got)
	}
}

func moveManyTasks(t *testing.T, s *Store, goal func(int) string) int {
	t.Helper()
	ctx := context.Background()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO project(name, repo, created_at) VALUES ('app', ?, ?)`, s.home+"/repo", "2026-09-26T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	n := moveBatch + 17
	for i := 1; i <= n; i++ {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (?, 'app', ?, ?, 'inbox', ?, ?)`,
			i, "Task "+strconv.Itoa(i), goal(i), "2026-09-26T00:00:00Z", "2026-09-26T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	return n
}

func TestMoveHomePagesBeyondABatch(t *testing.T) {
	parent := t.TempDir()
	setUserHome(t, parent)
	old := filepath.Join(parent, "fleet")
	s := openAt(t, old)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	n := moveManyTasks(t, s, func(int) string { return "See " + old + "/a" })
	to := filepath.Join(parent, "moved")
	rep, err := s.MoveHome(ctx, old, to)
	if err != nil {
		t.Fatal(err)
	}
	if want := n + 2; rep.Absolute != want || len(rep.Cells) != want || len(rep.Hits) != 0 {
		t.Fatalf("counts = %d absolute, %d cells, %d hits; want %d, %d, 0", rep.Absolute, len(rep.Cells), len(rep.Hits), want, want)
	}
	count := func(arg string) int {
		t.Helper()
		var c int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM task WHERE instr(goal, ?) > 0`, arg).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	if left := count(old); left != 0 {
		t.Fatalf("%d row(s) still name the old home", left)
	}
	if moved := count(to + "/a"); moved != n {
		t.Fatalf("%d of %d row(s) name the new home", moved, n)
	}
}

func TestPlanHomeReportsEveryHitBeyondABatch(t *testing.T) {
	parent := t.TempDir()
	old := filepath.Join(parent, "fleet")
	s := openAt(t, old)
	setUserHome(t, t.TempDir())
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	n := moveManyTasks(t, s, func(int) string { return "~/" + filepath.Base(old) + "/a" })
	rep, err := s.PlanHome(ctx, old, filepath.Join(parent, "moved"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Hits) != n {
		t.Fatalf("hits = %d, want %d", len(rep.Hits), n)
	}
}

func adoptStore(t *testing.T, parent, oldHome string) *Store {
	t.Helper()
	setUserHome(t, parent)
	s := openAt(t, filepath.Join(parent, "fleet-new"))
	if _, err := s.CreateFleet(context.Background(), "fleet"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE fleet SET home = ?`, oldHome); err != nil {
		t.Fatal(err)
	}
	return s
}

func cell(t *testing.T, s *Store, q string) string {
	t.Helper()
	var v string
	if err := s.db.QueryRow(q).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestAdoptRewritesAWindowsHomeOnAnotherSystem(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows home is native here")
	}
	parent := t.TempDir()
	old := `C:\Users\me\fleet`
	s := adoptStore(t, parent, old)
	to := filepath.Join(parent, "fleet-new")
	cells := map[int]string{
		1: `C:\Users\me\fleet\reports\t1\x.md`,
		2: `C:/Users/me/fleet/reports/y.md`,
		3: `c:\Users\me\fleet\reports\z.md and c:/Users/me/fleet/q`,
		4: `{"path":"C:\\Users\\me\\fleet\\reports\\a.md","url":"file:///C:/Users/me/fleet/b"}`,
		5: `C:\Users\me\fleet-old\keep and C:\Users\me\fleetx and C:\Users\me\fleet`,
	}
	for id, body := range cells {
		if _, err := s.db.Exec(`INSERT INTO project(name, repo, created_at, settings) VALUES (?, ?, '2026-09-26T00:00:00Z', '{}')`, "p"+strconv.Itoa(id), body); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.PlanAdopt(context.Background(), []string{old}, to); err != nil {
		t.Fatal(err)
	}
	rep, err := s.Adopt(context.Background(), []string{old}, to)
	if err != nil || len(rep.Hits) != 0 {
		t.Fatalf("adopt: %+v, %v", rep, err)
	}
	want := map[string]string{
		"p1": to + `/reports/t1/x.md`,
		"p2": to + `/reports/y.md`,
		"p3": to + `/reports/z.md and ` + to + `/q`,
		"p4": `{"path":"` + to + `/reports/a.md","url":"file://` + to + `/b"}`,
		"p5": `C:\Users\me\fleet-old\keep and C:\Users\me\fleetx and ` + to,
	}
	for name, w := range want {
		if got := cell(t, s, `SELECT repo FROM project WHERE name = '`+name+`'`); got != w {
			t.Errorf("%s = %q, want %q", name, got, w)
		}
	}
	if got := cell(t, s, `SELECT home FROM fleet`); got != to {
		t.Errorf("fleet.home = %q, want %q", got, to)
	}
}

func TestAdoptFromASlashFormWindowsHomeAlsoRewritesTheBackslashSpelling(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows home is native here")
	}
	parent := t.TempDir()
	home := `C:\Users\me\fleet`
	s := adoptStore(t, parent, home)
	to := filepath.Join(parent, "fleet-new")
	cells := map[string]string{
		"p1": `C:\Users\me\fleet\reports\x.md`,
		"p2": `c:/Users/me/fleet/y`,
		"p3": `{"path":"C:\\Users\\me\\fleet\\a.md"}`,
		"p4": `c:\Users\me\fleetx`,
	}
	for name, body := range cells {
		if _, err := s.db.Exec(`INSERT INTO project(name, repo, created_at, settings) VALUES (?, ?, '2026-09-26T00:00:00Z', '{}')`, name, body); err != nil {
			t.Fatal(err)
		}
	}
	for _, from := range []string{`c:/Users/me/fleet`, `C:/Users/me/fleet`} {
		rep, err := s.PlanAdopt(context.Background(), []string{from}, to)
		if err != nil || len(rep.Hits) != 0 || rep.Absolute != 4 {
			t.Fatalf("plan from %s: absolute=%d hits=%d, %v", from, rep.Absolute, len(rep.Hits), err)
		}
	}
	rep, err := s.Adopt(context.Background(), []string{`c:/Users/me/fleet`}, to)
	if err != nil || len(rep.Hits) != 0 {
		t.Fatalf("adopt: %+v, %v", rep, err)
	}
	want := map[string]string{
		"p1": to + `/reports/x.md`,
		"p2": to + `/y`,
		"p3": `{"path":"` + to + `/a.md"}`,
		"p4": `c:\Users\me\fleetx`,
	}
	for name, w := range want {
		if got := cell(t, s, `SELECT repo FROM project WHERE name = '`+name+`'`); got != w {
			t.Errorf("%s = %q, want %q", name, got, w)
		}
	}
}

func TestAdoptRewritesAnEscapedSlashSpellingOfAWindowsHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows home is native here")
	}
	parent := t.TempDir()
	old := `C:\Users\me\fleet`
	s := adoptStore(t, parent, old)
	if _, err := s.db.Exec(`INSERT INTO project(name, repo, created_at, settings) VALUES ('p', 'x', '2026-09-26T00:00:00Z', ?)`, `C:\u002fUsers\u002fme\u002ffleet\u002fq`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PlanAdopt(context.Background(), []string{old}, filepath.Join(parent, "fleet-new")); err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(parent, "fleet-new")
	rep, err := s.Adopt(context.Background(), []string{old}, to)
	if err != nil || len(rep.Hits) != 0 {
		t.Fatalf("adopt: %+v, %v", rep, err)
	}
	want := strings.ReplaceAll(to, "/", `\u002f`) + `\u002fq`
	if got := cell(t, s, `SELECT settings FROM project`); got != want {
		t.Fatalf("settings = %q, want %q", got, want)
	}
}

func TestAdoptNamesTheColumnThatCannotHoldTheRewrite(t *testing.T) {
	parent := t.TempDir()
	s := adoptStore(t, parent, filepath.Join(parent, "a"))
	old := filepath.Join(parent, "a")
	to := filepath.Join(parent, "a-much-longer-folder-name-for-the-new-home-than-before")
	title := strings.Repeat("x", 200-len(old)-1) + " " + old
	if _, err := s.db.Exec(`INSERT INTO project(name, repo, created_at, settings) VALUES ('app', 'x', '2026-09-26T00:00:00Z', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (1, 'app', ?, 'g', 'active', '2026-09-26T00:00:00Z', '2026-09-26T00:00:00Z')`, title); err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func() error{
		"plan":  func() error { _, err := s.PlanAdopt(context.Background(), []string{old}, to); return err },
		"adopt": func() error { _, err := s.Adopt(context.Background(), []string{old}, to); return err },
	} {
		err := run()
		if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "task.title of t1") || !strings.Contains(err.Error(), "edit that cell by hand") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if got := cell(t, s, `SELECT title FROM task WHERE id = 1`); got != title {
		t.Fatalf("a failed adoption changed the title")
	}
}

func TestAdoptRewritesATildeOnlyWhenTheOldHomeIsUnderHome(t *testing.T) {
	parent := t.TempDir()
	setUserHome(t, parent)
	outside := filepath.Join(t.TempDir(), "fleet")
	s := adoptStore(t, parent, outside)
	if _, err := s.db.Exec(`INSERT INTO project(name, repo, created_at, settings) VALUES ('p', 'x', '2026-09-26T00:00:00Z', ?)`, "see ~/fleet/x and "+outside+"/a"); err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(parent, "fleet-new")
	rep, err := s.Adopt(context.Background(), []string{outside}, to)
	if err != nil || len(rep.Hits) != 0 {
		t.Fatalf("a tilde that names another folder refused the adoption: %+v, %v", rep, err)
	}
	if got := cell(t, s, `SELECT settings FROM project`); got != "see ~/fleet/x and "+to+"/a" {
		t.Fatalf("settings = %q", got)
	}
}

func TestMovedSinceNamesAnAdoption(t *testing.T) {
	parent := t.TempDir()
	old := filepath.Join(parent, "fleet-old")
	s := adoptStore(t, parent, old)
	ctx := context.Background()
	to := filepath.Join(parent, "fleet-new")
	if _, err := s.Adopt(ctx, []string{old}, to); err != nil {
		t.Fatal(err)
	}
	from, dest, moved, err := s.MovedSince(ctx, clock().Add(-time.Second))
	if err != nil || !moved || from != old || dest != to {
		t.Fatalf("moved since = %q, %q, %v, %v; want %q, %q", from, dest, moved, err, old, to)
	}
	if _, _, moved, err := s.MovedSince(ctx, clock()); err != nil || moved {
		t.Fatalf("a supervisor that started at the adoption is not before it: moved = %v, %v", moved, err)
	}
}

func TestMoveHitsWithNoPatternFindsNothing(t *testing.T) {
	s, _ := openTest(t)
	hits, err := moveHits(context.Background(), s.db, nil, "/x", "", false)
	if err != nil || len(hits) != 0 {
		t.Fatalf("hits = %v, %v", hits, err)
	}
}

func TestAdoptFromASlashFormWindowsHomeToAWindowsTargetKeepsTheBackslashSpelling(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows home is native here")
	}
	parent := t.TempDir()
	s := adoptStore(t, parent, `C:\Users\me\fleet`)
	for name, body := range map[string]string{
		"p1": `C:\Users\me\fleet\reports\x.md`,
		"p2": `c:/Users/me/fleet/y`,
	} {
		if _, err := s.db.Exec(`INSERT INTO project(name, repo, created_at, settings) VALUES (?, ?, '2026-09-26T00:00:00Z', '{}')`, name, body); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Adopt(context.Background(), []string{`C:/Users/me/fleet`}, `D:/new`); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"p1": `D:\new\reports\x.md`,
		"p2": `D:/new/y`,
	}
	for name, w := range want {
		if got := cell(t, s, `SELECT repo FROM project WHERE name = '`+name+`'`); got != w {
			t.Errorf("%s = %q, want %q", name, got, w)
		}
	}
}

func TestAReadOnlyStoreReadsSupervisorsAndAttemptsOfEverySupportedSchema(t *testing.T) {
	for v := MinSchemaVersion; v < SchemaVersion; v++ {
		path := filepath.Join(t.TempDir(), "hand.db")
		db, err := sql.Open("sqlite", "file:"+path)
		if err != nil {
			t.Fatal(err)
		}
		stmts := append([]string{schema}, migrations[:v-MinSchemaVersion]...)
		stmts = append(stmts,
			`INSERT INTO project(name, repo, created_at) VALUES ('hand', '/r', '2026-09-26T00:00:00Z')`,
			`INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (1, 'hand', 'Fix', '', 'active', '2026-09-26T00:00:00Z', '2026-09-26T00:00:00Z')`,
			`INSERT INTO attempt(id, task_id, harness, model, effort, argv, worktree, branch, status, created_at) VALUES (1, 1, 'claude', 'sonnet', 'low', '[]', '/w', 'b', 'running', '2026-09-26T00:00:00Z')`,
			`INSERT INTO supervisor(id, harness, model, effort, argv, session, status, created_at) VALUES (1, 'claude', 'sonnet', 'low', '[]', 'sess', 'running', '2026-09-26T00:00:00Z')`,
			fmt.Sprintf(`PRAGMA user_version = %d`, v))
		for _, q := range stmts {
			if _, err := db.Exec(q); err != nil {
				t.Fatalf("schema %d: %v", v, err)
			}
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		s, err := OpenRead(path)
		if err != nil {
			t.Fatalf("schema %d: %v", v, err)
		}
		ctx := context.Background()
		if sup, ok, err := s.LiveSupervisor(ctx); err != nil || !ok || sup.Session != "sess" || sup.ResumeHold != "" {
			t.Fatalf("schema %d: live supervisor = %+v, %v, %v", v, sup, ok, err)
		}
		if all, err := s.Supervisors(ctx); err != nil || len(all) != 1 {
			t.Fatalf("schema %d: supervisors = %+v, %v", v, all, err)
		}
		if live, err := s.LiveAttempts(ctx); err != nil || len(live) != 1 || live[0].RunnerID != 0 {
			t.Fatalf("schema %d: live attempts = %+v, %v", v, live, err)
		}
		if a, ok, err := s.LatestAttempt(ctx, 1); err != nil || !ok || a.ID != 1 {
			t.Fatalf("schema %d: latest attempt = %+v, %v, %v", v, a, ok, err)
		}
		_ = s.Close()
		if got, _ := headerVersion(path); got != v {
			t.Fatalf("schema %d: read-only open left user_version %d", v, got)
		}
	}
}
