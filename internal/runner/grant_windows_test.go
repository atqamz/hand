package runner

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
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

func TestRunnerFilesAreReadWhileARenameStillHoldsThem(t *testing.T) {
	dir := Dir(t.TempDir(), fleetID)
	if err := WriteGrant(dir, Grant{Host: hostID, Fleet: fleetID, Version: "v1"}); err != nil {
		t.Fatal(err)
	}
	if err := NoteLinkState(dir, LinkWaiting, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	for file, read := range map[string]func() (bool, error){
		grantFile: func() (bool, error) {
			g, ok, err := ReadGrant(dir)
			return ok && g.Version == "v1", err
		},
		stateFile: func() (bool, error) {
			s, ok, err := ReadLinkState(dir)
			return ok && s.Link == LinkWaiting, err
		},
	} {
		t.Run(file, func(t *testing.T) {
			path := filepath.Join(dir, file)
			name, err := windows.UTF16PtrFromString(path)
			if err != nil {
				t.Fatal(err)
			}
			held, err := windows.CreateFile(name, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.ReadFile(path); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
				windows.CloseHandle(held)
				t.Fatalf("os.ReadFile = %v, so this test holds nothing", err)
			}
			time.AfterFunc(100*time.Millisecond, func() { windows.CloseHandle(held) })
			if ok, err := read(); err != nil || !ok {
				t.Fatalf("read = %v, %v", ok, err)
			}
		})
	}
}
