package desktop

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const accountsEvery = 5 * time.Second

const spareKey = "spare"

type accountsState struct {
	data   Accounts
	loaded bool
	old    bool
	err    string
	notice string
	say    string
	busy   bool
	gen    int
	tick   int
	acting string
	failed map[string]string
	daily  map[string]*string
	kept   map[string]string
	spare  string
	asked  string
	focus  string
	scroll ui.ScrollState
}

func shareLabel(harness, account string) string {
	return harness + " (" + shownText(account) + ")"
}

func (a *App) resetAccounts() {
	a.acc = accountsState{gen: a.acc.gen + 1}
}

func (a *App) openAccounts() {
	if a.acc.acting != "" {
		return
	}
	a.resetAccounts()
	a.loadAccounts()
}

func (a *App) loadAccounts() {
	if a.Model == nil || a.Fleet.ID == "" || a.acc.busy || a.acc.acting != "" {
		return
	}
	read, fleet := a.Model, a.Fleet.ID
	a.acc.gen++
	gen := a.acc.gen
	a.acc.busy = true
	a.offThread(func(ctx context.Context) func() {
		err := accountsFeature(ctx, read, fleet)
		var got Accounts
		if err == nil {
			got, err = read.Accounts(ctx, fleet)
		}
		return func() {
			if a.Fleet.ID != fleet || a.acc.gen != gen {
				return
			}
			a.acc.busy = false
			a.acc.old = errors.Is(err, errNoAccounts)
			if err != nil {
				a.acc.err = skillsFriendly(err)
				return
			}
			a.acc.err = ""
			a.takeAccounts(got)
		}
	})
}

func (a *App) pollAccounts() {
	if a.acc.busy || a.acc.acting != "" {
		return
	}
	a.acc.tick++
	if a.acc.tick%a.phoneEvery(accountsEvery) == 0 {
		a.loadAccounts()
	}
}

func dailyText(daily float64) string {
	if daily == 0 {
		return ""
	}
	return strconv.FormatFloat(daily, 'f', -1, 64)
}

func (a *App) takeAccounts(got Accounts) {
	if !a.acc.loaded || a.acc.spare == a.acc.data.Spare || !slices.ContainsFunc(spareOptions(got), func(o kit.Option) bool { return o.Value == a.acc.spare }) {
		a.acc.spare = got.Spare
	}
	a.acc.data, a.acc.loaded = got, true
	for _, acc := range got.Accounts {
		field, text := a.dailyField(acc.Name), dailyText(acc.Daily)
		if *field == a.acc.kept[acc.Name] {
			*field = text
		}
		a.acc.kept = withEntry(a.acc.kept, acc.Name, text)
	}
}

func (a *App) dailyField(name string) *string {
	if v := a.acc.daily[name]; v != nil {
		return v
	}
	a.acc.daily = withEntry(a.acc.daily, name, new(string))
	return a.acc.daily[name]
}

func parseDaily(text string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "%")), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func (a *App) saveShare(acc Account) {
	key := "share:" + acc.Name
	v, ok := parseDaily(*a.dailyField(acc.Name))
	if !ok {
		a.accountsFailed(key, "Enter a number above 0 and at most 100.")
		return
	}
	a.runAccounts(key, AccountChange{Harness: acc.Harness, Account: acc.Name, Daily: v})
}

func (a *App) accountsFailed(key, why string) {
	a.acc.failed = withEntry(a.acc.failed, key, why)
	a.acc.say = why
	if !a.writingElsewhere() {
		a.acc.focus = key
	}
}

const changeUnread = "The board took the change but its answer could not be read"

func changeResult(err error) (applied, refused bool, why string) {
	var unread *AppliedUnread
	if err == nil || errors.As(err, &unread) {
		return true, false, ""
	}
	var api *APIError
	if why = skillsFriendly(err); !errors.As(err, &api) {
		return false, false, why + ". Check Accounts for what is set now."
	}
	return false, api.Code != "no_answer", why
}

func (a *App) accountsNotice(what, key, why string, refused bool, fleet, fleetName string) {
	a.noticeTitle = what + " may not have been changed"
	if refused {
		a.noticeTitle = what + " was not changed"
	}
	if a.Fleet.ID != fleet {
		a.noticeTitle += " in " + shownText(fleetName)
	}
	a.notice, a.noticeKey, a.noticeError = why, "accounts:"+key, true
}

func (a *App) runAccounts(key string, change AccountChange) {
	if a.Model == nil || a.Fleet.ID == "" || a.acc.acting != "" {
		return
	}
	read, fleet, fleetName := a.Model, a.Fleet.ID, a.Fleet.Name
	sent := *a.dailyField(change.Account)
	a.acc.gen++
	gen := a.acc.gen
	a.acc.acting, a.acc.busy, a.acc.notice = key, false, ""
	delete(a.acc.failed, key)
	a.offThread(func(ctx context.Context) func() {
		got, err := read.AccountsRun(ctx, fleet, change)
		return func() {
			here := a.Fleet.ID == fleet && a.acc.gen == gen
			applied, refused, why := changeResult(err)
			if !applied && !(here && a.Screen == AccountsScreen) {
				what := "The share of " + shareLabel(change.Harness, change.Account)
				if change.Spare {
					what = "The spare account"
				}
				a.accountsNotice(what, key, why, refused, fleet, fleetName)
			}
			if !here {
				return
			}
			a.acc.acting = ""
			if !applied {
				if change.Spare && change.Account == "" {
					a.acc.spare = a.acc.data.Spare
				}
				a.accountsFailed(key, why)
				a.loadAccounts()
				return
			}
			if !a.writingElsewhere() {
				a.acc.focus = key
			}
			if change.Spare {
				a.acc.data.Spare = change.Account
			}
			if field := a.dailyField(change.Account); !change.Spare && *field == sent {
				*field = a.acc.kept[change.Account]
			}
			if err != nil {
				a.acc.notice = changeUnread
				a.acc.say = a.acc.notice
			} else {
				a.showReceipt(got.Receipt, got.Warn, "accounts:"+key)
				if len(got.Accounts) > 0 {
					a.takeAccounts(got)
				}
			}
			a.loadAccounts()
		}
	})
}

func (a *App) accountsPage(c *ui.Context, k kit.Colors, p palette) {
	if !a.acc.loaded && !a.acc.busy && a.acc.err == "" {
		a.loadAccounts()
	}
	host := !a.remoteFleet()
	c.Announce(a.acc.say)
	a.acc.say = ""
	switch {
	case a.acc.old:
		a.emptyCard(c, p, "This host has no accounts page", a.acc.err)
		return
	case !a.acc.loaded && a.acc.err != "":
		ui.Column(c).Gap(kit.Space8).Padding(kit.Space16).Radius(kit.RadiusLG).
			Background(p.failBG).Border(1, p.fail).Children(func() {
			ui.Text(c, "The accounts could not be read").FontSize(kit.Heading.Size).Bold().TextColor(p.fail)
			ui.Text(c, a.acc.err).FontSize(kit.Body.Size)
			if kit.Button(c, k, "accounts:retry", "Retry", 100, a.acc.busy) {
				a.acc.err = ""
				a.loadAccounts()
				a.loadLogins()
			}
		})
		return
	case !a.acc.loaded:
		a.emptyCard(c, p, "Reading the accounts…", "")
		return
	}
	if a.acc.err != "" {
		ui.Text(c, "Stale · "+a.acc.err).FontSize(kit.Meta.Size).TextColor(p.wait)
	}
	if !host {
		ui.Text(c, "Paired host · change shares and the spare account in the Hand window there").FontSize(kit.Meta.Size).TextColor(p.wait)
	}
	if a.acc.data.Problem != "" {
		ui.Column(c).Gap(kit.Space4).Padding(kit.Space12).Radius(kit.RadiusLG).
			Background(p.failBG).Border(1, p.fail).Label("File fault").Children(func() {
			ui.Text(c, "A file has a fault").FontSize(kit.Body.Size).Bold().TextColor(p.fail)
			ui.Text(c, shownText(a.acc.data.Problem)).FontSize(kit.Body.Size)
			ui.Text(c, "Correct it by hand; run hand account to see where it is. Until then no share can be set and new claude workers are refused.").
				FontSize(kit.Meta.Size)
		})
	}
	if a.acc.notice != "" {
		ui.Text(c, a.acc.notice).FontSize(kit.Body.Size).TextColor(p.wait)
	}
	ui.Column(c).Gap(kit.Space8).Label("Share of the week").Children(func() {
		ui.Text(c, "Share of the week").FontSize(kit.Heading.Size).Bold()
		ui.Text(c, "The percent of the account's week that each workday opens. When the use reaches what is open, new work on the account waits until more opens. A share holds for every fleet on this computer.").
			FontSize(kit.Meta.Size).TextColor(p.neutral)
		if a.acc.data.Note != "" {
			ui.Text(c, a.acc.data.Note).FontSize(kit.Meta.Size).TextColor(p.wait)
		}
		ui.Column(c).Gap(0).BorderWidth(1, 0, 0, 0).BorderColor(p.line).Children(func() {
			for _, acc := range a.acc.data.Accounts {
				a.shareRow(c, k, p, acc, host)
			}
		})
	})
	a.spareSection(c, k, p, host)
}

func (a *App) shareLine(acc Account) string {
	if acc.Daily == 0 && a.acc.data.Problem != "" {
		return "Share not known"
	}
	if acc.Daily == 0 {
		return "No share"
	}
	line := "Opens " + dailyText(acc.Daily) + "% each workday"
	if acc.Unlisted {
		return line + " · not in accounts.json, so it holds nothing"
	}
	i := slices.IndexFunc(a.Status.Shares, func(s Share) bool { return s.Harness == acc.Harness && s.Account == acc.Name })
	if i < 0 {
		return line
	}
	return line + " · " + shareUse(a.Status.Shares[i], a.now())
}

func (a *App) shareRow(c *ui.Context, k kit.Colors, p palette, acc Account, host bool) {
	key, label := "share:"+acc.Name, shareLabel(acc.Harness, acc.Name)
	about := func() {
		ui.Column(c).Gap(kit.Space4).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, label).FontSize(kit.Body.Size).Bold().SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).Tooltip(label)
				if acc.Name == a.acc.data.Own {
					ui.Text(c, "this fleet's own account").FontSize(kit.Meta.Size).TextColor(p.neutral).SingleLine().Shrink(0)
				}
			})
			ui.Text(c, a.shareLine(acc)).FontSize(kit.Meta.Size).TextColor(p.neutral)
		})
	}
	ui.Column(c.Key("account-row:"+acc.Name)).Gap(kit.Space8).Padding(kit.Space12, 0).
		BorderWidth(0, 0, 1, 0).BorderColor(p.line).Label("account " + label).Children(func() {
		switch {
		case !host:
			about()
		case a.narrow:
			about()
			ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() { a.shareControls(c, k, p, acc, key, label) })
		default:
			ui.Row(c).Gap(kit.Space12).AlignItems(ui.Center).Children(func() {
				about()
				ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Shrink(0).Children(func() { a.shareControls(c, k, p, acc, key, label) })
			})
		}
		if why := a.acc.failed[key]; why != "" {
			ui.Text(c, why).FontSize(kit.Meta.Size).TextColor(p.fail)
		}
	})
}

func (a *App) shareControls(c *ui.Context, k kit.Colors, p palette, acc Account, key, label string) {
	fault := a.acc.data.Problem != ""
	busy := a.acc.acting != "" || fault
	if !acc.Unlisted {
		submit := a.dailyInput(c, k, p, key, label, acc.Name, fault)
		text := "Save"
		if a.acc.acting == key {
			text = "Saving…"
		}
		if (kit.LabeledButton(c, k, "account-save:"+acc.Name, text, "Save the share of "+label, 72, busy) || submit) && !busy {
			a.saveShare(acc)
		}
	}
	if acc.Daily != 0 && kit.LabeledButton(c, k, "account-off:"+acc.Name, "Turn off", "Turn off the share of "+label, 80, busy) {
		a.runAccounts(key, AccountChange{Harness: acc.Harness, Account: acc.Name, Off: true})
	}
}

func (a *App) dailyInput(c *ui.Context, k kit.Colors, p palette, key, label, name string, disabled bool) (submit bool) {
	line, why := k.LineStrong, a.acc.failed[key]
	if why != "" {
		line = p.fail
	}
	ui.Row(c).Height(kit.Control).Width(180).Padding(0, kit.Space10).Gap(kit.Space8).Radius(kit.RadiusMD).
		Border(1, line).Background(k.BG).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "% per workday").FontSize(kit.Meta.Size).Bold().TextColor(k.Muted).SingleLine().Shrink(0)
		in := ui.TextInput(c.Key("account-daily:"+name), a.dailyField(name)).Grow(1).MinWidth(0).FontSize(kit.Body.Size).
			BorderWidth(0, 0, 0, 0).Background(ui.Transparent).Padding(0).Placeholder("off").
			Label("Percent per workday of " + label).Disabled(disabled)
		if why != "" {
			in.Error(why)
		}
		if a.acc.focus == key {
			in.Focus()
			a.acc.focus = ""
		}
		submit = in.Submitted()
		a.trackField(in)
	})
	return submit
}

func spareOptions(d Accounts) []kit.Option {
	out := []kit.Option{{Value: "", Label: "Off"}}
	known := false
	for _, acc := range d.Accounts {
		if acc.Harness != spareHarness || acc.Name != d.Spare && (acc.Name == d.Own || acc.Unlisted) {
			continue
		}
		known = known || acc.Name == d.Spare
		out = append(out, kit.Option{Value: acc.Name, Label: shareLabel(acc.Harness, acc.Name)})
	}
	if d.Spare != "" && !known {
		out = append(out, kit.Option{Value: d.Spare, Label: shareLabel(spareHarness, d.Spare)})
	}
	return out
}

func (a *App) spareSection(c *ui.Context, k kit.Colors, p palette, host bool) {
	d := a.acc.data
	busy := a.acc.acting != ""
	ui.Column(c).Gap(kit.Space8).Label("Spare account").Children(func() {
		ui.Text(c, "Spare account of this fleet").FontSize(kit.Heading.Size).Bold()
		ui.Text(c, "New workers start on the spare while the fleet's own account is held at its share. When you turn it off or change it, a worker that runs there is not stopped, but Hand types nothing more to it, except what somebody sends with `hand attempt send --anyway` or `hand attempt keys --anyway`. Its next continue is refused: that work starts fresh on the fleet's own account.").
			FontSize(kit.Meta.Size).TextColor(p.neutral)
		if !host {
			now := "Off"
			if d.Spare != "" {
				now = shareLabel(spareHarness, d.Spare)
			}
			ui.Text(c, now).FontSize(kit.Body.Size)
			return
		}
		options := spareOptions(d)
		if len(options) == 1 {
			ui.Text(c, "Off. Hand knows no other claude account; add one first.").FontSize(kit.Body.Size)
			return
		}
		ui.Row(c).Children(func() {
			picked := options[max(0, slices.IndexFunc(options, func(o kit.Option) bool { return o.Value == a.acc.spare }))].Label
			sel := kit.SelectLabel(c, k, "Spare", &a.acc.spare, options).Label("Spare account of this fleet: " + picked).MinWidth(220)
			if a.acc.focus == spareKey {
				sel.Focus()
				a.acc.focus = ""
			}
		})
		asks := a.acc.spare != "" && a.acc.spare != d.Spare
		if a.acc.asked != a.acc.spare {
			a.acc.asked = a.acc.spare
			if asks {
				delete(a.acc.failed, spareKey)
				a.acc.say = a.spareWarning()
				a.acc.scroll.Y = math.MaxFloat32
			}
		}
		if a.acc.spare == "" && d.Spare != "" && !busy {
			a.runAccounts(spareKey, AccountChange{Spare: true, Harness: spareHarness})
		}
		if asks {
			a.spareConfirm(c, k, p, busy)
		}
		if why := a.acc.failed[spareKey]; why != "" {
			ui.Text(c, why).FontSize(kit.Meta.Size).TextColor(p.fail)
		}
	})
}

func (a *App) spareWarning() string {
	own, spare := shareLabel(spareHarness, cmp.Or(a.acc.data.Own, "default")), shareLabel(spareHarness, a.acc.spare)
	say := "While " + own + " is held at its share, the text of this fleet's work then also goes to the subscription of " + spare + "."
	if parts := a.lacks(spareHarness, a.acc.spare); len(parts) > 0 {
		say += " " + spare + " " + lacking(parts) + "; Review on its row shows what Hand would take."
	}
	return say
}

func (a *App) spareConfirm(c *ui.Context, k kit.Colors, p palette, busy bool) {
	ui.Column(c.Key("spare-confirm")).Gap(kit.Space8).Padding(kit.Space12).Radius(kit.RadiusLG).
		Background(p.waitBG).Border(1, p.wait).Label("Turn on the spare account").Children(func() {
		ui.Text(c, a.spareWarning()).FontSize(kit.Body.Size)
		ui.Row(c).Gap(kit.Space8).Children(func() {
			text := "Turn on"
			if a.acc.acting == spareKey {
				text = "Turning on…"
			}
			if kit.PrimaryButton(c, k, "spare-on", text, 0, busy) {
				a.runAccounts(spareKey, AccountChange{Spare: true, Harness: spareHarness, Account: a.acc.spare})
			}
			if kit.Button(c, k, "spare-cancel", "Cancel", 80, busy) {
				a.acc.spare, a.acc.focus = a.acc.data.Spare, spareKey
				delete(a.acc.failed, spareKey)
			}
		})
	})
}
