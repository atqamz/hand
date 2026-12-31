package desktop

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	startNeed      = "nosup:"
	startCard      = 500
	startTwoFields = 360
	startSays      = "It takes your messages and starts new workers. Workers that already run keep going."
)

func stopped(sup *Supervisor) bool { return sup == nil || !sup.Live && sup.Status != "running" }

func (a *App) unsupervised() bool { return a.statusRead && stopped(a.Status.Supervisor) }

func (a *App) statusOld() bool { return a.errStatus || a.statusBehind }

func (a *App) resumeWaits(items []Need) bool {
	sup := a.Status.Supervisor
	return slices.ContainsFunc(items, func(n Need) bool { return n.Kind == "resume" }) ||
		sup != nil && !sup.Live && sup.Resumable &&
			(sup.Status == "interrupted" || sup.Status == "exited" || sup.Status == "failed" && sup.ResumeHold != "")
}

func (a *App) withStart(items []Need) []Need {
	if !a.unsupervised() || a.resumeWaits(items) {
		return items
	}
	start := Need{Kind: "nosup", Tone: "wait", Word: "NO SUPERVISOR"}
	out := make([]Need, 1, len(items)+1)
	for _, n := range items {
		if needKey(n) == startNeed {
			start = n
			start.Excerpt = n.Title
			continue
		}
		out = append(out, n)
	}
	start.Title = "Start a supervisor"
	out[0] = start
	return out
}

func (a *App) startShown() bool {
	return a.unsupervised() && a.needAt(a.visibleNeeds(), startNeed) >= 0
}

func (a *App) startAdded() bool {
	return a.needAt(a.Status.Needs.Items, startNeed) < 0 && a.startShown()
}

func (a *App) listWaits() (n int, worst string) {
	n, worst = a.waitingNeeds(), a.Status.Needs.Worst
	if a.startAdded() {
		return n + 1, cmp.Or(worst, "nosup")
	}
	return n, worst
}

func (a *App) settleStart() {
	sup := a.Status.Supervisor
	if stopped(sup) {
		return
	}
	a.startErr = ""
	if a.needClosedTop == startNeed {
		a.needClosedTop = ""
	}
	if sup.Status == "running" && !a.modelOpen {
		a.startHarness, a.picks = "", nil
	}
}

func (a *App) startFailed() {
	if !a.startShown() {
		return
	}
	a.startErr, a.startSay = a.ActionErr, "The supervisor did not start: "+a.ActionErr
	if a.unfolded() == startNeed {
		a.ActionErr = ""
	}
}

func (a *App) startChoice() (Harness, bool) {
	can := func(h Harness) bool { return supervisable(h) && h.Missing == "" }
	if h, ok := a.harnessNamed(a.startHarness); ok && can(h) {
		return h, true
	}
	if h, ok := a.harnessNamed(a.Models.Current); ok && can(h) {
		return h, true
	}
	if i := slices.IndexFunc(a.Models.Harnesses, can); i >= 0 {
		return a.Models.Harnesses[i], true
	}
	return Harness{}, false
}

func (a *App) startNeedBody(c *ui.Context, k kit.Colors, p palette, need Need) {
	if need.Excerpt != "" {
		ui.Text(c, need.Excerpt+".").FontSize(kit.Body.Size)
	}
	ui.Text(c, startSays).FontSize(kit.Body.Size)
	switch {
	case a.modelErr != "":
		a.modelsError(c, k, p)
	case len(a.Models.Harnesses) == 0:
		more(c, p, "Reading the models…")
	default:
		a.startForm(c, k, p)
	}
	if a.startSay != "" {
		c.Announce(a.startSay)
		a.startSay = ""
	}
	if a.startErr != "" {
		ui.Column(c).Label("The start failed").Gap(kit.Space2).Children(func() {
			ui.Text(c, "The supervisor did not start").FontSize(kit.Body.Size).Bold().TextColor(p.fail)
			ui.Text(c, a.startErr).FontSize(kit.Meta.Size).TextColor(p.fail)
		})
	}
}

func (a *App) startForm(c *ui.Context, k kit.Colors, p palette) {
	h, ok := a.startChoice()
	if ok {
		pk := a.pickFor(h)
		var options []kit.Option
		for _, h := range a.Models.Harnesses {
			if supervisable(h) && h.Missing == "" {
				options = append(options, kit.Option{Value: h.Name, Label: h.Name})
			}
		}
		harness := h.Name
		fields := []formField{{"Harness", func() {
			kit.Select(c, k, &harness, options).Description("Harness")
		}}}
		fields = append(fields, a.modelFields(c, k, p, h, pk, keepDefault(h), "default", true)...)
		if a.pickAccount(h, pk) != "" {
			fields = append(fields, formField{"Account", func() {
				kit.Select(c, k, &pk.account, accountOptions(h)).Description("Account")
			}})
		}
		if i := slices.IndexFunc(fields, func(f formField) bool { return f.label == otherModel }); i >= 0 {
			other := fields[i]
			fields = append(slices.Delete(fields, i, i+1), other)
		}
		model, other, effort, account := pk.model, pk.other, pk.effort, pk.account
		a.startGrid(c, k, fields)
		a.hold.noted = a.hold.noted || a.typingIn == typingForm
		if harness != h.Name || model != pk.model || other != pk.other || effort != pk.effort || account != pk.account {
			a.hold.acted = 3
		}
		if harness != h.Name {
			a.startHarness, a.startErr = harness, ""
			c.Invalidate()
		}
		if h.Note != "" {
			ui.Text(c, h.Note).FontSize(kit.Meta.Size).TextColor(p.wait)
		}
	}
	var unavailable []Harness
	for _, h := range a.Models.Harnesses {
		if supervisable(h) && h.Missing != "" {
			unavailable = append(unavailable, h)
		}
	}
	a.unavailable(c, k, p, unavailable)
}

func (a *App) startGrid(c *ui.Context, k kit.Colors, fields []formField) {
	grid := ui.Column(c.Key("start-form")).FillWidth().Label("Start a supervisor").Gap(kit.Space10)
	across := 2
	if w := grid.Bounds().W; w > 0 && w < startTwoFields {
		across = 1
	}
	grid.Children(func() {
		for row := range slices.Chunk(fields, across) {
			ui.Row(c).FillWidth().Gap(kit.Space12).AlignItems(ui.Start).Children(func() {
				for _, f := range row {
					ui.Column(c.Key("field:" + f.label)).Basis(0).Grow(1).MinWidth(0).Gap(kit.Space4).AlignItems(ui.Stretch).Children(func() {
						kit.FieldLabel(c, k, f.label)
						f.draw()
					})
				}
			})
		}
	})
}

func (a *App) startAnswer(c *ui.Context, k kit.Colors, p palette, need Need) {
	h, ok := a.startChoice()
	sup := a.Status.Supervisor
	off := a.locked() || a.statusOld() || !stopped(sup) || a.modelErr != "" || !ok || needsModel(h) && !hasModel(a.pickFor(h))
	label := "Start supervisor"
	if a.BusyAction == "start" || sup != nil && sup.Live && sup.Status != "running" {
		label = "Starting…"
	}
	var b ui.Element
	ui.Row(c).Gap(kit.Space12).AlignItems(ui.Center).Children(func() {
		b = kit.PrimaryElement(c, k, "nosup-start", label, 0, off).Shrink(0)
		if a.statusOld() {
			ui.Text(c, "The board could not be read").FontSize(kit.Meta.Size).TextColor(p.wait).Shrink(1).MinWidth(0)
		}
	})
	if a.pressed(c, b, a.keysOf(need), "start", &a.answerScroll.Handle) && !off {
		pk := a.pickFor(h)
		model, effort := a.chosenBare(h, pk, true)
		a.startHarness = h.Name
		a.startSupervisor(h.Name, model, effort, a.pickAccount(h, pk))
	}
}

func (a *App) onStart(c *ui.Context) bool {
	h := a.view.at["start"]
	return h != nil && c.Focused(*h)
}

func (a *App) waitsHint() string {
	hint := a.Status.ComposerHint
	if !a.unsupervised() {
		return hint
	}
	if a.statusOld() {
		return "The board could not be read; your draft stays."
	}
	why, _, _ := strings.Cut(hint, "; your message waits")
	return cmp.Or(strings.TrimSuffix(strings.TrimSpace(why), "."), "No supervisor is running") + "; your draft stays."
}

func (a *App) composerAsks() string {
	switch {
	case !a.unsupervised():
		return "Message the supervisor"
	case a.resumeWaits(a.Status.Needs.Items):
		return "Resume the supervisor to send a message"
	}
	return "Start a supervisor to send a message"
}
