package cli_test

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func dailyCopy(t *testing.T, h *harness) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.home, "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	at := h.now.Add(-26 * time.Hour)
	path := filepath.Join(h.home, "backups", "hand-"+at.Format("20060102")+".db")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return path
}

func TestLostDatabaseNamesTheBackup(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, how, age string
		copied         bool
		lose           func(t *testing.T, db string)
	}{
		{"missing", "is missing", "made 26h ago", false, func(t *testing.T, db string) {
			if err := os.Remove(db); err != nil {
				t.Fatal(err)
			}
		}},
		{"empty, in a copied folder", "is empty", "made 48h ago", true, func(t *testing.T, db string) {
			if err := os.WriteFile(db, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"no fleet", "holds no fleet", "made 26h ago", false, func(t *testing.T, db string) {
			raw, err := sql.Open("sqlite", db)
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			if _, err := raw.Exec(`DELETE FROM fleet`); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.ok("init")
			backup := dailyCopy(t, h)
			if tc.copied {
				if err := os.Chtimes(backup, h.now, h.now); err != nil {
					t.Fatal(err)
				}
			}
			db := filepath.Join(h.home, "hand.db")
			tc.lose(t, db)
			before, _ := os.ReadFile(db)
			wants := []string{tc.how, backup, tc.age, "into a new folder and keep them", "Restore a backup"}
			for _, args := range [][]string{{"task", "list"}, {"orient"}, {"fleet", "export", "--out", t.TempDir()}} {
				_, errOut, code := h.run(args...)
				if code != 3 || strings.Contains(errOut, "init`") {
					t.Fatalf("%q: exit %d: %s", args, code, errOut)
				}
				has(t, strings.Join(args, " "), errOut, wants...)
			}
			_, errOut, code := h.run("init")
			if code != 3 {
				t.Fatalf("init: exit %d: %s", code, errOut)
			}
			has(t, "init", errOut, append(wants, "made no new fleet", "backups.old")...)
			if after, _ := os.ReadFile(db); tc.name != "no fleet" && !bytes.Equal(before, after) {
				t.Fatalf("hand.db has %d bytes after the refused init, %d before", len(after), len(before))
			}
			h.ok("watch", "stop")
			out, _, _ := h.run("doctor")
			rows := checkRows(t, out)
			has(t, "restore points row", rows["restore points"][1], "1 hand.db backups", filepath.Base(backup))
			has(t, "fleet row", rows["fleet"][1], tc.how, "Restore a backup")
			h.vars["HAND_HOME"], h.cwd = "", filepath.Join(h.home, "projects")
			if err := os.MkdirAll(h.cwd, 0o755); err != nil {
				t.Fatal(err)
			}
			_, errOut, _ = h.run("task", "list")
			has(t, "from inside the folder", errOut, wants...)
			h.vars["HAND_HOME"], h.cwd = h.home, ""
			if err := os.Rename(filepath.Dir(backup), filepath.Join(h.home, "backups.old")); err != nil {
				t.Fatal(err)
			}
			h.ok("init")
			h.ok("task", "list")
		})
	}
}

func TestLostDatabaseNeedsAUsableBackup(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	if err := os.MkdirAll(filepath.Join(h.home, "backups"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.home, "backups", "hand-20260925.db"), []byte("not a database"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(h.home, "hand.db")); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := h.run("task", "list"); code != 3 || !strings.Contains(errOut, "no hand home at") {
		t.Fatalf("task list: exit %d: %s", code, errOut)
	}
	h.ok("init")

	stray := dailyCopy(t, h)
	above := filepath.Dir(h.home)
	if err := os.Rename(filepath.Dir(stray), filepath.Join(above, "backups")); err != nil {
		t.Fatal(err)
	}
	h.cwd = filepath.Join(above, "elsewhere")
	if err := os.MkdirAll(h.cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	h.vars["HAND_HOME"] = h.home
	h.ok("task", "list")
	h.vars["HAND_HOME"] = ""
	h.ok("init")
}

func TestReportFromAWorkerOfALostDatabaseNamesTheBackup(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	backup := dailyCopy(t, fx.h)
	wt := fx.h.worktree("t1-a1")
	if err := os.Remove(filepath.Join(fx.h.home, "hand.db")); err != nil {
		t.Fatal(err)
	}
	fx.h.vars["HAND_HOME"], fx.h.cwd = "", wt
	_, errOut, code := fx.h.run("report", "add", "--status", "progress", "--text", "halfway")
	if code != 2 {
		t.Fatalf("report add: exit %d: %s", code, errOut)
	}
	has(t, "report add", errOut, "is missing", backup)
}
