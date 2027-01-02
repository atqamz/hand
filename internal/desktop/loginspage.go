package desktop

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	loginsEvery = 30 * time.Second
	loginsWait  = 2 * time.Minute
)

type loginsState struct {
	data     Logins
	loaded   bool
	manage   bool
	machines bool
	fills    bool
	offer    *fillOffer
	signsFar bool
	far      map[string]*machineLogins
	err      string
	busy     bool
	gen      int
	tick     int
	runs     map[string]loginRun
	notice   string
	failed   map[string]string
	adding   bool
	harness  string
	name     string
	machine  string
	writing  bool
	removing string
	picks    map[string]*string
	focus    string
}

func (a *App) resetLogins() {
	a.li = loginsState{gen: a.li.gen + 1, harness: "claude", runs: a.li.runs}
	switch run := a.loginRun(); run.Verb {
	case loginAdd:
		a.li.adding, a.li.harness, a.li.name, a.li.machine = true, run.Harness, run.Account, run.Machine
	case loginRemove:
		a.li.removing = run.key
	}
}

func (a *App) openLogins() {
	was := a.li
	a.resetLogins()
	a.li.data, a.li.loaded, a.li.manage, a.si.focus = was.data, was.loaded, was.manage, a.si.now != nil
	a.li.machines, a.li.far = was.machines, was.far
	a.li.fills, a.li.offer = was.fills, was.offer
	for _, far := range a.li.far {
		far.fresh = false
	}
	a.loadLogins()
}

func (a *App) loadLogins() {
	if a.Model == nil || a.Fleet.ID == "" || a.remoteFleet() || a.li.busy || a.li.loaded && a.loginRun().key != "" {
		return
	}
	read, fleet := a.Model, a.Fleet.ID
	a.li.gen++
	gen, signInGen := a.li.gen, a.si.gen
	a.li.busy = true
	a.offThreadFor(loginsWait, func(ctx context.Context) func() {
		features, err := loginsFeatures(ctx, read, fleet)
		var got Logins
		var open *SignIn
		if err == nil {
			got, err = read.Logins(ctx, fleet)
		}
		if slices.Contains(features, "account_sign_in") {
			open, _ = read.SignIn(ctx, fleet, 0)
		}
		return func() {
			if a.Fleet.ID != fleet || a.li.gen != gen {
				return
			}
			a.li.busy = false
			if features != nil {
				a.li.manage, a.si.can = slices.Contains(features, "accounts_manage"), slices.Contains(features, "account_sign_in")
				a.li.machines, a.li.signsFar = slices.Contains(features, "runner_accounts"), slices.Contains(features, "runner_sign_in")
				a.li.fills = slices.Contains(features, "account_fill")
			}
			if open != nil && open.Running && a.si.now == nil && a.si.gen == signInGen {
				a.showSignIn(open)
			}
			if err != nil {
				a.li.err = skillsFriendly(err)
				return
			}
			a.takeLogins(got)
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

func (a *App) takeLogins(got Logins) {
	a.li.data, a.li.loaded, a.li.err, a.li.picks = got, true, "", nil
	a.closeRemoval("", got.Accounts)
}

func (a *App) accountsScreen(c *ui.Context, k kit.Colors, p palette) {
	if a.si.now != nil {
		a.signInView(c, k, p)
		return
	}
	page := ui.Scroll(c).Key("accounts-scroll").Grow(1).Padding(kit.Space20, a.pageMargin(c), 32).
		TrackScroll(&a.acc.scroll).Focusable().FocusRing(false).Label("Accounts")
	page.Children(func() {
		ui.Column(c).Gap(kit.Space16).Selectable().Children(func() {
			ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Accounts").FontSize(kit.Display.Size).Bold()
				ui.Spacer(c)
				if a.li.manage && !a.li.adding {
					add := kit.ButtonElement(c, k, loginAddButton, "Add account", 0, a.loginRun().key != "")
					a.loginFocus(add, loginAddButton)
					if add.Clicked() {
						a.li.adding, a.li.focus = true, loginName
					}
				}
			})
			if !a.remoteFleet() && !a.acc.old {
				a.loginsSection(c, k, p)
			}
			if a.remoteFleet() || a.acc.old || a.li.loaded || a.li.err != "" {
				a.accountsPage(c, k, p)
			}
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
	if a.li.adding {
		a.loginForm(c, k, p)
	}
	if strings.HasPrefix(a.li.removing, "login@") &&
		!slices.ContainsFunc(a.otherMachines(), func(m Machine) bool { return strings.HasPrefix(a.li.removing, loginPrefix(m.Name)) }) {
		a.li.removing = ""
		a.focusLogin(loginAddButton)
	}
	if run := a.loginRun(); run.Verb == loginRemove && a.li.removing != run.key {
		ui.Text(c, "Hand removes "+accountOn(run.Harness, run.Account, run.Machine)+". This can take a minute.").FontSize(kit.Body.Size).TextColor(p.wait)
	}
	if a.li.notice != "" && a.li.failed[a.li.removing] != a.li.notice {
		ui.Text(c, a.li.notice).FontSize(kit.Body.Size).TextColor(p.wait)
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
				a.loginRow(c, k, p, l, false)
			}
		})
	})
	for _, m := range a.otherMachines() {
		a.machineSection(c, k, p, m)
	}
	a.newWork(c, k, p)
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

func (l Login) key() string { return loginPrefix(l.Machine) + l.Harness + ":" + l.Name }

func (l Login) spare() bool {
	return slices.ContainsFunc(l.Uses, func(u LoginUse) bool { return u.Spare })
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
		out = append(out, "The login Hand uses when no account is chosen.")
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
		out = append(out, "There is no folder at "+shownText(l.Folder)+".")
	}
	if l.Why != "" {
		out = append(out, shownText(l.Why))
	}
	return strings.Join(out, " ")
}

func (a *App) loginRow(c *ui.Context, k kit.Colors, p palette, l Login, away bool) {
	key, name, who := l.key(), shareLabel(l.Harness, l.Name), l.who()
	signs := a.signsIn(l.Machine)
	ui.Column(c.Key(key)).Gap(kit.Space8).Padding(kit.Space10, 0).
		BorderWidth(0, 0, 1, 0).BorderColor(p.line).Label("account " + who).Children(func() {
		ui.Row(c).Gap(kit.Space12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(kit.Space2).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, name).FontSize(kit.Body.Size).Bold().SingleLine().Ellipsis("…").Tooltip(name)
				ui.Text(c, l.about()).FontSize(kit.Meta.Size).TextColor(p.neutral)
			})
			sign, word := l.sign()
			tone := kit.SignColor(k, sign)
			ui.Row(c).Gap(kit.Space4).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Icon(c, kit.Sign(sign, 16)).TextColor(tone)
				ui.Text(c, word).FontSize(kit.Meta.Size).Bold().TextColor(tone).SingleLine()
			})
			if l.Name == "default" || l.Unlisted || away {
				if strings.HasPrefix(a.li.focus, key+":") {
					a.li.focus = ""
					a.focusLogin(loginAddButton)
				}
				ui.Box(c).Size(kit.Control, kit.Control).Shrink(0)
				return
			}
			busy := a.loginRun().key != "" || a.si.starting != ""
			offered := a.li.offer != nil && a.li.offer.key == key && a.li.offer.next == fillThenSignIn
			if signs && !offered && (l.signedOut() || a.si.starting == key) {
				text := "Sign in"
				if a.si.starting == key {
					text = "Starting…"
				}
				in := kit.ButtonElement(c, k, key+":sign-in", text, 0, busy).Label(text + " to " + who)
				a.loginFocus(in, key+":sign-in")
				if in.Clicked() {
					a.startSignIn(l.Harness, l.Name, l.Machine)
				}
			}
			if !a.li.manage && (!signs || l.signedOut()) {
				ui.Box(c).Size(kit.Control, kit.Control).Shrink(0)
				return
			}
			more := ui.ButtonBase(c.Key(key+":more")).Size(kit.Control, kit.Control).Radius(kit.RadiusMD).Shrink(0).
				Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("More for " + who)
			more.Children(func() { ui.Icon(c, kit.Icon("more")).TextColor(k.Muted) })
			a.loginFocus(more, key+":more")
			if !signs || !l.signedOut() {
				a.loginFocus(more, key+":sign-in")
			}
			more.PopoverMenuButton(func(m *ui.Menu) {
				if signs && !l.signedOut() && m.Item("Sign in again").Disabled(busy).Chosen() {
					a.startSignIn(l.Harness, l.Name, l.Machine)
				}
				if a.li.manage && m.Item("Remove…").Disabled(busy).Chosen() {
					delete(a.li.failed, key)
					if a.li.offer != nil && a.li.offer.key == key {
						a.li.offer = nil
					}
					a.li.removing, a.li.focus = key, loginKeep
				}
			})
		})
		if a.li.removing == key {
			a.loginRemoval(c, k, p, key, l, away)
			return
		}
		if why := a.li.failed[key]; why != "" {
			ui.Text(c, why).FontSize(kit.Meta.Size).TextColor(p.fail)
		}
		if o := a.li.offer; o != nil && o.key == key {
			a.fillPanel(c, k, p, o)
		} else {
			a.lacksLine(c, k, p, l)
		}
	})
}
