package desktop

import (
	"cmp"
	"fmt"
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
	if a.signInKeys(c) {
		a.zoomKeys(c)
		a.helpKeys(c)
	}
	if w, _ := c.Size(); w > 0 {
		a.setWidth(w)
	}
	if a.writingElsewhere() || a.focusComposer || a.focusNote || a.focusSend || a.doc.focusFind {
		a.sec.focusNext = false
	}
	a.typingIn = typingNowhere
	a.composerWas, a.composerHeld = a.composerHeld, false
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
	a.noteMove(c)
	a.hold.built, a.hold.shaken, a.hold.acted = a.now(), max(a.hold.shaken-1, 0), max(a.hold.acted-1, 0)
	a.railKeys(c)
	ui.Row(c).Fill().HandleInput(a.pointerDown).Children(func() {
		if !a.narrow {
			a.sidebar(c, k, p)
		}
		ui.Column(c.Key("window")).Grow(1).MinWidth(0).FillHeight().Children(func() {
			place(c, func() {
				if a.narrow {
					a.topBar(c, k, p)
				}
			})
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

func (a *App) setWidth(width float32) {
	narrow, split := width < kit.BoardWidth, a.splitFits()
	a.winW = width
	crossed := narrow != a.narrow
	a.narrow = narrow
	if !crossed && split == a.splitFits() {
		return
	}
	tab := ""
	switch a.typingIn {
	case typingNote:
		a.focusNote, tab = true, tabChat
	case typingChat:
		a.focusComposer, tab = true, tabChat
	case typingSearch:
		a.hold.typing, a.hold.keyed = true, a.now()
	case typingSecret:
		a.sec.focus, tab = a.typingSecretAt, tabChat
	}
	if crossed && narrow && a.Screen == BoardScreen {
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
	if a.viewerOpen() {
		return a.splitFits() && !a.supCollapsed
	}
	return a.Screen == BoardScreen
}

func (a *App) splitFits() bool {
	return !a.narrow && a.middleWidth() >= minChat+minWork
}

func (a *App) middleWidth() float32 {
	return max(a.winW-kit.SidebarWidth-kit.ListWidth, 0)
}

func (a *App) pageWidth(c *ui.Context) float32 {
	if a.narrow {
		w, _ := c.Size()
		return w
	}
	return a.middleWidth()
}

func (a *App) pageMargin(c *ui.Context) float32 {
	return max(float32(kit.Space20), (a.pageWidth(c)-kit.Measure)/2)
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

type section struct {
	screen Screen
	item   kit.NavItem
}

func (a *App) sections() []section {
	cur := func(s Screen) bool { return !a.formShown() && a.underScreen() == s }
	out := []section{
		{BoardScreen, kit.NavItem{Key: "page:board", Keys: keyPageBoard.label(a.Apple), Label: "Chat", Icon: kit.Icon("chat"), Current: cur(BoardScreen)}},
		{TasksScreen, kit.NavItem{Key: "page:tasks", Keys: keyPageTasks.label(a.Apple), Label: "Tasks", Icon: kit.Icon("tasks"), Current: cur(TasksScreen)}},
		{SkillsScreen, kit.NavItem{Key: "page:skills", Keys: keyPageSkills.label(a.Apple), Label: "Skills", Icon: kit.Icon("skills"), Current: cur(SkillsScreen)}},
		{AlertsScreen, kit.NavItem{Key: "page:alerts", Keys: keyPageAlerts.label(a.Apple), Label: "Alerts", Icon: kit.Icon("bell"), Current: cur(AlertsScreen)}},
		{HistoryScreen, kit.NavItem{Key: "page:chat", Keys: keyPageChat.label(a.Apple), Label: "Conversation", Icon: kit.Icon("list"),
			Current: cur(HistoryScreen), Dot: a.busy()}},
		{AccountsScreen, kit.NavItem{Key: "page:accounts", Label: "Accounts", Icon: kit.Icon("person"), Current: cur(AccountsScreen)}},
	}
	if !a.remoteFleet() {
		out = append(out, section{PhoneScreen, kit.NavItem{Key: "page:companion", Keys: keyPageCompanion.label(a.Apple), Label: "Companion", Icon: kit.Icon("phone"), Current: cur(PhoneScreen)}})
	}
	return out
}

func (a *App) onComputer(s Screen) bool {
	return !a.remoteFleet() && (s == AccountsScreen || s == PhoneScreen)
}

type navRow func(kit.NavItem) bool

func (a *App) sidebar(c *ui.Context, k kit.Colors, p palette) {
	row := func(n kit.NavItem) bool { return kit.Nav(c, k, n) }
	kit.Sidebar(c, k, func() {
		if a.commandReady() && kit.CommandField(c, k, "Go to…", keyCommand.label(a.Apple)) {
			a.openCommand()
		}
		a.navFleets(c, k, p, row, func() {})
		a.navPages(c, k, row, func() {})
	}, func() {
		a.navComputer(c, k, row, func() {})
	})
}

func (a *App) navPages(c *ui.Context, k kit.Colors, row navRow, picked func()) {
	if !a.fleetOpen() {
		return
	}
	kit.FleetHead(c, k, a.Fleet.ID, fleetName(a.Fleet))
	for _, s := range a.sections() {
		if !a.onComputer(s.screen) && row(s.item) {
			a.goPage(s.screen)
			picked()
		}
	}
}

func (a *App) navComputer(c *ui.Context, k kit.Colors, row navRow, picked func()) {
	if !a.fleetOpen() {
		return
	}
	headed := false
	for _, s := range a.sections() {
		if !a.onComputer(s.screen) {
			continue
		}
		if !headed {
			kit.SectionHead(c, k, "This computer", nil)
			headed = true
		}
		if row(s.item) {
			a.goPage(s.screen)
			picked()
		}
	}
}

func fleetSign(k kit.Colors, tone, status string) (*ui.SVG, ui.Color) {
	name := stateIconName(status)
	switch tone {
	case "unavailable":
		return kit.Icon("close"), k.Neutral
	case "fail":
		if name != kit.SignBlocked {
			name = kit.SignFailed
		}
	case "wait":
		name = kit.SignWait
	case "neutral":
		name = kit.SignReport
	default:
		name = kit.SignIdle
		if status == "working" {
			name = kit.SignWorking
		}
	}
	return kit.Sign(name, 16), kit.SignColor(k, name)
}

func (a *App) navFleets(c *ui.Context, k kit.Colors, p palette, row navRow, picked func()) {
	if a.Model != nil {
		kit.SectionHead(c, k, "Fleets", func() {
			if kit.HeadButton(c, k, "fleet:new", "plus", "New fleet", a.formShown()) {
				a.openNewFleet()
				picked()
			}
			if a.remoteAvailable() && kit.HeadButton(c, k, "fleet:remote", "fleets", "Connect remote fleet", a.rfOpen) {
				a.openRemoteForm(Fleet{})
				picked()
			}
		})
	}
	for _, f := range a.Fleets {
		fleet := f
		tone, status := a.mark(fleet)
		n := kit.NavItem{Key: "fleet:" + fleet.ID, Label: fleetName(fleet), Fleet: fleet.ID, Current: !a.formShown() && fleet.ID == a.Fleet.ID, Status: status}
		n.Icon, n.IconColor = fleetSign(k, tone, status)
		if m, ok := a.linkOf(fleet); ok {
			_, n.LinkFG = toneColors(m.tone, p)
			n.Link, n.LinkIcon = m.word, m.icon
		}
		if row(n) {
			a.SelectFleet(fleet.ID)
			picked()
		}
	}
}

func (a *App) goPage(s Screen) {
	if s == TasksScreen {
		a.resetTaskForm()
	}
	a.Show(s)
}

func (a *App) railKeys(c *ui.Context) {
	if a.keysOpen || a.si.typing {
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
	if !a.signInShown() && !a.decisionTakes(keyComposer) && keyComposer.pressed(c) {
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
	done := func() { picked = true }
	dismissed := kit.NavSheet(c, k, &open, func() {
		row := func(n kit.NavItem) bool {
			n.Keys = ""
			return kit.Nav(c, k, n)
		}
		a.navFleets(c, k, p, row, done)
		a.navPages(c, k, row, done)
		a.navComputer(c, k, row, done)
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
	tabNeeds   = "needs"
	tabWorking = "working"
	tabChat    = "chat"
	tabPlaces  = "places"
)

func (a *App) defaultTab() string {
	return tabChat
}

func (a *App) tab() string {
	if a.Tab == "" {
		return a.defaultTab()
	}
	return a.Tab
}

func (a *App) pickTab(tab string) {
	if tab != tabNeeds && tab != tabWorking && tab != tabChat || a.Tab == tab {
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
// it, else the Working row, else the tab already shown.
func (a *App) tabHolding(ref string) string {
	if a.needHolds(ref) {
		return a.needTab(ref)
	}
	for _, r := range a.workers() {
		if r.Ref == ref {
			return tabWorking
		}
	}
	return a.tab()
}

func (a *App) needTab(ref string) string {
	for _, n := range a.Status.Needs.Items {
		if needKey(n) == a.hold.key && (needRef(n) == ref || n.Task == ref) {
			return tabChat
		}
	}
	return tabNeeds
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
		a.pickTab(a.needTab(ref))
	}
}

func (a *App) busy() bool {
	return !a.statusBehind && a.Status.AgentState == "working"
}

func (a *App) needsCounts(p palette) (bg, fg ui.Color) {
	_, worst := a.listWaits()
	switch worst {
	case "":
		return p.neutralBG, p.neutral
	case "nosup":
		return toneColors("fail", p)
	}
	return toneColors(worst, p)
}

func (a *App) topBar(c *ui.Context, k kit.Colors, p palette) {
	name := fleetName(a.Fleet)
	if name == "" {
		name = "Hand"
	}
	var sign *ui.SVG
	var color ui.Color
	if a.Fleet.ID != "" {
		tone, status := a.mark(a.Fleet)
		sign, color = fleetSign(k, tone, status)
	}
	var tabs []kit.Tab
	if a.boardShown() {
		bg, fg := a.needsCounts(p)
		waits, worst := a.listWaits()
		cur := func(tab string) bool { return !a.viewerOpen() && a.underScreen() == BoardScreen && a.tab() == tab }
		need := kit.Tab{Key: tabNeeds, Label: "Needs", Current: cur(tabNeeds), Count: waits, CountBG: bg, CountFG: fg}
		if name := stateIconName(worst); worst != "" && name != "close" {
			need.Icon, need.IconColor = kit.Sign(name, 16), kit.SignColor(k, name)
		}
		tabs = []kit.Tab{
			{Key: tabChat, Label: "Chat", Icon: kit.Icon("chat"), Current: cur(tabChat), Dot: a.busy()},
			need,
			{Key: tabWorking, Label: "Working", Icon: kit.Sign(kit.SignWorking, 16), IconColor: kit.SignColor(k, kit.SignWorking),
				Current: cur(tabWorking), Count: len(a.workers()), CountBG: p.neutralBG, CountFG: p.neutral},
		}
	}
	tabs = append(tabs, kit.Tab{Key: tabPlaces, Label: "Places", Icon: kit.Icon("list"), Current: a.sheetOpen})
	kit.TopBar(c, k, a.Fleet.ID, name, sign, color, tabs, a.pickTopTab)
}

func (a *App) pickTopTab(tab string) {
	if tab == tabPlaces {
		a.toggleSheet()
		return
	}
	if a.viewerOpen() || a.underScreen() != BoardScreen {
		a.Show(BoardScreen)
	}
	a.chooseTab(tab)
}

func (a *App) staleWord() string {
	if a.Stale == "" && a.marked() {
		return "Read earlier."
	}
	return a.Stale
}

func (a *App) statusLine(c *ui.Context, k kit.Colors, p palette) {
	fleet := a.Model != nil && a.Fleet.ID != ""
	if !fleet && a.staleWord() == "" {
		return
	}
	ui.Row(c).Shrink(0).Wrap().MinHeight(kit.Row).Padding(kit.Space4, kit.Space16).Gap(kit.Space8).AlignItems(ui.Center).
		AlignContent(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(k.Line).Label("Supervisor").Children(func() {
		if fleet {
			ref := ""
			if sup := a.knownSupervisor(); sup != nil {
				ref = sup.Ref
			}
			a.headState(c, p, ref)
			a.headFacts(c, p)
			return
		}
		a.staleText(c, p)
	})
}

func (a *App) headFacts(c *ui.Context, p palette) {
	if g := a.Status.Gauge; g.Text != "" {
		_, fg := toneColors(g.Level, p)
		if g.Level == "" {
			fg = p.neutral
		}
		text := ui.Text(c, g.Text).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(fg).FontFeatures("tnum").SingleLine().
			Label(fmt.Sprintf("Context %d%%, %s", g.Pct, g.Text))
		if g.Level == "fail" {
			text.Bold()
		}
	}
	if sup := a.Status.Supervisor; sup != nil && sup.Pending > 0 {
		ui.Textf(c, "%d queued", sup.Pending).FontSize(kit.Meta.Size).TextColor(p.neutral).SingleLine()
	}
	a.linkPill(c, p)
	a.staleText(c, p)
}

func (a *App) headFactsWidth(c *ui.Context) float32 {
	var w float32
	add := func(text, font string, weight int) {
		if text != "" {
			w += kit.Space8 + textWidth(c, text, font, kit.Meta, weight)
		}
	}
	add(a.Status.Gauge.Text, kit.Mono, gaugeWeight(a.Status.Gauge.Level))
	if sup := a.Status.Supervisor; sup != nil && sup.Pending > 0 {
		add(fmt.Sprintf("%d queued", sup.Pending), kit.Sans, 400)
	}
	if m, ok := a.linkOf(a.Fleet); ok {
		add(m.word, kit.Sans, 700)
		w += 2*kit.Space8 + 16 + 5
	}
	if a.staleWord() != "" {
		add("Stale · retrying", kit.Sans, 400)
	}
	return w
}

func gaugeWeight(level string) int {
	if level == "fail" {
		return 700
	}
	return 400
}

func (a *App) hasFacts() bool {
	if _, ok := a.linkOf(a.Fleet); ok {
		return true
	}
	sup := a.Status.Supervisor
	return a.Status.Gauge.Text != "" || sup != nil && sup.Pending > 0 || a.staleWord() != ""
}

func (a *App) staleText(c *ui.Context, p palette) {
	if stale := a.staleWord(); stale != "" {
		ui.Text(c, "Stale · retrying").FontSize(kit.Meta.Size).TextColor(p.wait).SingleLine().Tooltip(stale)
	}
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
		a.statusLine(c, k, p)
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
	items := a.prepareNeeds(c)
	ui.Row(c.Key("columns")).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
		settled := !a.viewerOpen()
		ui.Column(c.Key("middle")).Grow(1).MinWidth(0).Children(func() { a.middle(c, k, p, items) })
		if !a.narrow {
			a.listColumn(c, k, p, items, settled)
		}
	})
}

func (a *App) middle(c *ui.Context, k kit.Colors, p palette, items []Need) {
	if !a.chatOnScreen() {
		a.statusLine(c, k, p)
	}
	if a.viewerOpen() {
		a.objectLayout(c, k, p)
		return
	}
	a.notices(c, k, p)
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
	case AccountsScreen:
		a.accountsScreen(c, k, p)
		return
	case HistoryScreen:
		a.historyPage(c, k, p)
		return
	}
	if a.narrow {
		a.narrowPanes(c, k, p, items)
		return
	}
	a.boardMiddle(c, k, p)
}

func (a *App) readingBoard() bool {
	return (!a.statusRead || a.narrow && a.recalled && a.tab() == tabNeeds && !a.railReady()) && cmp.Or(a.Err, a.boardErr()) == ""
}

func (a *App) nextNotice(c *ui.Context, k kit.Colors, page float32) {
	b := kit.RoundDown(c, k, "notices:next", "Show the rest of the messages").Absolute().Bottom(kit.Space4).Right(kit.Space20)
	if b.Clicked() {
		a.noticeScroll.ScrollTo(0, a.noticeScroll.Y+page*3/4, ui.Smooth)
	}
}

func (a *App) notices(c *ui.Context, k kit.Colors, p palette) {
	if said := [2]string{a.ActionErr, cmp.Or(a.Err, a.boardErr())}; said != a.noticeFor {
		if said[0] != a.noticeFor[0] {
			a.noticeScroll = ui.ScrollState{}
		}
		a.noticeFor = said
		c.Invalidate()
	}
	frame := ui.Column(c).Shrink(0)
	var area ui.Element
	frame.Children(func() {
		area = ui.Scroll(c.Key("notices")).TrackScroll(&a.noticeScroll).Shrink(0)
		if a.noticeScroll.MaxY-a.noticeScroll.Y > kit.Space4 {
			a.nextNotice(c, k, area.Bounds().H)
		}
	})
	chat := !slices.Contains([]Screen{TasksScreen, SkillsScreen, AlertsScreen, PhoneScreen, AccountsScreen, HistoryScreen}, a.underScreen()) &&
		(!a.narrow || a.tab() == tabChat)
	if chat {
		_, window := c.Size()
		room := area.Bounds().H + window - a.feedBox.Bounds(c).Y - a.composerRim() - kit.Tap
		if a.detailOpen() && !a.folded() {
			room -= minItemView
		}
		area.MaxHeight(max(room, noticeLeast))
	}
	area.Children(func() {
		place(c, func() { a.actionCard(c, p) })
		switch {
		case !chat:
		case a.narrow:
			side := composerMargin(a.pageWidth(c))
			if a.Screen == BoardScreen && a.openFeedback() {
				ui.Column(c).Padding(kit.Space20, side, 0).Children(func() { a.openCard(c, p) })
			}
			if a.Err != "" && !a.errScreen {
				ui.Column(c).Padding(kit.Space20, side, 0).Children(func() { a.errorCard(c, p) })
			}
		case a.Screen == BoardScreen && a.openFeedback() || a.boardErr() != "" || a.readingBoard():
			ui.Column(c).Shrink(0).Gap(kit.Space16).Padding(kit.Space16, kit.Space16, 0).Selectable().Children(func() {
				a.boardNotices(c, p)
			})
		}
	})
}

func (a *App) boardNotices(c *ui.Context, p palette) {
	if a.Screen == BoardScreen {
		a.openCard(c, p)
	}
	if msg := a.boardErr(); msg != "" {
		a.errorCardFor(c, p, msg)
	}
	if a.readingBoard() {
		a.emptyCard(c, p, "Reading the board", "")
	}
}

func (a *App) detailOpen() bool {
	return a.statusRead && slices.ContainsFunc(a.visibleNeeds(), func(n Need) bool { return needKey(n) == a.railOpen })
}

func (a *App) boardMiddle(c *ui.Context, k kit.Colors, p palette) {
	if a.splitFits() {
		a.panes(c, k, p, nil)
		return
	}
	a.chatPane(c, k, p)
}

func (a *App) boardScrollArea(c *ui.Context, label string) ui.Element {
	page := ui.Scroll(c).Key("board-scroll").TrackScroll(&a.boardScroll).
		Focusable().FocusRing(false).Label(label)
	if a.boardFocus {
		a.boardFocus = false
		page.Focus()
	}
	return page
}

func (a *App) narrowPanes(c *ui.Context, k kit.Colors, p palette, items []Need) {
	box := ui.Column(c).Grow(1).MinHeight(0)
	box.Children(func() {
		w, _ := c.Size()
		m := a.pageMargin(c)
		if a.tab() == tabChat {
			side := composerMargin(w)
			if a.limited() {
				ui.Scroll(c).Shrink(0).MaxHeight(blockedMax).Padding(kit.Space16, side, 0).Children(func() {
					ui.Column(c).Gap(kit.Space8).Children(func() { a.limitCards(c, p) })
				})
			}
			a.chatPane(c, k, p)
			return
		}
		label := "Needs and workers"
		if a.tab() == tabWorking {
			label = "Working list"
		}
		page := a.boardScrollArea(c, label).Grow(1).Padding(kit.Space20, m, 32).Bind(&a.listPort)
		page.Children(func() {
			ui.Column(c).Gap(kit.Space16).Selectable().Bind(&a.listBody).Children(func() {
				a.boardNotices(c, p)
				a.limitCards(c, p)
				if a.tab() == tabWorking {
					a.workingList(c, k, p)
					a.machineList(c, k)
					a.shareLines(c, p)
					return
				}
				a.waitingList(c, k, p, items)
				a.workingList(c, k, p)
				a.deliveredList(c, k)
				a.machineList(c, k)
				a.shareLines(c, p)
			})
		})
	})
}

func (a *App) listColumn(c *ui.Context, k kit.Colors, p palette, items []Need, settled bool) {
	ui.Column(c.Key("list")).Width(kit.ListWidth).Shrink(0).FillHeight().Background(k.BG).
		BorderWidth(0, 0, 0, 1).BorderColor(k.Line).Children(func() {
		page := ui.Scroll(c).Key("list-scroll").Grow(1).MinHeight(0).Padding(kit.Space8, 0).
			Focusable().FocusRing(false).Label("Needs and workers").Bind(&a.listPort)
		if a.boardFocus && settled && a.underScreen() == BoardScreen && !a.viewerOpen() && !a.detailOpen() {
			a.boardFocus = false
			page.Focus()
		}
		page.Children(func() {
			ui.Column(c).Gap(kit.Space12).Bind(&a.listBody).Children(func() {
				ui.Column(c).Gap(kit.Space8).Padding(0, kit.Space8).Children(func() { a.limitCards(c, p) })
				a.waitingList(c, k, p, items)
				a.workingList(c, k, p)
				a.deliveredList(c, k)
				a.machineList(c, k)
				ui.Column(c).Padding(0, kit.ListEdge).Children(func() { a.shareLines(c, p) })
			})
		})
	})
}

func (a *App) boardErr() string {
	shown := len(a.visibleNeeds())
	if a.startAdded() {
		shown--
	}
	if a.narrow && a.tab() == tabWorking {
		shown = len(a.workers())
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
	if a.Screen != TasksScreen && (a.errStatus || a.reads[readStatus].err != "") {
		return ""
	}
	return a.tasksErr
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
	case "decision":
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
	case "wait":
		return kit.SignWait
	}
	return kit.SignIdle
}

func signColor(state string, k kit.Colors) ui.Color {
	name := stateIconName(state)
	if name == "close" {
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

func needName(need Need) string { return strings.TrimSpace(needWord(need.Kind) + " " + need.Ref) }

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
