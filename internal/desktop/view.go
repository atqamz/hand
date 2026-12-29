package desktop

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/atqamz/hand/internal/desktop/kit"
	pictures "github.com/atqamz/hand/internal/markdown"
)

type palette struct {
	bg                                          ui.Color
	line, lineStrong, panel, card, hover        ui.Color
	fail, wait, pass, neutral, accent           ui.Color
	failBG, waitBG, passBG, neutralBG, accentBG ui.Color
	decision, decisionBG                        ui.Color
	dark                                        bool
	screen, screenFG                            ui.Color
}

func paletteFor(dark bool) palette {
	k := kit.ColorsFor(dark)
	return palette{
		bg:   k.BG,
		line: k.Line, lineStrong: k.LineStrong, panel: k.Panel, card: k.Card, hover: k.Hover,
		fail: k.Fail, wait: k.Wait, pass: k.Pass, neutral: k.Neutral, accent: k.Accent,
		failBG: k.FailBG, waitBG: k.WaitBG, passBG: k.PassBG, neutralBG: k.NeutralBG, accentBG: k.AccentBG,
		screen: k.Screen, screenFG: k.ScreenFG,
		decision: k.SignDecision, decisionBG: k.DecisionBG,
		dark: dark,
	}
}

func boardTheme(dark bool) *ui.Theme {
	t := ui.LightTheme()
	if dark {
		t = ui.DarkTheme()
	}
	k := kit.ColorsFor(dark)
	p := paletteFor(dark)
	t.Background = k.BG
	t.Surface = k.BG
	t.SurfaceHover = p.hover
	t.SurfacePressed = p.card
	t.Border = p.lineStrong
	t.Text = k.FG
	t.TextMuted = p.neutral
	t.Accent = p.accent
	t.AccentHover = p.accent
	t.AccentPressed = p.accent
	t.AccentText = k.OnPrimary
	t.Danger = p.fail
	t.Warning = p.wait
	t.Success = p.pass
	t.Selection = p.accentBG
	t.Focus = k.Focus
	t.Scrollbar = p.lineStrong
	t.Radius = kit.RadiusMD
	t.Spacing = kit.Space4
	t.FontSize = kit.Body.Size
	t.Font = kit.Sans
	return t
}

func (a *App) View(c *ui.Context) {
	defer a.keepAnswer()
	c.SetZoom(a.drawnZoom(c))
	if at := (secretPlace{a.Screen, a.Ref}); at != a.secretAt {
		a.secretAt = at
		a.clearSecrets()
		a.noteArm = ""
	}
	a.secretSeen = map[string]bool{}
	a.holdSecretKeys(c)
	a.zoomKeys(c)
	a.helpKeys(c)
	if w, _ := c.Size(); w > 0 {
		a.setNarrow(w < kit.BoardWidth)
	}
	if a.writingElsewhere() || a.focusComposer || a.focusNote || a.focusSend || a.doc.focusFind {
		a.sec.focusNext = false
	}
	a.typingIn = typingNowhere
	due, dueSecret := a.dueFocus()
	if a.Tab == "" && a.known() {
		a.Tab = a.defaultTab()
	}
	if a.sheetOpen && !a.narrow {
		a.sheetOpen = false
	}
	a.picSeq = 0
	dark := c.Theme().Dark
	p, k := paletteFor(dark), kit.ColorsFor(dark)
	c.SetTheme(boardTheme(dark))
	if a.receipt != "" || a.receiptWarn != "" {
		t := ui.Toast{ID: a.receiptKey, Title: a.receipt, Timeout: receiptFor}
		if a.receiptWarn != "" {
			t.Type, t.Timeout = "warn", receiptWarnFor
			if t.Title == "" {
				t.Title = a.receiptWarn
			} else {
				t.Description = a.receiptWarn
			}
		}
		c.AddToast(t)
		a.receipt, a.receiptKey, a.receiptWarn = "", "", ""
	}
	if a.notice != "" {
		timeout := receiptFor
		kind := ""
		if a.noticeError {
			timeout, kind = errorFor, "error"
		}
		c.AddToast(ui.Toast{ID: a.noticeKey, Title: a.noticeTitle, Description: a.notice,
			Type: kind, Timeout: timeout})
		a.notice, a.noticeTitle, a.noticeKey, a.noticeError = "", "", "", false
	}
	a.announceNotes(c)
	a.railKeys(c)
	ui.Row(c).Fill().HandleInput(a.pointerDown).Children(func() {
		if !a.narrow {
			a.rail(c, k, p)
		}
		ui.Column(c.Key("window")).Grow(1).MinWidth(0).FillHeight().Children(func() {
			a.masthead(c, k, p)
			a.body(c, k, p)
		})
	})
	if a.refocus != "" {
		if a.refocusAge++; a.refocusAge > 1 {
			a.refocus, a.refocusAge = "", 0
		}
	}
	for _, asked := range due {
		*asked = false
	}
	if a.sec.focus == dueSecret {
		a.sec.focus = ""
	}
	if a.narrow && a.sheetOpen {
		a.sheet(c, k, p)
	}
	a.keysSheet(c, k)
	a.commandSheet(c, k, p)
	a.toasts(c, k, p)
	if a.writingElsewhere() {
		a.typingSecretAt = ""
		a.sec.focusNext = false
	}
	a.dropUnseenSecrets()
}

func (a *App) trackField(el ui.Element) {
	if el.FocusWithin() {
		a.typingIn = typingForm
		a.sec.focusNext = false
	}
}

func (a *App) dueFocus() (due []*bool, secret string) {
	for _, asked := range [...]*bool{&a.focusComposer, &a.focusNote, &a.focusSend, &a.doc.focusFind} {
		if *asked {
			due = append(due, asked)
		}
	}
	return due, a.sec.focus
}

const (
	typingNowhere = iota
	typingNote
	typingChat
	typingSearch
	typingSecret
	typingForm
)

func (a *App) setNarrow(narrow bool) {
	if narrow == a.narrow {
		return
	}
	a.narrow = narrow
	tab := ""
	switch a.typingIn {
	case typingNote:
		a.focusNote, tab = true, tabNeeds
	case typingChat:
		a.focusComposer, tab = true, tabChat
	case typingSearch:
		a.hold.typing, a.hold.keyed = true, a.now()
	case typingSecret:
		a.sec.focus, tab = a.typingSecretAt, tabNeeds
	}
	if narrow && a.Screen == BoardScreen {
		a.pickTab(tab)
	}
}

func (a *App) chatOnScreen() bool {
	if !a.boardShown() {
		return false
	}
	if a.narrow {
		return a.Screen == BoardScreen && a.tab() == tabChat
	}
	return !a.collapsedSupervisor() && (a.Screen == BoardScreen || a.viewerOpen())
}

const noticesShown = 3

func (a *App) announceNotes(c *ui.Context) {
	for key := range a.notesUp {
		if fleet, _, _ := strings.Cut(key, "\x00"); fleet != a.Fleet.ID {
			delete(a.swept, key)
			c.CloseToast("note:" + key)
		}
	}
	later := a.keptNotes[:0]
	for _, key := range a.keptNotes {
		fleet, ref, _ := strings.Cut(key, "\x00")
		switch {
		case fleet != a.Fleet.ID:
			delete(a.swept, key)
		case a.answersOnDisk[key] == "":
		case len(a.notesUp) == noticesShown:
			later = append(later, key)
		default:
			c.AddToast(ui.Toast{ID: "note:" + key, Title: ref + " is no longer open",
				Description: "Your unsent note is kept on its page.", Timeout: errorFor, Action: "Show note",
				OnAction: func() { a.OpenRef(ref) },
				OnClose: func() {
					delete(a.notesUp, key)
					c.Invalidate()
				}})
			if a.notesUp == nil {
				a.notesUp = map[string]bool{}
			}
			a.notesUp[key] = true
		}
	}
	a.keptNotes = later
}

func (a *App) toasts(c *ui.Context, k kit.Colors, p palette) {
	bottom := float32(kit.Space16)
	if a.chatOnScreen() {
		h := max(a.composerH, 58)
		bottom += h + kit.Space8
	}
	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		viewport.Padding(kit.Space16, kit.Space16, bottom, kit.Space16).Gap(kit.Space8).AlignItems(ui.End)
		for _, t := range toasts {
			parts := ui.ToastBase(c, t)
			border := p.line
			switch t.Type {
			case "error":
				border = p.fail
			case "warn":
				border = p.wait
			}
			parts.Root.Column().Gap(kit.Space2).MaxWidth(28*kit.Body.Size).
				Padding(kit.Space10, kit.Space14).Radius(kit.RadiusLG).
				Background(p.bg).Border(1, border).
				Shadow(0, 8, 24, 0, k.Shadow).Children(func() {
				ui.Text(c, t.Title).FontSize(kit.Body.Size).Bold().TextColor(k.FG)
				if t.Description != "" {
					ui.Text(c, t.Description).FontSize(kit.Body.Size).TextColor(k.Muted)
				}
				if t.Action != "" {
					action := parts.ActionButton().AlignSelf(ui.Start).Cursor(ui.CursorPointer).Label(t.Action)
					action.Children(func() { ui.Text(c, t.Action).FontSize(kit.Body.Size).Bold().TextColor(k.Accent) })
				}
			})
		}
	})
}

func (a *App) viewerOpen() bool {
	return a.Model != nil && a.Fleet.ID != "" && !isBase(a.Screen)
}

func (a *App) underScreen() Screen {
	switch a.Screen {
	case TaskScreen, AttemptScreen, DecisionScreen, DocScreen:
		return a.base
	}
	return a.Screen
}

func (a *App) rail(c *ui.Context, k kit.Colors, p palette) {
	kit.Rail(c, k, func() {
		a.navFleets(c, k, p, false, func(n kit.NavItem) bool { return kit.Nav(c, k, n) })
	})
}

type section struct {
	screen Screen
	item   kit.NavItem
}

func (a *App) sections(p palette) []section {
	bg, fg := toneColors(a.Status.Needs.Worst, p)
	if a.Status.Needs.Worst == "" {
		bg, fg = p.neutralBG, p.neutral
	}
	cur := func(s Screen) bool { return !a.formShown() && a.underScreen() == s }
	out := []section{
		{BoardScreen, kit.NavItem{Key: "page:board", Keys: keyPageBoard.label(a.Apple), Label: "Board", Icon: "list",
			Current: cur(BoardScreen), Count: a.waitingNeeds(), CountBG: bg, CountFG: fg}},
		{TasksScreen, kit.NavItem{Key: "page:tasks", Keys: keyPageTasks.label(a.Apple), Label: "Tasks", Icon: "tasks", Current: cur(TasksScreen)}},
		{SkillsScreen, kit.NavItem{Key: "page:skills", Keys: keyPageSkills.label(a.Apple), Label: "Skills", Icon: "skills", Current: cur(SkillsScreen)}},
		{AlertsScreen, kit.NavItem{Key: "page:alerts", Keys: keyPageAlerts.label(a.Apple), Label: "Alerts", Icon: "bell", Current: cur(AlertsScreen)}},
		{HistoryScreen, kit.NavItem{Key: "page:chat", Keys: keyPageChat.label(a.Apple), Label: "Conversation", Icon: "chat",
			Current: cur(HistoryScreen), Dot: a.busy()}},
	}
	if !a.remoteFleet() {
		out = append(out, section{PhoneScreen, kit.NavItem{Key: "page:companion", Keys: keyPageCompanion.label(a.Apple), Label: "Companion", Icon: "phone", Current: cur(PhoneScreen)}})
	}
	return out
}

func (a *App) navPages(p palette, item func(kit.NavItem) bool) {
	for _, s := range a.sections(p) {
		if item(s.item) {
			a.goPage(s.screen)
		}
	}
}

func (a *App) navFleets(c *ui.Context, k kit.Colors, p palette, open bool, item func(kit.NavItem) bool) {
	draw := func(n kit.NavItem) bool {
		n.Open = open
		return item(n)
	}
	if a.Model != nil && open {
		kit.RailHead(c, k, open, "Fleets")
	}
	named := make([]kit.Named, len(a.Fleets))
	for i, f := range a.Fleets {
		named[i] = kit.Named{ID: f.ID, Name: fleetName(f)}
	}
	monos := kit.Monograms(named)
	for _, f := range a.Fleets {
		fleet := f
		tone, status := a.mark(fleet)
		n := kit.NavItem{Key: "fleet:" + fleet.ID, Label: fleetName(fleet), Fleet: fleet.ID, Mono: monos[fleet.ID], Current: !a.formShown() && fleet.ID == a.Fleet.ID, Tone: tone, Status: status}
		if m, ok := a.linkOf(fleet); ok {
			_, n.LinkFG = toneColors(m.tone, p)
			n.Link, n.LinkIcon = m.word, m.icon
		}
		if draw(n) {
			a.SelectFleet(fleet.ID)
		}
	}
	if a.Model != nil && draw(kit.NavItem{Key: "fleet:new", Label: "New fleet", Icon: "plus", Current: a.formShown()}) {
		a.openNewFleet()
	}
	if a.Model != nil && a.remoteAvailable() && draw(kit.NavItem{Key: "fleet:remote", Label: "Connect remote fleet", Icon: "fleets", Current: a.rfOpen}) {
		a.openRemoteForm(Fleet{})
	}
}

func (a *App) goPage(s Screen) {
	if s == TasksScreen {
		a.resetTaskForm()
	}
	a.Show(s)
}

func (a *App) railKeys(c *ui.Context) {
	if a.keysOpen {
		return
	}
	if (a.rfOpen || a.nfOpen) && keyClosePage.pressedOn(c, a.Apple) {
		if a.rfOpen {
			a.closeRemoteForm()
		} else {
			a.closeNewFleet()
		}
		return
	}
	if !a.decisionTakes(keyComposer) && keyComposer.pressed(c) {
		a.focusMessage()
		return
	}
	if !a.narrow && keyCommand.pressed(c) {
		a.openCommand()
		return
	}
	switch {
	case keyPageBoard.pressedOn(c, a.Apple):
		a.goPage(BoardScreen)
	case keyPageTasks.pressedOn(c, a.Apple):
		a.goPage(TasksScreen)
	case keyPageSkills.pressedOn(c, a.Apple):
		a.goPage(SkillsScreen)
	case keyPageAlerts.pressedOn(c, a.Apple):
		a.goPage(AlertsScreen)
	case keyPageChat.pressedOn(c, a.Apple):
		a.goPage(HistoryScreen)
	case keyPageCompanion.pressedOn(c, a.Apple) && !a.remoteFleet():
		a.goPage(PhoneScreen)
	}
}

func (a *App) sheet(c *ui.Context, k kit.Colors, p palette) {
	open, picked := true, false
	dismissed := kit.NavSheet(c, k, &open, func() {
		pick := func(n kit.NavItem) bool {
			n.Keys = ""
			if !kit.Nav(c, k, n) {
				return false
			}
			picked = true
			return true
		}
		a.navPages(p, func(n kit.NavItem) bool { n.Open = true; return pick(n) })
		a.navFleets(c, k, p, true, pick)
	})
	if dismissed || picked || !open {
		a.sheetOpen = false
	}
}

func (a *App) toggleSheet() {
	a.sheetOpen = !a.sheetOpen && a.narrow
}

func (a *App) boardShown() bool {
	return a.fleetOpen() && !a.nfOpen && !a.rfOpen
}

func (a *App) fleetOpen() bool {
	if a.Model == nil || a.Fleet.ID == "" || a.refusal() != "" {
		return false
	}
	return a.remoteFleet() || !a.auth && !a.Starting && a.StartErr == ""
}

const (
	tabNeeds = "needs"
	tabTasks = "tasks"
	tabChat  = "chat"
)

func (a *App) defaultTab() string {
	return tabTasks
}

func (a *App) tab() string {
	if a.Tab == "" {
		return a.defaultTab()
	}
	return a.Tab
}

func (a *App) pickTab(tab string) {
	if tab != tabNeeds && tab != tabTasks && tab != tabChat || a.Tab == tab {
		return
	}
	a.Tab = tab
}

func (a *App) chooseTab(tab string) {
	a.tabFor = ""
	a.boardScroll = ui.ScrollState{}
	a.pickTab(tab)
}

// tabHolding is the tab an opened ref lives in: the Needs item that names
// it, else the Tasks row, else the tab already shown.
func (a *App) tabHolding(ref string) string {
	if a.needHolds(ref) {
		return tabNeeds
	}
	for _, g := range a.Tasks.Groups {
		for _, r := range g.Tasks {
			if r.Ref == ref {
				return tabTasks
			}
		}
	}
	return a.tab()
}

func (a *App) needHolds(ref string) bool {
	for _, n := range a.Status.Needs.Items {
		if r := needRef(n); r != "" && (r == ref || n.Task == ref) {
			return true
		}
	}
	return false
}

// resolveTab picks the tab an opened ref is owed once the collection that
// holds it is known: Needs with the status, Tasks only after a read that
// succeeded, so a failed one leaves the reference for the next load.
func (a *App) resolveTab(tasksOK bool) {
	ref := a.tabFor
	if ref == "" {
		return
	}
	switch {
	case tasksOK:
		a.tabFor = ""
		a.pickTab(a.tabHolding(ref))
	case a.needHolds(ref):
		a.tabFor = ""
		a.pickTab(tabNeeds)
	}
}

func (a *App) busy() bool {
	return !a.statusBehind && a.Status.AgentState == "working"
}

func (a *App) masthead(c *ui.Context, k kit.Colors, p palette) {
	name := fleetName(a.Fleet)
	if name == "" {
		name = "Hand"
	}
	if a.narrow {
		var tabs []kit.Tab
		if a.boardShown() && a.underScreen() == BoardScreen {
			bg, fg := toneColors(a.Status.Needs.Worst, p)
			if a.Status.Needs.Worst == "" {
				bg, fg = p.neutralBG, p.neutral
			}
			tabs = []kit.Tab{
				{Key: tabNeeds, Label: "Needs", Current: a.tab() == tabNeeds, Count: a.waitingNeeds(), CountBG: bg, CountFG: fg},
				{Key: tabTasks, Label: "Tasks", Current: a.tab() == tabTasks},
				{Key: tabChat, Label: "Chat", Current: a.tab() == tabChat, Dot: a.busy()},
			}
		}
		kit.MastheadTabs(c, k, a.Fleet.ID, name, a.toggleSheet, func() { a.mastheadStrip(c, k, p) }, tabs, a.chooseTab)
		return
	}
	var tabs []kit.Tab
	if a.fleetOpen() {
		for _, s := range a.sections(p) {
			n := s.item
			tabs = append(tabs, kit.Tab{Key: n.Key, Label: n.Label, Keys: n.Keys, Current: n.Current,
				Count: n.Count, CountBG: n.CountBG, CountFG: n.CountFG, Dot: n.Dot})
		}
	}
	pick := func(key string) {
		for _, s := range a.sections(p) {
			if s.item.Key == key {
				a.goPage(s.screen)
			}
		}
	}
	var field func()
	if a.commandReady() {
		field = func() {
			if kit.CommandField(c, k, commandHint, keyCommand.label(a.Apple)) {
				a.openCommand()
			}
		}
	}
	kit.Header(c, k, a.Fleet.ID, name, tabs, pick, field, func() { a.mastheadStrip(c, k, p) })
}

func (a *App) mastheadStrip(c *ui.Context, k kit.Colors, p palette) {
	ui.Row(c).Gap(kit.Space12).AlignItems(ui.Center).Children(func() {
		if a.Model != nil && a.Fleet.ID != "" {
			a.linkPill(c, p)
			statusPill(c, p, a.supWord())
			if sup := a.Status.Supervisor; sup != nil && sup.Pending > 0 {
				ui.Textf(c, "%d queued", sup.Pending).FontSize(kit.Meta.Size).TextColor(p.neutral)
			}
			if g := a.Status.Gauge; g.Text != "" {
				_, fg := toneColors(g.Level, p)
				if g.Level == "" {
					fg = p.accent
				}
				kit.ContextBar(c, k, g.Pct, fg)
				text := ui.Text(c, g.Text).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.neutral).FontFeatures("tnum")
				if g.Level != "" {
					text.TextColor(fg)
				}
				if g.Level == "fail" {
					text.Bold()
				}
			}
		}
		stale := a.Stale
		if stale == "" && a.marked() {
			stale = "Read earlier."
		}
		if stale != "" {
			ui.Text(c, "Stale · retrying").FontSize(kit.Meta.Size).TextColor(p.wait).Tooltip(stale)
		}
	})
}

func (a *App) hostsCard(c *ui.Context, p palette) {
	if a.hostsErr == nil {
		return
	}
	ui.Column(c).Label("Remote hosts hidden").Gap(8).Padding(14).Margin(8, 16, 0).Radius(10).Background(p.failBG).
		Border(1, p.fail).Children(func() {
		ui.Text(c, "Remote hosts are hidden").FontSize(kit.Title.Size).Bold().TextColor(p.fail)
		ui.Text(c, "The remote hosts file is not valid, so no remote fleet is listed: "+a.hostsErr.Error()).FontSize(kit.Meta.Size)
	})
}

func place(c *ui.Context, draw func()) {
	ui.Column(c).Children(draw)
}

func (a *App) body(c *ui.Context, k kit.Colors, p palette) {
	place(c, func() { a.hostsCard(c, p) })
	place(c, func() { a.installedNotice(c, p) })
	if !a.boardShown() {
		ui.Scroll(c).Grow(1).Padding(20, 20, 32).Children(func() {
			ui.Column(c).Gap(16).Children(func() {
				if a.Screen == BoardScreen {
					a.openCard(c, p)
				}
				switch {
				case a.refusal() != "" && !a.rfOpen && !a.nfOpen:
					a.refusalCard(c, k, p, a.refusal())
				case a.Starting || a.StartErr != "" || a.auth || a.noFleets || a.nfOpen || a.rfOpen:
					a.stateCard(c, k, p)
				case a.Err != "":
					a.errorCard(c, p)
				case a.Loading:
					a.emptyCard(c, p, "Reading the board", "")
				default:
					a.emptyCard(c, p, "Nothing to show", "Register a fleet and start its board with `hand board start`.")
				}
			})
		})
		return
	}
	place(c, func() { a.needsRail(c, k, p) })
	if a.viewerOpen() {
		a.objectLayout(c, k, p)
		return
	}
	place(c, func() { a.actionCard(c, p) })
	switch a.underScreen() {
	case TasksScreen:
		a.tasksPage(c, k, p)
		return
	case SkillsScreen:
		a.skillsPage(c, k, p)
		return
	case AlertsScreen:
		a.alertsPage(c, k, p)
		return
	case PhoneScreen:
		a.phonePage(c, k, p)
		return
	case HistoryScreen:
		a.historyPage(c, k, p)
		return
	}
	if a.narrow {
		a.narrowPanes(c, k, p)
		return
	}
	a.panes(c, k, p, func() { a.workPane(c, k, p) })
}

func (a *App) narrowPanes(c *ui.Context, k kit.Colors, p palette) {
	box := ui.Column(c).Grow(1).MinHeight(0)
	box.Children(func() {
		w, _ := c.Size()
		m := max(float32(kit.Space20), (w-kit.Measure)/2)
		if a.Screen == BoardScreen && a.openFeedback() {
			card := m
			if a.tab() == tabChat {
				card = composerMargin(w)
			}
			ui.Column(c).Padding(kit.Space20, card, 0).Children(func() { a.openCard(c, p) })
		}
		if a.tab() == tabChat {
			if a.Err != "" && !a.errScreen {
				ui.Column(c).Padding(kit.Space20, composerMargin(w), 0).Children(func() { a.errorCard(c, p) })
			}
			a.chatPane(c, k, p)
			return
		}
		page := ui.Scroll(c).Key("board-scroll").Grow(1).Padding(kit.Space20, m, 32).TrackScroll(&a.boardScroll).
			Focusable().FocusRing(false).Label("The board")
		if a.boardFocus {
			a.boardFocus = false
			page.Focus()
		}
		page.Children(func() {
			ui.Column(c).Gap(kit.Space16).Selectable().Children(func() {
				a.limitCards(c, p)
				msg := a.boardErr()
				if msg != "" {
					a.errorCardFor(c, p, msg)
				}
				switch {
				case !a.statusRead || a.recalled && a.tab() == tabNeeds && !a.railReady():
					if cmp.Or(a.Err, msg) == "" {
						a.emptyCard(c, p, "Reading the board", "")
					}
				case a.tab() == tabNeeds:
					a.needsDetail(c, k, p)
				default:
					a.tasksScreen(c, p)
				}
			})
		})
	})
}

func (a *App) workPane(c *ui.Context, k kit.Colors, p palette) {
	page := ui.Scroll(c).Key("board-scroll").Grow(1).Padding(20, 20, 32).TrackScroll(&a.boardScroll).
		Focusable().FocusRing(false).Label("The board")
	if a.boardFocus {
		a.boardFocus = false
		page.Focus()
	}
	page.Children(func() {
		ui.Column(c).Gap(16).Selectable().Children(func() {
			if a.Screen == BoardScreen {
				a.openCard(c, p)
			}
			a.limitCards(c, p)
			msg := a.boardErr()
			if msg != "" {
				a.errorCardFor(c, p, msg)
			}
			switch {
			case !a.statusRead:
				if cmp.Or(a.Err, msg) == "" {
					a.emptyCard(c, p, "Reading the board", "")
				}
			default:
				if shown := a.needsDetail(c, k, p); !shown || a.tasksReadErr() != "" {
					a.tasksScreen(c, p)
				}
			}
		})
	})
}

func (a *App) boardErr() string {
	shown := len(a.visibleNeeds())
	if a.narrow && a.tab() == tabTasks {
		shown = len(a.Tasks.Groups)
	}
	switch {
	case a.errScreen:
		return ""
	case a.Err == "" && a.statusBehind && shown == 0:
		return a.pageErr()
	}
	return a.Err
}

func (a *App) errorCard(c *ui.Context, p palette) {
	a.errorCardFor(c, p, a.Err)
}

func (a *App) tasksReadErr() string {
	switch {
	case a.Screen != BoardScreen:
		return ""
	case a.errScreen:
		return a.Err
	case a.reads[readStatus].err == "":
		return a.reads[readScreen].err
	}
	return ""
}

func (a *App) errorCardFor(c *ui.Context, p palette, msg string) {
	ui.Column(c).Gap(10).Padding(16).Radius(10).Background(p.failBG).
		Border(1, p.fail).Children(func() {
		ui.Text(c, "The board could not be read").FontSize(kit.Heading.Size).Bold().TextColor(p.fail)
		ui.Text(c, msg).FontSize(kit.Body.Size)
		if len(a.back) > 0 && ui.Button(c.Key("back"), "Back").Width(100).Clicked() {
			a.Back()
		}
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c.Key("retry"), "Retry").Width(100).Clicked() {
				a.Retry()
			}
			a.copyStart(c, msg)
		})
	})
}

const boardStartHint = "`hand board start`"

func (a *App) copyStart(c *ui.Context, msg string) {
	if !strings.Contains(msg, boardStartHint) || strings.Contains(msg, "`hand board stop`") {
		return
	}
	const key = "board:start"
	label := "Copy command"
	if a.copiedKey == key && !a.copiedAt.IsZero() && c.Now().Sub(a.copiedAt) < copyReceipt {
		label = "Copied"
	}
	if ui.Button(c.Key(key), label).Width(140).Clicked() {
		c.WriteClipboard("hand board start")
		c.Announce("Copied")
		a.copiedKey, a.copiedAt = key, c.Now()
		c.After(copyReceipt)
	}
}

func (a *App) openFeedback() bool {
	return a.OpenErr != ""
}

func (a *App) openCard(c *ui.Context, p palette) {
	if !a.openFeedback() {
		return
	}
	ui.Column(c).Label("Open feedback").Gap(8).Padding(14).Radius(10).Background(p.failBG).
		Border(1, p.fail).Children(func() {
		ui.Text(c, "This page did not open").FontSize(kit.Title.Size).Bold().TextColor(p.fail)
		ui.Text(c, a.OpenErr).FontSize(kit.Meta.Size)
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c.Key("dismiss-open"), "Dismiss").Clicked() {
				a.OpenErr = ""
			}
		})
	})
}

func (a *App) emptyCard(c *ui.Context, p palette, title, body string) {
	ui.Column(c).Gap(6).Padding(20).Radius(10).Background(p.card).
		Border(1, p.line).Children(func() {
		ui.Text(c, title).FontSize(kit.Heading.Size).Bold()
		if body != "" {
			ui.Text(c, body).FontSize(kit.Body.Size).TextColor(p.neutral)
		}
	})
}

func (a *App) actionCard(c *ui.Context, p palette) {
	if a.ActionErr == "" {
		return
	}
	title, bg, tone := "The action did not go through", p.failBG, p.fail
	if a.ActionWarn {
		title, bg, tone = "The action went through", p.waitBG, p.wait
	}
	ui.Column(c).Gap(8).Padding(14).Margin(8, 16, 0).Radius(10).Background(bg).
		Border(1, tone).Children(func() {
		ui.Text(c, title).FontSize(kit.Title.Size).Bold().TextColor(tone)
		ui.Text(c, a.ActionErr).FontSize(kit.Meta.Size)
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c.Key("dismiss-action"), "Dismiss").Clicked() {
				a.ActionErr = ""
				a.ActionWarn = false
			}
			if ui.Button(c.Key("retry-action"), "Refresh").Clicked() {
				a.Retry()
			}
		})
	})
}

var supervisorKeyLabels = map[string]string{"enter": "Enter", "esc": "Esc", "up": "↑", "down": "↓"}

func more(c *ui.Context, p palette, text string) {
	ui.Text(c, text).FontSize(kit.Meta.Size).TextColor(p.neutral)
}

func (a *App) deliveredTarget(d Deliverable) (string, bool) {
	switch {
	case d.Href != "":
		return a.linkTarget(d.Href)
	case d.Kind != "file":
		return a.linkTarget(d.Ref)
	}
	return "", false
}

func statusPill(c *ui.Context, p palette, word string) {
	if word == "" {
		word = "unknown"
	}
	bg, fg := toneColors(word, p)
	ui.Row(c).Gap(5).Padding(1, 8).Radius(999).Background(bg).Children(func() {
		stateSign(c, kit.ColorsFor(p.dark), word)
		ui.Text(c, word).FontSize(kit.Meta.Size).Bold().TextColor(fg)
	})
}

func toneOf(state string) string {
	switch state {
	case "fail", "failing", "failed", "failure", "blocked", "unreachable", "held", "exited", "worker", "resume", "interrupted", "stuck":
		return "fail"
	case "wait", "warn", "waiting", "limited", "nosup", "stalled", "decision", "pending":
		return "wait"
	case "pass", "ready", "passing", "done":
		return "pass"
	case "accent", "working", "running":
		return "accent"
	}
	return "neutral"
}

func toneColors(tone string, p palette) (bg, fg ui.Color) {
	if tone == "decision" || tone == "waiting" {
		return p.decisionBG, p.decision
	}
	switch toneOf(tone) {
	case "fail":
		return p.failBG, p.fail
	case "wait":
		return p.waitBG, p.wait
	case "pass":
		return p.passBG, p.pass
	case "accent":
		return p.accentBG, p.accent
	}
	return p.neutralBG, p.neutral
}

func stateIconName(state string) string {
	switch state {
	case "running", "working", "accent":
		return kit.SignWorking
	case "blocked", "worker":
		return kit.SignBlocked
	case "decision", "waiting":
		return kit.SignDecision
	case "report":
		return kit.SignReport
	case "nosup", "no supervisor":
		return kit.SignNosup
	case "abandoned":
		return "close"
	}
	switch toneOf(state) {
	case "fail":
		return kit.SignFailed
	case "pass":
		return kit.SignDone
	}
	return kit.SignIdle
}

func signColor(state string, k kit.Colors) ui.Color {
	name := stateIconName(state)
	switch {
	case name == kit.SignIdle && toneOf(state) == "wait":
		return k.Wait
	case name == "close":
		return k.Neutral
	}
	return kit.SignColor(k, name)
}

func stateSign(c *ui.Context, k kit.Colors, state string) ui.Element {
	name := stateIconName(state)
	icon := kit.Icon("close")
	if name != "close" {
		icon = kit.Sign(name, 16)
	}
	return ui.Icon(c, icon).TextColor(signColor(state, k))
}

func stateColor(state string, p palette) ui.Color {
	_, fg := toneColors(state, p)
	return fg
}

func needState(n Need) string {
	switch n.Kind {
	case "blocked", "worker":
		return "blocked"
	case "failure", "unreachable", "resume":
		return "failed"
	case "decision", "nosup":
		return n.Kind
	case "report", "kept", "artifacts":
		return "report"
	}
	return n.Tone
}

func needTone(n Need) string {
	if n.Kind == "decision" {
		return n.Kind
	}
	return n.Tone
}

func stateWord(state string) string {
	if state == "" {
		return kit.StateEmptyWord
	}
	return state
}

func needLabel(need Need) string {
	switch {
	case need.Title != "":
		return need.Title
	case need.Headline != "":
		return need.Headline
	}
	word := needWord(need.Kind)
	if need.Ref != "" {
		return word + " · " + need.Ref
	}
	return word
}

func needWord(kind string) string {
	if word, ok := kit.NeedWords[kind]; ok {
		return word
	}
	return capitalize(strings.ReplaceAll(kind, "_", " "))
}

func capitalize(s string) string {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func needRef(need Need) string {
	refs := map[string]string{"decision": need.Decision, "report": need.Report, "attempt": need.Attempt, "task": need.Task}
	for _, key := range kit.NeedRefOrder {
		if refs[key] != "" {
			return refs[key]
		}
	}
	return ""
}

func roleName(e Entry) string {
	switch e.Role {
	case "operator":
		return "you"
	case "supervisor":
		if e.Ref != "" {
			return e.Ref
		}
		return "supervisor"
	}
	return "hand"
}

var (
	optionLine  = regexp.MustCompile(`^\s*(\d+|[A-Z])[.)]\s+(.+)$`)
	recommended = regexp.MustCompile(`(?i)\s*\(recommended\)`)
)

func optionKey(line string) (string, bool) {
	m := optionLine.FindStringSubmatch(line)
	if m == nil || strings.TrimSpace(recommended.ReplaceAllString(m[2], "")) == "" {
		return "", false
	}
	return m[1], true
}

func questionBody(question, headline string, options []Option) string {
	body := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(question), strings.TrimSpace(headline)))
	if len(options) == 0 {
		return body
	}
	seen := map[string]bool{}
	var keep []string
	fence := ""
	lines := strings.Split(body, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		t := strings.TrimSpace(line)
		if fence != "" {
			if pictures.ClosesFence(t, fence) {
				fence = ""
			}
		} else if fence = pictures.OpensFence(t); fence == "" {
			if key, ok := optionKey(line); ok && !seen[key] {
				seen[key] = true
				if optionPicture(options, key) && i+1 < len(lines) {
					if _, ok := pictures.PictureLine(lines[i+1]); ok {
						i++
					}
				}
				continue
			}
		}
		keep = append(keep, line)
	}
	return strings.TrimSpace(strings.Join(keep, "\n"))
}

func fleetName(f Fleet) string {
	if f.Name != "" {
		return f.Name
	}
	return f.ID
}

func stamp(at string) string {
	t, ok := parseAt(at)
	if !ok {
		return shownText(at)
	}
	return t.Local().Format("Jan 2, 15:04")
}

func (a *App) markdown(c *ui.Context, src string) {
	a.markdownAt(c, src, nil)
}

// markdownCopy renders a body, such as a report's, in the Board's Copy type:
// 15px on a 24px line, filling its card.
func (a *App) markdownCopy(c *ui.Context, src string) {
	a.markdownAt(c, src, &markdown.Theme{
		FontSize:   kit.Message.Size,
		LineHeight: kit.Message.Line / kit.Message.Size,
	})
}

func (a *App) markdownAt(c *ui.Context, src string, theme *markdown.Theme) {
	for _, s := range pictures.Segments(shownText(src)) {
		if s.Text != "" {
			a.markdownOf(c, a.linked(s.Text), theme)
		} else {
			a.pictureRow(c, s.Pictures)
		}
	}
}

func (a *App) markdownOf(c *ui.Context, linked string, theme *markdown.Theme) {
	a.md.ShareSelection = true
	a.md.OnLink = func(dest string) { a.follow(c, dest) }
	a.md.Theme = theme
	prev := a.md.Block
	a.md.Block = a.withLinkBlock(prev)
	markdown.View(c, linked, &a.md)
	a.md.Block = prev
	a.md.Theme = nil
}

func (a *App) follow(c *ui.Context, dest string) {
	if a.Screen == DocScreen {
		if a.openPictureLink(dest) {
			return
		}
		if rel, ok := a.docLink(dest); ok {
			a.OpenDoc(rel)
			return
		}
	}
	if ref, ok := refPath(a.Fleet.ID, dest); ok {
		a.OpenRef(ref)
		return
	}
	target, board := a.linkTarget(dest)
	switch {
	case board && a.openDocLink(target):
	case board:
		a.openBoardLink(target)
	case target != "":
		c.OpenURL(target)
	}
}

func (a *App) linkTarget(dest string) (string, bool) {
	if strings.ContainsAny(dest, "\\\x00") || strings.HasPrefix(dest, "//") {
		return "", false
	}
	u, err := url.Parse(dest)
	if err != nil {
		return "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host != "" && ui.SafeToOpen(dest) {
			return dest, false
		}
	case "":
		if a.Fleet.ID == "" || u.Host != "" || !strings.HasPrefix(u.EscapedPath(), "/"+a.Fleet.ID+"/") && u.EscapedPath() != "/"+a.Fleet.ID {
			return "", false
		}
		if slices.Contains(strings.Split(u.Path, "/"), "..") {
			return "", false
		}
		return dest, true
	}
	return "", false
}
