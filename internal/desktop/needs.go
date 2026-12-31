package desktop

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	receiptFor       = 4 * time.Second
	receiptWarnFor   = 12 * time.Second
	errorFor         = 8 * time.Second
	noteRequiredText = "Write your answer: that option asks for one."
)

func needKey(n Need) string { return n.Kind + ":" + n.Ref }

func needHasBody(n Need) bool {
	switch n.Kind {
	case "blocked", "decision", "report", "resume", "nosup", "stalled", "limited", "artifacts":
		return true
	}
	return n.Attempt != "" || n.Excerpt != "" || n.Status != ""
}

type sentRecord struct {
	label  string
	digest string
}

func (a *App) markSent(ref, digest, label string) {
	if ref == "" {
		return
	}
	if a.sentNeeds == nil {
		a.sentNeeds = map[string]sentRecord{}
	}
	a.sentNeeds[ref] = sentRecord{label: "Sent " + label + " · waiting…", digest: digest}
	if a.hold.was.names(ref) {
		a.hold.did = ref
	}
}

func sentLabel(values ...string) string {
	var heads []string
	for _, value := range values {
		head, _, _ := strings.Cut(strings.TrimSpace(value), ".")
		if head = strings.TrimSpace(head); head != "" {
			heads = append(heads, head)
		}
	}
	if len(heads) == 0 {
		return "answer"
	}
	return strings.Join(heads, ", ")
}

func (a *App) sentNeed(n Need) (string, bool) {
	digest := ""
	if n.Keys != nil {
		digest = n.Keys.Digest
	}
	for _, ref := range []string{n.Decision, n.Ref} {
		if ref == "" {
			continue
		}
		if s, ok := a.sentNeeds[ref]; ok && (s.digest == "" || s.digest == digest) {
			return s.label, true
		}
	}
	return "", false
}

func (a *App) reconcileSent() {
	if len(a.sentNeeds) == 0 {
		return
	}
	live := make(map[string]string, 2*len(a.Status.Needs.Items))
	for _, n := range a.Status.Needs.Items {
		digest := ""
		if n.Keys != nil {
			digest = n.Keys.Digest
		}
		if n.Decision != "" {
			live[n.Decision] = digest
		}
		if n.Ref != "" {
			live[n.Ref] = digest
		}
	}
	for ref, s := range a.sentNeeds {
		digest, ok := live[ref]
		if !ok || s.digest != "" && s.digest != digest {
			delete(a.sentNeeds, ref)
		}
	}
}

func (a *App) needOpens(n Need) bool {
	if !needHasBody(n) {
		return false
	}
	_, sent := a.sentNeed(n)
	return !sent
}

func (a *App) visibleNeeds() []Need {
	items := a.Status.Needs.Items
	a.reconcileSent()
	if len(a.ackDone) == 0 {
		return items
	}
	out := make([]Need, 0, len(items))
	for _, n := range items {
		if !a.ackDone[needRef(n)] {
			out = append(out, n)
		}
	}
	return out
}

func (a *App) waitingNeeds() int {
	if len(a.ackDone) == 0 {
		return a.Status.Needs.Waiting
	}
	hidden := 0
	for _, n := range a.Status.Needs.Items {
		if a.ackDone[needRef(n)] {
			hidden++
		}
	}
	return max(0, a.Status.Needs.Waiting-hidden)
}

func (a *App) reconcileAcked() {
	if len(a.ackDone) == 0 {
		return
	}
	live := make(map[string]bool, len(a.Status.Needs.Items))
	for _, n := range a.Status.Needs.Items {
		live[needRef(n)] = true
	}
	for ref := range a.ackDone {
		if !live[ref] {
			delete(a.ackDone, ref)
		}
	}
}

func (a *App) syncAnswer(items []Need, open string) {
	ref := ""
	for _, n := range items {
		if needKey(n) == open && n.Kind == "decision" {
			ref = n.Decision
			break
		}
	}
	a.useAnswer(ref)
}

func (a *App) toggleNeed(key, top string, open bool) {
	if open {
		a.hold.key = ""
		a.needClosedTop = top
		a.takeAim(key)
	} else {
		a.chooseNeed(key)
	}
	a.decTried, a.decErr = "", ""
	a.attTried, a.attErr = "", ""
}

func (a *App) showReceipt(receipt, warn, key string) {
	if receipt == "" && warn == "" {
		return
	}
	a.receipt, a.receiptKey, a.receiptWarn = receipt, key, warn
}

func (a *App) loadNeedDecision(ref string) {
	if a.Model == nil || a.Fleet.ID == "" || a.decTried == ref {
		return
	}
	a.decTried, a.decErr = ref, ""
	a.decGen++
	gen := a.decGen
	model, fleet, post := a.Model, a.Fleet.ID, a.Post
	ctx, cancel := context.WithTimeout(a.Context, a.pollTimeout())
	apply := func(d DecisionDetail, err error) {
		if a.Fleet.ID != fleet || a.decTried != ref || a.decGen != gen {
			return
		}
		if err != nil {
			a.decErr = friendly(err)
			return
		}
		a.Decision = d
	}
	if post == nil {
		d, err := model.Decision(ctx, fleet, ref)
		cancel()
		apply(d, err)
		return
	}
	go func() {
		d, err := model.Decision(ctx, fleet, ref)
		cancel()
		post(func() { apply(d, err) })
	}()
}

func (a *App) loadNeedAttempt(ref string) {
	if a.Model == nil || a.Fleet.ID == "" || ref == "" || a.attTried == ref {
		return
	}
	a.attTried, a.attErr = ref, ""
	a.attGen++
	gen := a.attGen
	model, fleet, post := a.Model, a.Fleet.ID, a.Post
	ctx, cancel := context.WithTimeout(a.Context, a.pollTimeout())
	apply := func(d AttemptDetail, err error) {
		if a.Fleet.ID != fleet || a.attTried != ref || a.attGen != gen {
			return
		}
		if err != nil {
			a.attErr = friendly(err)
			return
		}
		a.needAttempt = d
	}
	if post == nil {
		d, err := model.Attempt(ctx, fleet, ref)
		cancel()
		apply(d, err)
		return
	}
	go func() {
		d, err := model.Attempt(ctx, fleet, ref)
		cancel()
		post(func() { apply(d, err) })
	}()
}

func (a *App) railReady() bool {
	return a.statusRead && (!a.recalled && !a.statusBehind || len(a.visibleNeeds()) > 0)
}

func (a *App) railOnBoard() bool {
	return a.underScreen() == BoardScreen && !a.viewerOpen() && (!a.narrow || a.tab() == tabNeeds)
}

func (a *App) prepareNeeds(c *ui.Context) []Need {
	if !a.railReady() {
		return nil
	}
	items := a.visibleNeeds()
	a.noteList(items)
	a.railOpen = ""
	if a.railOnBoard() {
		if len(items) > 0 {
			a.railOpen = a.openNeed(items)
		}
		if of := a.Fleet.ID + "\x00" + a.railOpen; of != a.boardFor {
			a.boardFor, a.boardScroll.Y, a.answerScroll.Y = of, 0, 0
		}
		if a.sec.focusNext && !a.Loading && !strings.HasPrefix(a.railOpen, "decision:") {
			a.sec.focusNext = false
		}
		a.aim(items, a.railOpen)
		a.watchTyping(c)
		if len(items) > 0 {
			a.syncAnswer(items, a.railOpen)
			a.holdShownDecision(a.Decision)
			if !a.settling() {
				a.choiceKeysFor(c, items, a.railOpen)
			}
			a.needKeys(c, items, a.railOpen)
		}
		if a.settling() {
			c.After(a.settlesIn())
		}
	}
	return items
}

func needAge(at string, now time.Time) string {
	t, ok := parseAt(at)
	if !ok {
		return ""
	}
	d := max(now.Sub(t), 0)
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

func (a *App) ticketSlug(n Need) string {
	if sent, ok := a.sentNeed(n); ok {
		return sent
	}
	task := ""
	if n.Task != "" && n.Task != n.Ref {
		task = n.Task
	}
	switch {
	case n.AttemptMeta != nil:
		return joined(task, strings.TrimSpace(accountLabel(n.AttemptMeta.Harness, n.AttemptMeta.Account)+" "+n.AttemptMeta.Model))
	case n.Kind == "blocked" || n.Kind == "resume":
		if sup := a.Status.Supervisor; sup != nil {
			return joined(task, strings.TrimSpace(accountLabel(sup.Harness, sup.Account)+" "+sup.Model))
		}
	}
	return task
}

func (a *App) rowSpec(c *ui.Context, k kit.Colors, n Need, focus bool) kit.RowSpec {
	sent, wasSent := a.sentNeed(n)
	state := needState(n)
	name := stateIconName(state)
	icon := kit.Icon("close")
	if name != "close" {
		icon = kit.Sign(name, 16)
	}
	slug := ""
	if !wasSent {
		slug = a.ticketSlug(n)
	}
	return kit.RowSpec{
		Key:    "ticket:" + needKey(n),
		Sign:   icon,
		Ink:    signColor(state, k),
		Title:  needLabel(n),
		Strong: true,
		Note:   sent,
		Line:   joined(a.needWord(n)+" "+n.Ref, needAge(n.CreatedAt, a.now()), slug),
		Focus:  focus,
		Inert:  !needHasBody(n) || wasSent,
		Label:  needWord(n.Kind) + " " + n.Ref + ": " + needLabel(n),
		Menu:   a.needMenu(c, n),
	}
}

type railGhost struct {
	need    Need
	at      int
	leaving bool
	height  float32
}

func (a *App) trackRail(items []Need) {
	if a.railFleet != a.Fleet.ID {
		a.railFleet, a.railSeen, a.railGhosts = a.Fleet.ID, nil, nil
	}
	live := make(map[string]bool, len(items))
	for _, n := range items {
		live[needKey(n)] = true
	}
	kept := a.railGhosts[:0]
	for _, g := range a.railGhosts {
		if !live[needKey(g.need)] {
			kept = append(kept, g)
		}
	}
	a.railGhosts = kept
	for i, n := range a.railSeen {
		if live[needKey(n)] || slices.ContainsFunc(a.railGhosts, func(g railGhost) bool { return needKey(g.need) == needKey(n) }) {
			continue
		}
		a.railGhosts = append(a.railGhosts, railGhost{need: n, at: i})
	}
	a.railSeen = append(a.railSeen[:0], items...)
}

func (a *App) focusKey(items []Need, open string) string {
	if open != "" {
		return open
	}
	for _, n := range items {
		if needKey(n) == a.railFocus {
			return a.railFocus
		}
	}
	return needKey(items[0])
}

func (a *App) waitingList(c *ui.Context, k kit.Colors, p palette, items []Need) {
	if !a.railReady() {
		return
	}
	open := a.railOpen
	if a.narrow {
		a.railSeen, a.railGhosts = nil, nil
	} else {
		a.trackRail(items)
	}
	focus := ""
	if len(items) > 0 {
		focus = a.focusKey(items, open)
		a.railFocus = focus
	}
	ui.Column(c).Shrink(0).Gap(kit.Space2).Label("Waiting on you").Children(func() {
		a.waitingHead(c, k, p, items)
		if len(items) == 0 && len(a.railGhosts) == 0 {
			return
		}
		a.needList(c, k, items, open, focus)
		if len(items) > 0 && a.railOnBoard() {
			ui.Row(c).Wrap().Gap(kit.Space12).Padding(kit.Space4, kit.Space12).AlignItems(ui.Center).Children(func() {
				a.railHints(c, k, items, open)
			})
		}
	})
}

func narrowRows(h float32) int {
	return max(1, min(int((h-narrowRowsBase)/(kit.ListRow+kit.Space4)), narrowRowsMax))
}

const (
	narrowRowsBase = 500
	narrowRowsMax  = 4
)

func (a *App) needList(c *ui.Context, k kit.Colors, items []Need, open, focus string) {
	slots := make([]railSlot, 0, len(items)+len(a.railGhosts))
	for _, n := range items {
		slots = append(slots, railSlot{need: n, ghost: -1})
	}
	for i, g := range a.railGhosts {
		at := min(g.at, len(slots))
		slots = slices.Insert(slots, at, railSlot{need: g.need, ghost: i})
	}
	start, end, rows := 0, len(slots), 0
	var hidden []Need
	if a.narrow {
		_, h := c.Size()
		rows = a.listRows(h, len(items))
		at := max(slices.IndexFunc(items, func(n Need) bool { return needKey(n) == focus }), 0)
		start = max(at-rows+1, 0)
		end = min(start+rows, len(items))
		hidden = slices.Concat(items[:start], items[end:])
	}
	top := ""
	if len(items) > 0 {
		top = needKey(items[0])
	}
	var gone []int
	ui.Column(c).AlignItems(ui.Stretch).Padding(0, kit.Space4).Label("Tickets").Children(func() {
		for _, s := range slots[start:end] {
			if s.ghost >= 0 {
				g := &a.railGhosts[s.ghost]
				if kit.ListGhost(c, k, a.rowSpec(c, k, g.need, false), g.leaving, &g.height) {
					gone = append(gone, s.ghost)
				}
				if !g.leaving {
					g.leaving = true
					c.Invalidate()
				}
				continue
			}
			key := needKey(s.need)
			spec := a.rowSpec(c, k, s.need, key == focus && a.railOnBoard())
			if a.railReveal == key {
				spec.Reveal, a.railReveal = true, ""
			}
			row := func() {
				if kit.ListItem(c, k, spec) && a.stood() {
					a.railFocus = key
					if a.railOnBoard() {
						a.toggleNeed(key, top, key == open)
					} else {
						a.showNeed(s.need, items)
					}
				}
			}
			if !a.narrow {
				row()
				continue
			}
			spec.Short = true
			if spec.Note != "" {
				spec.Line, spec.Note = joined(spec.Note, spec.Line), ""
			}
			ui.Row(c.Key("line:" + key)).Shrink(0).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Children(row)
				if key == needKey(items[end-1]) {
					a.moreNeeds(c, k, kit.Body.Size, hidden, items).Shrink(0)
				}
			})
		}
		for i := end - start; i < rows; i++ {
			ui.Box(c.Key(i)).Height(kit.ListRow + 1)
		}
		if !a.narrow {
			a.moreNeeds(c, k, kit.Body.Size, hidden, items).Padding(kit.Space8, kit.Space12)
		}
	})
	slices.Sort(gone)
	if len(gone) > 0 {
		c.Invalidate()
	}
	for i := len(gone) - 1; i >= 0; i-- {
		a.railGhosts = slices.Delete(a.railGhosts, gone[i], gone[i]+1)
	}
}

func (a *App) waitingHead(c *ui.Context, k kit.Colors, p palette, items []Need) {
	if len(items) == 0 {
		ui.Column(c).Padding(kit.Space8, kit.Space12).Children(func() {
			if n := a.waitingNeeds(); n > 0 {
				ui.Textf(c, "%d more waiting", n).FontSize(kit.Meta.Size).TextColor(k.Muted)
			} else {
				a.allClear(c, k)
			}
		})
	} else if a.narrow {
		ui.Row(c).MinHeight(kit.Control).Padding(0, kit.Space12).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Waiting on you").FontSize(kit.Body.Size).Bold().SingleLine()
			a.railCounts(c, k, p, items)
			ui.Box(c).Grow(1)
			a.waitingNews(c, k, p, items)
		})
		return
	} else {
		kit.ListHead(c, k, "Waiting on you", func() {
			if n := a.waitingNeeds(); n > 0 {
				bg, fg := a.needsCounts(p)
				kit.CountPill(c, strconv.Itoa(n), bg, fg)
			}
		})
		ui.Row(c).Wrap().Padding(0, kit.Space12).Gap(kit.Space8).AlignItems(ui.Center).Children(func() { a.railCounts(c, k, p, items) })
	}
	if _, ok := a.newsNeed(items); ok || a.Status.Needs.ClearedToday > 0 {
		ui.Column(c).Padding(0, kit.Space12).AlignItems(ui.Stretch).Children(func() { a.waitingNews(c, k, p, items) })
	} else {
		a.hold.said = ""
	}
}

func (a *App) waitingNews(c *ui.Context, k kit.Colors, p palette, items []Need) {
	if news, ok := a.newsNeed(items); ok {
		a.newsRow(c, k, p, items, news)
		return
	}
	a.hold.said = ""
	a.clearedToday(c, k)
}

func (a *App) clearedToday(c *ui.Context, k kit.Colors) {
	if n := a.Status.Needs.ClearedToday; n > 0 {
		ui.Textf(c, "Cleared %d today", n).FontSize(kit.Meta.Size).TextColor(k.Muted).SingleLine()
	}
}

func (a *App) railHints(c *ui.Context, k kit.Colors, items []Need, open string) {
	focus := items[slices.IndexFunc(items, func(n Need) bool { return needKey(n) == a.focusKey(items, open) })]
	isOpen := needKey(focus) == open
	type hint struct{ keys, name, does string }
	var hints []hint
	if len(items) > 1 {
		hints = append(hints, hint{"J K", "J and K", "move"})
	}
	switch {
	case isOpen && (focus.Kind == "blocked" || focus.Kind == "worker"):
		hints = append(hints, hint{"1–9", "1 to 9", "answer"})
	case isOpen && focus.Kind == "decision":
		var keys []string
		digits := true
		if a.Decision.Decision.Ref == focus.Decision && a.Decision.Decision.Status == "open" {
			for _, o := range a.Decision.Options {
				if _, _, ok := choicePress(o.Key); ok {
					keys = append(keys, o.Key)
					digits = digits && o.Key >= "0" && o.Key <= "9"
				}
			}
		}
		switch {
		case len(keys) == 0:
		case digits:
			hints = append(hints, hint{"1–9", "1 to 9", "answer"})
		default:
			hints = append(hints, hint{strings.Join(keys, " "), "Keys " + strings.Join(keys, ", "), "answer"})
		}
	}
	if focus.Kind == "report" {
		hints = append(hints, hint{"A", "A", "mark read"})
	}
	switch {
	case isOpen && focus.Kind == "decision" && (a.AnswerChoice != "" || len(a.AnswerChoices) > 0):
		does := "send"
		if a.Decision.Decision.Ref == focus.Decision && len(a.unseenPicks(c, a.Decision, &a.boardScroll.Handle)) > 0 {
			does = "show answer"
		}
		hints = append(hints, hint{"Enter", "Enter", does})
	case isOpen:
		hints = append(hints, hint{"Enter", "Enter", "close"})
	case a.needOpens(focus):
		hints = append(hints, hint{"Enter", "Enter", "expand"})
	}
	for _, h := range hints {
		ui.Row(c).Gap(kit.Space4).AlignItems(ui.Center).Shrink(0).Label(h.name + ": " + h.does).Children(func() {
			kit.Keys(c, k, h.keys)
			ui.Text(c, h.does).FontSize(kit.Meta.Size).TextColor(k.Muted).SingleLine()
		})
	}
}

func (a *App) railCounts(c *ui.Context, k kit.Colors, p palette, items []Need) {
	type count struct {
		word string
		tone string
		n    int
	}
	var counts []count
	for _, n := range items {
		word := a.needWord(n)
		i := slices.IndexFunc(counts, func(x count) bool { return x.word == word })
		if i < 0 {
			counts = append(counts, count{word: word, tone: needState(n)})
			i = len(counts) - 1
		}
		counts[i].n++
	}
	for _, x := range counts {
		word := strings.ToLower(x.word)
		if x.n > 1 && (word == "decision" || word == "report") {
			word += "s"
		}
		ui.Row(c).Gap(kit.Space4).AlignItems(ui.Center).Shrink(0).Children(func() {
			stateSign(c, k, x.tone)
			ui.Textf(c, "%d %s", x.n, word).FontSize(kit.Meta.Size).TextColor(k.FG).SingleLine()
		})
	}
}

type railSlot struct {
	need  Need
	ghost int
}

func (a *App) moreNeeds(c *ui.Context, k kit.Colors, size float32, hidden, items []Need) ui.Element {
	left := a.Status.Needs.More
	count := len(hidden) + left
	if count == 0 {
		return ui.Element{}
	}
	text := func(color ui.Color) ui.Element {
		return ui.Textf(c, "+%d more", count).Font(kit.Mono).FontSize(size).Bold().TextColor(color).SingleLine()
	}
	if len(hidden) == 0 {
		return text(k.FG)
	}
	more := ui.ButtonBase(c.Key("needs:more")).MinHeight(kit.Control).MinWidth(kit.Control).Radius(kit.RadiusMD).
		Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(fmt.Sprintf("%d more tickets", count))
	more.Children(func() { text(k.Accent) })
	more.PopoverMenuButton(func(m *ui.Menu) {
		for _, n := range hidden {
			if m.Item(menuLine(needWord(n.Kind)+" "+n.Ref+": "+shownText(needLabel(n)))).Chosen() && a.stood() {
				a.showNeed(n, items)
			}
		}
		if left > 0 {
			m.Item(fmt.Sprintf("+%d more", left)).Disabled(true)
		}
	})
	return more
}

const menuRunes = 72

func menuLine(s string) string {
	if short := clipRunes(s, menuRunes); short != s {
		return short + "…"
	}
	return s
}

func (a *App) showNeed(n Need, items []Need) {
	a.Show(BoardScreen)
	a.pickTab(tabNeeds)
	a.railFocus = needKey(n)
	if a.needOpens(n) {
		a.toggleNeed(needKey(n), needKey(items[0]), false)
	}
}

func (a *App) needsDetail(c *ui.Context, k kit.Colors, p palette, height float32) {
	items := a.visibleNeeds()
	at := slices.IndexFunc(items, func(n Need) bool { return needKey(n) == a.railOpen })
	if at < 0 {
		return
	}
	if a.view.y != a.boardScroll.Y {
		a.view.y = a.boardScroll.Y
		c.Invalidate()
	}
	short := height < shortItem
	head := func() { a.triageHead(c, k, items, at) }
	ui.Column(c.Key("ticket")).Gap(kit.Space16).Shrink(1).MinHeight(0).Selectable().Children(func() {
		if !short {
			head()
			head = nil
		}
		a.needRow(c, k, p, items[at], needKey(items[0]), height, head)
	})
}

func (a *App) triageHead(c *ui.Context, k kit.Colors, items []Need, at int) {
	ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Label("Triage").Children(func() {
		ui.Textf(c, "Ticket %d of %d", at+1, len(items)).Font(kit.Mono).FontSize(kit.Meta.Size).Bold().FontFeatures("tnum").
			TextColor(k.FG).SingleLine()
		ui.Box(c).Grow(1)
		if a.triageButton(c, k, "triage:prev", "Previous", keyTicketPrev.label(false), a.stepTo(items, at, -1) < 0, &a.pager[0]) {
			a.moveNeed(items, a.railOpen, at, a.stepTo(items, at, -1))
		}
		if a.triageButton(c, k, "triage:next", "Next", keyTicketNext.label(false), a.stepTo(items, at, 1) < 0, &a.pager[1]) {
			a.moveNeed(items, a.railOpen, at, a.stepTo(items, at, 1))
		}
		if a.triageButton(c, k, "triage:tasks", "Close", "Enter", false, nil) {
			a.toggleNeed(a.railOpen, needKey(items[0]), true)
		}
	})
}

func (a *App) triageButton(c *ui.Context, k kit.Colors, key, label, hint string, off bool, h *ui.Handle) bool {
	b := ui.ButtonBase(c.Key(key)).Height(kit.Control-kit.Space8).Padding(0, kit.Space8).Gap(kit.Space6).
		AlignItems(ui.Center).Radius(kit.RadiusMD).Border(1, k.LineStrong).Background(k.BG).
		Disabled(off).Cursor(ui.CursorPointer).Label(label)
	if off {
		b.Opacity(.55)
	}
	if h != nil {
		b.Bind(h)
	}
	if hint != "" {
		b.Description(kit.KeysName(hint))
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(kit.Meta.Size).TextColor(k.FG).SingleLine()
		if hint != "" {
			kit.Keys(c, k, hint)
		}
	})
	return b.Clicked()
}

func (a *App) stepTo(items []Need, at, dir int) int {
	for i := at + dir; i >= 0 && i < len(items); i += dir {
		if a.needOpens(items[i]) {
			return i
		}
	}
	return -1
}

func (a *App) moveNeed(items []Need, open string, at, to int) {
	if to < 0 || to >= len(items) || to == at {
		return
	}
	next := items[to]
	a.railFocus = needKey(next)
	a.railReveal = a.railFocus
	if a.needOpens(next) {
		a.toggleNeed(needKey(next), needKey(items[0]), false)
	} else if open != "" {
		a.toggleNeed(open, needKey(items[0]), true)
	}
}

func (a *App) needKeys(c *ui.Context, items []Need, open string) {
	if a.keysOpen || a.settling() && !a.hold.own {
		return
	}
	focus := a.focusKey(items, open)
	at := slices.IndexFunc(items, func(n Need) bool { return needKey(n) == focus })
	if at < 0 {
		return
	}
	need := items[at]
	switch {
	case keyTicketNext.pressed(c) && !a.optionKeyed(need, open, keyTicketNext):
		a.moveNeed(items, open, at, a.stepTo(items, at, 1))
	case keyTicketPrev.pressed(c) && !a.optionKeyed(need, open, keyTicketPrev):
		a.moveNeed(items, open, at, a.stepTo(items, at, -1))
	case need.Kind == "report" && keyTicketRead.pressed(c) && !a.settling():
		a.Ack(need.Report)
	case needKey(need) == open && a.pressNth(c, need):
	case !a.settling() && a.AnswerChoice == "" && len(a.AnswerChoices) == 0 && !c.Focused(a.pager[0]) && !c.Focused(a.pager[1]) && keyTicketOpen.pressed(c):
		if open == needKey(need) {
			a.toggleNeed(open, needKey(items[0]), true)
		} else if a.needOpens(need) {
			a.toggleNeed(needKey(need), needKey(items[0]), false)
		}
	}
}

func (a *App) optionKeyed(need Need, open string, key shortcut) bool {
	if needKey(need) != open || need.Kind != "decision" || a.Decision.Decision.Ref != need.Decision {
		return false
	}
	for _, o := range a.Decision.Options {
		if got, _, ok := choicePress(o.Key); ok && key.is(0, got) {
			return true
		}
	}
	return false
}

func (a *App) decisionTakes(key shortcut) bool {
	if a.locked() || a.settling() {
		return false
	}
	d := a.Decision
	if d.Decision.Status != "open" || len(d.Options) == 0 || d.Secret != nil && !a.remoteFleet() {
		return false
	}
	active := a.Screen == DecisionScreen && d.Decision.Ref == a.Ref
	if !active && a.railOpen != "" {
		for _, n := range a.visibleNeeds() {
			if needKey(n) == a.railOpen && n.Kind == "decision" && n.Decision == d.Decision.Ref {
				active = true
				break
			}
		}
	}
	if !active {
		return false
	}
	for _, o := range d.Options {
		if got, _, ok := choicePress(o.Key); ok && key.is(0, got) {
			return true
		}
	}
	return false
}

func (a *App) pressNth(c *ui.Context, need Need) bool {
	if a.locked() || a.settling() {
		return false
	}
	var choices []keyChoice
	switch need.Kind {
	case "blocked":
		sup := a.knownSupervisor()
		if sup == nil || !sup.Blocked || sup.Keys == nil || sup.Ask == nil {
			return false
		}
		choices = askKeyChoices(sup.Ask)
	case "worker":
		if need.Keys == nil || len(need.Options) == 0 && len(need.Keys.Options) == 0 {
			return false
		}
		choices = workerKeyChoices(need)
	default:
		return false
	}
	i, ok := keyTicketPick.nth(c)
	if !ok {
		return false
	}
	if j := slices.IndexFunc(choices, func(ch keyChoice) bool { return len(ch.Keys) == 1 && ch.Keys[0] == strconv.Itoa(i+1) }); j >= 0 {
		i = j
	} else if i >= len(choices) || digitKeyed(choices[i]) {
		return false
	}
	if !a.answerSeen(c, a.keysOf(need), choices[i].Action, &a.answerScroll.Handle) {
		return true
	}
	if need.Kind == "blocked" {
		a.Press(choices[i].Label, choices[i].Keys...)
	} else {
		a.pressWorker(need, choices[i])
	}
	return true
}

func (a *App) keysOf(need Need) string { return a.Fleet.ID + "\x00" + needKey(need) }

func digitKeyed(ch keyChoice) bool {
	return len(ch.Keys) == 1 && len(ch.Keys[0]) == 1 && ch.Keys[0][0] >= '1' && ch.Keys[0][0] <= '9'
}

func (a *App) allClear(c *ui.Context, k kit.Colors) {
	n := a.Status.Needs
	rest := ""
	if n.Cleared != "" {
		rest += " since " + stamp(n.Cleared)
	}
	if n.Summary != "" {
		rest += " · " + n.Summary
	}
	ui.Row(c).Gap(kit.Space6).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Icon(c, kit.Sign(kit.SignDone, 16)).TextColor(k.SignDone)
		ui.Text(c, "All clear").FontSize(kit.Body.Size).Bold()
		if rest = strings.TrimSpace(rest); rest != "" {
			ui.Text(c, rest).FontSize(kit.Body.Size).TextColor(k.Muted)
		}
	})
}

func (a *App) needRow(c *ui.Context, k kit.Colors, p palette, need Need, top string, height float32, short func()) {
	bg, ink := toneColors(needTone(need), p)
	card := ui.Column(c.Key("card")).Margin(kit.Space6, 0, kit.Space10).Shrink(1).MinHeight(0).Border(1, k.Line).Radius(kit.RadiusLG).Clip().Bind(&a.itemCard)
	veil := need.Kind == "decision" && a.Decision.Decision.Ref == need.Decision && a.answerTarget(c, card, a.Decision)
	headRow := func() {
		head := ui.ButtonBase(c.Key("need:"+needKey(need))).Gap(kit.Space10).Label(need.Title).Shrink(0).
			Cursor(ui.CursorPointer).ContextMenu(a.needMenu(c, need)).
			Background(bg).Padding(kit.Space12, 15, kit.Space10).AlignItems(ui.Start)
		head.Children(func() {
			stateSign(c, k, needState(need)).Margin(3, 0, 0)
			ui.Column(c).Grow(1).MinWidth(0).Gap(kit.Space2).Children(func() {
				ui.Text(c, needLabel(need)).FontSize(kit.Title.Size).Bold()
				a.needSlug(c, k, p, need, bg, ink)
			})
			if need.DenyAt != "" {
				a.needCountdown(c, p, need)
			}
			ui.Icon(c, kit.Icon("chevron")).TextColor(k.Muted).Rotate(180)
		})
		if head.Clicked() {
			a.toggleNeed(needKey(need), top, true)
		}
	}
	card.Children(func() {
		if short == nil {
			headRow()
		}
		a.boardScrollArea(c).Shrink(bodyShrinkFirst).MinHeight(minItemRow).Children(func() {
			if short != nil {
				ui.Column(c).Padding(kit.Space8, 15).Children(short)
				headRow()
			}
			a.needBody(c, k, p, need)
		})
		if answer := a.needAnswer(c, k, p, need); answer != nil {
			ui.Column(c.Key("answer-row")).Shrink(1).MinHeight(minAnswerRow).Children(func() {
				ui.Scroll(c.Key("answer:"+a.Fleet.ID+":"+needKey(need))).Label("Your answer").TrackScroll(&a.answerScroll).
					MaxHeight(max(height/2, minAnswer)).Padding(kit.Space10, 15).
					BorderWidth(1, 0, 0, 0).BorderColor(k.Line).Children(func() {
					ui.Column(c.Key("answer")).Gap(kit.Space8).IgnoreInput(a.settling()).Children(answer)
				})
				ui.Box(c).Absolute().Top(-kit.Space8).Left(0).Right(0).Height(kit.Space8).
					Gradient(k.BG.Alpha(0), k.BG, 180).IgnoreInput(true)
			})
		}
		if veil {
			kit.DropVeil(c, k, "")
		}
	})
}

func (a *App) needSlug(c *ui.Context, k kit.Colors, p palette, need Need, bg, ink ui.Color) {
	slug := k.Muted
	switch needTone(need) {
	case "fail", "wait", "decision":
		slug = ink.Mix(k.FG, 0.45)
	}
	meta := func(line string) {
		if line == "" {
			return
		}
		ui.Text(c, line).FontSize(kit.Meta.Size).TextColor(slug).SingleLine()
	}
	ref := func(text string) {
		if text == "" {
			return
		}
		ui.Text(c, text).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(slug).SingleLine()
	}
	ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Wrap().Children(func() {
		if word := a.needWord(need); word != "" {
			ui.Badge(c, word).Background(bg).TextColor(ink)
		}
		ref(need.Ref)
		if need.Task != need.Ref {
			ref(need.Task)
		}
		if a.Status.Projects > 1 && need.Project != "" && (need.Kind == "decision" || need.Kind == "report") {
			ui.Badge(c, taskProject(need.Project)).Background(p.neutralBG).TextColor(p.neutral).
				Label("project " + need.Project).Tooltip(need.Project).Shrink(0)
		}
		switch {
		case need.Decision != "":
			meta(at(need.CreatedAt))
		case need.Report != "":
			meta(joined(need.Attempt, need.Status))
			meta(at(need.CreatedAt))
		case need.Kind == "resume":
			sup := a.Status.Supervisor
			if sup == nil {
				return
			}
			meta(joined(strings.TrimSpace(accountLabel(sup.Harness, sup.Account)+" "+sup.Model), a.unlessWord(need, sup.Status)))
			meta(at(sup.EndedAt))
		case need.AttemptMeta != nil:
			m := need.AttemptMeta
			meta(joined(strings.TrimSpace(accountLabel(m.Harness, m.Account)+" "+m.Model), a.unlessWord(need, m.Status)))
			meta(at(m.EndedAt))
		}
	})
}

func (a *App) unlessWord(need Need, status string) string {
	if strings.EqualFold(status, a.needWord(need)) {
		return ""
	}
	return status
}

func joined(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, " · ")
}

func at(stampAt string) string {
	if stampAt == "" {
		return ""
	}
	return stamp(stampAt)
}

func (a *App) needBody(c *ui.Context, k kit.Colors, p palette, need Need) {
	switch need.Kind {
	case "decision":
		a.loadNeedDecision(need.Decision)
	case "failure":
		if need.Reason == "" {
			a.loadNeedAttempt(need.Attempt)
		}
	case "kept":
		a.loadNeedAttempt(need.Attempt)
	}
	body := ui.Column(c.Key("body:" + a.Fleet.ID + ":" + needKey(need))).IgnoreInput(a.settling())
	if a.needReveal == needKey(need) {
		a.needReveal = ""
		body.ScrollIntoView()
	}
	body.Gap(kit.Space10).Padding(kit.Space10, 15, 15, 41).Children(func() {
		link := func(ref string) {
			if ref == "" {
				return
			}
			label := "View " + ref
			switch need.Kind {
			case "decision":
				label = "Open " + ref
			case "report":
				if need.Cut {
					label = "read more"
				} else {
					label = "Open " + ref
				}
			}
			el := ui.ButtonBase(c.Key("open:" + ref)).Height(kit.Control).AlignSelf(ui.Start).Cursor(ui.CursorPointer).Label(label)
			el.Children(func() { ui.Text(c, label).FontSize(kit.Body.Size).TextColor(k.Accent) })
			if el.Clicked() {
				a.OpenRef(ref)
			}
		}
		switch need.Kind {
		case "report":
			if need.Excerpt != "" {
				a.markdown(c, need.Excerpt)
			}
			ui.Row(c).Gap(kit.Space12).AlignItems(ui.Center).Children(func() {
				label := "Mark read"
				if a.Busy {
					label = "Marking read…"
				}
				if a.pressed(c, ui.Button(c.Key("ack:"+need.Report), label).Disabled(a.locked()), a.keysOf(need), "ack", &a.boardScroll.Handle) {
					a.Ack(need.Report)
				}
				link(need.Report)
			})
		case "decision":
			d := a.Decision
			switch {
			case a.decTried == need.Decision && a.decErr != "":
				a.needReadError(c, p, "retry-decision:"+need.Decision, a.decErr, func() { a.decTried, a.decErr = "", "" })
			case d.Decision.Ref == need.Decision:
				a.prLine(c, p, d.Decision.PR)
				if body := a.cardProse(d, questionBody(d.Decision.Question, d.Decision.Headline, d.Options)); body != "" {
					a.markdown(c, shownText(body))
				}
				a.answerOptions(c, k, p, d, &a.boardScroll.Handle)
			default:
				ui.Text(c, "Reading "+need.Decision+"…").FontSize(kit.Body.Size).TextColor(k.Muted)
			}
			link(need.Decision)
		case "blocked":
			a.blockedNeedBody(c, k, p, need)
		case "worker":
			a.workerNeedBody(c, p, need)
		case "failure":
			ref := need.Attempt
			if ref == "" {
				ref = need.Ref
			}
			reason := need.Reason
			loaded := a.needAttempt.Attempt.Ref == need.Attempt
			if reason == "" && loaded {
				reason = a.needAttempt.Attempt.Reason
			}
			switch {
			case need.Reason != "" || loaded:
				if reason != "" {
					a.plain(c, reason).FontSize(kit.Body.Size).TextColor(k.FG)
				}
				if need.Next != "" {
					a.plain(c, need.Next).FontSize(kit.Body.Size).TextColor(k.Muted)
				}
				ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
					if sup := a.Status.Supervisor; sup != nil && ref != "" {
						if kit.PrimaryButton(c, k, "failure:ask:"+ref, "Ask "+sup.Ref+" about "+ref, 0, false) {
							a.settleKept(ref, reason)
						}
					}
					if ref != "" && kit.Button(c, k, "failure:view:"+ref, "View "+ref, 0, false) {
						a.OpenRef(ref)
					}
				})
			case a.attErr != "" && a.attTried == need.Attempt:
				a.needReadError(c, p, "retry-attempt:"+need.Attempt, a.attErr, func() { a.attTried, a.attErr = "", "" })
				link(need.Attempt)
			default:
				if need.Attempt != "" {
					ui.Text(c, "Reading "+need.Attempt+"…").FontSize(kit.Body.Size).TextColor(k.Muted)
				}
				link(need.Attempt)
			}
		case "kept":
			a.keptNeedBody(c, k, p, need)
			link(need.Attempt)
		case "resume":
			a.resumeNeedBody(c, need)
		case "nosup":
			a.nosupNeedBody(c, k, need)
		case "stalled":
			a.stalledNeedBody(c, need)
		case "limited":
			if need.Attempt != "" {
				link(need.Attempt)
			} else {
				a.limitedNeedBody(c, k, need)
			}
		case "artifacts":
			a.artifactsNeedBody(c, k, p, need)
		default:
			link(need.Attempt)
		}
	})
}

const keptPathsShown = 8

func fileCount(n int) string {
	if n == 1 {
		return "1 file"
	}
	return strconv.Itoa(n) + " files"
}

func keptReason(need Need, d AttemptDetail) string {
	if d.Attempt.Ref == need.Attempt && d.Attempt.CleanedAt == "" && d.Attempt.Kept != "" {
		return d.Attempt.Kept
	}
	return strings.TrimPrefix(need.Title, "Worktree kept: ")
}

func (a *App) keptNeedBody(c *ui.Context, k kit.Colors, p palette, need Need) {
	ref := need.Attempt
	d := a.needAttempt
	loaded := d.Attempt.Ref == ref
	reason := keptReason(need, d)
	ui.Text(c, reason).FontSize(kit.Body.Size).TextColor(k.Muted)
	var dirty *Dirty
	if loaded {
		dirty = d.Dirty
	}
	switch {
	case a.attErr != "" && a.attTried == ref:
		a.needReadError(c, p, "retry-attempt:"+ref, a.attErr, func() { a.attTried, a.attErr = "", "" })
	case !loaded:
		ui.Text(c, "Reading "+ref+"…").FontSize(kit.Body.Size).TextColor(k.Muted)
	case dirty != nil && dirty.Total > 0:
		shown := dirty.Paths[:min(len(dirty.Paths), keptPathsShown)]
		text := strings.Join(shown, "\n")
		if more := dirty.Total - len(shown); more > 0 {
			text += "\n… and " + strconv.Itoa(more) + " more"
		}
		a.screenExcerpt(c, p, text, false)
	}
	dirtyFiles := 0
	if dirty != nil {
		dirtyFiles = dirty.Total
	}
	armed := a.cleanArm == ref && dirtyFiles > 0
	ui.Row(c).Gap(kit.Space8).Wrap().Children(func() {
		label := "Clean worktree"
		if a.BusyAction == "clean" {
			label = "Cleaning…"
		}
		if a.pressed(c, ui.Button(c.Key("kept-clean:"+ref), label).Disabled(a.locked() || !loaded || dirtyFiles > 0), a.keysOf(need), "clean", &a.boardScroll.Handle) {
			digest := ""
			if dirty != nil {
				digest = dirty.Digest
			}
			a.cleanKept(ref, false, digest)
		}
		if ui.Button(c.Key("kept-discard:"+ref), "Discard changes and clean").Disabled(a.locked() || dirtyFiles == 0).Clicked() {
			a.cleanArm = ref
		}
		if ui.Button(c.Key("kept-ask:"+ref), "Ask the supervisor").Clicked() {
			a.settleKept(ref, reason)
		}
	})
	if armed {
		ui.Text(c, "Discard "+fileCount(dirtyFiles)+" in "+ref+" and remove the worktree? The branch is kept.").FontSize(kit.Body.Size).TextColor(p.fail)
		ui.Row(c).Gap(kit.Space8).Children(func() {
			if a.pressed(c, ui.Button(c.Key("kept-discard-yes:"+ref), "Discard "+fileCount(dirtyFiles)).Disabled(a.locked()), a.keysOf(need), "discard", &a.boardScroll.Handle) {
				a.cleanKept(ref, true, dirty.Digest)
			}
			if ui.Button(c.Key("kept-discard-no:"+ref), "Keep them").Clicked() {
				a.cleanArm = ""
			}
		})
	}
}

func (a *App) settleKept(ref, reason string) {
	line := "Settle " + ref
	if strings.TrimSpace(reason) != "" {
		line += ": " + reason
	}
	if a.Draft != "" {
		line = a.Draft + "\n" + line
	}
	a.Draft = line
	a.saveDraft()
	a.messageSupervisor()
}

func (a *App) cleanKept(ref string, discard bool, digest string) {
	if a.locked() || a.Model == nil || a.Fleet.ID == "" || ref == "" {
		return
	}
	model, fleet := a.Model, a.Fleet.ID
	id, ctx, cancel := a.nextLoad()
	post := a.Post
	a.Busy, a.BusyAction = true, "clean"
	applied := func(p Pressed) {
		if id != a.loadID {
			return
		}
		a.Busy, a.BusyAction, a.cleanArm = false, "", ""
		a.showReceipt(p.Receipt, p.Warn, "clean:"+ref)
		a.attTried, a.needAttempt = "", AttemptDetail{}
		a.Reload()
	}
	failed := func(err error) {
		if id != a.loadID {
			return
		}
		a.Busy, a.BusyAction, a.cleanArm = false, "", ""
		a.ActionErr = friendly(err)
		a.ActionWarn = false
		if isConflict(err) {
			a.attTried = ""
		}
	}
	fetch := func() {
		pressed, err := model.CleanAttempt(ctx, fleet, ref, discard, digest)
		cancel()
		if err != nil {
			if post == nil {
				failed(err)
			} else {
				post(func() { failed(err) })
			}
			return
		}
		if post == nil {
			applied(pressed)
		} else {
			post(func() { applied(pressed) })
		}
	}
	if post == nil {
		fetch()
		return
	}
	post(func() {})
	go fetch()
}

func (a *App) resumeNeedBody(c *ui.Context, need Need) {
	label := "Resume"
	if a.Busy {
		label = "Resuming…"
	}
	sup := a.Status.Supervisor
	ui.Row(c).Gap(kit.Space8).Children(func() {
		if (need.Kind == "resume" || sup != nil && sup.Resumable) &&
			ui.Button(c.Key("sup-resume:"+need.Kind+need.Ref), label).Disabled(a.locked()).Clicked() {
			a.Supervise("resume")
		}
		if ui.Button(c.Key("sup-start:"+need.Kind+need.Ref), "New session").Disabled(a.locked() || sup == nil || !canSupervise(sup, "start")).Clicked() {
			a.Supervise("start")
		}
	})
}

func (a *App) nosupNeedBody(c *ui.Context, k kit.Colors, need Need) {
	if a.Status.Supervisor != nil {
		a.resumeNeedBody(c, need)
		return
	}
	ui.Text(c, "No supervisor has run in this fleet. Start one:").FontSize(kit.Body.Size).TextColor(k.Muted)
	ui.Row(c).Gap(kit.Space8).Wrap().Children(func() {
		for _, h := range a.Models.Harnesses {
			pk := a.pickFor(h)
			off := a.locked() || h.Missing != "" || needsModel(h) && !hasModel(pk)
			if ui.Button(c.Key("nosup-start:"+h.Name), "Start "+h.Name).Disabled(off).Clicked() {
				model, effort := a.chosenBare(h, pk, true)
				a.startSupervisor(h.Name, model, effort, a.pickAccount(h, pk))
			}
		}
	})
}

func (a *App) messageSupervisor() {
	if a.narrow {
		a.chooseTab(tabChat)
	} else {
		if a.viewerOpen() && !a.splitFits() {
			a.Show(BoardScreen)
		}
		a.supCollapsed = false
	}
	a.focusComposer = true
}

func (a *App) interruptButton(c *ui.Context, need Need) {
	label := "Interrupt"
	if a.BusyAction == "interrupt" {
		label = "Interrupting…"
	}
	sup := a.Status.Supervisor
	off := a.locked() || sup == nil || !canSupervise(sup, "interrupt")
	if ui.Button(c.Key("sup-interrupt:"+need.Ref), label).Disabled(off).Clicked() {
		a.Supervise("interrupt")
	}
}

func (a *App) stalledNeedBody(c *ui.Context, need Need) {
	ui.Row(c).Gap(kit.Space8).Children(func() {
		if ui.Button(c.Key("sup-message:"+need.Ref), "Message the supervisor").Clicked() {
			a.messageSupervisor()
		}
		a.interruptButton(c, need)
	})
}

func (a *App) canSwitchModel() bool {
	sup := a.Status.Supervisor
	return sup != nil && sup.Status == "running" && a.Models.Switching == "" && (a.Models.Current == "" || a.Models.Switchable)
}

func (a *App) limitedNeedBody(c *ui.Context, k kit.Colors, need Need) {
	ui.Text(c, "The supervisor hit its usage limit.").FontSize(kit.Body.Size)
	if sup := a.Status.Supervisor; sup != nil {
		if line := strings.TrimSpace(accountLabel(sup.Harness, sup.Account) + " " + sup.Model); line != "" {
			ui.Text(c, line).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(k.Muted)
		}
	}
	if ui.Button(c.Key("sup-switch:"+need.Ref), "Switch model").Disabled(a.locked() || !a.canSwitchModel()).Clicked() {
		if a.narrow {
			a.chooseTab(tabChat)
		}
		a.openModelMenu()
	}
}

func (a *App) artifactsNeedBody(c *ui.Context, k kit.Colors, p palette, need Need) {
	if a.gcNeedBody(c, k, p, need) {
		return
	}
	ui.Text(c, "List what is old, then delete it:").FontSize(kit.Body.Size).TextColor(k.Muted)
	ui.Column(c).Selectable().Children(func() {
		ui.Text(c, "hand gc --older-than 30d").Font(kit.Mono).FontSize(kit.Meta.Size)
	})
}

func (a *App) blockedNeedBody(c *ui.Context, k kit.Colors, p palette, need Need) {
	sup := a.knownSupervisor()
	var ask *Ask
	if sup != nil && sup.Blocked {
		ask = sup.Ask
	}
	if ask != nil && ask.Question != "" {
		ui.Text(c, ask.Question).FontSize(kit.Body.Size).Bold()
	}
	a.screenExcerpt(c, p, need.Excerpt, need.Cut)
	if sup != nil && sup.Blocked {
		a.misread(c, p, need)
	}
}

func (a *App) workerNeedBody(c *ui.Context, p palette, need Need) {
	a.screenExcerpt(c, p, need.Excerpt, need.Cut)
}

func (a *App) needAnswer(c *ui.Context, k kit.Colors, p palette, need Need) func() {
	switch need.Kind {
	case "decision":
		d := a.Decision
		if a.decTried == need.Decision && a.decErr != "" || d.Decision.Ref != need.Decision || !a.answerOpen(d) {
			return nil
		}
		return func() { a.answerRow(c, k, p, d, &a.boardScroll.Handle) }
	case "blocked":
		return func() {
			sup := a.knownSupervisor()
			var ask *Ask
			if sup != nil && sup.Blocked {
				ask = sup.Ask
			}
			enabled := sup != nil && sup.Blocked && sup.Keys != nil
			a.keyRow(c, p, need, supervisorKeyChoices(&Supervisor{Ask: ask}), !enabled, func(choice keyChoice) {
				a.Press(choice.Label, choice.Keys...)
			})
		}
	case "worker":
		return func() { a.workerKeyButtons(c, p, need) }
	}
	return nil
}

func (a *App) screenExcerpt(c *ui.Context, p palette, text string, cut bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if cut && !strings.HasSuffix(strings.TrimSpace(text), "…") {
		text += "\n…"
	}
	ui.Column(c).Background(p.screen).Radius(kit.RadiusMD).Padding(10, 12).Border(1, p.line).Children(func() {
		ui.Text(c, text).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.screenFG)
	})
}

func (a *App) misread(c *ui.Context, p palette, need Need) {
	open := a.misreadFor(needKey(need))
	was := *open
	ui.Collapsible(c, "Screen misread?", open, func() {
		force := ui.Column(c).Gap(kit.Space8).Bind(&a.view.force)
		if a.view.forcing {
			force.ScrollIntoView()
			a.view.forcing = !a.inView(c, &a.view.force, &a.boardScroll.Handle)
		}
		force.Children(func() {
			ui.Text(c, "Types the queued messages, or else the wakes, into its prompt.").
				FontSize(kit.Meta.Size).TextColor(p.neutral)
			label := "Type queued messages anyway"
			if a.BusyAction == "force" {
				label = "Forcing…"
			}
			if a.pressed(c, ui.Button(c.Key("force:"+need.Ref), label).Disabled(a.locked()), a.keysOf(need), "force", &a.boardScroll.Handle) {
				a.Supervise("force")
			}
		})
	})
	if *open != was {
		a.view.forcing = *open
	}
}

func (a *App) misreadFor(key string) *bool {
	if a.misreadOpen == nil {
		a.misreadOpen = map[string]*bool{}
	}
	if a.misreadOpen[key] == nil {
		a.misreadOpen[key] = new(bool)
	}
	return a.misreadOpen[key]
}

func (a *App) pressWorker(need Need, choice keyChoice) {
	if a.locked() || a.Model == nil || a.Fleet.ID == "" || need.Keys == nil || len(choice.Keys) == 0 {
		return
	}
	ref := need.Attempt
	if ref == "" {
		ref = need.Ref
	}
	guard := *need.Keys
	model, fleet := a.Model, a.Fleet.ID
	id, ctx, cancel := a.nextLoad()
	post := a.Post
	a.Busy, a.BusyAction = true, choice.Action
	sent := sentKeyLabel(choice.Label)
	applied := func(p Pressed) {
		if id != a.loadID {
			return
		}
		a.Busy, a.BusyAction = false, ""
		a.markSent(ref, guard.Digest, sent)
		a.showReceipt(p.Receipt, p.Warn, "akey:"+ref+":"+sent)
	}
	failed := func(err error) {
		if id != a.loadID {
			return
		}
		a.Busy, a.BusyAction = false, ""
		if isConflict(err) {
			delete(a.sentNeeds, ref)
			a.receipt = "the screen moved; nothing was sent"
			a.receiptKey = "akey:" + ref
			a.reopenNeed(need)
			a.Reload()
			return
		}
		a.ActionErr = friendly(err)
		a.ActionWarn = false
	}
	fetch := func() {
		pressed, err := model.PressAttemptKeys(ctx, fleet, ref, strings.Join(choice.Keys, " "), guard.Revision, guard.Pressed, guard.Digest)
		cancel()
		if err != nil {
			if post == nil {
				failed(err)
			} else {
				post(func() { failed(err) })
			}
			return
		}
		if post == nil {
			applied(pressed)
		} else {
			post(func() { applied(pressed) })
		}
	}
	if post == nil {
		fetch()
		return
	}
	post(func() {})
	go fetch()
}

func sentKeyLabel(label string) string {
	if fields := strings.Fields(label); len(fields) > 0 {
		return fields[0]
	}
	return "key"
}

func (a *App) reopenNeed(n Need) {
	if a.hold.key == "" {
		a.chooseNeed(needKey(n))
	}
}

func (a *App) needCountdown(c *ui.Context, p palette, need Need) {
	text, ok := denyText(need.DenyAt, a.now())
	if !ok {
		return
	}
	ui.Row(c).Height(kit.Badge).Padding(0, kit.Space6).Radius(kit.RadiusSM).
		Background(p.bg).Border(1, p.line).AlignItems(ui.Center).Label("Auto-deny countdown").Children(func() {
		ui.Text(c, text).Font(kit.Mono).FontSize(kit.Meta.Size).Bold().TextColor(p.fail).FontFeatures("tnum")
	})
}

func denyText(at string, now time.Time) (string, bool) {
	deadline, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return "", false
	}
	left := deadline.Sub(now)
	if left <= 0 {
		return "denying…", true
	}
	secs := int((left + time.Second - 1) / time.Second)
	return fmt.Sprintf("%d:%02d", secs/60, secs%60), true
}

func (a *App) resetDeny() {
	a.denyGen++
	if a.denyTimer != nil {
		a.denyTimer()
		a.denyTimer = nil
	}
	a.denyWatch = ""
	a.denyFired = nil
}

func (a *App) watchDeny() {
	a.pruneDeny()
	next := a.nextDeny()
	if next == "" || (a.Clock == nil && a.Post == nil) {
		a.denyWatch = ""
		if a.denyTimer != nil {
			a.denyTimer()
			a.denyTimer = nil
		}
		return
	}
	if next == a.denyWatch && a.denyTimer != nil {
		return
	}
	a.denyWatch = next
	if a.denyTimer != nil {
		a.denyTimer()
		a.denyTimer = nil
	}
	a.denyGen++
	gen := a.denyGen
	a.denyTimer = a.clock().After(time.Second, func() {
		if a.Post != nil {
			a.Post(func() { a.denyTick(gen) })
			return
		}
		a.denyTick(gen)
	})
}

func (a *App) pruneDeny() {
	if len(a.denyFired) == 0 {
		return
	}
	live := make(map[string]string, len(a.Status.Needs.Items))
	for _, n := range a.Status.Needs.Items {
		if n.DenyAt != "" {
			live[n.Ref] = n.DenyAt
		}
	}
	for ref, at := range a.denyFired {
		if live[ref] != at {
			delete(a.denyFired, ref)
		}
	}
}

func (a *App) nextDeny() string {
	for _, n := range a.Status.Needs.Items {
		if n.DenyAt != "" && a.denyFired[n.Ref] != n.DenyAt {
			return n.DenyAt
		}
	}
	return ""
}

func (a *App) denyTick(gen int) {
	if gen != a.denyGen {
		return
	}
	a.denyTimer = nil
	a.denyWatch = ""
	if a.denyFired == nil {
		a.denyFired = map[string]string{}
	}
	now := a.now()
	ref, deadline := "", ""
	for _, n := range a.Status.Needs.Items {
		if n.DenyAt == "" || a.denyFired[n.Ref] == n.DenyAt {
			continue
		}
		at, err := time.Parse(time.RFC3339, n.DenyAt)
		if err != nil || at.After(now) {
			continue
		}
		ref, deadline = n.Ref, n.DenyAt
		break
	}
	if ref != "" {
		if a.Busy {
			a.watchDeny()
			return
		}
		a.denyFired[ref] = deadline
		a.receipt = ref + " denied · refreshing"
		a.receiptKey = "deny:" + ref
		a.Reload()
		return
	}
	a.watchDeny()
}

func (a *App) needReadError(c *ui.Context, p palette, key, msg string, retry func()) {
	ui.Column(c).Gap(6).Children(func() {
		ui.Text(c, msg).FontSize(kit.Body.Size).TextColor(p.fail)
		if ui.Button(c.Key(key), "Retry").Clicked() {
			retry()
		}
	})
}

func (a *App) pickChoice(value string, options []Option, multi bool) {
	a.view.walked = nil
	if multi {
		if slices.Contains(a.AnswerChoices, value) {
			a.AnswerChoices = slices.DeleteFunc(a.AnswerChoices, func(v string) bool { return v == value })
		} else {
			a.AnswerChoices = append(a.AnswerChoices, value)
		}
		for _, o := range options {
			if o.Value == value {
				chosen := slices.Contains(a.AnswerChoices, value)
				a.focusSend, a.focusNote = !(o.Other && chosen), o.Other && chosen
				return
			}
		}
		return
	}
	a.AnswerChoice = value
	for _, o := range options {
		if o.Value == value {
			a.focusSend, a.focusNote = !o.Other, o.Other
			return
		}
	}
}

func (a *App) selectedChoices() []string {
	var out []string
	for _, o := range a.Decision.Options {
		if slices.Contains(a.AnswerChoices, o.Value) {
			out = append(out, o.Value)
		}
	}
	return out
}

func (a *App) answerNeedsNote(choice string, choices []string, note string) bool {
	if strings.TrimSpace(note) != "" {
		return false
	}
	if len(choices) == 0 && choice != "" {
		choices = []string{choice}
	}
	for _, o := range a.Decision.Options {
		if o.Other && slices.Contains(choices, o.Value) {
			return true
		}
	}
	return false
}

func (a *App) answerOpen(d DecisionDetail) bool {
	return d.Decision.Status == "open" && (d.Secret == nil || a.remoteFleet())
}

func (a *App) answerOptions(c *ui.Context, k kit.Colors, p palette, d DecisionDetail, port *ui.Handle) {
	if d.Decision.Status != "open" {
		a.answeredDecision(c, k, p, d)
		a.keptNote(c, p, d, port)
		return
	}
	a.answerAsks(d)
	if d.Secret != nil {
		if !a.remoteFleet() {
			a.secretCard(c, k, p, d, port)
			return
		}
		a.sec.focusNext = false
		ui.Text(c, "Paired host · give the value in the Hand window there").FontSize(kit.Meta.Size).TextColor(p.wait)
	} else if a.sec.focusNext {
		a.sec.focusNext = false
	}
	multi, selected := d.Decision.Multi, a.picked()
	of := answerKey(a.Fleet.ID, d.Decision.Ref)
	if len(d.Options) > 0 {
		if multi {
			ui.Text(c, "Pick one or more").FontSize(kit.Meta.Size).TextColor(p.neutral)
		}
		options := make([]kit.Choice, 0, len(d.Options))
		for i, o := range d.Options {
			var at *ui.Handle
			if slices.IndexFunc(d.Options, func(x Option) bool { return x.Value == o.Value }) == i {
				at = a.answerAt(of, o.Value)
			}
			options = append(options, kit.Choice{
				Value: o.Value, Key: o.Key, Label: shownText(o.Label), Note: a.optionNote(c, o),
				Recommended: o.Recommended, Long: o.Long,
				Picked: slices.Contains(selected, o.Value), Disabled: a.locked(),
				Picture: a.optionPicture(c, o),
				At:      at, Show: a.showsAnswer(of, o.Value),
			})
		}
		if picked := kit.ChoiceList(c, k, options, multi); picked != "" && !a.locked() {
			a.pickChoice(picked, d.Options, multi)
		}
	}
}

func (a *App) answerRow(c *ui.Context, k kit.Colors, p palette, d DecisionDetail, port *ui.Handle) {
	selected := a.picked()
	other := slices.ContainsFunc(d.Options, func(o Option) bool { return o.Other && slices.Contains(selected, o.Value) })
	placeholder := "Your answer"
	if len(d.Options) > 0 {
		placeholder = "Add a note (optional)"
	}
	if other {
		placeholder = "Write your answer (required)"
	}
	a.answerPictures(c, k)
	if other && strings.TrimSpace(a.AnswerNote) == "" {
		ui.Text(c, noteRequiredText).FontSize(kit.Meta.Size).TextColor(p.fail)
	}
	ui.Row(c.Key("answer-line")).Gap(kit.Space8).AlignItems(ui.End).Wrap().Children(func() {
		note := ui.TextArea(c.Key("answer-note"), &a.AnswerNote).Label("Note").Placeholder(placeholder).Grow(1).MinWidth(minNote)
		if len(d.Options) > 0 {
			note = note.Lines(1, 1).MinHeight(kit.Control)
		}
		clip := c.Services()
		note = note.Disabled(a.locked()).OnPaste(func(text string) bool { return text == "" && a.pasteAnswerImage(clip) })
		a.hold.noted = a.hold.noted || note.Focused()
		if note.FocusWithin() {
			a.typingIn = typingNote
			a.sec.focusNext = false
		}
		if a.focusNote {
			note.Focus()
			a.focusNote = false
			a.typingIn = typingNote
		}
		if kit.Button(c, k, "answer-picture", "Add picture", 0, a.locked() || a.Pick == nil) {
			a.PickAnswerPictures()
		}
		ready := len(selected) > 0 || strings.TrimSpace(a.AnswerNote) != "" || len(a.answerPics) > 0
		a.sendAnswer(c, k, d, port, ready)
	})
}

func (a *App) keptNote(c *ui.Context, p palette, d DecisionDetail, port *ui.Handle) {
	ref := d.Decision.Ref
	key := answerKey(a.Fleet.ID, ref)
	if a.answerFor != key || a.secretNotes[key] || !unsentNote(a.AnswerNote, d.Decision.Answer) {
		return
	}
	ui.Column(c).Gap(kit.Space8).Children(func() {
		ui.Text(c, "Your unsent note").FontSize(kit.Meta.Size).Bold().TextColor(p.wait)
		a.written(c, shownText(a.AnswerNote), func(t ui.Element) { t.FontSize(kit.Body.Size) })
		ui.Row(c).Gap(kit.Space8).Wrap().Children(func() {
			if ui.Button(c.Key("note-move:"+ref), "Add to message").Disabled(a.Busy || a.sending[a.Fleet.ID] > 0).Clicked() {
				a.noteToMessage(ref)
			}
			if ui.Button(c.Key("note-discard:"+ref), "Discard note").Clicked() {
				a.noteArm = key
			}
		})
		if a.noteArm != key {
			return
		}
		ui.Text(c, "Discard this note? This is the only copy.").FontSize(kit.Body.Size).TextColor(p.fail)
		ui.Row(c).Gap(kit.Space8).Wrap().Children(func() {
			if a.pressed(c, ui.Button(c.Key("note-discard-yes:"+ref), "Discard it"), key, "note-discard", port) {
				a.noteArm = ""
				a.dropAnswer(a.Fleet.ID, ref)
			}
			if ui.Button(c.Key("note-discard-no:"+ref), "Keep note").Clicked() {
				a.noteArm = ""
			}
		})
	})
}

func (a *App) sendAnswer(c *ui.Context, k kit.Colors, d DecisionDetail, port *ui.Handle, ready bool) {
	label := "Send answer"
	if a.Busy {
		label = "Sending…"
	}
	bg, fg, edge := k.Primary, k.OnPrimary, ui.Transparent
	if !ready {
		bg, fg, edge = k.BG, k.Muted, k.Line
	}
	b := ui.ButtonBase(c.Key("send-answer")).Height(kit.Control).Shrink(0).Padding(0, kit.Space12).
		Radius(kit.RadiusMD).Background(bg).Border(1, edge).Justify(ui.Center).AlignItems(ui.Center).
		Disabled(a.locked() || !ready).Cursor(ui.CursorPointer).Label(label)
	b.Children(func() {
		ui.Text(c, label).FontSize(kit.Body.Size).Bold().TextColor(fg).SingleLine()
	})
	if a.focusSend {
		b.Focus()
		a.focusSend = false
	}
	enter, space := b.Shortcut(0, ui.KeyEnter), b.Shortcut(0, ui.KeySpace)
	switch {
	case !ready:
	case enter || space:
		if !a.settling() && !a.locked() {
			a.answerByKey(c, d, port)
		}
	case b.Clicked():
		a.Answer()
	}
}

func choicePress(key string) (ui.Key, bool, bool) {
	if len(key) != 1 {
		return 0, false, false
	}
	switch r := rune(key[0]); {
	case r >= '0' && r <= '9':
		return ui.Key0 + ui.Key(r-'0'), false, true
	case r >= 'A' && r <= 'Z':
		return ui.KeyA + ui.Key(r-'A'), true, true
	}
	return 0, false, false
}

func (a *App) choiceKeys(c *ui.Context, d DecisionDetail, port *ui.Handle) {
	if a.locked() || d.Decision.Status != "open" || len(d.Options) == 0 || d.Secret != nil && !a.remoteFleet() {
		return
	}
	a.answerAsks(d)
	for _, o := range d.Options {
		key, shifted, ok := choicePress(o.Key)
		if !ok {
			continue
		}
		if c.Shortcut(0, key) || shifted && c.Shortcut(ui.Shift, key) {
			a.pickChoice(o.Value, d.Options, d.Decision.Multi)
			a.answerPaused()
			if !a.inView(c, a.answerAt(answerKey(a.Fleet.ID, d.Decision.Ref), o.Value), port) {
				a.showAnswer(o.Value)
			}
			break
		}
	}
	if (a.AnswerChoice != "" || len(a.AnswerChoices) > 0) && c.Shortcut(0, ui.KeyEnter) {
		a.answerByKey(c, d, port)
	}
}

func (a *App) choiceKeysFor(c *ui.Context, items []Need, open string) {
	if open == "" {
		return
	}
	for _, n := range items {
		if needKey(n) != open || n.Kind != "decision" {
			continue
		}
		if a.Decision.Decision.Ref == n.Decision {
			a.choiceKeys(c, a.Decision, &a.boardScroll.Handle)
		}
		return
	}
}
