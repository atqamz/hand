package desktop

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

func (a *App) limitCards(c *ui.Context, p palette) {
	if a.Screen != BoardScreen {
		return
	}
	for _, l := range a.Status.Limits {
		a.limitCard(c, p, l)
	}
}

func (a *App) limitCard(c *ui.Context, p palette, l Limit) {
	label := accountLabel(l.Harness, l.Account)
	next := "New starts on " + label + " are refused until then. Another harness works."
	if l.Account != "" && l.Account != "default" {
		next = "New starts on " + label + " are refused until then. Your other accounts and harnesses still work."
	}
	ui.Column(c.Key("limit:"+l.Harness+":"+l.Provider+":"+l.Account)).Gap(kit.Space4).Padding(kit.Space12, kit.Space16).Radius(10).
		Background(p.waitBG).Border(1, p.wait).Label(label + " usage limit").Children(func() {
		ui.Textf(c, "! %s is at its usage limit", label).FontSize(kit.Body.Size).Bold().TextColor(p.wait)
		ui.Text(c, limitReset(l.Until, a.now())).FontSize(kit.Body.Size)
		if len(l.Stopped) > 0 {
			ui.Text(c, "Stopped: "+strings.Join(l.Stopped, ", ")).FontSize(kit.Meta.Size).TextColor(p.neutral)
		} else {
			ui.Text(c, "No attempt or supervisor is waiting on it.").FontSize(kit.Meta.Size).TextColor(p.neutral)
		}
		ui.Text(c, next).FontSize(kit.Meta.Size).TextColor(p.neutral)
	})
}

func limitReset(until string, now time.Time) string {
	t, ok := parseAt(until)
	if !ok {
		return "Reset unknown. Held for an hour."
	}
	d := t.Sub(now).Round(time.Minute)
	if d <= 0 {
		return "Resets " + t.Format("Jan 2, 15:04")
	}
	return "Resets " + t.Format("Jan 2, 15:04") + " (in " + spanOf(d) + ")"
}

func spanOf(d time.Duration) string {
	h, m := int(d.Hours()), int(d.Minutes())%60
	switch {
	case h == 0:
		return fmt.Sprintf("%dm", m)
	case m == 0:
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh%dm", h, m)
}
