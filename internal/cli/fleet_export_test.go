package cli_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/state"
)

type exportManifestRead struct {
	Format      int    `json:"format"`
	HandVersion string `json:"hand_version"`
	HandCommit  string `json:"hand_commit"`
	Fleet       struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"fleet"`
	WithFiles bool             `json:"with_files"`
	Counts    map[string]int64 `json:"counts"`
	Files     []struct {
		Path   string `json:"path"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
		Copied bool   `json:"copied"`
	} `json:"files"`
}

func readExportManifest(t *testing.T, out string) exportManifestRead {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(out, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m exportManifestRead
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("manifest: %v\n%s", err, b)
	}
	return m
}

func readExportJSONL(t *testing.T, path string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	var rows []map[string]any
	for dec.More() {
		var row map[string]any
		if err := dec.Decode(&row); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		rows = append(rows, row)
	}
	return rows
}

func exportString(t *testing.T, row map[string]any, key string) string {
	t.Helper()
	v, ok := row[key]
	if !ok {
		t.Fatalf("record %v lacks %q", row, key)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("%s = %#v, want string", key, v)
	}
	return s
}

func checkExportRefs(t *testing.T, out string, records map[string][]map[string]any) {
	t.Helper()
	refs := map[string]bool{}
	for _, kind := range []string{"tasks", "attempts", "decisions", "reports", "messages", "replies", "timers"} {
		for _, row := range records[kind] {
			ref := exportString(t, row, "ref")
			if refs[ref] {
				t.Fatalf("duplicate ref %s", ref)
			}
			refs[ref] = true
		}
	}
	check := func(file, field, ref string) {
		if ref != "" && !refs[ref] {
			t.Fatalf("%s %s names %s, which is not in the export", file, field, ref)
		}
	}
	for _, row := range records["tasks"] {
		check("tasks", "parent", exportString(t, row, "parent"))
	}
	for _, row := range records["attempts"] {
		check("attempts", "task", exportString(t, row, "task"))
		check("attempts", "continues", exportString(t, row, "continues"))
	}
	for _, row := range records["decisions"] {
		check("decisions", "task", exportString(t, row, "task"))
	}
	for _, row := range records["reports"] {
		check("reports", "task", exportString(t, row, "task"))
		check("reports", "attempt", exportString(t, row, "attempt"))
	}
	for _, row := range records["timers"] {
		check("timers", "task", exportString(t, row, "task"))
	}
	for _, row := range records["events"] {
		check("events", "task", exportString(t, row, "task"))
	}
	for _, name := range []string{"manifest.json"} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func exportTableCount(t *testing.T, home, table string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(importQuery(t, home, "SELECT count(*) FROM "+table), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func exportTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			files[rel+"/"] = "dir"
			return nil
		}
		if !d.Type().IsRegular() {
			files[rel] = "special"
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		h := sha256.Sum256(b)
		files[rel] = hex.EncodeToString(h[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestFleetExportWritesEveryRecordType(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	home := h.home
	fleetID := field(h.ok("init", "--name", "exportable"), "id")
	h.ok("project", "add", "app", gitRepo(t))
	h.ok("task", "add", "--goal", "make the export real", "app", "First task")
	h.ok("task", "add", "--parent", "t1", "app", "Child task")
	importExec(t, home, `UPDATE task SET former_titles = ? WHERE id = 1`, "Second title\nFirst title")
	importExec(t, home, `INSERT INTO plan(task_id, revision, body, created_at) VALUES(1, 1, 'plan one', '2026-10-01T00:00:00Z'), (1, 2, 'plan two', '2026-10-01T00:01:00Z')`)
	importExec(t, home, `INSERT INTO task_file(task_id, name, added_at) VALUES(1, '20261001-000000-1-note.txt', '2026-10-01T00:00:00Z')`)
	importExec(t, home, `INSERT INTO attempt(id, task_id, harness, model, effort, argv, worktree, branch, status, reason, continues, created_at, ended_at, cleaned_at, kept, reader) VALUES
		(1, 1, 'claude', 'sonnet', 'high', '["claude","--x"]', '/w/t1-a1', 'branch-1', 'exited', 'done', 0, '2026-10-01T00:02:00Z', '2026-10-01T00:03:00Z', '', '', 0),
		(2, 2, 'codex', 'gpt', 'low', '[]', '/w/t2-a2', 'branch-2', 'stopped', 'later', 1, '2026-10-01T00:04:00Z', '', '2026-10-01T00:05:00Z', '', 0),
		(3, 1, 'claude', 'sonnet', 'low', '[]', '/w/t1-a3', '', 'exited', '', 0, '2026-10-01T00:05:00Z', '2026-10-01T00:06:00Z', '', '', 1)`)
	importExec(t, home, `INSERT INTO decision(id, task_id, question, status, answer, answered_by, created_at, closed_at) VALUES
		(1, 1, 'Proceed?', 'answered', 'Yes', 'operator', '2026-10-01T00:06:00Z', '2026-10-01T00:07:00Z'),
		(2, 2, 'Later?', 'open', '', '', '2026-10-01T00:08:00Z', '')`)
	importExec(t, home, `INSERT INTO report(id, attempt_id, task_id, status, body, created_at, acked_at, acked_by) VALUES
		(1, 1, 1, 'done', 'finished', '2026-10-01T00:09:00Z', '', ''),
		(2, NULL, 1, 'progress', 'supervisor note', '2026-10-01T00:10:00Z', '2026-10-01T00:11:00Z', 'operator')`)
	importExec(t, home, `INSERT INTO supervisor(id, harness, model, effort, argv, session, status, created_at) VALUES(1, 'claude', 'sonnet', 'high', '["claude"]', 'sess-export', 'exited', '2026-10-01T00:00:00Z')`)
	importExec(t, home, `INSERT INTO supervisor_input(id, body, created_at, delivered_at, answered_at, reason, reason_detail) VALUES
		(1, 'hello supervisor', '2026-10-01T00:12:00Z', '2026-10-01T00:13:00Z', '2026-10-01T00:14:00Z', '', ''),
		(2, 'queued note', '2026-10-01T00:15:00Z', '', '', 'held', 'waiting')`)
	importExec(t, home, `INSERT INTO supervisor_reply(id, supervisor_id, session, at, n, body) VALUES
		(1, 1, 'sess-export', '2026-10-01T00:16:00Z', 0, 'acknowledged'),
		(2, 1, 'sess-export', '2026-10-01T00:17:00Z', 1, 'second reply')`)
	importExec(t, home, `INSERT INTO timer(id, due_at, every, task_id, note, status, created_at, ended_at, waits) VALUES
		(1, '2026-10-02T00:00:00Z', 60, 1, 'check in', 'armed', '2026-10-01T00:18:00Z', '', 0),
		(2, '2026-10-03T00:00:00Z', 0, NULL, 'outside', 'fired', '2026-10-01T00:19:00Z', '2026-10-03T00:00:00Z', 1)`)
	importExec(t, home, `INSERT INTO event(at, kind, task_id, detail) VALUES
		('2026-10-01T00:20:00Z', 'custom.linked', 1, 't1 a1 d1 r1 w1 i1 y1'),
		('2026-10-01T00:21:00Z', 'custom.global', NULL, 'all')`)

	token := "board-token-marker-1751"
	secret := "device-secret-marker-1751"
	topic := "notify-topic-marker-1751"
	writeImportFile(t, home, "board.token", token+"\n")
	writeImportFile(t, home, "routing.json", `{"notify":["ntfy","pub","`+topic+`"]}`+"\n")
	writeImportFile(t, home, "mcp/set.json", `{"secret":"`+secret+`"}`+"\n")
	writeImportFile(t, home, ".claude/auth.json", `{"secret":"`+secret+`"}`+"\n")
	importExec(t, home, `INSERT INTO device(name, login, secret_hash, paired_at, phone) VALUES('phone', 'iroh:test', ?, '2026-10-01T00:00:00Z', '')`, secret+strings.Repeat("0", 64-len(secret)))
	writeImportFile(t, home, "memory/operator.md", "operator memory\n")
	writeImportFile(t, home, "memory/operator/topic.md", "# topic\n")
	writeImportFile(t, home, "reports/t1/report.txt", "report file\n")
	writeImportFile(t, home, "shots/t1/shot.txt", "shot bytes\x00\x01")
	writeImportFile(t, home, "inbox/20261001-000000-1-note.txt", "attached\n")
	if runtime.GOOS != "windows" {
		if err := os.Symlink("../board.token", filepath.Join(home, "memory", "token-link")); err != nil {
			t.Fatal(err)
		}
	}

	before := exportTree(t, home)
	out := filepath.Join(t.TempDir(), "export")
	stdout, stderr, code := h.run("fleet", "export", "--out", out)
	if code != 0 {
		t.Fatalf("export: exit %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "private text") {
		t.Fatalf("output does not say the export holds private text:\n%s", stdout)
	}
	for _, marker := range []string{token, secret, topic} {
		if strings.Contains(stdout, marker) || strings.Contains(stderr, marker) {
			t.Fatalf("command output leaked %q", marker)
		}
	}
	after := exportTree(t, home)
	for path, want := range before {
		if got, ok := after[path]; !ok {
			t.Fatalf("export removed %s", path)
		} else if got != want {
			t.Fatalf("export changed %s: %s -> %s", path, want, got)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Fatalf("export created %s", path)
		}
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(out)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Fatalf("export dir mode = %o, want 700", fi.Mode().Perm())
		}
	}

	m := readExportManifest(t, out)
	if m.Format != 1 {
		t.Fatalf("format = %d", m.Format)
	}
	if m.HandVersion != cli.Version {
		t.Fatalf("hand_version = %q, want %q", m.HandVersion, cli.Version)
	}
	if m.Fleet.ID != fleetID || m.Fleet.Name != "exportable" {
		t.Fatalf("fleet = %+v", m.Fleet)
	}
	if m.WithFiles {
		t.Fatal("with_files = true without --with-files")
	}
	wantCounts := map[string]string{
		"tasks": "task", "attempts": "attempt", "decisions": "decision", "reports": "report",
		"messages": "supervisor_input", "replies": "supervisor_reply", "timers": "timer", "events": "event",
	}
	for kind, table := range wantCounts {
		if m.Counts[kind] != exportTableCount(t, home, table) {
			t.Fatalf("manifest %s count = %d, db has %d", kind, m.Counts[kind], exportTableCount(t, home, table))
		}
	}
	if len(m.Files) != 5 {
		t.Fatalf("manifest files = %+v, want 5 regular files", m.Files)
	}
	wantPaths := []string{"inbox/20261001-000000-1-note.txt", "memory/operator.md", "memory/operator/topic.md", "reports/t1/report.txt", "shots/t1/shot.txt"}
	var gotPaths []string
	for _, f := range m.Files {
		gotPaths = append(gotPaths, f.Path)
		if f.Copied {
			t.Fatalf("%s copied without --with-files", f.Path)
		}
		if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(f.Path))); !os.IsNotExist(err) {
			t.Fatalf("%s exists without --with-files", f.Path)
		}
	}
	if fmt.Sprint(gotPaths) != fmt.Sprint(wantPaths) {
		t.Fatalf("manifest files = %v, want %v", gotPaths, wantPaths)
	}
	for _, f := range m.Files {
		b, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(f.Path)))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		if f.Size != int64(len(b)) || f.SHA256 != hex.EncodeToString(sum[:]) {
			t.Fatalf("%s manifest size/hash = %d/%s, want %d/%s", f.Path, f.Size, f.SHA256, len(b), hex.EncodeToString(sum[:]))
		}
	}

	records := map[string][]map[string]any{}
	for kind := range wantCounts {
		path := filepath.Join(out, kind+".jsonl")
		rows := readExportJSONL(t, path)
		records[kind] = rows
		if int64(len(rows)) != m.Counts[kind] {
			t.Fatalf("%s has %d lines, manifest says %d", kind, len(rows), m.Counts[kind])
		}
		if runtime.GOOS != "windows" {
			fi, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if fi.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode = %o, want 600", kind, fi.Mode().Perm())
			}
		}
	}
	checkExportRefs(t, out, records)
	if a := records["attempts"]; a[0]["reader"] != false || a[2]["reader"] != true || a[2]["branch"] != "" {
		t.Fatalf("attempts = %v", a)
	}

	firstTask := records["tasks"][0]
	if firstTask["ref"] != "t1" || firstTask["title"] != "First task" || firstTask["goal"] != "make the export real" || firstTask["finished_at"] != "" {
		t.Fatalf("task t1 = %v", firstTask)
	}
	if firstTask["parent"] != "" {
		t.Fatalf("task t1 parent = %v", firstTask["parent"])
	}
	if fmt.Sprint(firstTask["former_titles"]) != "[Second title First title]" {
		t.Fatalf("task t1 former_titles = %v, want newest first [Second title First title]", firstTask["former_titles"])
	}
	if fmt.Sprint(firstTask["plans"]) != "[map[body:plan one created_at:2026-10-01T00:00:00Z revision:1] map[body:plan two created_at:2026-10-01T00:01:00Z revision:2]]" {
		t.Fatalf("task t1 plans = %v", firstTask["plans"])
	}
	if fmt.Sprint(firstTask["files"]) != "[map[added_at:2026-10-01T00:00:00Z name:20261001-000000-1-note.txt]]" {
		t.Fatalf("task t1 files = %v", firstTask["files"])
	}
	secondTask := records["tasks"][1]
	if secondTask["ref"] != "t2" || secondTask["parent"] != "t1" {
		t.Fatalf("task t2 = %v", secondTask)
	}
	if records["attempts"][0]["continues"] != "" || records["attempts"][0]["task"] != "t1" {
		t.Fatalf("attempt a1 = %v", records["attempts"][0])
	}
	if records["attempts"][1]["continues"] != "a1" || fmt.Sprint(records["attempts"][1]["argv"]) != "[]" {
		t.Fatalf("attempt a2 = %v", records["attempts"][1])
	}
	if records["reports"][1]["attempt"] != "" || records["reports"][0]["attempt"] != "a1" {
		t.Fatalf("reports = %v", records["reports"])
	}
	if records["messages"][0]["status"] != "answered" || records["messages"][1]["status"] != "queued" {
		t.Fatalf("messages = %v", records["messages"])
	}
	if records["messages"][1]["reason"] != "held" || records["messages"][1]["reason_detail"] != "waiting" {
		t.Fatalf("message i2 = %v", records["messages"][1])
	}
	if records["replies"][1]["ref"] != "y2" || records["replies"][1]["session"] != "sess-export" {
		t.Fatalf("reply y2 = %v", records["replies"][1])
	}
	if records["timers"][0]["ref"] != "w1" || records["timers"][0]["task"] != "t1" || records["timers"][1]["task"] != "" {
		t.Fatalf("timers = %v", records["timers"])
	}
	if records["timers"][1]["waits"] != true || records["timers"][0]["every"].(json.Number).String() != "60" {
		t.Fatalf("timers = %v", records["timers"])
	}

	var lastSeq int64
	for _, ev := range records["events"] {
		seq, err := ev["seq"].(json.Number).Int64()
		if err != nil {
			t.Fatal(err)
		}
		if seq <= lastSeq {
			t.Fatalf("events out of order at %d after %d", seq, lastSeq)
		}
		lastSeq = seq
	}

	all := exportTree(t, out)
	for _, marker := range []string{token, secret, topic} {
		for path, content := range all {
			if strings.Contains(path, marker) || strings.Contains(content, marker) {
				t.Fatalf("export file %s leaked %q", path, marker)
			}
		}
	}
	for path := range all {
		for _, secretFile := range []string{"board.token", "routing.json", "mcp/", ".claude/", "device", "token-link"} {
			if strings.Contains(path, secretFile) {
				t.Fatalf("export contains %s", path)
			}
		}
	}
}

func TestFleetExportWithFilesCopiesOnlyPlainFiles(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	home := h.home
	h.ok("init", "--name", "files")
	writeImportFile(t, home, "memory/operator.md", "op\n")
	writeImportFile(t, home, "memory/operator/topic.md", "topic\n")
	writeImportFile(t, home, "reports/t1/result.md", "result\n")
	writeImportFile(t, home, "shots/t1/shot.txt", "shot\n")
	writeImportFile(t, home, "inbox/20261001-000000-1-a.txt", "one\n")
	writeImportFile(t, home, "inbox/20261001-000000-2-empty.txt", "")
	writeImportFile(t, home, "board.token", "hidden-token\n")
	writeImportFile(t, home, "routing.json", "{\"notify\":[\"ntfy\",\"hidden\"]}\n")
	if err := os.MkdirAll(filepath.Join(home, "shots", "t1"), 0o700); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(t.TempDir(), "with-files")
	if _, err, code := h.run("fleet", "export", "--with-files", "--out", out); code != 0 {
		t.Fatalf("export: exit %d: %s", code, err)
	}
	m := readExportManifest(t, out)
	if !m.WithFiles {
		t.Fatal("with_files = false")
	}
	wantCounts := map[string]string{
		"tasks": "task", "attempts": "attempt", "decisions": "decision", "reports": "report",
		"messages": "supervisor_input", "replies": "supervisor_reply", "timers": "timer", "events": "event",
	}
	for kind, table := range wantCounts {
		got, ok := m.Counts[kind]
		if !ok || got != exportTableCount(t, home, table) {
			t.Fatalf("manifest %s count = %d (present %v), db has %d", kind, got, ok, exportTableCount(t, home, table))
		}
	}
	want := []string{"inbox/20261001-000000-1-a.txt", "inbox/20261001-000000-2-empty.txt", "memory/operator.md", "memory/operator/topic.md", "reports/t1/result.md", "shots/t1/shot.txt"}
	if len(m.Files) != len(want) {
		t.Fatalf("files = %+v", m.Files)
	}
	for i, f := range m.Files {
		if f.Path != want[i] || !f.Copied {
			t.Fatalf("file[%d] = %+v, want %s copied", i, f, want[i])
		}
		src, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(f.Path)))
		if err != nil {
			t.Fatal(err)
		}
		dst, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(f.Path)))
		if err != nil {
			t.Fatal(err)
		}
		if string(src) != string(dst) {
			t.Fatalf("%s copy differs", f.Path)
		}
		sum := sha256.Sum256(src)
		if f.Size != int64(len(src)) || f.SHA256 != hex.EncodeToString(sum[:]) {
			t.Fatalf("%s manifest metadata = %+v", f.Path, f)
		}
		if runtime.GOOS != "windows" {
			fi, err := os.Stat(filepath.Join(out, filepath.FromSlash(f.Path)))
			if err != nil {
				t.Fatal(err)
			}
			if fi.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode = %o, want 600", f.Path, fi.Mode().Perm())
			}
			di, err := os.Stat(filepath.Dir(filepath.Join(out, filepath.FromSlash(f.Path))))
			if err != nil {
				t.Fatal(err)
			}
			if di.Mode().Perm() != 0o700 {
				t.Fatalf("%s dir mode = %o, want 700", filepath.Dir(f.Path), di.Mode().Perm())
			}
		}
	}
	for _, p := range []string{"board.token", "routing.json"} {
		if _, err := os.Stat(filepath.Join(out, p)); !os.IsNotExist(err) {
			t.Fatalf("secret %s was copied", p)
		}
	}
}

func TestFleetExportRefusesANonEmptyOrInsideDirectory(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	home := h.home
	h.ok("init", "--name", "refuse")

	nonEmpty := t.TempDir()
	writeImportFile(t, nonEmpty, "keep.txt", "keep\n")
	if _, errOut, code := h.run("fleet", "export", "--out", nonEmpty); code != 3 || !strings.Contains(errOut, "not empty") {
		t.Fatalf("non-empty: code=%d stderr=%q", code, errOut)
	}
	if b, err := os.ReadFile(filepath.Join(nonEmpty, "keep.txt")); err != nil || string(b) != "keep\n" {
		t.Fatalf("non-empty directory changed: %v %q", err, b)
	}
	file := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := h.run("fleet", "export", "--out", file); code != 3 || !strings.Contains(errOut, "not a directory") {
		t.Fatalf("file: code=%d stderr=%q", code, errOut)
	}
	if _, errOut, code := h.run("fleet", "export"); code != 2 || !strings.Contains(errOut, "--out") {
		t.Fatalf("missing out: code=%d stderr=%q", code, errOut)
	}
	if _, errOut, code := h.run("fleet", "export", "--out", filepath.Join(t.TempDir(), "o"), "extra"); code != 2 {
		t.Fatalf("extra arg: code=%d stderr=%q", code, errOut)
	}
	inside := filepath.Join(home, "export-out")
	if _, errOut, code := h.run("fleet", "export", "--out", inside); code != 3 || !strings.Contains(errOut, "inside the fleet") {
		t.Fatalf("inside: code=%d stderr=%q", code, errOut)
	}
	if _, err := os.Stat(inside); !os.IsNotExist(err) {
		t.Fatal("refused export created its directory inside the fleet")
	}
	if runtime.GOOS != "windows" {
		target := t.TempDir()
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if _, errOut, code := h.run("fleet", "export", "--out", link); code != 3 || !strings.Contains(errOut, "symbolic link") {
			t.Fatalf("symlink: code=%d stderr=%q", code, errOut)
		}
	}
	empty := t.TempDir()
	if runtime.GOOS != "windows" {
		if err := os.Chmod(empty, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, errOut, code := h.run("fleet", "export", "--out", empty); code != 0 {
		t.Fatalf("empty dir: code=%d stderr=%q", code, errOut)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(empty)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Fatalf("empty dir mode = %o, want 700", fi.Mode().Perm())
		}
	}
	importExec(t, home, `PRAGMA user_version = 24`)
	oldOut := filepath.Join(t.TempDir(), "old-schema")
	if _, errOut, code := h.run("fleet", "export", "--out", oldOut); code != 2 || !strings.Contains(errOut, "schema 24") || !strings.Contains(errOut, "older than this hand reads") || !strings.Contains(errOut, fmt.Sprintf("%d to %d", state.MinSchemaVersion, state.SchemaVersion)) {
		t.Fatalf("old schema: code=%d stderr=%q", code, errOut)
	}
	if _, err := os.Lstat(oldOut); !os.IsNotExist(err) {
		t.Fatal("refused old-schema export left its output directory")
	}
}

func TestFleetExportDuringBusyWritesIsConsistent(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	home := h.home
	h.ok("init", "--name", "busy")
	h.ok("project", "add", "app", gitRepo(t))
	h.ok("task", "add", "app", "base task")
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "hand.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const preseed = 3000
	seed, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	seedInserts := []struct {
		query string
		args  func(int) []any
	}{
		{`INSERT INTO attempt(id, task_id, harness, model, effort, argv, worktree, branch, status, created_at) VALUES(?, 1, 'claude', 'sonnet', 'low', '[]', '/w', 'b', 'exited', '2026-10-01T00:00:00Z')`, func(i int) []any { return []any{i} }},
		{`INSERT INTO decision(id, task_id, question, status, created_at) VALUES(?, 1, 'seeded?', 'open', '2026-10-01T00:00:00Z')`, func(i int) []any { return []any{i} }},
		{`INSERT INTO report(id, attempt_id, task_id, status, body, created_at) VALUES(?, NULL, 1, 'progress', 'seeded', '2026-10-01T00:00:00Z')`, func(i int) []any { return []any{i} }},
		{`INSERT INTO supervisor_input(id, body, created_at, delivered_at, answered_at, reason, reason_detail) VALUES(?, 'seeded', '2026-10-01T00:00:00Z', '', '', '', '')`, func(i int) []any { return []any{i} }},
		{`INSERT INTO supervisor_reply(id, supervisor_id, session, at, n, body) VALUES(?, 1, 'sess-preseed', '2026-10-01T00:00:00Z', ?, 'seeded')`, func(i int) []any { return []any{i, i} }},
		{`INSERT INTO timer(id, due_at, every, task_id, note, status, created_at, waits) VALUES(?, '2026-10-02T00:00:00Z', 0, NULL, '', 'armed', '2026-10-01T00:00:00Z', 0)`, func(i int) []any { return []any{i} }},
	}
	if _, err := seed.Exec(`INSERT INTO supervisor(id, harness, model, effort, argv, session, status, created_at) VALUES(1, 'claude', 'sonnet', 'high', '["claude"]', 'sess-preseed', 'exited', '2026-10-01T00:00:00Z')`); err != nil {
		_ = seed.Rollback()
		t.Fatal(err)
	}
	for _, ins := range seedInserts {
		stmt, err := seed.Prepare(ins.query)
		if err != nil {
			_ = seed.Rollback()
			t.Fatal(err)
		}
		for j := range preseed {
			if _, err := stmt.Exec(ins.args(j + 1)...); err != nil {
				_ = stmt.Close()
				_ = seed.Rollback()
				t.Fatal(err)
			}
		}
		if err := stmt.Close(); err != nil {
			_ = seed.Rollback()
			t.Fatal(err)
		}
	}
	if err := seed.Commit(); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	ready := make(chan struct{})
	errc := make(chan error, 1)
	var stopOnce sync.Once
	var werr error
	stopWriter := func() error {
		stopOnce.Do(func() {
			close(stop)
			werr = <-errc
		})
		return werr
	}
	defer func() { _ = stopWriter() }()
	go func() {
		first := true
		for i := 2; ; i++ {
			tx, err := db.Begin()
			if err != nil {
				errc <- err
				return
			}
			at := "2026-10-01T00:00:00Z"
			_, err = tx.Exec(`INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES(?, 'app', ?, '', 'inbox', ?, ?)`, i, fmt.Sprintf("busy %d", i), at, at)
			if err == nil {
				_, err = tx.Exec(`INSERT INTO event(at, kind, task_id, detail) VALUES(?, 'busy.write', ?, '')`, at, i)
			}
			if err == nil {
				err = tx.Commit()
			} else {
				_ = tx.Rollback()
			}
			if err != nil {
				errc <- err
				return
			}
			if first {
				close(ready)
				first = false
			}
			select {
			case <-stop:
				errc <- nil
				return
			default:
			}
			runtime.Gosched()
		}
	}()
	<-ready
	base := t.TempDir()
	for round := range 3 {
		out := filepath.Join(base, fmt.Sprintf("busy-export-%d", round))
		stdout, stderr, code := h.run("fleet", "export", "--out", out)
		if code != 0 {
			t.Fatalf("export %d: exit %d: %s", round, code, stderr)
		}
		m := readExportManifest(t, out)
		records := map[string][]map[string]any{}
		for kind, count := range m.Counts {
			records[kind] = readExportJSONL(t, filepath.Join(out, kind+".jsonl"))
			if int64(len(records[kind])) != count {
				t.Fatalf("export %d: %s has %d lines, manifest says %d", round, kind, len(records[kind]), count)
			}
		}
		checkExportRefs(t, out, records)
		if m.Counts["tasks"] < 2 || m.Counts["events"] < 2 {
			t.Fatalf("export %d: snapshot missed the busy writes: %v", round, m.Counts)
		}
		if !strings.Contains(stdout, "private text") {
			t.Fatalf("export %d: output lacks private-text notice:\n%s", round, stdout)
		}
		taskIDs := map[string]bool{}
		var ids []int
		for _, row := range records["tasks"] {
			ref := exportString(t, row, "ref")
			id, err := strconv.Atoi(strings.TrimPrefix(ref, "t"))
			if err != nil {
				t.Fatalf("export %d: task ref %q: %v", round, ref, err)
			}
			ids = append(ids, id)
			taskIDs[ref] = true
		}
		if !sort.IntsAreSorted(ids) {
			t.Fatalf("export %d: tasks not sorted by id: %v", round, ids)
		}
		var busy int64
		for _, row := range records["events"] {
			if exportString(t, row, "kind") != "busy.write" {
				continue
			}
			busy++
			ref := exportString(t, row, "task")
			if ref == "" || !taskIDs[ref] {
				t.Fatalf("export %d: busy.write event names task %q, absent from tasks.jsonl", round, ref)
			}
		}
		if m.Counts["tasks"]-1 != busy {
			t.Fatalf("export %d: tasks=%d but busy.write events=%d; export is not one snapshot", round, m.Counts["tasks"], busy)
		}
	}
	if werr := stopWriter(); werr != nil {
		t.Fatalf("busy writer: %v", werr)
	}
}
