package desktop

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	loginAddButton = "login-add"
	loginName      = "login-name"
	loginKeep      = "login-keep"
)

type loginRun struct {
	key string
	LoginChange
}

func (a *App) loginRun() loginRun { return a.li.runs[a.Fleet.ID] }

func harnessName(h string) string {
	if h == "codex" {
		return "Codex"
	}
	return "Claude"
}

func (a *App) runLogins(key string, ch LoginChange) {
	if a.Model == nil || a.Fleet.ID == "" || a.loginRun().key != "" {
		return
	}
	read, fleet, fleetName := a.Model, a.Fleet.ID, a.Fleet.Name
	a.li.gen++
	a.li.runs = withEntry(a.li.runs, fleet, loginRun{key, ch})
	if ch.Machine == "" {
		a.li.busy = false
	} else {
		far := a.machineLogins(ch.Machine)
		far.gen++
		far.busy = false
	}
	a.li.notice = ""
	delete(a.li.failed, key)
	a.offThreadFor(loginsWait, func(ctx context.Context) func() {
		got, err := read.LoginsRun(ctx, fleet, ch)
		return func() {
			delete(a.li.runs, fleet)
			here := a.Fleet.ID == fleet
			applied, refused, why := changeResult(err)
			if !applied && !(here && a.Screen == AccountsScreen) {
				what := "The list of accounts"
				if ch.Verb == loginDefault {
					what = "The account for new work"
				}
				if ch.Machine != "" {
					what += " of " + shownText(ch.Machine)
				}
				a.accountsNotice(what, key, why, refused, fleet, fleetName)
			}
			if !here {
				return
			}
			a.li.gen++
			a.li.busy, a.li.picks = false, nil
			if ch.Machine != "" {
				a.machineLogins(ch.Machine).fresh = false
			}
			if !applied {
				if ch.Verb == loginRemove {
					a.li.removing = key
					if !refused {
						a.li.notice = why
					}
				}
				a.li.failed = withEntry(a.li.failed, key, why)
				a.acc.say = why
				a.focusLogin(key)
				a.loadLogins()
				return
			}
			switch ch.Verb {
			case loginAdd:
				a.focusLogin(loginAddButton)
				a.li.adding, a.li.name, a.li.machine = false, "", ""
				if a.li.fills && ch.Machine != "" {
					a.li.notice = "To give it what your own folder there has, run `hand account fill " + ch.Harness + " " + shownText(ch.Account) + "` on " + shownText(ch.Machine) + "."
				}
			case loginRemove:
				a.li.removing = ""
				a.focusLogin(loginAddButton)
			default:
				a.focusLogin(key)
			}
			if err != nil {
				a.li.notice, a.acc.say = changeUnread, changeUnread
				a.loadLogins()
			} else {
				a.showReceipt(got.Receipt, got.Warn, "accounts:"+key)
				if len(got.Accounts) > 0 && ch.Machine != "" {
					a.takeMachine(ch.Machine, got)
				} else if len(got.Accounts) > 0 {
					a.takeLogins(got)
				}
				a.loadLogins()
			}
			a.loadAccounts()
			switch {
			case ch.Verb != loginAdd:
			case a.li.fills && ch.Machine == "":
				o := &fillOffer{key: Login{Harness: ch.Harness, Name: ch.Account}.key(), harness: ch.Harness, account: ch.Account}
				if a.signsIn("") {
					o.next = fillThenSignIn
				}
				a.openFill(o)
			case a.signsIn(ch.Machine):
				a.startSignIn(ch.Harness, ch.Account, ch.Machine)
			}
		}
	})
}

func (a *App) focusLogin(key string) {
	if !a.writingElsewhere() || a.li.adding && a.li.writing {
		a.li.focus = key
	}
}

func (a *App) loginFocus(el ui.Element, key string) {
	if a.li.focus == key {
		el.Focus()
		a.li.focus = ""
	}
}

func (a *App) loginRemoval(c *ui.Context, k kit.Colors, p palette, key string, l Login, away bool) {
	run, ask := a.loginRun(), "Remove "+l.who()+" from Hand?"
	busy := run.key != ""
	ui.Column(c).Gap(kit.Space8).Padding(kit.Space12).Radius(kit.RadiusLG).Background(p.waitBG).Border(1, p.wait).
		Label(ask).Children(func() {
		folder := shownText(l.Folder)
		if l.Machine != "" {
			folder += " on " + shownText(l.Machine)
		}
		say := "Hand forgets the name. The folder " + folder + " stays, and its login too unless you sign out."
		if l.spare() {
			say += " The spare account is then off."
		}
		ui.Text(c, ask).FontSize(kit.Body.Size).Bold()
		ui.Text(c, say).FontSize(kit.Meta.Size)
		if why := a.li.failed[key]; why != "" {
			ui.Text(c, why).FontSize(kit.Body.Size).TextColor(p.fail)
		}
		out, remove := "Sign out and remove", "Remove"
		if run.key == key && run.SignOut {
			out = "Signing out…"
			ui.Text(c, "Hand signs the account out. This can take a minute.").FontSize(kit.Meta.Size).TextColor(p.neutral)
		} else if run.key == key {
			remove = "Removing…"
		}
		ui.Row(c).Gap(kit.Space8).Wrap().Children(func() {
			keep := kit.ButtonElement(c, k, loginKeep, "Keep", 0, busy)
			a.loginFocus(keep, loginKeep)
			a.loginFocus(keep, key)
			if keep.Clicked() {
				a.li.removing, a.li.focus = "", key+":more"
				delete(a.li.failed, key)
			}
			change := LoginChange{Verb: loginRemove, Harness: l.Harness, Account: l.Name, Machine: l.Machine}
			if kit.Button(c, k, "login-out", out, 0, busy || away) {
				change.SignOut = true
				a.runLogins(key, change)
			}
			if kit.Button(c, k, "login-remove", remove, 0, busy || away) {
				a.runLogins(key, change)
			}
		})
	})
}

func (a *App) loginForm(c *ui.Context, k kit.Colors, p palette) {
	busy, why := a.loginRun().key != "", a.li.failed[loginName]
	ui.Column(c).Gap(kit.Space12).Padding(kit.Space12).Radius(kit.RadiusLG).Border(1, p.line).
		Label("Add account").Children(func() {
		submit := false
		ui.Row(c).Gap(kit.Space8).Wrap().Children(func() {
			kit.SelectLabel(c, k, "For", &a.li.harness, []kit.Option{{Value: "claude", Label: "Claude"}, {Value: "codex", Label: "Codex"}}).
				Label("Account for " + harnessName(a.li.harness)).MinWidth(130)
			if places := a.loginPlaces(); len(places) > 1 {
				place := places[slices.IndexFunc(places, func(o kit.Option) bool { return o.Value == a.li.machine })].Label
				kit.SelectLabel(c, k, "On", &a.li.machine, places).Label("Computer of the account: " + place).MinWidth(150)
			}
			line := k.LineStrong
			if why != "" {
				line = p.fail
			}
			ui.Row(c).Height(kit.Control).Grow(1).MinWidth(220).Padding(0, kit.Space10).Gap(kit.Space8).Radius(kit.RadiusMD).
				Border(1, line).Background(k.BG).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Name").FontSize(kit.Meta.Size).Bold().TextColor(k.Muted).Shrink(0)
				in := ui.TextInput(c.Key(loginName), &a.li.name).Grow(1).MinWidth(0).FontSize(kit.Body.Size).
					BorderWidth(0, 0, 0, 0).Background(ui.Transparent).Padding(0).Label("Name of the account")
				if why != "" {
					in.Error(why)
				}
				a.loginFocus(in, loginName)
				submit = in.Submitted()
				a.trackField(in)
				a.li.writing = in.FocusWithin()
			})
		})
		if why != "" {
			ui.Text(c, why).FontSize(kit.Meta.Size).TextColor(p.fail)
		}
		name, where, there := strings.TrimSpace(a.li.name), "", ""
		if a.li.machine != "" {
			where, there = " on "+shownText(a.li.machine), " there"
		}
		ui.Text(c, "A short name such as work: a–z, 0–9 and -. Hand keeps the account in its own folder"+where+", as accounts/"+a.li.harness+"-"+cmp.Or(shownText(name), "NAME")+
			", and adds it to accounts.json"+there+". A folder that is there already is used as it is.").FontSize(kit.Meta.Size).TextColor(p.neutral)
		ui.Row(c).Gap(kit.Space8).Children(func() {
			text, width := "Add", float32(80)
			if a.signsIn(a.li.machine) {
				text, width = "Add and sign in", 132
			}
			if a.loginRun().key == loginName {
				text = "Adding…"
			}
			off := busy || name == "" || !a.machineReady(a.li.machine)
			if (kit.PrimaryButton(c, k, "login-save", text, width, off) || submit) && !off {
				a.runLogins(loginName, LoginChange{Verb: loginAdd, Harness: a.li.harness, Account: name, Machine: a.li.machine})
			}
			if kit.Button(c, k, "login-cancel", "Cancel", 80, busy) {
				a.li.adding, a.li.name, a.li.machine, a.li.focus = false, "", "", loginAddButton
				delete(a.li.failed, loginName)
			}
		})
	})
}

func (a *App) chosenLogin(project, harness string) string {
	i := slices.IndexFunc(a.li.data.Defaults, func(d LoginChoice) bool { return d.Project == project && d.Harness == harness })
	if i < 0 || project == "" && a.li.data.Defaults[i].Account == "default" {
		return ""
	}
	return a.li.data.Defaults[i].Account
}

func (a *App) loginOptions(project, harness, chosen string) []kit.Option {
	out := []kit.Option{{Value: "", Label: "default"}}
	if project != "" {
		out = []kit.Option{{Value: "", Label: "as the fleet"}, {Value: "default", Label: "default"}}
	}
	for _, l := range a.li.data.Accounts {
		if l.Harness == harness && l.Name != "default" && !l.Unlisted {
			out = append(out, kit.Option{Value: l.Name, Label: shownText(l.Name)})
		}
	}
	if !slices.ContainsFunc(out, func(o kit.Option) bool { return o.Value == chosen }) {
		out = append(out, kit.Option{Value: chosen, Label: shownText(chosen) + " (not listed)"})
	}
	return out
}

func (a *App) newWork(c *ui.Context, k kit.Colors, p palette) {
	ui.Column(c).Gap(kit.Space8).Label("New work uses").Children(func() {
		ui.Text(c, "New work uses").FontSize(kit.Heading.Size).Bold()
		ui.Column(c).Gap(0).BorderWidth(1, 0, 0, 0).BorderColor(p.line).Children(func() {
			for _, project := range append([]string{""}, a.li.data.Projects...) {
				a.newWorkRow(c, k, p, project)
			}
		})
		ui.Text(c, "A worker that runs keeps its account.").FontSize(kit.Meta.Size).TextColor(p.neutral)
	})
}

func (a *App) newWorkRow(c *ui.Context, k kit.Colors, p palette, project string) {
	who := "Fleet " + fleetName(a.Fleet)
	if project != "" {
		who = "Project " + shownText(project)
	}
	ui.Column(c.Key("work:"+project)).Gap(kit.Space4).Padding(kit.Space8, 0).
		BorderWidth(0, 0, 1, 0).BorderColor(p.line).Label(who).Children(func() {
		ui.Text(c, who).FontSize(kit.Body.Size).SingleLine().Ellipsis("…").Tooltip(who)
		ui.Row(c).Gap(kit.Space12).Wrap().Children(func() {
			for _, h := range []string{"claude", "codex"} {
				a.newWorkChoice(c, k, project, h, who)
			}
		})
		for _, h := range []string{"claude", "codex"} {
			key := workKey(project, h)
			if why := a.li.failed[key]; why != "" {
				ui.Text(c, why).FontSize(kit.Meta.Size).TextColor(p.fail)
			}
			if o := a.li.offer; o != nil && o.key == key {
				ui.Text(c, o.who()+" "+lacking(a.lacks(o.harness, o.account))+".").FontSize(kit.Meta.Size).TextColor(p.wait)
				a.fillPanel(c, k, p, o)
			}
		}
	})
}

func workKey(project, harness string) string { return "work:" + harness + ":" + project }

func (a *App) newWorkChoice(c *ui.Context, k kit.Colors, project, harness, who string) {
	key, chosen := workKey(project, harness), a.chosenLogin(project, harness)
	pick := a.li.picks[key]
	if pick == nil {
		pick = new(chosen)
		if o := a.li.offer; o != nil && o.key == key {
			pick = new(o.account)
		}
		a.li.picks = withEntry(a.li.picks, key, pick)
	}
	options := a.loginOptions(project, harness, chosen)
	picked := options[max(0, slices.IndexFunc(options, func(o kit.Option) bool { return o.Value == *pick }))].Label
	filling := a.li.offer != nil && a.li.offer.busy
	sel := kit.SelectLabel(c, k, harnessName(harness), pick, options).Width(190).Shrink(0).Disabled(a.loginRun().key != "" || filling).
		Label(harnessName(harness) + " account of " + who + ": " + picked)
	a.loginFocus(sel, key)
	o := a.li.offer
	offered := o != nil && o.key == key
	switch {
	case *pick == chosen:
		if offered && !o.busy {
			a.li.offer = nil
		}
	case a.loginRun().key != "" || offered && o.account == *pick:
	case len(a.lacks(harness, *pick)) > 0:
		a.openFill(&fillOffer{key: key, harness: harness, account: *pick, project: project, next: fillThenUse})
	default:
		if offered {
			a.li.offer = nil
		}
		a.runLogins(key, LoginChange{Verb: loginDefault, Harness: harness, Account: *pick, Project: project})
	}
}
