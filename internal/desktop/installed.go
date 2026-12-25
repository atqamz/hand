package desktop

import (
	"os"
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	newerDesktop     = "A newer Hand Desktop is installed; close and open the window."
	installedRefresh = 5 * time.Second
)

type selfWatch struct {
	path string
	info os.FileInfo
}

func (a *App) WatchSelf() {
	path, err := os.Executable()
	if err != nil || path == "" {
		return
	}
	src := path
	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/proc/self/exe"); err == nil {
			src = "/proc/self/exe"
		}
	}
	a.watchExecutable(path, src)
}

func (a *App) WatchExecutable(path string) {
	if path == "" {
		return
	}
	a.watchExecutable(path, path)
}

func (a *App) watchExecutable(path, src string) {
	info, err := executableInfo(path, src)
	if err != nil {
		return
	}
	a.self = selfWatch{path: path, info: info}
	a.armInstalled()
}

func executableInfo(path, src string) (os.FileInfo, error) {
	f, err := os.Open(src)
	if err == nil {
		info, serr := f.Stat()
		f.Close()
		if serr == nil {
			return info, nil
		}
	}
	return os.Stat(path)
}

func (a *App) newerInstalled() bool {
	if a.installed {
		return true
	}
	if a.self.path == "" || a.self.info == nil {
		return false
	}
	info, err := os.Stat(a.self.path)
	if err == nil && !os.SameFile(a.self.info, info) {
		a.installed = true
	}
	return a.installed
}

func (a *App) armInstalled() {
	if a.installedTimer != nil || a.closed || !a.polling || a.installed || a.self.path == "" || (a.Clock == nil && a.Post == nil) {
		return
	}
	gen := a.installedGen
	a.installedTimer = a.clock().After(installedRefresh, func() { a.installedAt(gen) })
}

func (a *App) installedAt(gen int) {
	if post := a.Post; post != nil {
		post(func() { a.installedOnce(gen) })
		return
	}
	a.installedOnce(gen)
}

func (a *App) installedOnce(gen int) {
	if gen != a.installedGen || a.closed {
		return
	}
	a.installedTimer = nil
	if a.newerInstalled() {
		return
	}
	a.armInstalled()
}

func (a *App) resetInstalled() {
	a.installedGen++
	if a.installedTimer != nil {
		a.installedTimer()
		a.installedTimer = nil
	}
}

func (a *App) installedNotice(c *ui.Context, p palette) {
	if !a.newerInstalled() {
		return
	}
	ui.Row(c).FillWidth().Padding(kit.Space8, kit.Space16).Background(p.waitBG).
		BorderWidth(0, 0, 1, 0).BorderColor(p.wait).AlignItems(ui.Center).Children(func() {
		ui.Text(c, newerDesktop).FontSize(kit.Meta.Size).TextColor(p.wait)
	})
}
