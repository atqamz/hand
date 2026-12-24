package state

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStoreBackupMakesAReadableCopy(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.CreateFleet(ctx, "alpha"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "hand.db.20261002T010203")
	if err := s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	cp, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Close()
	if f, err := cp.Fleet(ctx); err != nil || f.Name != "alpha" {
		t.Fatalf("copy fleet = %+v, %v", f, err)
	}
	if err := s.Backup(ctx, path); err == nil {
		t.Fatal("a second backup to the same path succeeded")
	}
	again, err := Open(path, clock)
	if err != nil {
		t.Fatalf("a refused backup removed the earlier one: %v", err)
	}
	_ = again.Close()
}

func TestAFailedBackupTakesItsJournalWithIt(t *testing.T) {
	s, _ := openTest(t)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, earlier := range map[string]bool{"a copy of this run": false, "a copy that was there": true} {
		path := filepath.Join(t.TempDir(), "hand.db.20261002T010203")
		files := []string{path + "-journal"}
		if earlier {
			files = append(files, path)
		}
		for _, f := range files {
			if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Backup(cancelled, path); err == nil {
			t.Fatalf("%s: the backup worked", name)
		}
		for _, f := range files {
			if _, err := os.Stat(f); (err == nil) != earlier {
				t.Fatalf("%s: %s is left = %v", name, filepath.Base(f), err == nil)
			}
		}
	}
}
