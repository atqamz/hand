package cli_test

import (
	"bytes"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDoctorFindsAnUnusableDatabase(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, row, words, sqlite string
		unix                     bool
		spoil                    func(t *testing.T, h *harness)
	}{
		{"read-only file", "database", "the database is read-only", "readonly database", false, func(t *testing.T, h *harness) {
			chmod(t, filepath.Join(h.home, "hand.db"), 0o444)
		}},
		{"read-only folder", "database", "cannot write a file in", "permission denied", true, func(t *testing.T, h *harness) {
			chmod(t, h.home, 0o555)
		}},
		{"damaged table", "database", "into a new folder and keep them", "quick_check", false, func(t *testing.T, h *harness) {
			damageTable(t, filepath.Join(h.home, "hand.db"), "event")
		}},
		{"not a database", "schema", "into a new folder and keep them", "file is not a database", false, func(t *testing.T, h *harness) {
			if err := os.WriteFile(filepath.Join(h.home, "hand.db"), bytes.Repeat([]byte{0xa5}, 40000), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.unix && runtime.GOOS == "windows" || strings.HasPrefix(tc.name, "read-only") && os.Geteuid() == 0 {
				t.Skip("file modes do not refuse this user a write")
			}
			h := newHarness(t)
			h.ok("init")
			dailyCopy(t, h)
			out, _, _ := h.run("doctor")
			if rows := checkRows(t, out); rows["database"][0] != "ok" {
				t.Fatalf("database row of a sound fleet = %q", rows["database"])
			}
			tc.spoil(t, h)
			before, err := os.ReadFile(filepath.Join(h.home, "hand.db"))
			if err != nil {
				t.Fatal(err)
			}
			out, _, code := h.run("doctor")
			rows := checkRows(t, out)
			if code != 1 || rows[tc.row][0] != "fail" || rows["restore points"][0] != "info" {
				t.Fatalf("doctor: exit %d, %s row %q, restore points row %q", code, tc.row, rows[tc.row], rows["restore points"])
			}
			has(t, tc.row+" row", rows[tc.row][1], tc.words, tc.sqlite)
			if after, err := os.ReadFile(filepath.Join(h.home, "hand.db")); err != nil || !bytes.Equal(before, after) {
				t.Fatalf("doctor changed hand.db: %v", err)
			}
			if left, _ := filepath.Glob(filepath.Join(h.home, ".doctor-*")); len(left) != 0 {
				t.Fatalf("doctor left %v", left)
			}
		})
	}
}

func TestDoctorSaysBusyForAHeldWriteLock(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	db, err := sql.Open("sqlite", filepath.Join(h.home, "hand.db")+"?_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	held, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback() }()
	out, errOut, _ := h.run("doctor")
	rows := checkRows(t, out)
	if rows["database"][0] != "warn" || rows["fleet"][0] != "ok" {
		t.Fatalf("database row %q, fleet row %q: %s", rows["database"], rows["fleet"], errOut)
	}
	has(t, "database row", rows["database"][1], "busy, not checked")
}

func chmod(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, fi.Mode().Perm()) })
}

func damageTable(t *testing.T, db, table string) {
	t.Helper()
	raw, err := sql.Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	var page, size int64
	_, err = raw.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	err = errors.Join(err, raw.QueryRow(`SELECT rootpage FROM sqlite_master WHERE name = ?`, table).Scan(&page), raw.QueryRow(`PRAGMA page_size`).Scan(&size), raw.Close())
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(db, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteAt(bytes.Repeat([]byte{0xa5}, int(size)), (page-1)*size)
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
}

func TestAFullDiskIsSaidInPlainWords(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("no file size limit to stand in for a full disk")
	}
	h := newHarness(t)
	h.ok("init")
	cmd := exec.Command("/bin/sh", "-c", `ulimit -f 16 && exec "$0" task list`, os.Args[0])
	cmd.Env = environment(os.Environ(), "HAND_TEST_AS_HAND=1", "HAND_HOME="+h.home, "SECONDHAND_HOME="+h.vars["SECONDHAND_HOME"])
	out, err := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != 1 {
		t.Fatalf("exit = %v, want 1: %s", err, out)
	}
	has(t, "task list", string(out), "the disk that holds the database is full", "free some space", "(SQLite: ")
}
