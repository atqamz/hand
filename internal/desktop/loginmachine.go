package desktop

import (
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

type machineLogins struct {
	data   Logins
	loaded bool
	fresh  bool
	busy   bool
	gen    int
	err    string
}

func loginPrefix(machine string) string {
	if machine == "" {
		return "login:"
	}
	return "login@" + machine + ":"
}

func (l Login) who() string { return accountOn(l.Harness, l.Name, l.Machine) }

func accountOn(harness, account, machine string) string {
	if machine == "" {
		return shareLabel(harness, account)
	}
	return shareLabel(harness, account) + " on " + shownText(machine)
}

func (m Machine) connected() bool { return m.State == "connected" && !m.NeedsUpdate }

func (a *App) otherMachines() []Machine {
	if len(a.Status.Machines) == 0 {
		return nil
	}
	return a.Status.Machines[1:]
}

func (a *App) signsIn(machine string) bool { return a.si.can && (machine == "" || a.li.signsFar) }

func (a *App) machineReady(name string) bool {
	return name == "" || a.li.machines && slices.ContainsFunc(a.otherMachines(), func(m Machine) bool { return m.Name == name && m.connected() })
}

func (a *App) machineLogins(name string) *machineLogins {
	if a.li.far[name] == nil {
		a.li.far = withEntry(a.li.far, name, &machineLogins{})
	}
	return a.li.far[name]
}

func (a *App) loadMachine(name string) {
	far := a.machineLogins(name)
	if a.Model == nil || a.Fleet.ID == "" || far.busy || a.loginRun().Machine == name {
		return
	}
	read, fleet := a.Model, a.Fleet.ID
	far.gen++
	gen := far.gen
	far.busy, far.fresh = true, true
	a.offThreadFor(loginsWait, func(ctx context.Context) func() {
		got, err := read.LoginsRun(ctx, fleet, LoginChange{Verb: loginCheck, Machine: name})
		return func() {
			if a.Fleet.ID != fleet || a.li.far[name] != far || far.gen != gen {
				return
			}
			far.busy = false
			if err != nil {
				far.err = skillsFriendly(err)
				return
			}
			a.takeMachine(name, got)
		}
	})
}

func (a *App) takeMachine(name string, got Logins) {
	far := a.machineLogins(name)
	for i := range got.Accounts {
		got.Accounts[i].Machine = name
	}
	far.data, far.loaded, far.fresh, far.err = got, true, true, ""
	a.closeRemoval(name, got.Accounts)
}

func (a *App) closeRemoval(machine string, accounts []Login) {
	if strings.HasPrefix(a.li.removing, loginPrefix(machine)) &&
		!slices.ContainsFunc(accounts, func(l Login) bool { return !l.Unlisted && l.key() == a.li.removing }) {
		a.li.removing = ""
		a.focusLogin(loginAddButton)
	}
}

func (a *App) machineState(m Machine) (string, string) {
	switch {
	case m.NeedsUpdate:
		return "needs update", "It runs another version of Hand. Update Hand on it, then its accounts show here."
	case m.State == "unreachable":
		word := "away"
		if since := m.since(a.now()); since != "" {
			word += " since " + since
		}
		return word, "Its accounts can be changed when it is connected again."
	case !m.connected():
		return "not connected", "Start `hand runner run` on it, then its accounts show here."
	case !a.li.machines:
		return "connected", "This board does not show the accounts of another machine; update hand and restart the board."
	}
	return "connected", ""
}

func (a *App) machineSection(c *ui.Context, k kit.Colors, p palette, m Machine) {
	far, name := a.machineLogins(m.Name), shownText(m.Name)
	word, why := a.machineState(m)
	ready := why == ""
	if !ready {
		far.fresh = false
	} else if !far.fresh {
		a.loadMachine(m.Name)
	}
	tone := p.neutral
	if !m.connected() {
		tone = p.wait
	}
	ui.Column(c.Key("login-machine:" + m.Name)).Gap(kit.Space8).Label("Accounts of " + name).Children(func() {
		ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, name).FontSize(kit.Heading.Size).Bold().SingleLine().Ellipsis("…").MinWidth(0).Tooltip(name)
			ui.Text(c, word).FontSize(kit.Meta.Size).TextColor(tone).FontFeatures("tnum").SingleLine().Shrink(0)
			ui.Spacer(c)
			if ready {
				text := "Check again"
				if far.busy {
					text = "Checking…"
				}
				if kit.LabeledButton(c, k, "login-check:"+m.Name, text, text+", accounts of "+name, 0, far.busy || a.loginRun().key != "") {
					a.loadMachine(m.Name)
				}
			}
		})
		for _, line := range []struct {
			text string
			tone ui.Color
		}{{why, p.neutral}, {far.err, p.wait}, {shownText(far.data.Problem), p.fail}} {
			if line.text != "" {
				ui.Text(c, line.text).FontSize(kit.Meta.Size).TextColor(line.tone)
			}
		}
		if far.busy && !far.loaded {
			ui.Text(c, "Asking "+name+" for its accounts…").FontSize(kit.Meta.Size).TextColor(p.neutral)
		}
		if len(far.data.Accounts) == 0 {
			return
		}
		ui.Column(c).Gap(0).BorderWidth(1, 0, 0, 0).BorderColor(p.line).Children(func() {
			for _, l := range far.data.Accounts {
				a.loginRow(c, k, p, l, !ready)
			}
		})
	})
}

func (a *App) loginPlaces() []kit.Option {
	out := []kit.Option{{Value: "", Label: "This computer"}}
	for _, m := range a.otherMachines() {
		if a.machineReady(m.Name) {
			out = append(out, kit.Option{Value: m.Name, Label: shownText(m.Name)})
		} else if m.Name == a.li.machine {
			out = append(out, kit.Option{Value: m.Name, Label: shownText(m.Name) + " (away)"})
		}
	}
	if !slices.ContainsFunc(out, func(o kit.Option) bool { return o.Value == a.li.machine }) {
		out = append(out, kit.Option{Value: a.li.machine, Label: shownText(a.li.machine) + " (removed)"})
	}
	return out
}
