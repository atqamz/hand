package desktop

import (
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

type pick struct {
	model, other, effort, harness, account string
	scroll                                 ui.ScrollState
}

func (a *App) modelsKey() string {
	sup := a.Status.Supervisor
	if sup == nil {
		return a.Fleet.ID + "|none"
	}
	live := "live"
	if !sup.Live {
		live = "down"
	}
	return a.Fleet.ID + "|" + sup.Ref + "|" + live
}

func (a *App) syncModels() {
	if a.Model == nil || a.Fleet.ID == "" || !a.known() {
		return
	}
	if a.modelsBusy {
		a.modelsAgain = true
		return
	}
	key := a.modelsKey()
	if key == a.modelsFor && !a.modelsAgain {
		return
	}
	a.modelsAgain = false
	a.modelsFor = key
	a.loadModels()
}

func (a *App) loadModels() {
	if a.Model == nil || a.Fleet.ID == "" {
		return
	}
	read, fleet := a.Model, a.Fleet.ID
	key := a.modelsKey()
	a.modelsGen++
	gen := a.modelsGen
	a.modelsBusy = true
	post := a.Post
	ctx, cancel := context.WithTimeout(a.Context, a.pollTimeout())
	apply := func(m Models, err error) {
		if a.Fleet.ID != fleet || a.modelsGen != gen {
			return
		}
		a.modelsBusy = false
		if err != nil {
			a.modelsAgain = false
			a.modelErr = friendly(err)
			return
		}
		if a.modelsKey() != key {
			a.syncModels()
			return
		}
		a.Models, a.modelErr = m, ""
		a.modelsFor = key
		a.syncModels()
	}
	if post == nil {
		m, err := read.Models(ctx, fleet)
		cancel()
		apply(m, err)
		return
	}
	go func() {
		m, err := read.Models(ctx, fleet)
		cancel()
		post(func() { apply(m, err) })
	}()
}

func (a *App) startSupervisor(harness, model, effort, account string) {
	sup := a.Status.Supervisor
	if a.locked() || a.Model == nil || a.Fleet.ID == "" || sup != nil && sup.Live {
		return
	}
	read, fleet := a.Model, a.Fleet.ID
	a.modelOpen = false
	a.runControl("start", func(ctx context.Context) (Control, error) {
		return read.StartWith(ctx, fleet, harness, model, effort, account)
	})
}

func (a *App) switchSupervisor(sw Switch) {
	sup := a.Status.Supervisor
	if a.locked() || a.Model == nil || a.Fleet.ID == "" || sup == nil {
		return
	}
	if sw.Ref == "" {
		sw.Ref = sup.Ref
	}
	read, fleet := a.Model, a.Fleet.ID
	a.modelOpen = false
	a.runControl("switch", func(ctx context.Context) (Control, error) {
		return read.Switch(ctx, fleet, sw)
	})
}

func (a *App) cancelSwitch(ref string) {
	if ref == "" {
		ref = a.Models.DropRef
	}
	a.switchSupervisor(Switch{Ref: ref, Cancel: true})
}

func (a *App) refreshModels() {
	if a.Model == nil || a.Fleet.ID == "" || a.modelsBusy {
		return
	}
	read, fleet := a.Model, a.Fleet.ID
	key := a.modelsKey()
	a.modelsGen++
	gen := a.modelsGen
	a.modelsBusy = true
	post := a.Post
	ctx, cancel := context.WithTimeout(a.Context, a.pollTimeout())
	apply := func(r Refreshed, err error) {
		if a.Fleet.ID != fleet || a.modelsGen != gen {
			return
		}
		a.modelsBusy = false
		if err != nil {
			a.modelsAgain = false
			a.ActionErr, a.ActionWarn = friendly(err), false
			return
		}
		a.showReceipt(r.Receipt, r.Warn, "models:refresh")
		if r.Stale {
			a.modelsFor = ""
			a.syncModels()
			return
		}
		if a.modelsKey() != key {
			a.syncModels()
			return
		}
		a.Models, a.modelErr = r.Models, ""
		a.modelsFor = key
		a.picks, a.change = nil, pick{}
		a.syncModels()
	}
	if post == nil {
		r, err := read.RefreshModels(ctx, fleet, "")
		cancel()
		apply(r, err)
		return
	}
	go func() {
		r, err := read.RefreshModels(ctx, fleet, "")
		cancel()
		post(func() { apply(r, err) })
	}()
}

func (a *App) pickFor(h Harness) *pick {
	if a.picks == nil {
		a.picks = map[string]*pick{}
	}
	p, ok := a.picks[h.Name]
	if !ok {
		p = &pick{effort: h.Effort, account: firstAccount(h)}
		switch {
		case h.Model != "" && len(h.Groups) == 0:
			p.other = h.Model
		case h.Model != "":
			p.model = h.Model
		case needsModel(h):
			p.model = firstModel(h)
		}
		a.picks[h.Name] = p
	}
	return p
}

func firstAccount(h Harness) string {
	if len(h.Accounts) == 0 {
		return ""
	}
	return h.Accounts[0]
}

func accountOptions(h Harness) []kit.Option {
	options := make([]kit.Option, 0, len(h.Accounts))
	for _, name := range h.Accounts {
		options = append(options, kit.Option{Value: name, Label: name})
	}
	return options
}

func (a *App) pickAccount(h Harness, p *pick) string {
	if len(h.Accounts) == 0 {
		p.account = ""
		return ""
	}
	if !slices.Contains(h.Accounts, p.account) {
		p.account = h.Accounts[0]
	}
	return p.account
}

func modelNamed(h Harness, name string) (ModelOption, bool) {
	for _, g := range h.Groups {
		for _, m := range g.Models {
			if name != "" && m.Name == name {
				return m, true
			}
		}
	}
	return ModelOption{}, false
}

func (a *App) harnessNamed(name string) (Harness, bool) {
	for _, h := range a.Models.Harnesses {
		if h.Name == name {
			return h, true
		}
	}
	return Harness{}, false
}

func effortWord(h Harness) string {
	if h.Name == "opencode" {
		return "Variant"
	}
	return "Effort"
}

func modelOptions(h Harness, chosen, keep string) []kit.Option {
	var options []kit.Option
	if keep != "" {
		options = append(options, kit.Option{Label: keep})
	}
	for _, g := range h.Groups {
		for _, m := range g.Models {
			options = append(options, kit.Option{Value: m.Name, Label: m.Text})
		}
	}
	for _, name := range [...]string{h.Model, chosen} {
		if name != "" && !slices.ContainsFunc(options, func(o kit.Option) bool { return o.Value == name }) {
			options = append(options, kit.Option{Value: name, Label: name})
		}
	}
	return options
}

func effortOptions(h Harness, model, keep string) ([]kit.Option, bool) {
	listed := h.Efforts
	if m, ok := modelNamed(h, model); ok {
		listed = m.Efforts
	}
	if len(listed) == 0 {
		return nil, true
	}
	options := make([]kit.Option, 0, len(listed)+1)
	options = append(options, kit.Option{Label: keep})
	for _, e := range listed {
		options = append(options, kit.Option{Value: e, Label: e})
	}
	return options, false
}

func listedEffort(h Harness, model, effort string) string {
	options, _ := effortOptions(h, model, "")
	for _, o := range options {
		if o.Value == effort {
			return effort
		}
	}
	return ""
}

func (a *App) chosen(h Harness, p *pick) (string, string) {
	model := strings.TrimSpace(p.other)
	if model == "" {
		model = p.model
	}
	effort := strings.TrimSpace(p.effort)
	if _, hidden := effortOptions(h, p.model, ""); !hidden {
		effort = listedEffort(h, p.model, effort)
	}
	return model, effort
}

func unverified(h Harness, p *pick) bool {
	if p.model == "" {
		return false
	}
	m, ok := modelNamed(h, p.model)
	return ok && m.Unverified
}

func (a *App) openModelMenu() {
	a.modelOpen = true
	a.picks, a.change = nil, pick{}
	if a.modelsBusy {
		a.modelsAgain = true
	} else {
		a.loadModels()
	}
}

func (a *App) modelHead(c *ui.Context, k kit.Colors, p palette, sup *Supervisor) {
	if a.Models.Switching != "" {
		return
	}
	if a.Models.Current != "" && !a.Models.Switchable {
		ui.Text(c, modelLine(sup)).FontSize(kit.Body.Size).Bold()
		return
	}
	pill := ui.ButtonBase(c.Key("model-menu")).Height(kit.Control).Padding(0, kit.Space10).Gap(kit.Space6).
		Radius(kit.RadiusMD).Justify(ui.Center).AlignItems(ui.Center).Shrink(1).MinWidth(kit.Control).
		Cursor(ui.CursorPointer).Label("Model: " + modelLine(sup))
	pill.Children(func() {
		ui.Text(c, modelLine(sup)).FontSize(kit.Body.Size).Bold().SingleLine().Ellipsis("…").Shrink(1)
		ui.Icon(c, kit.Icon("chevron")).TextColor(k.Muted)
	})
	if pill.Clicked() {
		if a.modelOpen {
			a.modelOpen = false
		} else {
			a.openModelMenu()
		}
	}
	if !a.modelOpen {
		return
	}
	w, h := c.Size()
	width, room := float32(min(300, w-24)), menuRoom(float32(h), pill.Bounds())
	ui.PopoverBase(c, pill, &a.modelOpen, func(panel ui.Element) {
		kit.MenuPanel(c, k, panel, width, room)
		panel.Children(func() {
			ui.Scroll(c).FillWidth().MaxHeight(room).Children(func() {
				ui.Column(c).FillWidth().Gap(kit.Space8).Children(func() {
					switch {
					case a.modelErr != "":
						a.modelsError(c, k, p)
					case a.modelsBusy && len(a.Models.Harnesses) == 0:
						more(c, p, "Reading the models…")
					default:
						inner := width - 2*kit.Space12 - 2
						a.menuNow(c, k, p)
						a.menuChange(c, k, p, inner)
					}
				})
			})
		})
	})
}

func menuRoom(window float32, anchor ui.Rect) float32 {
	below, above := window-(anchor.Y+anchor.H), anchor.Y
	return max(max(below, above)-kit.Space8-kit.Space6, minMenuRoom)
}

const minMenuRoom = 120

func (a *App) menuNow(c *ui.Context, k kit.Colors, p palette) {
	kit.FieldLabel(c, k, "Running now")
	dl := func(label, value string) {
		ui.Row(c).Gap(kit.Space8).Children(func() {
			ui.Text(c, label).FontSize(kit.Meta.Size).Bold().TextColor(p.neutral).Width(56)
			ui.Text(c, value).FontSize(kit.Body.Size).SingleLine().Ellipsis("…").Grow(1)
		})
	}
	harnessName := a.Models.Current
	if sup := a.Status.Supervisor; sup != nil && sup.Harness == a.Models.Current {
		harnessName = accountLabel(sup.Harness, sup.Account)
	}
	dl("Harness", harnessName)
	if a.Models.Model != "" {
		dl("Model", a.Models.Model)
	}
	if a.Models.Effort != "" {
		h, _ := a.harnessNamed(a.Models.Current)
		dl(effortWord(h), a.Models.Effort)
	}
	if a.Models.ModelNote != "" {
		ui.Text(c, a.Models.ModelNote).FontSize(kit.Meta.Size).TextColor(p.wait)
	}
}

func (a *App) menuChange(c *ui.Context, k kit.Colors, p palette, width float32) {
	cur, ok := a.harnessNamed(a.Models.Current)
	if !ok {
		return
	}
	var options []kit.Option
	var unavailable []Harness
	for _, h := range a.Models.Harnesses {
		switch {
		case !supervisable(h):
		case h.Missing != "" && h.Name != cur.Name:
			unavailable = append(unavailable, h)
		case h.Name == cur.Name:
			options = append(options, kit.Option{Value: h.Name, Label: h.Name + " (running)"})
		default:
			options = append(options, kit.Option{Value: h.Name, Label: h.Name})
		}
	}
	target := cur
	if h, ok := a.harnessNamed(a.change.harness); ok && supervisable(h) && h.Missing == "" {
		target = h
	}
	a.change.harness = target.Name
	kit.FieldLabel(c, k, "Change harness, model or "+strings.ToLower(effortWord(cur)))
	kit.Form(c, k, func() {
		kit.FieldLabel(c, k, "Harness")
		kit.Select(c, k, &a.change.harness, options)
		if target.Name == cur.Name {
			a.menuFields(c, k, p, cur, &a.change, "keep "+orText(a.Models.Model, "current"),
				"keep "+orText(a.Models.Effort, "current"), a.Models.Model == "")
			label := "Switch after this turn"
			if a.Status.AgentState == "ready" {
				label = "Switch now"
			}
			model, effort := a.chosenBare(cur, &a.change, a.Models.Model == "")
			if kit.Button(c, k, "switch:now", label, width, a.locked() || model == "" && effort == "") {
				a.switchSupervisor(Switch{Model: model, Effort: effort})
			}
			if cur.Note != "" {
				ui.Text(c, cur.Note).FontSize(kit.Meta.Size).TextColor(p.wait)
			}
			return
		}
		pk := a.pickFor(target)
		a.menuFields(c, k, p, target, pk, keepDefault(target), "default", true)
		ref := a.Status.Supervisor.Ref
		ui.Text(c, "Stops "+ref+" and starts a new session on "+target.Name+"; "+ref+"'s conversation stays in Chat.").
			FontSize(kit.Meta.Size)
		working, blocked := a.Status.AgentState == "working", a.Status.Supervisor != nil && a.Status.Supervisor.Blocked
		switch {
		case working:
			ui.Text(c, ref+" is working; switch harness when its turn ends, or interrupt it first").
				FontSize(kit.Meta.Size).TextColor(p.wait)
		case blocked:
			ui.Text(c, ref+" is blocked; answer its screen or wait until it is idle, then switch harness").
				FontSize(kit.Meta.Size).TextColor(p.wait)
		}
		model, effort := a.chosenBare(target, pk, true)
		if kit.Button(c, k, "switch:"+target.Name, "Switch to "+target.Name, width, a.locked() || working || blocked || model == "" && needsModel(target)) {
			a.switchSupervisor(Switch{Harness: target.Name, Model: model, Effort: effort})
		}
		if target.Note != "" {
			ui.Text(c, target.Note).FontSize(kit.Meta.Size).TextColor(p.wait)
		}
	})
	a.unavailable(c, k, p, unavailable)
}

func firstModel(h Harness) string {
	for _, g := range h.Groups {
		for _, m := range g.Models {
			return m.Name
		}
	}
	return ""
}

func supervisable(h Harness) bool { return h.Name != "copilot" }

func needsModel(h Harness) bool { return h.Name != "opencode" }

func keepDefault(h Harness) string {
	if needsModel(h) {
		return ""
	}
	return "default"
}

func hasModel(pk *pick) bool { return pk.model != "" || strings.TrimSpace(pk.other) != "" }

func noVariant(h Harness, pk *pick, bare bool) bool {
	return bare && h.Name == "opencode" && !hasModel(pk)
}

func (a *App) chosenBare(h Harness, p *pick, bare bool) (string, string) {
	model, effort := a.chosen(h, p)
	if model == "" && noVariant(h, p, bare) {
		effort = ""
	}
	return model, effort
}

func orText(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

type formField struct {
	label string
	draw  func()
}

const otherModel = "Other model"

func (a *App) menuFields(c *ui.Context, k kit.Colors, p palette, h Harness, pk *pick, keepModel, keepEffort string, bare bool) {
	for _, f := range a.modelFields(c, k, p, h, pk, keepModel, keepEffort, bare) {
		kit.FieldLabel(c, k, f.label)
		f.draw()
	}
}

func (a *App) modelFields(c *ui.Context, k kit.Colors, p palette, h Harness, pk *pick, keepModel, keepEffort string, bare bool) []formField {
	text := func(label string, value *string, placeholder, name string) formField {
		return formField{label, func() {
			a.trackField(ui.TextInput(c, value).Placeholder(placeholder).Label(h.Name + " " + name))
		}}
	}
	effort := strings.ToLower(effortWord(h))
	if len(h.Groups) == 0 {
		fields := []formField{text("Model", &pk.other, orText(h.Model, "model"), "model")}
		if !noVariant(h, pk, bare) {
			fields = append(fields, text(effortWord(h), &pk.effort, orText(h.Effort, "effort"), effort))
		}
		return fields
	}
	fields := []formField{
		{"Model", func() {
			kit.SelectScrolling(c, k, &pk.model, modelOptions(h, pk.model, keepModel), &pk.scroll).Description("Model")
		}},
		text(otherModel, &pk.other, otherModel, "other model"),
	}
	if noVariant(h, pk, bare) {
		return fields
	}
	options, hidden := effortOptions(h, pk.model, keepEffort)
	switch {
	case !hidden:
		pk.effort = listedEffort(h, pk.model, pk.effort)
		fields = append(fields, formField{effortWord(h), func() {
			kit.Select(c, k, &pk.effort, options).Description(effortWord(h))
			if unverified(h, pk) {
				ui.Text(c, "efforts unverified").FontSize(kit.Meta.Size).Bold().TextColor(p.wait)
			}
		}})
	case h.Name == "opencode":
		fields = append(fields, text(effortWord(h), &pk.effort, "variant", "variant"))
	default:
		pk.effort = ""
	}
	return fields
}

func (a *App) unavailable(c *ui.Context, k kit.Colors, p palette, harnesses []Harness) {
	if len(harnesses) == 0 {
		return
	}
	kit.FieldLabel(c, k, "Unavailable")
	for _, h := range harnesses {
		ui.Text(c, h.Name+": "+h.Missing).FontSize(kit.Meta.Size).TextColor(p.wait)
	}
}

func (a *App) modelsError(c *ui.Context, k kit.Colors, p palette) {
	ui.Text(c, "The models could not be read").FontSize(kit.Body.Size).Bold().TextColor(p.fail)
	ui.Text(c, a.modelErr).FontSize(kit.Meta.Size)
	if kit.Button(c, k, "models:retry", "Retry", 0, a.modelsBusy) {
		a.loadModels()
	}
}
