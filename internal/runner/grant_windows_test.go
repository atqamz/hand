package runner

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAGrantIsReplacedWhileSomeoneReadsIt(t *testing.T) {
	dir := Dir(t.TempDir(), fleetID)
	if err := WriteGrant(dir, Grant{Host: hostID, Fleet: fleetID, Version: "v1"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, grantFile)
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(dir, "probe")
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(probe, path); err == nil {
		t.Fatal("os.Rename succeeded over an open handle, so this test holds nothing")
	}
	time.AfterFunc(100*time.Millisecond, func() { held.Close() })
	if err := WriteGrant(dir, Grant{Host: hostID, Fleet: fleetID, Version: "v2"}); err != nil {
		t.Fatal(err)
	}
	if g, ok, err := ReadGrant(dir); err != nil || !ok || g.Version != "v2" {
		t.Fatalf("grant = %v %v, version %q", ok, err, g.Version)
	}
}
