package fleet_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fleet"
)

func TestAHostMarkerIsReplacedWhileSomeoneReadsIt(t *testing.T) {
	home := t.TempDir()
	if err := fleet.WriteHost(home, marker("desk", "boot-b", -time.Minute)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, fleet.HostFile)
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(home, "probe")
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(probe, path); err == nil {
		t.Fatal("os.Rename succeeded over an open handle, so this test holds nothing")
	}
	want := marker("desk", "boot-b", 0)
	time.AfterFunc(100*time.Millisecond, func() { held.Close() })
	if err := fleet.WriteHost(home, want); err != nil {
		t.Fatal(err)
	}
	if got, found, err := fleet.ReadHost(home); err != nil || !found || got != want {
		t.Fatalf("read %+v found=%v err=%v, want %+v", got, found, err, want)
	}
}
