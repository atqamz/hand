package desktop

import (
	"os"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const newerDesktop = "A newer Hand Desktop is installed; close and open the window."

type selfWatch struct {
	path string
	info os.FileInfo
}

func (a *App) WatchExecutable(path string) {
	if path == "" {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	info, err := f.Stat()
	f.Close()
	if err != nil {
		return
	}
	a.self = selfWatch{path: path, info: info}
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

func (a *App) installedNotice(c *ui.Context, p palette) {
	if !a.newerInstalled() {
		return
	}
	ui.Row(c).FillWidth().Padding(kit.Space8, kit.Space16).Background(p.waitBG).
		BorderWidth(0, 0, 1, 0).BorderColor(p.wait).AlignItems(ui.Center).Children(func() {
		ui.Text(c, newerDesktop).FontSize(kit.Meta.Size).TextColor(p.wait)
	})
}
