package desktop

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	loginsEvery = 30 * time.Second
	loginsWait  = 90 * time.Second
)

type loginsState struct {
	data   Logins
	loaded bool
	old    bool
	err    string
	busy   bool
	gen    int
	tick   int
}

func (a *App) resetLogins() {
	a.li = loginsState{gen: a.li.gen + 1}
}

func (a *App) openLogins() {
	a.resetLogins()
	a.loadLogins()
}

func (a *App) loadLogins() {
	if a.Model == nil || a.Fleet.ID == "" || a.remoteFleet() || a.li.busy {
		return
	}
	read, fleet := a.Model, a.Fleet.ID
	a.li.gen++
	gen := a.li.gen
	a.li.busy = true
	a.offThreadFor(loginsWait, func(ctx context.Context) func() {
		err := loginsFeature(ctx, read, fleet)
		var got Logins
		if err == nil {
			got, err = read.Logins(ctx, fleet)
		}
		return func() {
			if a.Fleet.ID != fleet || a.li.gen != gen {
				return
			}
			a.li.busy = false
			a.li.old = errors.Is(err, errNoLogins)
			if err != nil {
				a.li.err = skillsFriendly(err)
				return
			}
			a.li.data, a.li.loaded, a.li.err = got, true, ""
		}
	})
}

func (a *App) pollLogins() {
	if a.li.busy {
		return
	}
	a.li.tick++
	if a.li.tick%a.phoneEvery(loginsEvery) == 0 {
		a.loadLogins()
	}
}

func harnessName(h string) string {
	if h == "codex" {
		return "Codex"
	}
	return "Claude"
}

func (a *App) accountsScreen(c *ui.Context, k kit.Colors, p palette) {
	page := ui.Scroll(c).Key("accounts-scroll").Grow(1).Padding(kit.Space20, a.pageMargin(c), 32).
		TrackScroll(&a.acc.scroll).Focusable().FocusRing(false).Label("Accounts")
	page.Children(func() {
		ui.Column(c).Gap(kit.Space16).Selectable().Children(func() {
			ui.Text(c, "Accounts").FontSize(kit.Display.Size).Bold()
			if !a.remoteFleet() && !a.acc.old {
				a.loginsSection(c, k, p)
			}
			a.accountsPage(c, k, p)
		})
	})
}

func (a *App) loginsSection(c *ui.Context, k kit.Colors, p palette) {
	d := a.li.data
	switch {
	case !a.li.loaded && !a.li.busy && a.li.err == "":
		a.loadLogins()
	case !a.li.loaded && a.li.err != "":
		if a.acc.err == "" {
			ui.Text(c, "The sign-ins could not be read: "+a.li.err).FontSize(kit.Meta.Size).TextColor(p.wait)
		}
		return
	}
	if !a.li.loaded {
		ui.Text(c, "Reading the sign-ins…").FontSize(kit.Meta.Size).TextColor(p.neutral)
		return
	}
	if a.li.err != "" && a.acc.err == "" {
		ui.Text(c, "Stale · "+a.li.err).FontSize(kit.Meta.Size).TextColor(p.wait)
	}
	if d.Problem != "" && d.Problem != a.acc.data.Problem {
		ui.Text(c, shownText(d.Problem)).FontSize(kit.Body.Size).TextColor(p.fail)
	}
	ui.Column(c).Gap(kit.Space8).Label("Accounts of this computer").Children(func() {
		ui.Text(c, "This computer").FontSize(kit.Heading.Size).Bold()
		ui.Column(c).Gap(0).BorderWidth(1, 0, 0, 0).BorderColor(p.line).Children(func() {
			for _, l := range d.Accounts {
				a.loginRow(c, k, p, l)
			}
		})
		if slices.ContainsFunc(d.Accounts, func(l Login) bool { return l.signedOut() }) {
			ui.Text(c, "To sign in, run `hand account` in a terminal. It prints the command for each account that is not signed in.").
				FontSize(kit.Meta.Size).TextColor(p.neutral)
		}
	})
}

func (l Login) signedOut() bool { return l.State == "not signed in" || l.State == "no folder" }

func (l Login) sign() (string, string) {
	switch {
	case l.Unlisted:
		return kit.SignWait, "not listed"
	case l.State == "ok":
		return kit.SignDone, "signed in"
	case l.signedOut():
		return kit.SignIdle, "not signed in"
	case l.State == "unknown":
		return kit.SignWait, "not known"
	}
	return kit.SignIdle, shownText(l.State)
}

func (l Login) about() string {
	var by, spare []string
	for _, u := range l.Uses {
		fleet := "fleet " + shownText(u.Fleet)
		switch {
		case u.Spare:
			spare = append(spare, fleet)
		case u.Project != "":
			by = append(by, "project "+shownText(u.Project)+" of "+fleet)
		default:
			by = append(by, fleet)
		}
	}
	var out []string
	if l.Name == "default" {
		out = append(out, "Your own login, as in a terminal.")
	}
	if len(by) > 0 {
		out = append(out, "Used by "+strings.Join(by, ", ")+".")
	}
	if len(spare) > 0 {
		out = append(out, "The spare account of "+strings.Join(spare, ", ")+".")
	}
	if len(l.Uses) == 0 {
		out = append(out, "Not used.")
	}
	if l.Unlisted {
		out = append(out, "accounts.json does not list it, so new work on it is refused.")
	}
	if l.State == "no folder" {
		out = append(out, "The folder "+shownText(l.Folder)+" does not exist yet.")
	}
	if l.Why != "" {
		out = append(out, shownText(l.Why))
	}
	return strings.Join(out, " ")
}

func (a *App) loginRow(c *ui.Context, k kit.Colors, p palette, l Login) {
	name := shownText(l.Name)
	who := harnessName(l.Harness) + " " + name
	ui.Column(c.Key("login:"+l.Harness+":"+l.Name)).Padding(kit.Space10, 0).
		BorderWidth(0, 0, 1, 0).BorderColor(p.line).Label("account " + who).Children(func() {
		ui.Row(c).Gap(kit.Space12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(kit.Space2).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).Gap(kit.Space8).AlignItems(ui.Baseline).Children(func() {
					ui.Text(c, harnessName(l.Harness)).FontSize(kit.Body.Size).TextColor(p.neutral).SingleLine().Shrink(0)
					ui.Text(c, name).FontSize(kit.Body.Size).Bold().SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
				})
				ui.Text(c, l.about()).FontSize(kit.Meta.Size).TextColor(p.neutral)
			})
			sign, word := l.sign()
			tone := kit.SignColor(k, sign)
			ui.Row(c).Gap(kit.Space4).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Icon(c, kit.Sign(sign, 16)).TextColor(tone)
				ui.Text(c, word).FontSize(kit.Meta.Size).Bold().TextColor(tone).SingleLine()
			})
		})
	})
}
