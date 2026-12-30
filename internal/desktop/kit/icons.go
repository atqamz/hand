package kit

import (
	"embed"
	"io/fs"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

//go:embed icons
var iconFiles embed.FS

var icons = func() map[string]*ui.SVG {
	names, err := fs.Glob(iconFiles, "icons/*.svg")
	if err != nil {
		panic(err)
	}
	m := make(map[string]*ui.SVG, len(names))
	for _, file := range names {
		data, err := iconFiles.ReadFile(file)
		if err != nil {
			panic(err)
		}
		m[strings.TrimSuffix(strings.TrimPrefix(file, "icons/"), ".svg")] = ui.MustParseSVG(data)
	}
	return m
}()

func drawn(name string, size int) *ui.SVG {
	return icons[name+"-"+strconv.Itoa(size)]
}

func Icon(name string) *ui.SVG {
	if i := drawn(name, 16); i != nil {
		return i
	}
	if i := drawn(name, 20); i != nil {
		return i
	}
	panic("kit: no icon " + name)
}

const (
	SignBlocked  = "blocked"
	SignFailed   = "failed"
	SignDecision = "decision"
	SignReport   = "report"
	SignWorking  = "working"
	SignDone     = "done"
	SignIdle     = "idle"
	SignNosup    = "nosup"
	SignWait     = "wait"
)

func Sign(name string, size int) *ui.SVG {
	i := drawn(name, size)
	if i == nil {
		panic("kit: no sign " + name + " at " + strconv.Itoa(size))
	}
	return i
}

func SignColor(k Colors, name string) ui.Color {
	switch name {
	case SignBlocked, SignFailed, SignNosup:
		return k.SignFail
	case SignDecision:
		return k.SignDecision
	case SignReport:
		return k.SignReport
	case SignWait:
		return k.Wait
	case SignWorking:
		return k.SignWorking
	case SignDone:
		return k.SignDone
	}
	return k.SignIdle
}
