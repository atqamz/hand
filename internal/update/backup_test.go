package update

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/state"
)

var stamp = time.Date(2026, 10, 2, 1, 2, 3, 0, time.UTC)

func longAgo() time.Time { return stamp.Add(-time.Hour) }

func newFleet(t *testing.T, root, name string) (string, string) {
	t.Helper()
	return newFleetAt(t, root, name, t.TempDir())
}

func newFleetAt(t *testing.T, root, name, home string) (string, string) {
	t.Helper()
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(filepath.Join(home, "hand.db"), longAgo)
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.CreateFleet(context.Background(), name)
	_ = st.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fleet.Register(root, f.ID, home); err != nil {
		t.Fatal(err)
	}
	return f.ID, home
}

func entries(t *testing.T, root string) []fleet.Entry {
	t.Helper()
	list, err := fleet.List(root)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func binary(t *testing.T, body string) string {
	t.Helper()
	name := "hand"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	des, _ := os.ReadDir(dir)
	var out []string
	for _, de := range des {
		out = append(out, de.Name())
	}
	return out
}

func TestBackupCopiesEachFleetAndTheBinary(t *testing.T) {
	root := t.TempDir()
	_, a := newFleet(t, root, "alpha")
	_, b := newFleet(t, root, "beta")
	target := binary(t, "old hand")
	got, err := Backup(context.Background(), root, target, entries(t, root), stamp)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(a, "backups", "hand.db.20261002T010203"), filepath.Join(b, "backups", "hand.db.20261002T010203"), filepath.Join(root, "backups", "hand.20261002T010203")}
	slices.Sort(want[:2])
	slices.Sort(got[:min(2, len(got))])
	if !slices.Equal(got, want) {
		t.Fatalf("backups = %q, want %q", got, want)
	}
	if body, err := os.ReadFile(want[2]); err != nil || !bytes.Equal(body, []byte("old hand")) {
		t.Fatalf("binary copy = %q, %v", body, err)
	}
	for _, p := range want[:2] {
		st, err := state.Open(p, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		_ = st.Close()
	}
}

func TestBackupKeepsTheTwoNewestSets(t *testing.T) {
	root := t.TempDir()
	_, home := newFleet(t, root, "alpha")
	target := binary(t, "old hand")
	for i := range 3 {
		if _, err := Backup(context.Background(), root, target, entries(t, root), stamp.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if got := names(t, filepath.Join(home, "backups")); len(got) != 3 {
		t.Fatalf("Backup pruned before the swap: %q", got)
	}
	if err := Prune(root, entries(t, root)); err != nil {
		t.Fatal(err)
	}
	if got := names(t, filepath.Join(home, "backups")); !slices.Equal(got, []string{"hand.db.20261002T010204", "hand.db.20261002T010205"}) {
		t.Fatalf("fleet backups = %q", got)
	}
	if got := names(t, filepath.Join(root, "backups")); !slices.Equal(got, []string{"hand.20261002T010204", "hand.20261002T010205"}) {
		t.Fatalf("binary backups = %q", got)
	}
}

func TestBackupSkipsAFleetThatIsNotOk(t *testing.T) {
	root := t.TempDir()
	_, home := newFleet(t, root, "alpha")
	if err := os.RemoveAll(home); err != nil {
		t.Fatal(err)
	}
	list := entries(t, root)
	if len(list) != 1 || list[0].State != "missing" {
		t.Fatalf("entries = %+v", list)
	}
	got, err := Backup(context.Background(), root, binary(t, "old hand"), list, stamp)
	if err != nil || !slices.Equal(got, []string{filepath.Join(root, "backups", "hand.20261002T010203")}) {
		t.Fatalf("backups = %q, %v", got, err)
	}
	absent(t, filepath.Join(home, "backups"))
}

func TestBackupMovesPastAnExistingStamp(t *testing.T) {
	root := t.TempDir()
	_, home := newFleet(t, root, "alpha")
	if err := os.MkdirAll(filepath.Join(root, "backups"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "backups", "hand.20261002T010203"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Backup(context.Background(), root, binary(t, "old hand"), entries(t, root), stamp)
	want := []string{filepath.Join(home, "backups", "hand.db.20261002T010204"), filepath.Join(root, "backups", "hand.20261002T010204")}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("backups = %q, %v", got, err)
	}
}

func TestPruneLeavesTheWatcherSnapshots(t *testing.T) {
	root := t.TempDir()
	_, home := newFleet(t, root, "alpha")
	dir := filepath.Join(home, "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	want := []string{"hand-20261001.db", "hand-20261002.db", "hand-20261003.db"}
	for _, n := range want {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Prune(root, entries(t, root)); err != nil {
		t.Fatal(err)
	}
	if got := names(t, dir); !slices.Equal(got, want) {
		t.Fatalf("Prune left %q, want %q", got, want)
	}
}

func TestAFailedBackupLeavesNoCopiesOfThisRun(t *testing.T) {
	for name, breakLast := range map[string]bool{"a fleet fails": true, "the binary copy fails": false} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			newFleet(t, root, "alpha")
			newFleet(t, root, "beta")
			list := entries(t, root)
			older := filepath.Join(list[0].Home, "backups", "hand.db.20250101T000000")
			if err := os.MkdirAll(filepath.Dir(older), 0o700); err != nil {
				t.Fatal(err)
			}
			broken := filepath.Join(root, "backups")
			if breakLast {
				broken = filepath.Join(list[1].Home, "backups")
			}
			for _, p := range []string{older, broken} {
				if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := Backup(context.Background(), root, binary(t, "old hand"), list, stamp)
			if err == nil || len(got) != 0 {
				t.Fatalf("backups = %q, %v", got, err)
			}
			if breakLast && !strings.Contains(err.Error(), "back up fleet "+list[1].Name+": ") {
				t.Fatalf("the error does not name the fleet: %v", err)
			}
			if left := names(t, filepath.Dir(older)); !slices.Equal(left, []string{filepath.Base(older)}) {
				t.Fatalf("%s holds %q", list[0].Name, left)
			}
			if !breakLast {
				if left := names(t, filepath.Join(list[1].Home, "backups")); len(left) != 0 {
					t.Fatalf("%s holds %q", list[1].Name, left)
				}
			}
		})
	}
}
