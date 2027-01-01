package desktop

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	minChat    = 360
	minWork    = 440
	firstW     = 1100
	chatVW     = .38
	chatLow    = 400
	chatHigh   = 720
	blockedMax = 180
	headRow    = 545
	buttonsRow = 420
	factsRow   = 680
)

func chatWidth(pref, total, viewport float32) float32 {
	if pref <= 0 {
		pref = min(max(viewport*chatVW, chatLow), chatHigh)
	}
	return min(max(pref, minChat), max(minChat, total-minWork))
}

func (a *App) panes(c *ui.Context, k kit.Colors, p palette, work func()) {
	box := ui.Column(c.Key("panes")).Grow(1).MinHeight(0)
	total, side := box.Bounds().W, float32(kit.SidebarWidth+kit.ListWidth)
	if total <= 0 {
		total = firstW - side
	}
	if total != a.paneW {
		a.paneW = total
		c.Invalidate()
	}
	if a.collapsedSupervisor() {
		a.workW = max(total-kit.SupStrip, 0)
		box.Children(func() {
			ui.Row(c).Grow(1).MinHeight(0).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).FillHeight().Children(work)
				a.supervisorStrip(c, k, p)
			})
		})
		return
	}
	if work == nil {
		a.workW = 0
		box.Children(func() { splitClosed(c, func() { a.chatPane(c, k, p) }) })
		return
	}
	split := max(total-chatWidth(a.Chat, total, total+side), 0)
	a.workW = split
	box.Children(func() {
		sp := ui.Split(c, &split, work, func() { a.chatPane(c, k, p) }).Grow(1)
		if sp.Changed() {
			if chat := chatWidth(total-split, total, total+side); chat != a.Chat {
				a.Chat = chat
				a.settlePrefs()
			}
		}
	})
}

func splitClosed(c *ui.Context, second func()) {
	ui.Row(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
			ui.Box(c)
			ui.Box(c)
			ui.Box(c).Grow(1).MinWidth(0).Clip().Children(second)
		})
	})
}

func (a *App) objectLayout(c *ui.Context, k kit.Colors, p palette) {
	if !a.splitFits() {
		a.workW = a.middleWidth()
		if a.narrow {
			a.workW, _ = c.Size()
		}
		a.viewer(c, k, p)
		return
	}
	a.panes(c, k, p, func() { a.viewer(c, k, p) })
}

func (a *App) collapsedSupervisor() bool {
	return a.supCollapsed && a.viewerOpen() && a.splitFits()
}

func (a *App) toggleSupervisor() {
	a.supCollapsed = !a.supCollapsed
	a.viewerFocus = true
}

func (a *App) supervisorStrip(c *ui.Context, k kit.Colors, p palette) {
	sup := a.knownSupervisor()
	name := "Supervisor"
	if sup != nil {
		name += " " + sup.Ref + " " + a.supWord()
	}
	ui.Column(c).Width(kit.SupStrip).FillHeight().Shrink(0).Background(k.Chat).
		BorderWidth(0, 0, 0, 1).BorderColor(k.Line).AlignItems(ui.Center).
		Padding(kit.Space8, 0).Gap(kit.Space10).Label(name).Children(func() {
		a.supervisorToggle(c, k, "Expand the supervisor")
		if sup == nil {
			return
		}
		word := a.supWord()
		stateSign(c, k, word)
		ui.Text(c, sup.Ref).Font(kit.Mono).FontSize(kit.Meta.Size).Bold().SingleLine().TextColor(k.FG)
	})
}

func (a *App) supervisorToggle(c *ui.Context, k kit.Colors, label string) {
	btn := ui.ButtonBase(c.Key("supervisor:toggle")).Size(kit.Control, kit.Control).Radius(kit.RadiusMD).
		Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(label)
	btn.Children(func() { ui.Icon(c, kit.Icon("sidebar")).TextColor(k.Muted) })
	if btn.Clicked() {
		a.toggleSupervisor()
	}
}

func (a *App) chatPane(c *ui.Context, k kit.Colors, p palette) {
	k.Muted, p.neutral = k.ChatMuted, k.ChatMuted
	pane := ui.Column(c.Key("chat")).Fill().MinHeight(0).Background(k.Chat)
	if dropped := pane.DroppedFiles(); len(dropped) > 0 {
		a.Attach(dropped...)
	}
	width := pane.Bounds().W
	if width <= 0 && a.narrow {
		width, _ = c.Size()
	}
	if !a.narrow {
		width = a.middleWidth()
		if a.splitFits() && a.viewerOpen() {
			width = chatWidth(a.Chat, width, width+kit.SidebarWidth+kit.ListWidth)
		}
	}
	pane.Children(func() {
		a.paneHead(c, k, p, width)
		if a.TimelineErr != "" || a.OlderErr != "" {
			ui.Scroll(c).MaxHeight(blockedMax).Padding(12, 16, 0).Children(func() {
				ui.Column(c).Gap(8).Children(func() { a.timelineError(c, p) })
			})
		}
		pinned, reading := !a.away(), a.logBox.FocusWithin(c)
		if pinned {
			a.latestNew = 0
		}
		from, last := min(a.scroll.Y, a.scroll.MaxY), a.scroll.MaxY
		if !reading && a.scroll.Y == math.MaxFloat32 {
			a.scroll.Y = a.scroll.MaxY
		}
		m := composerMargin(width)
		column := max(width-2*m, 0)
		var item ui.Element
		feed := ui.Column(c.Key("feed")).Grow(1).MinHeight(0).Bind(&a.feedBox)
		feed.Children(func() {
			scroll := ui.Scroll(c.Key("chat-scroll")).Label("The conversation").Grow(1).Padding(kit.Space16, m, 0).TrackScroll(&a.scroll)
			held := max(scroll.Bounds().H-32, 0)
			if held != a.chatH {
				a.chatH = held
				c.Invalidate()
			}
			if pinned && reading {
				services := c.Services()
				scroll.Draw(func(*ui.Painter, ui.Rect) {
					if a.scroll.MaxY > last && a.scroll.Y >= from && a.scroll.Y < a.scroll.MaxY {
						a.scroll.Y = a.scroll.MaxY
						services.Invalidate()
					}
				})
			}
			scroll.Children(func() {
				ui.Column(c).FillWidth().MinHeight(held).Children(func() {
					log := ui.Column(c).Selectable().FillWidth().Grow(1).Shrink(0).Justify(ui.End).Bind(&a.logBox)
					log.Children(func() { a.timelineEntries(c, k, p, log, column) })
					item = a.openItem(c, k, p, held)
				})
				if !reading && a.scroll.Y == math.MaxFloat32 {
					a.scroll.Y, pinned = a.scroll.MaxY, true
				}
				end := ui.Box(c).Height(kit.Space16).Shrink(0)
				if pinned && !reading && (item.Bounds().H <= held || !item.FocusWithin() && a.view.shown.IsZero()) {
					end.ScrollIntoView()
				}
			})
			ui.Box(c).Absolute().Top(0).Left(m).Right(m).Height(kit.Space16).
				Gradient(k.Chat, k.Chat.Alpha(0), 180).IgnoreInput(true)
		})
		if top := feed.Bounds().Y; top != a.feedTop {
			a.feedTop = top
			c.Invalidate()
		}
		taken := a.feedTop + a.composerRim()
		if item != (ui.Element{}) && !a.folded() {
			taken += minItemView
			feed.MinHeight(minItemView)
		}
		a.composer(c, k, p, width, taken)
		if !item.FocusWithin() && keyAnswerPaste.pressedIn(pane) {
			a.pasteImage(c.Services())
		}
		if pane.FileDragOver() && a.canAttach() {
			kit.DropVeil(c, k, kit.DropNote)
		}
	})
}

func (a *App) timelineError(c *ui.Context, p palette) {
	fail := func(key, title, msg string, retry func()) {
		ui.Column(c).Gap(6).Padding(12).Radius(kit.RadiusLG).Background(p.failBG).Border(1, p.fail).Children(func() {
			ui.Text(c, title).FontSize(kit.Body.Size).Bold().TextColor(p.fail)
			ui.Text(c, msg).FontSize(kit.Meta.Size)
			if ui.Button(c.Key(key), "Retry").Clicked() {
				retry()
			}
		})
	}
	if a.TimelineErr != "" {
		fail("timeline:retry", "The conversation could not be read", a.TimelineErr, a.Retry)
	}
	if a.OlderErr != "" {
		fail("timeline:older-retry", "The earlier messages could not be read", a.OlderErr, func() {
			a.focusSecretCard()
			a.Older()
		})
	}
}

func (a *App) known() bool {
	return a.statusRead && !a.errStatus && (!a.Loading || a.recalled)
}

func supervisorWord(st Status) string {
	sup := st.Supervisor
	switch {
	case sup == nil:
		return "no supervisor"
	case sup.Status != "running":
		if sup.Live {
			return "starting"
		}
		if sup.ResumeHold != "" {
			return "held"
		}
		return sup.Status
	case st.Line == "unreachable":
		return st.Line
	case sup.Blocked:
		return "blocked"
	case sup.Held:
		return "held"
	}
	for _, n := range st.Needs.Items {
		if n.Kind == "limited" && n.Ref == sup.Ref {
			return "limited"
		}
	}
	if st.AgentState == "working" {
		return "working"
	}
	return "ready"
}

func (a *App) supWord() string {
	if !a.known() {
		return ""
	}
	return supervisorWord(a.Status)
}

func (a *App) needWord(n Need) string {
	switch n.Kind {
	case "blocked", "limited", "resume":
		if sup := a.Status.Supervisor; sup != nil && n.Ref == sup.Ref && a.known() {
			return strings.ToUpper(a.supWord())
		}
	}
	return n.Word
}

func (a *App) headState(c *ui.Context, p palette, ref string) {
	word := a.supWord()
	if word == "" {
		word = "unknown"
	}
	ui.Row(c).Gap(kit.Space4).AlignItems(ui.Center).Shrink(0).Children(func() {
		stateSign(c, kit.ColorsFor(p.dark), word)
		if ref != "" {
			ui.Text(c, ref).Font(kit.Mono).FontSize(kit.Meta.Size).Bold().SingleLine()
		}
		ui.Text(c, word).FontSize(kit.Meta.Size).Bold().TextColor(stateColor(word, p)).SingleLine()
	})
}

func (a *App) knownSupervisor() *Supervisor {
	if !a.known() {
		return nil
	}
	return a.Status.Supervisor
}

func (a *App) paneHead(c *ui.Context, k kit.Colors, p palette, width float32) {
	sup := a.Status.Supervisor
	need, wide, buttons := float32(headRow), float32(factsRow), float32(buttonsRow)
	if a.viewerOpen() && !a.narrow {
		need += kit.Control + kit.Space8
		wide += kit.Control + kit.Space8
		buttons += kit.Control + kit.Space8
	}
	own := sup != nil && sup.Status == "running" && a.Models.Switching == "" && width < need
	factsBelow := sup != nil && !own && width < wide && a.hasFacts()
	stacked := sup != nil && width > 0 && width < buttons
	if a.known() && sup != nil && sup.Status != "running" && width > 0 {
		row := a.stoppedHeadWidth(c, sup)
		factsBelow = factsBelow || a.hasFacts() && row+a.headFactsWidth(c) > width
		stacked = stacked || row > width
	}
	below := a.known() && sup != nil && (a.Models.Switching != "" || own || factsBelow || stacked)
	head := ui.Column(c).FillWidth().MinHeight(0).Shrink(0).Label("Supervisor")
	if below {
		head.BorderWidth(0, 0, 1, 0).BorderColor(k.Line)
	}
	head.Children(func() {
		row := ui.Row(c).FillWidth().MinHeight(kit.Sheet).Padding(kit.Space8, kit.Space16).Gap(kit.Space8).
			AlignItems(ui.Center)
		if !below {
			row.BorderWidth(0, 0, 1, 0).BorderColor(k.Line)
		}
		row.Children(func() {
			switch {
			case !a.known(), sup == nil:
				a.headState(c, p, "")
				a.headFacts(c, p)
				ui.Spacer(c)
			default:
				a.headState(c, p, sup.Ref)
				if sup.Status != "running" {
					a.modelOpen = false
					ui.Text(c, modelLine(sup)).FontSize(kit.Body.Size).Bold().SingleLine().Ellipsis("…").Grow(1)
				} else {
					ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
						if !own {
							a.modelHead(c, k, p, sup)
						}
					})
				}
				if !own && !factsBelow {
					a.headFacts(c, p)
				}
				if !stacked {
					a.controls(c, k, sup)
				}
			}
			if a.viewerOpen() && !a.narrow {
				a.supervisorToggle(c, k, "Collapse the supervisor")
			}
			a.overflow(c, k, a.knownSupervisor())
		})
		if !a.known() || sup == nil {
			return
		}
		if factsBelow {
			ui.Row(c).FillWidth().Wrap().Padding(0, kit.Space16, kit.Space8).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
				a.headFacts(c, p)
			})
		}
		if own {
			ui.Row(c).FillWidth().Wrap().Padding(0, kit.Space16, kit.Space8).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
				a.modelHead(c, k, p, sup)
				a.headFacts(c, p)
			})
		}
		if stacked {
			ui.Row(c).FillWidth().Wrap().Justify(ui.End).Padding(0, kit.Space16, kit.Space8).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
				a.controls(c, k, sup)
			})
		}
		a.blockedPointer(c, k)
		a.holdLine(c, k, sup)
		if a.Models.Switching != "" {
			ui.Row(c).FillWidth().Padding(0, kit.Space16, kit.Space8).Gap(kit.Space8).
				AlignItems(ui.Center).Children(func() {
				ui.Text(c, "next turn: "+switchLine(a.Models.Switching)).FontSize(kit.Body.Size).Bold().
					TextColor(p.wait).SingleLine().Ellipsis("…").Grow(1)
				if kit.Button(c, k, "switch:cancel", "Cancel switch", 120, a.locked()) {
					a.cancelSwitch(a.Models.DropRef)
				}
			})
		}
	})
}

func (a *App) stoppedHeadWidth(c *ui.Context, sup *Supervisor) float32 {
	word := a.supWord()
	w := 2*kit.Space16 + 16 + 2*kit.Space4 +
		textWidth(c, sup.Ref, kit.Mono, kit.Meta, 700) + textWidth(c, word, kit.Sans, kit.Meta, 700) +
		kit.Space8 + textWidth(c, modelLine(sup), kit.Sans, kit.Body, 700)
	button := func(label string) float32 {
		return kit.Space8 + textWidth(c, label, kit.Sans, kit.Body, 400) + 2*kit.Space10 + 2
	}
	if !sup.Live && a.Models.Drop != "" {
		w += button("Drop switch")
	}
	switch {
	case sup.Live:
		w += kit.Space8 + textWidth(c, "starting…", kit.Sans, kit.Body, 400)
	case sup.Resumable:
		w += button("Resume") + 16 + kit.Space6
	default:
		w += button("Start new, same as "+sup.Ref) + 16 + kit.Space6
	}
	if a.viewerOpen() && !a.narrow {
		w += kit.Space8 + kit.Control
	}
	return w + kit.Space8 + kit.Control
}

func textWidth(c *ui.Context, text, font string, role kit.Role, weight int) float32 {
	w, _ := c.MeasureText(1e6, ui.Span{Text: text, Font: font, Size: role.Size, Weight: weight})
	return w
}

func (a *App) blockedPointer(c *ui.Context, k kit.Colors) {
	if !a.blockedHint() || !slices.ContainsFunc(a.Status.Needs.Items, func(n Need) bool {
		return n.Kind == "blocked" && n.Ref == a.Status.Supervisor.Ref && needKey(n) != a.unfolded()
	}) {
		return
	}
	text := "Open the screen"
	if ask := a.Status.Supervisor.Ask; ask != nil && ask.Question != "" {
		text = "Open the question"
	}
	ui.Row(c).FillWidth().Padding(kit.Space8, kit.Space16).Children(func() {
		link := ui.ButtonBase(c.Key("head:blocked")).Cursor(ui.CursorPointer).Label(text)
		link.Children(func() {
			ui.Text(c, text).FontSize(kit.Meta.Size).Bold().TextColor(k.Accent).SingleLine().Ellipsis("…")
		})
		if link.Clicked() {
			a.openBlockedNeed()
		}
	})
}

func (a *App) holdLine(c *ui.Context, k kit.Colors, sup *Supervisor) {
	if sup.ResumeHold == "" || sup.Live || sup.Status == "running" {
		return
	}
	ui.Row(c).FillWidth().Padding(0, kit.Space16, kit.Space8).Children(func() {
		ui.Text(c, "Held: it "+sup.ResumeHold+". Resume starts it again.").FontSize(kit.Body.Size).TextColor(k.Fail)
	})
}

func switchLine(switching string) string {
	model, effort, ok := strings.Cut(switching, " ")
	if !ok {
		return switching
	}
	return model + " · " + effort
}

func modelLine(sup *Supervisor) string {
	line := sup.Model
	if line == "" {
		line = accountLabel(sup.Harness, sup.Account)
	} else if sup.Account != "" && sup.Account != "default" {
		line = accountLabel(sup.Harness, sup.Account) + " · " + line
	}
	if sup.Effort != "" {
		line += " · " + sup.Effort
	}
	return line
}

func (a *App) controls(c *ui.Context, k kit.Colors, sup *Supervisor) {
	button := func(action, label, busy string, icon *ui.SVG, l look) bool {
		if a.BusyAction == action {
			label = busy
		}
		return headButton(c, "control:"+action, label, icon, l, a.locked() || action == "start" && a.statusOld())
	}
	stopWidth := max(headButtonWidth(c, "Confirm"), headButtonWidth(c, "Stopping…")) + 16 + kit.Space6
	plain := look{edge: k.LineStrong, fg: k.FG, bg: k.BG}
	danger := look{edge: k.Fail, fg: k.Fail, bg: k.BG}
	if !sup.Live && a.Models.Drop != "" {
		if headButton(c, "switch:drop", "Drop switch", nil, plain, a.locked()) {
			a.cancelSwitch(a.Models.DropRef)
		}
	}
	switch {
	case sup.Status == "running":
		if a.Status.AgentState == "working" && !sup.Blocked &&
			button("interrupt", "Interrupt", "Interrupting…", kit.Icon("stop"), danger) {
			a.Supervise("interrupt")
		}
		if sup.Blocked && button("force", "Force", "Forcing…", kit.Icon("send"), plain) {
			a.Supervise("force")
		}
		stop, label := look{edge: k.LineStrong, fg: k.Muted, bg: k.BG}, "Stop"
		if a.StopArmed && a.stopRef == sup.Ref {
			stop, label = look{edge: k.Fail, fg: k.Fail, bg: k.FailBG, spoken: "Confirm: press again to stop"}, "Confirm"
		}
		stop.width = stopWidth
		if button("stop", label, "Stopping…", kit.Icon("power"), stop) {
			a.PressStop()
		}
	case sup.Live:
		ui.Text(c, "starting…").FontSize(kit.Body.Size).TextColor(k.Muted)
	case sup.Resumable:
		resume := look{edge: ui.Transparent, fg: k.OnPrimary, bg: k.Primary}
		if a.startShown() {
			resume = plain
		}
		if button("resume", "Resume", "Resuming…", kit.Icon("play"), resume) {
			a.Supervise("resume")
		}
	default:
		if button("start", "Start new, same as "+sup.Ref, "Starting…", kit.Icon("plus"), plain) {
			a.Supervise("start")
		}
	}
}

type keyChoice struct {
	Label  string
	Keys   []string
	Action string
}

func supervisorKeyChoices(sup *Supervisor) []keyChoice {
	if sup.Ask != nil {
		return askKeyChoices(sup.Ask)
	}
	return fixedKeyChoices("key:")
}

func fixedKeyChoices(prefix string) []keyChoice {
	choices := make([]keyChoice, 0, len(supervisorControlKeys))
	for _, key := range supervisorControlKeys {
		label := key
		if l, ok := supervisorKeyLabels[key]; ok {
			label = l
		}
		choices = append(choices, keyChoice{Label: label, Keys: []string{key}, Action: prefix + key})
	}
	return choices
}

func askKeyChoices(ask *Ask) []keyChoice {
	choices := make([]keyChoice, 0, len(ask.Options))
	for _, option := range ask.Options {
		choices = append(choices, keyChoice{
			Label: option.Label, Keys: option.Keys, Action: "key:" + strings.Join(option.Keys, " "),
		})
	}
	return choices
}

func workerKeyChoices(need Need) []keyChoice {
	options := need.Options
	if len(options) == 0 && need.Keys != nil {
		options = need.Keys.Options
	}
	if len(options) == 0 {
		return fixedKeyChoices("akey:" + need.Ref + ":")
	}
	choices := make([]keyChoice, 0, len(options))
	for _, option := range options {
		choices = append(choices, keyChoice{
			Label: option.Label, Keys: option.Keys,
			Action: "akey:" + need.Ref + ":" + strings.Join(option.Keys, " "),
		})
	}
	return choices
}

func (a *App) keyButtons(c *ui.Context, p palette, need Need, choices []keyChoice, disabled bool, act func(keyChoice)) {
	k := kit.ColorsFor(p.dark)
	for i, choice := range choices {
		option := choice
		of := a.keysOf(need)
		off := disabled || a.locked()
		button := kit.AnswerButton(c, k, option.Action, option.Label, len(option.Keys) == 1 && option.Keys[0] == option.Label[:min(len(option.Label), 1)],
			a.BusyAction == option.Action, off)
		name := option.Action
		if slices.IndexFunc(choices, func(ch keyChoice) bool { return ch.Action == option.Action }) != i {
			name += "#" + strconv.Itoa(i)
		}
		if a.pressed(c, button, of, name, &a.answerScroll.Handle) && !off && !a.settling() {
			act(option)
		}
	}
}

func (a *App) workerKeyButtons(c *ui.Context, p palette, need Need) {
	enabled := need.Keys != nil
	ui.Row(c).Gap(6).Wrap().Children(func() {
		a.keyButtons(c, p, need, workerKeyChoices(need), !enabled, func(choice keyChoice) {
			a.pressWorker(need, choice)
		})
	})
}

const (
	overflowIcon = "gear"
	overflowTip  = "Refresh, models, notifications"
)

func (a *App) overflow(c *ui.Context, k kit.Colors, sup *Supervisor) {
	more := ui.ButtonBase(c.Key("more")).Size(kit.Control, kit.Control).Radius(kit.RadiusMD).
		Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("More").Description(overflowTip)
	more.Children(func() { ui.Icon(c, kit.Icon(overflowIcon)).TextColor(k.Muted) })
	ui.TooltipBase(c, more, func(tip ui.Element) {
		tip.Padding(3, kit.Space8).Radius(kit.RadiusSM).Background(k.FG).TextColor(k.BG)
		tip.Children(func() { ui.Text(c, overflowTip).FontSize(kit.Meta.Size) })
	})
	more.PopoverMenuButton(func(m *ui.Menu) {
		if sup != nil && sup.Resumable && !sup.Live && sup.Status != "running" && m.Item("New session").Disabled(a.locked() || a.statusOld()).Chosen() {
			a.Supervise("start")
		}
		if m.Item("Refresh now").Chosen() {
			a.Refresh()
		}
		if !a.remoteFleet() && m.Item("Refresh models").Disabled(a.modelsBusy).Chosen() {
			a.refreshModels()
		}
		label := "Notify when a screen is blocked"
		if !a.notifyOK {
			label = "Notifications are not available here"
		}
		if m.Item(label).Checked(a.Notify && a.notifyOK).Disabled(!a.notifyOK).Chosen() {
			a.SetNotify(!a.Notify)
		}
		if a.notifyNote != "" {
			m.Item(a.notifyNote).Disabled(true)
		}
		if m.Item("Keyboard shortcuts").Chosen() {
			a.keysOpen = true
		}
	})
}

type look struct {
	edge, fg, bg ui.Color
	width        float32
	spoken       string
}

func headButtonWidth(c *ui.Context, label string) float32 {
	w, _ := c.MeasureText(1e6, ui.Span{Text: label, Font: kit.Sans, Size: kit.Body.Size})
	return w + 2*kit.Space10 + 4
}

func headButton(c *ui.Context, key, label string, icon *ui.SVG, l look, disabled bool) bool {
	el := ui.ButtonBase(c.Key(key)).Height(kit.Control).Padding(0, kit.Space10).Gap(kit.Space6).
		Radius(kit.RadiusMD).Border(1, l.edge).Background(l.bg).Justify(ui.Center).AlignItems(ui.Center).
		Disabled(disabled).Cursor(ui.CursorPointer).Label(cmp.Or(l.spoken, label))
	if l.width > 0 {
		el.Width(l.width)
	}
	el.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).TextColor(l.fg)
		}
		ui.Text(c, label).FontSize(kit.Body.Size).TextColor(l.fg).SingleLine()
	})
	return el.Clicked()
}
