//go:build windows

package uninstall

import (
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"

	"github.com/atqamz/hand/internal/state"
)

func TestUserPathEditsOnlyTheListedFolder(t *testing.T) {
	old := envKey
	envKey = `Software\HandUninstallTest-` + rand.Text()
	t.Cleanup(func() {
		envKey = old
		_ = registry.DeleteKey(registry.CURRENT_USER, `Software\`+envKey[len(`Software\`):])
	})
	k, _, err := registry.CreateKey(registry.CURRENT_USER, envKey, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	dir := `C:\hand-test\bin`
	if found, err := userPath(dir, true); found || err != nil {
		t.Fatalf("userPath with no Path value = %v, %v", found, err)
	}
	if err := k.SetExpandStringValue("Path", `C:\a;`+dir+`;%SystemRoot%\b`); err != nil {
		t.Fatal(err)
	}
	if found, err := userPath(dir, false); !found || err != nil {
		t.Fatalf("userPath probe = %v, %v", found, err)
	}
	if got, _, _ := k.GetStringValue("Path"); got != `C:\a;`+dir+`;%SystemRoot%\b` {
		t.Fatalf("the probe changed Path to %q", got)
	}
	if found, err := userPath(dir, true); !found || err != nil {
		t.Fatalf("userPath = %v, %v", found, err)
	}
	got, kind, _ := k.GetStringValue("Path")
	if got != `C:\a;%SystemRoot%\b` || kind != registry.EXPAND_SZ {
		t.Fatalf("Path = %q (type %d)", got, kind)
	}
	if err := k.SetStringValue("Path", dir); err != nil {
		t.Fatal(err)
	}
	if found, err := userPath(dir, true); !found || err != nil {
		t.Fatalf("userPath = %v, %v", found, err)
	}
	if _, _, err := k.GetStringValue("Path"); !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("an emptied Path was kept: %v", err)
	}
}

func TestUninstallRemovesNothingWhileTheWindowRuns(t *testing.T) {
	ping, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "ping.exe"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hand-desktop.exe", "hand-desktop.exe.old"} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			target, window := filepath.Join(bin, "hand.exe"), filepath.Join(bin, name)
			for _, p := range []string{target, window, filepath.Join(bin, "hand.ico")} {
				if err := os.WriteFile(p, ping, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(window, "-n", "60", "127.0.0.1")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			})
			_, err := Run(Options{Target: target, Root: t.TempDir(), OS: "windows",
				Getenv:   func(string) string { return "" },
				Owned:    func(func(string) string) ([]string, string, error) { return nil, "", nil },
				UserPath: func(string, bool) (bool, error) { return false, nil },
			})
			if !errors.Is(err, state.ErrConflict) || !strings.Contains(err.Error(), "end hand-desktop.exe in Task Manager") {
				t.Fatalf("uninstall with %s running = %v", name, err)
			}
			if _, err := os.Stat(filepath.Join(bin, "hand.ico")); err != nil {
				t.Fatalf("a refused uninstall removed a file: %v", err)
			}
		})
	}
}
