package desktop

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

func (a *App) limited() bool {
	return a.Screen == BoardScreen && (len(a.Status.Limits) > 0 || a.Status.ShareFault != "" ||
		slices.ContainsFunc(a.Status.Shares, func(s Share) bool { return s.Held }))
}

func (a *App) limitCards(c *ui.Context, p palette) {
	for _, l := range a.Status.Limits {
		a.limitCard(c, p, l)
	}
	if a.Status.ShareFault != "" {
		ui.Text(c, "The shares cannot be read: "+shownText(a.Status.ShareFault)).FontSize(kit.Body.Size).TextColor(p.wait)
	}
	for _, s := range a.Status.Shares {
		if s.Held {
			a.shareCard(c, p, s)
		}
	}
}

func (a *App) shareLines(c *ui.Context, p palette) {
	open := slices.DeleteFunc(slices.Clone(a.Status.Shares), func(s Share) bool { return s.Held })
	if len(open) == 0 {
		return
	}
	ui.Column(c).Gap(kit.Space4).Label("Shares").Children(func() {
		for _, s := range open {
			ui.Text(c, shareLabel(s.Harness, s.Account)+": "+shareUse(s, a.now())).FontSize(kit.Meta.Size).TextColor(p.neutral)
		}
	})
}

func shareUse(s Share, now time.Time) string {
	switch {
	case !s.Known:
		return "no reading yet, not held"
	case s.Held:
		return fmt.Sprintf("held, %d%% of the week used, %d%% open. %s", s.Used, s.Open, shareOpens(s.Opens, now))
	}
	return fmt.Sprintf("%d%% used, %d%% open today", s.Used, s.Open)
}

func (a *App) shareCard(c *ui.Context, p palette, s Share) {
	label := shareLabel(s.Harness, s.Account)
	ui.Column(c.Key("share:"+s.Harness+":"+s.Account)).Gap(kit.Space4).Padding(kit.Space12, kit.Space16).Radius(kit.RadiusLG).
		Background(p.waitBG).Border(1, p.wait).Label(label + " at your own share").Children(func() {
		ui.Textf(c, "! %s is at your own share", label).FontSize(kit.Body.Size).Bold().TextColor(p.wait)
		ui.Textf(c, "%d%% of the week used, %d%% open. %s", s.Used, s.Open, shareOpens(s.Opens, a.now())).FontSize(kit.Body.Size)
		stopped := "No worker is waiting on it."
		if len(s.Stopped) > 0 {
			stopped = "Stopped: " + strings.Join(s.Stopped, ", ")
		}
		ui.Text(c, stopped).FontSize(kit.Meta.Size).TextColor(p.neutral)
		if s.Spare != "" {
			ui.Text(c, "New workers start on the spare, "+shareLabel(s.Harness, s.Spare)+".").FontSize(kit.Meta.Size).TextColor(p.neutral)
		}
	})
}

func shareOpens(opens string, now time.Time) string {
	t, ok := parseAt(opens)
	if !ok {
		return "Opening time unknown"
	}
	return "Opens " + atAndSpan(t, now)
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
	return "Resets " + atAndSpan(t, now)
}

func atAndSpan(t, now time.Time) string {
	d := t.Sub(now).Round(time.Minute)
	if d <= 0 {
		return t.Format("Jan 2, 15:04")
	}
	return t.Format("Jan 2, 15:04") + " (in " + spanOf(d) + ")"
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
