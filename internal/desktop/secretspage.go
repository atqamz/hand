package desktop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
	"github.com/atqamz/hand/internal/secret"
)

const secretsEvery = 5 * time.Second

const (
	skillsTab = iota
	secretsTab
	accountsTab
)

type secretsState struct {
	data      SecretList
	loaded    bool
	old       bool
	err       string
	notice    string
	say       string
	busy      bool
	gen       int
	tick      int
	acting    string
	failed    map[string]string
	adding    bool
	name      string
	note      string
	editing   string
	removing  string
	picks     map[string]*string
	focus     string
	focusNext bool

	history    string
	historyGen int
	uses       []SecretUse
	usesRead   bool
	usesErr    string
	use        string
	output     string
	outputRead bool
	outputErr  string

	scroll ui.ScrollState
}

func (a *App) secretHolder(owner string) *string {
	if v := a.secretValues[owner]; v != nil {
		return v
	}
	a.secretValues = withEntry(a.secretValues, owner, new(string))
	return a.secretValues[owner]
}

func (a *App) clearSecrets() {
	for _, v := range a.secretValues {
		*v = ""
	}
	a.secretValues = nil
	a.secretGen++
}

func (a *App) takeSecret(owner string) Secret {
	value := Secret(*a.secretHolder(owner))
	a.clearSecrets()
	return value
}

type secretPlace struct {
	screen Screen
	ref    string
}

func (a *App) secretHeld() bool {
	if a.cardBusy != "" || a.sec.acting == secretAdd || strings.HasPrefix(a.sec.acting, secretSet+":") {
		return true
	}
	for _, v := range a.secretValues {
		if *v != "" {
			return true
		}
	}
	return false
}

func (a *App) holdSecretKeys(c *ui.Context) {
	if !a.secretHeld() {
		return
	}
	for _, key := range typingKeys {
		c.Shortcut(0, key)
		c.Shortcut(ui.Shift, key)
	}
}

func (a *App) writingElsewhere() bool {
	return a.typingIn != typingNowhere && a.typingIn != typingSecret
}

func (a *App) dropUnseenSecrets() {
	for owner, v := range a.secretValues {
		if !a.secretSeen[owner] {
			*v = ""
			delete(a.secretValues, owner)
			a.secretGen++
		}
	}
}

func (a *App) resetSecrets() {
	a.clearSecrets()
	a.sec = secretsState{gen: a.sec.gen + 1, historyGen: a.sec.historyGen + 1}
	a.cardBusy, a.cardErr, a.typingSecretAt = "", nil, ""
}

func (a *App) openSecrets() {
	a.clearSecrets()
	if a.sec.acting != "" {
		return
	}
	a.sec = secretsState{gen: a.sec.gen + 1, historyGen: a.sec.historyGen + 1}
	a.loadSecrets()
}

func (a *App) ShowSecrets(on bool) {
	tab := skillsTab
	if on {
		tab = secretsTab
	}
	a.showSkillsTab(tab)
}

func (a *App) ShowAccounts() { a.showSkillsTab(accountsTab) }

func (a *App) showSkillsTab(tab int) {
	a.skillsTab = tab
	if a.Screen != SkillsScreen {
		a.Show(SkillsScreen)
		return
	}
	a.clearSecrets()
	switch {
	case tab == secretsTab:
		a.openSecrets()
	case tab == accountsTab:
		a.openAccounts()
	case !a.sk.loaded:
		a.openSkills()
	}
}

func (a *App) loadSecrets() {
	if a.Model == nil || a.Fleet.ID == "" || a.sec.busy || a.sec.acting != "" {
		return
	}
	read, fleet := a.Model, a.Fleet.ID
	a.sec.gen++
	gen := a.sec.gen
	a.sec.busy = true
	a.offThread(func(ctx context.Context) func() {
		err := secretsFeature(ctx, read, fleet)
		var list SecretList
		if err == nil {
			list, err = read.Secrets(ctx, fleet)
		}
		return func() {
			if a.Fleet.ID != fleet || a.sec.gen != gen {
				return
			}
			a.sec.busy = false
			a.sec.old = errors.Is(err, errNoSecrets)
			if err != nil {
				a.sec.err = skillsFriendly(err)
				return
			}
			a.sec.err = ""
			a.takeSecrets(list)
		}
	})
}

func (a *App) takeSecrets(list SecretList) {
	a.sec.data, a.sec.loaded = list, true
	has := func(name string) bool {
		return slices.ContainsFunc(list.Secrets, func(s SecretEntry) bool { return s.Name == name })
	}
	for _, s := range list.Secrets {
		a.secretPick(s.Name, s.Permission)
		if a.sec.acting == "" {
			*a.sec.picks[s.Name] = s.Permission
		}
	}
	gone := ""
	if a.sec.editing != "" && !has(a.sec.editing) {
		gone, a.sec.editing = a.sec.editing, ""
		a.clearSecrets()
	}
	if a.sec.removing != "" && !has(a.sec.removing) {
		gone, a.sec.removing = a.sec.removing, ""
	}
	if a.sec.history != "" && !has(a.sec.history) {
		gone = a.sec.history
		a.closeSecretHistory()
	}
	if gone != "" {
		a.sec.notice = gone + " was removed meanwhile"
		a.sec.say = a.sec.notice
	}
}

func (a *App) secretPick(name, permission string) *string {
	if v := a.sec.picks[name]; v != nil {
		return v
	}
	a.sec.picks = withEntry(a.sec.picks, name, &permission)
	return a.sec.picks[name]
}

func (a *App) pollSecrets() {
	if a.skillsTab != secretsTab || a.sec.busy || a.sec.acting != "" {
		return
	}
	a.sec.tick++
	if a.sec.tick%a.phoneEvery(secretsEvery) == 0 {
		a.loadSecrets()
	}
}

func (a *App) runSecrets(change SecretChange) {
	if a.Model == nil || a.Fleet.ID == "" || a.sec.acting != "" {
		return
	}
	read, fleet, fleetName := a.Model, a.Fleet.ID, a.Fleet.Name
	key := change.Verb + ":" + change.Name
	if change.Verb == secretAdd {
		key = secretAdd
	}
	a.sec.gen++
	gen := a.sec.gen
	a.sec.acting, a.sec.busy, a.sec.notice = key, false, ""
	delete(a.sec.failed, key)
	a.offThread(func(ctx context.Context) func() {
		list, err := read.SecretsRun(ctx, fleet, change)
		return func() {
			var unread *AppliedUnread
			here := a.Fleet.ID == fleet && a.sec.gen == gen
			if err != nil && !errors.As(err, &unread) && !(here && a.Screen == SkillsScreen && a.skillsTab == secretsTab) {
				a.noticeTitle = "Secret " + shownText(change.Name) + " was not changed"
				if change.Verb == secretAdd {
					a.noticeTitle = "The secret was not added"
				}
				if a.Fleet.ID != fleet {
					a.noticeTitle += " in " + shownText(fleetName)
				}
				a.notice, a.noticeKey, a.noticeError = skillsFriendly(err), "secrets:"+key, true
			}
			if !here {
				return
			}
			a.sec.acting = ""
			if change.Verb == secretAllow {
				delete(a.sec.picks, change.Name)
			}
			switch {
			case errors.As(err, &unread):
				a.sec.notice = "The board took the change but its answer could not be read"
				a.sec.say = a.sec.notice
			case err != nil:
				var api *APIError
				if errors.As(err, &api) && api.Status == 404 && change.Verb != secretAdd {
					a.sec.notice = change.Name + " was removed meanwhile"
					a.sec.say = a.sec.notice
					a.sec.editing, a.sec.removing = "", ""
				} else {
					a.sec.failed = withEntry(a.sec.failed, key, skillsFriendly(err))
					switch change.Verb {
					case secretAdd, secretSet:
						if !a.writingElsewhere() {
							a.sec.focus = "value:" + key
						}
					default:
						a.sec.say = a.sec.failed[key]
					}
				}
			default:
				a.showReceipt(list.Receipt, list.Warn, "secrets:"+key)
				a.secretDone(change)
				if list.Warn == "" || len(list.Secrets) > 0 {
					a.takeSecrets(list)
				}
			}
			a.loadSecrets()
		}
	})
}

func (a *App) secretDone(change SecretChange) {
	switch change.Verb {
	case secretAdd:
		a.sec.adding, a.sec.name, a.sec.note = false, "", ""
		a.sec.focus = "set:" + change.Name
	case secretSet:
		a.sec.editing = ""
		a.sec.focus = "set:" + change.Name
	case secretRemove:
		a.sec.removing = ""
		a.sec.focus = "add"
		all := a.sec.data.Secrets
		if i := slices.IndexFunc(all, func(s SecretEntry) bool { return s.Name == change.Name }); i >= 0 {
			switch {
			case i+1 < len(all):
				a.sec.focus = "set:" + all[i+1].Name
			case i > 0:
				a.sec.focus = "set:" + all[i-1].Name
			}
		}
		if a.sec.history == change.Name {
			a.closeSecretHistory()
		}
	}
}

func (a *App) closeSecretHistory() {
	a.sec.historyGen++
	a.sec.history, a.sec.uses, a.sec.usesRead, a.sec.usesErr = "", nil, false, ""
	a.sec.use, a.sec.output, a.sec.outputRead, a.sec.outputErr = "", "", false, ""
}

func (a *App) openSecretHistory(name string) {
	a.closeSecretHistory()
	if a.Model == nil || a.Fleet.ID == "" {
		return
	}
	read, fleet, gen := a.Model, a.Fleet.ID, a.sec.historyGen
	a.sec.history = name
	a.offThread(func(ctx context.Context) func() {
		uses, err := read.SecretHistory(ctx, fleet, name)
		return func() {
			if a.Fleet.ID != fleet || a.sec.historyGen != gen {
				return
			}
			a.sec.usesRead = true
			if err != nil {
				a.sec.usesErr = skillsFriendly(err)
				return
			}
			a.sec.uses = uses
		}
	})
}

func (a *App) openSecretOutput(ref string) {
	if a.Model == nil || a.Fleet.ID == "" {
		return
	}
	a.sec.use, a.sec.output, a.sec.outputRead, a.sec.outputErr = ref, "", false, ""
	read, fleet, gen := a.Model, a.Fleet.ID, a.sec.historyGen
	a.offThread(func(ctx context.Context) func() {
		out, err := read.SecretOutput(ctx, fleet, ref)
		return func() {
			if a.Fleet.ID != fleet || a.sec.historyGen != gen || a.sec.use != ref {
				return
			}
			a.sec.outputRead = true
			if err != nil {
				a.sec.outputErr = skillsFriendly(err)
				return
			}
			a.sec.output = out
		}
	})
}

func (a *App) saveSecretCard(ref string) {
	if a.locked() || a.cardBusy != "" || a.Model == nil || a.Fleet.ID == "" {
		return
	}
	value := a.takeSecret("card:" + ref)
	read, fleet, fleetName := a.Model, a.Fleet.ID, a.Fleet.Name
	name := ref
	if a.Decision.Secret != nil && a.Decision.Decision.Ref == ref {
		name = a.Decision.Secret.Name
	}
	a.cardBusy = ref
	delete(a.cardErr, ref)
	a.offThread(func(ctx context.Context) func() {
		ans, err := read.SecretCard(ctx, fleet, ref, value)
		return func() {
			if a.Fleet.ID != fleet || a.cardBusy != ref {
				var unread *AppliedUnread
				if a.Fleet.ID != fleet && err != nil && !errors.As(err, &unread) {
					a.noticeTitle = "Secret " + shownText(name) + " was not changed in " + shownText(fleetName)
					a.notice, a.noticeKey, a.noticeError = skillsFriendly(err), "secrets:card:"+ref, true
				}
				return
			}
			a.cardBusy = ""
			var unread *AppliedUnread
			if err != nil && !errors.As(err, &unread) {
				a.cardErr = withEntry(a.cardErr, ref, skillsFriendly(err))
				if a.secretSeen["card:"+ref] && !a.writingElsewhere() {
					a.sec.focus = "value:card:" + ref
				}
				a.Reload()
				return
			}
			if a.Decision.Decision.Ref == ref && ans.Decision.Ref == ref {
				a.Decision = ans.DecisionDetail
			}
			if v := a.secretValues["card:"+ref]; v != nil {
				*v = ""
				delete(a.secretValues, "card:"+ref)
			}
			a.markSent(ref, "", "the value")
			if a.writingElsewhere() || a.typingIn == typingSecret && !strings.HasSuffix(a.typingSecretAt, ":card:"+ref) {
				a.viewerFocus = false
			} else {
				a.viewerFocus = a.viewerOpen()
				if a.Screen == BoardScreen {
					a.sec.focusNext = true
				}
			}
			a.showReceipt(ans.Receipt, ans.Warn, "secret:"+ref)
			a.Reload()
		}
	})
}

func (a *App) secretField(c *ui.Context, k kit.Colors, p palette, owner, label, problem string, disabled bool, place func(ui.Element)) (submit, focused bool) {
	holder := a.secretHolder(owner)
	a.secretSeen[owner] = true
	ui.Column(c).Gap(kit.Space4).Children(func() {
		if strings.ContainsAny(*holder, "\r\n") {
			ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
				lines := strings.Count(strings.TrimSuffix(*holder, "\n"), "\n") + 1
				ui.Text(c, fmt.Sprintf("Pasted value · %d lines", lines)).FontSize(kit.Body.Size).Grow(1)
				if kit.Button(c, k, "secret-clear:"+owner, "Clear", 0, disabled) {
					a.clearSecrets()
					a.sec.focus = "value:" + owner
				}
			})
		} else {
			line := k.LineStrong
			if problem != "" {
				line = p.fail
			}
			ui.Row(c).Height(kit.Control).Padding(0, kit.Space10).Gap(kit.Space8).Radius(kit.RadiusMD).
				Border(1, line).Background(k.BG).AlignItems(ui.Center).HandleInput(a.pointerDown).Children(func() {
				ui.Text(c, "Value").FontSize(kit.Meta.Size).Bold().TextColor(k.Muted).Shrink(0)
				in := ui.TextInput(c.Key("secret:"+owner+":"+strconv.Itoa(a.secretGen)), holder).Password().
					Grow(1).MinWidth(0).FontSize(kit.Body.Size).BorderWidth(0, 0, 0, 0).
					Background(ui.Transparent).Padding(0).Label(label).Disabled(disabled).InputMethod(false)
				if problem != "" {
					in.Error(problem)
				}
				if place != nil {
					place(in)
				}
				from, to := in.TextSelection()
				in.OnPaste(func(text string) bool {
					if !strings.ContainsAny(text, "\r\n") {
						return false
					}
					one := text
					if strings.HasSuffix(one, "\n") {
						one = strings.TrimSuffix(strings.TrimSuffix(one, "\n"), "\r")
					}
					a.secretGen++
					if strings.ContainsAny(one, "\r\n") {
						*holder = text
						a.sec.focus = "save:" + owner
						return true
					}
					typed := []rune(*holder)
					*holder = string(typed[:min(from, len(typed))]) + one + string(typed[min(to, len(typed)):])
					a.sec.focus = "value:" + owner
					return true
				})
				if a.sec.focus == "value:"+owner {
					in.Focus()
					a.sec.focus = ""
				}
				submit, focused = in.Submitted(), in.Focused()
				if focused {
					a.typingIn, a.typingSecretAt = typingSecret, "value:"+owner
					a.sec.focusNext = false
				}
			})
		}
		if problem != "" {
			ui.Text(c, problem).FontSize(kit.Meta.Size).TextColor(p.fail)
		}
	})
	return submit, focused
}

func (a *App) cardProse(d DecisionDetail, body string) string {
	if d.Secret == nil || a.remoteFleet() {
		return body
	}
	return strings.TrimSpace(strings.Replace(body, secret.CardHow(d.Secret.Name), "", 1))
}

func (a *App) secretSave(c *ui.Context, k kit.Colors, key, owner, label string, width float32, disabled bool) ui.Element {
	el := kit.PrimaryElement(c, k, key, label, width, disabled)
	if a.sec.focus == "save:"+owner {
		el.Focus()
		a.sec.focus = ""
	}
	if el.Focused() {
		a.typingIn, a.typingSecretAt = typingSecret, "save:"+owner
		a.sec.focusNext = false
	}
	return el
}

func (a *App) focusSecretCard() {
	d := a.Decision
	if d.Secret != nil && !a.remoteFleet() && strings.HasSuffix(a.typingSecretAt, ":card:"+d.Decision.Ref) {
		a.sec.focus = "value:card:" + d.Decision.Ref
	}
}

func (a *App) secretCard(c *ui.Context, k kit.Colors, p palette, d DecisionDetail, port *ui.Handle) {
	ref, name := d.Decision.Ref, d.Secret.Name
	of := answerKey(a.Fleet.ID, ref)
	busy := a.locked() || a.cardBusy != ""
	if a.sec.focusNext && !busy && !a.settling() && !a.writingElsewhere() && !a.focusComposer && !a.focusNote && !a.doc.focusFind {
		a.sec.focusNext = false
		a.sec.focus = "value:card:" + ref
	}
	submit, focused := a.secretField(c, k, p, "card:"+ref, "Value of "+name, a.cardErr[ref], busy, func(in ui.Element) {
		a.placeAnswer(in, of, "secret-value")
	})
	submit = submit && a.answerSeen(c, of, "secret-value", port)
	a.hold.noted = a.hold.noted || focused || a.cardBusy == ref || *a.secretHolder("card:" + ref) != ""
	ui.Row(c).Gap(kit.Space8).Children(func() {
		label := "Save value"
		if a.cardBusy == ref {
			label = "Saving…"
		}
		if a.pressed(c, a.secretSave(c, k, "secret-save:"+ref, "card:"+ref, label, 0, busy), of, "secret-save", port) || submit {
			a.saveSecretCard(ref)
		}
		if len(d.Options) > 0 && a.pressed(c, kit.ButtonElement(c, k, "secret-later:"+ref, "Not now", 0, busy), of, "secret-later", port) {
			a.clearSecrets()
			a.typingSecretAt = ""
			a.AnswerNote, a.AnswerChoices, a.AnswerChoice = "", nil, d.Options[0].Value
			a.Answer()
		}
	})
}

func (a *App) secretsPage(c *ui.Context, k kit.Colors, p palette) {
	if !a.sec.loaded && !a.sec.busy && a.sec.err == "" {
		a.loadSecrets()
	}
	host := !a.remoteFleet()
	c.Announce(a.sec.say)
	a.sec.say = ""
	ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "Secrets").FontSize(kit.Display.Size).Bold()
		ui.Spacer(c)
		if host && a.sec.loaded {
			add := ui.ButtonBase(c.Key("secret-add")).Height(kit.Control).Padding(0, kit.Space10).Radius(kit.RadiusMD).
				Border(1, k.LineStrong).Background(k.BG).Justify(ui.Center).AlignItems(ui.Center).
				Cursor(ui.CursorPointer).Label("Add secret")
			add.Children(func() { ui.Text(c, "Add secret").FontSize(kit.Body.Size) })
			if a.sec.focus == "add" {
				add.Focus()
				a.sec.focus = ""
			}
			if add.Clicked() {
				a.clearSecrets()
				a.sec.adding, a.sec.editing, a.sec.removing, a.sec.focus = true, "", "", "name"
				delete(a.sec.failed, secretAdd)
			}
		}
	})
	switch {
	case a.sec.old:
		a.emptyCard(c, p, "This host has no secrets page", a.sec.err)
		return
	case !a.sec.loaded && a.sec.err != "":
		ui.Column(c).Gap(kit.Space8).Padding(kit.Space16).Radius(kit.RadiusLG).
			Background(p.failBG).Border(1, p.fail).Children(func() {
			ui.Text(c, "The secrets could not be read").FontSize(kit.Heading.Size).Bold().TextColor(p.fail)
			ui.Text(c, a.sec.err).FontSize(kit.Body.Size)
			if kit.Button(c, k, "secrets:retry", "Retry", 100, a.sec.busy) {
				a.sec.err = ""
				a.loadSecrets()
			}
		})
		return
	case !a.sec.loaded:
		a.emptyCard(c, p, "Reading secrets…", "")
		return
	}
	if a.sec.err != "" {
		ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Stale · "+a.sec.err).FontSize(kit.Meta.Size).TextColor(p.wait).Grow(1).MinWidth(0)
			if kit.Button(c, k, "secrets:retry", "Retry", 80, a.sec.busy) {
				a.loadSecrets()
			}
		})
	}
	if !host {
		ui.Text(c, "Paired host · change secrets in the Hand window there").FontSize(kit.Meta.Size).TextColor(p.wait)
	}
	if a.sec.data.Problem != "" {
		ui.Column(c).Gap(kit.Space4).Padding(kit.Space12).Radius(kit.RadiusLG).
			Background(p.failBG).Border(1, p.fail).Children(func() {
			ui.Text(c, "Values cannot be read").FontSize(kit.Body.Size).Bold().TextColor(p.fail)
			ui.Text(c, shownText(a.sec.data.Problem)).FontSize(kit.Meta.Size)
		})
	}
	if a.sec.notice != "" {
		ui.Text(c, a.sec.notice).FontSize(kit.Body.Size).TextColor(p.wait)
	}
	if a.sec.adding && host {
		a.secretAddForm(c, k, p)
	}
	if len(a.sec.data.Secrets) == 0 {
		ui.Text(c, "No secrets.").FontSize(kit.Body.Size).TextColor(p.neutral)
		return
	}
	ui.Column(c).Gap(0).BorderWidth(1, 0, 0, 0).BorderColor(p.line).Children(func() {
		for _, s := range a.sec.data.Secrets {
			a.secretRow(c, k, p, s, host)
		}
	})
}

func (a *App) secretInput(c *ui.Context, k kit.Colors, label, focus string, value *string) {
	ui.Row(c).Height(kit.Control).Padding(0, kit.Space10).Gap(kit.Space8).Radius(kit.RadiusMD).
		Border(1, k.LineStrong).Background(k.BG).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(kit.Meta.Size).Bold().TextColor(k.Muted).Shrink(0)
		in := ui.TextInput(c.Key("secret-"+focus), value).Grow(1).MinWidth(0).FontSize(kit.Body.Size).
			BorderWidth(0, 0, 0, 0).Background(ui.Transparent).Padding(0).Label(label)
		if a.sec.focus == focus {
			in.Focus()
			a.sec.focus = ""
		}
		if in.Focused() {
			a.typingIn = typingForm
			a.sec.focusNext = false
		}
	})
}

func (a *App) secretAddForm(c *ui.Context, k kit.Colors, p palette) {
	busy := a.sec.acting != ""
	ui.Column(c).Gap(kit.Space8).Padding(kit.Space12).Radius(kit.RadiusLG).Border(1, p.line).
		Label("Add secret").Children(func() {
		a.secretInput(c, k, "Name", "name", &a.sec.name)
		a.secretInput(c, k, "Note", "note", &a.sec.note)
		submit, _ := a.secretField(c, k, p, secretAdd, "Value of the new secret", a.sec.failed[secretAdd], busy, nil)
		ui.Row(c).Gap(kit.Space8).Children(func() {
			label := "Save"
			if a.sec.acting == secretAdd {
				label = "Saving…"
			}
			if (a.secretSave(c, k, "secret-add-save", secretAdd, label, 80, busy).Clicked() || submit) && !busy {
				a.runSecrets(SecretChange{Verb: secretAdd, Name: a.sec.name, Note: a.sec.note, Value: a.takeSecret(secretAdd)})
			}
			if kit.Button(c, k, "secret-add-cancel", "Cancel", 80, busy) {
				a.clearSecrets()
				a.sec.adding, a.sec.name, a.sec.note, a.sec.focus = false, "", "", "add"
			}
		})
	})
}

var secretPermissions = []kit.Option{{Value: "ask", Label: "ask"}, {Value: "always", Label: "always"}, {Value: "never", Label: "never"}}

func (a *App) secretState(c *ui.Context, k kit.Colors, p palette, word string) {
	icon, tone := kit.SignIdle, p.neutral
	switch word {
	case "set":
		icon, tone = kit.SignDone, k.Pass
	case "unreadable":
		icon, tone = kit.SignFailed, p.fail
	}
	ui.Row(c).Gap(kit.Space4).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, kit.Sign(icon, 16)).TextColor(tone)
		ui.Text(c, word).FontSize(kit.Meta.Size).Bold().TextColor(tone).SingleLine()
	})
}

func (a *App) secretRow(c *ui.Context, k kit.Colors, p palette, s SecretEntry, host bool) {
	name := s.Name
	busy := a.sec.acting != ""
	row := ui.Column(c.Key("secret-row:"+name)).Gap(kit.Space8).Padding(kit.Space12, 0).
		BorderWidth(0, 0, 1, 0).BorderColor(p.line).Label("secret " + name)
	row.Children(func() {
		ui.Row(c).Gap(kit.Space12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, shownText(name)).Font(kit.Mono).FontSize(kit.Body.Size).Bold().
				SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
			a.secretState(c, k, p, s.Value)
			if !host {
				ui.Text(c, "permission "+s.Permission).FontSize(kit.Meta.Size).TextColor(p.neutral).SingleLine()
				return
			}
			pick := a.secretPick(name, s.Permission)
			kit.SelectLabel(c, k, "Permission", pick, secretPermissions).Label("Permission of " + name)
			if !busy && *pick != s.Permission {
				a.runSecrets(SecretChange{Verb: secretAllow, Name: name, Permission: *pick})
			}
		})
		ui.Row(c).Gap(kit.Space12).Children(func() {
			ui.Text(c, shownText(s.Note)).FontSize(kit.Meta.Size).TextColor(p.neutral).Grow(1).MinWidth(0)
			used := "never used"
			if s.LastUse != "" {
				used = "used " + stamp(s.LastUse)
			}
			ui.Text(c, used).FontSize(kit.Meta.Size).TextColor(p.neutral).SingleLine().Shrink(0)
		})
		ui.Row(c).Gap(kit.Space8).Children(func() {
			if host {
				label := "New value"
				if s.Value == "not set" {
					label = "Set value"
				}
				set := ui.ButtonBase(c.Key("secret-set:"+name)).Height(kit.Control).Padding(0, kit.Space10).
					Radius(kit.RadiusMD).Border(1, k.LineStrong).Background(k.BG).Justify(ui.Center).
					AlignItems(ui.Center).Disabled(busy).Cursor(ui.CursorPointer).Label(label + " for " + name)
				set.Children(func() { ui.Text(c, label).FontSize(kit.Body.Size).SingleLine() })
				if a.sec.focus == "set:"+name {
					set.Focus()
					a.sec.focus = ""
				}
				if set.Clicked() {
					a.clearSecrets()
					a.sec.editing, a.sec.removing, a.sec.adding = name, "", false
					a.sec.focus = "value:" + secretSet + ":" + name
					delete(a.sec.failed, secretSet+":"+name)
				}
			}
			open := a.sec.history == name
			label := "History"
			if open {
				label = "Close history"
			}
			if kit.LabeledButton(c, k, "secret-history:"+name, label, label+" of "+name, 0, false) {
				if open {
					a.closeSecretHistory()
				} else {
					a.openSecretHistory(name)
				}
			}
			ui.Spacer(c)
			if host && kit.LabeledButton(c, k, "secret-remove:"+name, "Remove", "Remove "+name, 0, busy) {
				a.clearSecrets()
				a.sec.removing, a.sec.editing, a.sec.focus = name, "", "keep"
				a.sec.say = "Remove " + name + " and its value?"
				delete(a.sec.failed, secretRemove+":"+name)
			}
		})
		if host && a.sec.editing == name {
			key := secretSet + ":" + name
			submit, _ := a.secretField(c, k, p, key, "New value of "+name, a.sec.failed[key], busy, nil)
			ui.Row(c).Gap(kit.Space8).Children(func() {
				label := "Save value"
				if a.sec.acting == key {
					label = "Saving…"
				}
				if (a.secretSave(c, k, "secret-value-save:"+name, key, label, 0, busy).Clicked() || submit) && !busy {
					a.runSecrets(SecretChange{Verb: secretSet, Name: name, Value: a.takeSecret(key)})
				}
				if kit.Button(c, k, "secret-value-cancel:"+name, "Cancel", 80, busy) {
					a.clearSecrets()
					a.sec.editing, a.sec.focus = "", "set:"+name
				}
			})
		}
		if host && a.sec.removing == name {
			ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Remove "+shownText(name)+" and its value?").FontSize(kit.Body.Size).Bold().Grow(1).MinWidth(0)
				keep := ui.ButtonBase(c.Key("secret-keep:"+name)).Height(kit.Control).Padding(0, kit.Space10).
					Radius(kit.RadiusMD).Border(1, k.LineStrong).Background(k.BG).Justify(ui.Center).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("Keep " + name)
				keep.Children(func() { ui.Text(c, "Keep").FontSize(kit.Body.Size) })
				if a.sec.focus == "keep" {
					keep.Focus()
					a.sec.focus = ""
				}
				if keep.Clicked() {
					a.sec.removing, a.sec.focus = "", "set:"+name
				}
				yes := ui.ButtonBase(c.Key("secret-remove-yes:"+name)).Height(kit.Control).Padding(0, kit.Space10).
					Radius(kit.RadiusMD).Border(1, p.fail).Background(p.failBG).Justify(ui.Center).
					AlignItems(ui.Center).Disabled(busy).Cursor(ui.CursorPointer).Label("Yes, remove " + name)
				yes.Children(func() { ui.Text(c, "Yes, remove").FontSize(kit.Body.Size).Bold().TextColor(p.fail) })
				if yes.Clicked() {
					a.runSecrets(SecretChange{Verb: secretRemove, Name: name})
				}
			})
		}
		for _, verb := range []string{secretAllow, secretRemove} {
			if msg := a.sec.failed[verb+":"+name]; msg != "" {
				ui.Text(c, msg).FontSize(kit.Meta.Size).TextColor(p.fail)
			}
		}
		if a.sec.history == name {
			a.secretHistory(c, k, p, name, host)
		}
	})
}

func (a *App) secretHistory(c *ui.Context, k kit.Colors, p palette, name string, host bool) {
	ui.Column(c).Gap(kit.Space8).Padding(0, 0, 0, kit.Space12).Label("history of " + name).Children(func() {
		switch {
		case !a.sec.usesRead:
			ui.Text(c, "Reading history…").FontSize(kit.Meta.Size).TextColor(p.neutral)
		case a.sec.usesErr != "":
			ui.Text(c, a.sec.usesErr).FontSize(kit.Meta.Size).TextColor(p.fail)
			ui.Row(c).Children(func() {
				if kit.Button(c, k, "secret-history-retry:"+name, "Retry", 80, false) {
					a.openSecretHistory(name)
				}
			})
		case len(a.sec.uses) == 0:
			ui.Text(c, "No uses.").FontSize(kit.Meta.Size).TextColor(p.neutral)
		}
		for _, u := range a.sec.uses {
			ui.Column(c.Key("secret-use:" + u.Ref)).Gap(kit.Space2).Children(func() {
				head := []string{u.Ref, u.Kind, u.State}
				if u.Exit != nil {
					head = append(head, "exit "+strconv.Itoa(*u.Exit))
				}
				who := []string{stamp(u.Asked), u.Who, u.Task}
				ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, strings.Join(head, " · ")).FontSize(kit.Meta.Size).Bold()
					ui.Text(c, shownText(strings.Join(slices.DeleteFunc(who, func(s string) bool { return s == "" }), " · "))).
						FontSize(kit.Meta.Size).TextColor(p.neutral).Grow(1).MinWidth(0)
					open := a.sec.use == u.Ref
					label := "Output"
					if open {
						label = "Close output"
					}
					if host && u.Output && kit.LabeledButton(c, k, "secret-output:"+u.Ref, label, label+" of "+u.Ref, 0, false) {
						if open {
							a.sec.use = ""
						} else {
							a.openSecretOutput(u.Ref)
						}
					}
				})
				if u.Command != "" {
					ui.Text(c, shownText(u.Command)).Font(kit.Mono).FontSize(kit.Meta.Size)
				}
				for _, line := range []string{u.Why, u.Answer, u.Reason} {
					if line != "" {
						ui.Text(c, shownText(line)).FontSize(kit.Meta.Size).TextColor(p.neutral)
					}
				}
				if host && a.sec.use == u.Ref {
					a.secretOutput(c, k, p, u.Ref)
				}
			})
		}
	})
}

func (a *App) secretOutput(c *ui.Context, k kit.Colors, p palette, ref string) {
	switch {
	case !a.sec.outputRead:
		ui.Text(c, "Reading output…").FontSize(kit.Meta.Size).TextColor(p.neutral)
	case a.sec.outputErr != "":
		ui.Text(c, a.sec.outputErr).FontSize(kit.Meta.Size).TextColor(p.fail)
	case a.sec.output == "":
		ui.Text(c, "No output.").FontSize(kit.Meta.Size).TextColor(p.neutral)
	default:
		ui.Scroll(c).Key("secret-output-text:" + ref).MaxHeight(240).Padding(kit.Space10).Radius(kit.RadiusMD).
			Background(k.Panel).Focusable().Label("Output of " + ref).Children(func() {
			ui.Text(c, shownText(a.sec.output)).Font(kit.Mono).FontSize(kit.Meta.Size).Selectable()
		})
	}
}
