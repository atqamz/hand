package desktop

import (
	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

func prWords(pr PR) (checks, tone string) {
	switch pr.Checks {
	case "green":
		return "checks green", "pass"
	case "red":
		return "checks red", "fail"
	case "running":
		return "checks running", "wait"
	}
	return "no checks reported", "neutral"
}

func (a *App) prLine(c *ui.Context, p palette, pr *PR) {
	if pr == nil {
		return
	}
	checks, tone := prWords(*pr)
	bg, fg := toneColors(tone, p)
	ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "Merge approval for "+shownText(pr.Commit)).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.neutral)
		ui.Badge(c, checks).Background(bg).TextColor(fg)
		if pr.Override {
			ui.Badge(c, "override").Background(p.waitBG).TextColor(p.wait)
		}
	})
}
