package desktop_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const newerDesktopLine = "A newer Hand Desktop is installed; close and open the window."

func executableFixture(t *testing.T) (path, next string) {
	t.Helper()
	dir := t.TempDir()
	path = filepath.Join(dir, "hand-desktop")
	if err := os.WriteFile(path, []byte("old build"), 0o755); err != nil {
		t.Fatal(err)
	}
	next = filepath.Join(dir, "hand-desktop.next")
	if err := os.WriteFile(next, []byte("new build"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, next
}

func replaceExecutable(t *testing.T, path, next string) {
	t.Helper()
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
}

func TestTheWindowSaysWhenANewerDesktopIsInstalled(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			exe, next := executableFixture(t)
			app := newApp(t, goldenFixture(t))
			app.WatchExecutable(exe)
			tt := sized(t, app, 1100, 760, dark)
			tt.Frame()
			mustNotText(t, tt, newerDesktopLine)
			replaceExecutable(t, exe, next)
			tt.Frame()
			mustText(t, tt, newerDesktopLine)
		})
	}
}

func TestScenesNewerDesktopInstalled(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			exe, next := executableFixture(t)
			app := newApp(t, goldenFixture(t))
			app.Now = func() time.Time { return time.Date(2026, 11, 1, 14, 32, 0, 0, time.UTC) }
			app.WatchExecutable(exe)
			replaceExecutable(t, exe, next)
			tt := sized(t, app, 1100, 760, dark)
			tt.Frame()
			mustText(t, tt, newerDesktopLine)
			shotSized(t, tt, "158-desktop-newer-1100x760-"+theme(dark), 1100, 760)
		})
	}
}
