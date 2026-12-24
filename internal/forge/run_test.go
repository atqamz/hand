package forge

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
)

func TestMain(m *testing.M) {
	fakebin.Main(map[string]func([]string) int{"heldgh": heldGH, "slowgh": func([]string) int {
		time.Sleep(3 * time.Second)
		if err := os.WriteFile(fakebin.Params()["save"], []byte("saved"), 0o600); err != nil {
			return 1
		}
		return 0
	}})
	os.Exit(m.Run())
}

func TestAReadPastItsLimitIsLeftToSaveItsLogin(t *testing.T) {
	dir := t.TempDir()
	save := filepath.Join(dir, "saved")
	fakebin.Install(t, dir, "gh", "slowgh", map[string]string{"save": save})
	ref, err := Parse("https://github.com/acme/app/pull/7")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := Read(ctx, ref, dir); err == nil {
		t.Fatal("Read of a slow gh returned no error")
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(save); err == nil {
			return
		}
		if time.Now().After(end) {
			t.Fatal("gh was ended before it could save")
		}
	}
}
