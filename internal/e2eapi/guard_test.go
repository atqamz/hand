package e2eapi_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func guardBase(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	if fleetHomeError("E2E_TMP", base) == nil {
		return base
	}
	if runtime.GOOS == "windows" {
		t.Fatalf("the test temp folder %s is inside a fleet home", base)
	}
	d, err := os.MkdirTemp("/tmp", "hand-guard-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	if err := fleetHomeError("E2E_TMP", d); err != nil {
		t.Fatalf("the fallback temp folder %s is inside a fleet home: %v", d, err)
	}
	return d
}

func TestRefuseFleetHome(t *testing.T) {
	base := guardBase(t)
	fleet := filepath.Join(base, "fleet")
	if err := os.MkdirAll(filepath.Join(fleet, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fleet, "hand.db"), []byte("not a real database\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(base, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, variable, value string
		refuse                bool
	}{
		{"E2E_TMP is the fleet home", "E2E_TMP", fleet, true},
		{"E2E_TMP is a subfolder of the fleet home", "E2E_TMP", filepath.Join(fleet, "nested"), true},
		{"E2E_TMP is a missing subfolder of the fleet home", "E2E_TMP", filepath.Join(fleet, "missing", "deeper"), true},
		{"E2E_DIST is inside the fleet home", "E2E_DIST", filepath.Join(fleet, "nested"), true},
		{"HAND_HOME is the fleet home", "HAND_HOME", fleet, true},
		{"HAND_HOME is a subfolder of the fleet home", "HAND_HOME", filepath.Join(fleet, "nested"), true},
		{"E2E_TMP is a normal temp folder", "E2E_TMP", filepath.Join(plain, "work"), false},
		{"HAND_HOME is a normal temp folder", "HAND_HOME", filepath.Join(plain, "home"), false},
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(fleet, link); err == nil {
		cases = append(cases, struct {
			name, variable, value string
			refuse                bool
		}{"E2E_TMP follows a symlink into the fleet home", "E2E_TMP", filepath.Join(link, "nested"), true})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := fleetHomeError(tc.variable, tc.value)
			if !tc.refuse {
				if err != nil {
					t.Fatalf("fleetHomeError(%s, %s) = %v, want nil", tc.variable, tc.value, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("fleetHomeError(%s, %s) = nil, want a refusal", tc.variable, tc.value)
			}
			msg := err.Error()
			for _, want := range []string{tc.variable, tc.value, "fleet home", "hand.db"} {
				if !strings.Contains(msg, want) {
					t.Fatalf("fleetHomeError(%s, %s) = %q, want it to name %q", tc.variable, tc.value, msg, want)
				}
			}
		})
	}
}
