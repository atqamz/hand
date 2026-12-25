package desktop_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop"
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

func TestTheWindowNoticesAReplacementOfAnUnreadableExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod does not remove read access on Windows")
	}
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			exe, next := executableFixture(t)
			if err := os.Chmod(exe, 0o111); err != nil {
				t.Fatal(err)
			}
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

func TestTheInstalledNoticeAppearsWithoutABoardRedraw(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			exe, next := executableFixture(t)
			app := newApp(t, goldenFixture(t))
			app.Model = nil
			app.WatchExecutable(exe)
			clock := newFakeClock()
			app.Clock = clock
			app.StartRefresh()
			if got := clock.delay(); got != desktop.InstalledRefresh {
				t.Fatalf("installed check delay = %v, want %v", got, desktop.InstalledRefresh)
			}
			tt := sized(t, app, 1100, 760, dark)
			tt.Frame()
			mustNotText(t, tt, newerDesktopLine)
			replaceExecutable(t, exe, next)
			clock.Advance(desktop.InstalledRefresh)
			tt.Frame()
			mustText(t, tt, newerDesktopLine)
			if fired := clock.Advance(time.Minute); fired != 0 {
				t.Fatalf("fired %d installed checks after the notice appeared", fired)
			}
		})
	}
}

func TestCloseStopsTheInstalledCheck(t *testing.T) {
	exe, _ := executableFixture(t)
	app := newApp(t, goldenFixture(t))
	app.Model = nil
	app.WatchExecutable(exe)
	clock := newFakeClock()
	app.Clock = clock
	app.StartRefresh()
	app.Close()
	if fired := clock.Advance(time.Minute); fired != 0 {
		t.Fatalf("fired %d installed checks after Close", fired)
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
