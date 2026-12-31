package desktop

import (
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const readPause = time.Second

const switched = "switched"

type heldTicket struct {
	key     string
	order   []string
	known   map[string]bool
	news    map[string]bool
	said    string
	aimed   string
	fold    string
	tell    string
	drawn   bool
	list    []string
	change  time.Time
	shifted time.Time
	was     Need
	own     bool
	did     string
	noted   bool
	typing  bool
	keyed   time.Time
	place   itemPlace
	built   time.Time
	moved   time.Time
	shaken  int
	acted   int
	rows    rowPlaces
}

type rowPlaces struct {
	size [2]float32
	port float32
	end  scrollEnd
	at   map[string]float32
}

type itemPlace struct {
	of            string
	size          [3]float32
	head, foot    float32
	feed          float32
	inFeed, under float32
	room          float32
	says          string
	body, answer  float32
}

type scrollEnd struct{ y, most float32 }

func (was scrollEnd) pulled(is scrollEnd) bool {
	return was.most-is.most > .5 && was.y-is.y > .5
}

func switchedTicket() heldTicket {
	return heldTicket{aimed: switched, drawn: true}
}

type keptAnswer struct {
	asked    string
	choice   string
	choices  []string
	note     string
	pics     []chip
	say, why string
	checking int
}

func answerKey(fleet, ref string) string {
	if ref == "" {
		return ""
	}
	return fleet + "\x00" + ref
}

func (a *App) useAnswer(ref string) {
	a.switchAnswer(answerKey(a.Fleet.ID, ref))
}

func (a *App) onAnswer(key string, fn func()) {
	shown, acted := a.answerFor, a.hold.acted
	a.switchAnswer(key)
	fn()
	a.switchAnswer(shown)
	if shown != key {
		a.hold.acted = acted
	}
}

func (a *App) answerFleet() string {
	if fleet, _, ok := strings.Cut(a.answerFor, "\x00"); ok {
		return fleet
	}
	return a.Fleet.ID
}

func (a *App) liveAnswer() keptAnswer {
	return keptAnswer{a.answerAsked, a.AnswerChoice, a.AnswerChoices, a.AnswerNote, a.answerPics, a.answerSay, a.answerWhy, a.answerChecking}
}

func (a *App) setLiveAnswer(k keptAnswer) {
	a.answerAsked, a.AnswerChoice, a.AnswerChoices, a.AnswerNote, a.answerPics, a.answerSay, a.answerWhy, a.answerChecking = k.asked, k.choice, k.choices, k.note, k.pics, k.say, k.why, k.checking
}

func (a *App) switchAnswer(key string) {
	if key == a.answerFor {
		return
	}
	a.keepAnswer()
	if a.answerFor != "" {
		if a.answers == nil {
			a.answers = map[string]keptAnswer{}
		}
		a.answers[a.answerFor] = a.liveAnswer()
	}
	kept, ok := a.answers[key]
	stored := false
	if !ok && key != "" {
		kept, stored = a.storedAnswer(key)
	}
	if ok || stored || a.answerFor != "" {
		a.setLiveAnswer(kept)
	}
	delete(a.answers, key)
	a.answerFor = key
	if stored {
		a.checkStoredPictures(key)
	}
}

func (a *App) dropAnswer(fleet, ref string) {
	key := answerKey(fleet, ref)
	if key == a.answerFor {
		a.setLiveAnswer(keptAnswer{})
	} else {
		if a.answers == nil {
			a.answers = map[string]keptAnswer{}
		}
		a.answers[key] = keptAnswer{}
	}
	delete(a.answersOnDisk, key)
	a.draftWriter().SaveAnswer(fleet, ref, "")
}

func (a *App) fresh(t time.Time) bool {
	return !t.IsZero() && a.now().Sub(t) < readPause
}

func (a *App) holdShownDecision(d DecisionDetail) {
	unseen := d.Decision.Status == "open" && a.answerFor == answerKey(a.Fleet.ID, d.Decision.Ref) && a.unseenPick[a.answerFor]
	if unseen {
		delete(a.unseenPick, a.answerFor)
	}
	switch {
	case a.hold.aimed == switched:
		a.hold.aimed = a.Fleet.ID
	case unseen:
		a.hold.own = a.hold.own || !a.changing()
	default:
		return
	}
	a.hold.change = a.now()
}

func (a *App) changing() bool {
	return a.fresh(a.hold.change) || a.hold.typing && a.fresh(a.hold.keyed)
}

func (a *App) settling() bool { return a.changing() || a.fresh(a.hold.moved) }

func (a *App) placeOfItem(c *ui.Context) itemPlace {
	card := a.cardBox.Bounds(c)
	if card.H <= 0 || a.chatH <= 0 {
		return itemPlace{}
	}
	w, h := c.Size()
	feed, field := a.feedBox.Bounds(c), a.fieldBox.Bounds(c).H
	return itemPlace{
		of: a.hold.aimed, size: [3]float32{w, h, card.W}, head: card.Y, foot: card.Y + card.H,
		feed: feed.Y, inFeed: card.Y - a.logBox.Bounds(c).Y, under: feed.Y + feed.H + field,
		room: feed.H, says: strings.Join(a.picked(), "\x00") + "\x00\x00" + a.AnswerNote + "\x00" + a.cleanArm,
		body: a.boardScroll.MaxY, answer: a.answerScroll.MaxY,
	}
}

func (a *App) noteMove(c *ui.Context) {
	was, is := a.hold.place, a.placeOfItem(c)
	if kind := a.hold.was.Kind; kind == "worker" || kind == "blocked" {
		is.body = 0
	}
	a.hold.place = is
	if was.of != is.of {
		a.hold.acted = 3
	}
	if was.of == "" || was.of != is.of || was.size != is.size {
		return
	}
	if differ(was.under, is.under) || differ(was.feed, is.feed) {
		a.hold.shaken = 3
	}
	if was.says != is.says || differ(was.room, is.room) {
		a.hold.acted = 3
	}
	own := a.hold.acted > 0
	if !own && was.foot-was.head-is.foot+is.head > .5 {
		a.hold.shaken = 3
	}
	head, foot := differ(was.head, is.head), differ(was.foot, is.foot)
	slid := !own && !head && !foot && (differ(was.body, is.body) || differ(was.answer, is.answer))
	if a.hold.shaken > 0 && (head || foot) || head && foot && differ(was.inFeed, is.inFeed) || slid {
		a.hold.moved = a.hold.built
	}
}

func (a *App) itemPressed(c *ui.Context) func(ui.InputEvent) bool {
	return func(ev ui.InputEvent) bool {
		a.pointerDown(ev)
		if ev.Kind != ui.InputPointerDown {
			return false
		}
		a.noteMove(c)
		return a.fresh(a.hold.moved)
	}
}

func (a *App) settlesIn() time.Duration {
	since := a.hold.change
	if a.hold.typing && a.hold.keyed.After(since) {
		since = a.hold.keyed
	}
	return readPause - a.now().Sub(since)
}

var typingKeys = func() []ui.Key {
	keys := []ui.Key{
		ui.KeyEnter, ui.KeySpace, ui.KeyBackspace, ui.KeyDelete, ui.KeyMinus, ui.KeyEqual, ui.KeyComma, ui.KeyPeriod,
		ui.KeySlash, ui.KeySemicolon, ui.KeyQuote, ui.KeyBracketLeft, ui.KeyBracketRight, ui.KeyBackslash, ui.KeyBackquote,
	}
	for i := range 26 {
		keys = append(keys, ui.KeyA+ui.Key(i))
	}
	for i := range 10 {
		keys = append(keys, ui.Key0+ui.Key(i))
	}
	return keys
}()

func (a *App) watchTyping(c *ui.Context) {
	a.hold.typing = a.hold.typing && a.fresh(a.hold.keyed)
	if !a.hold.typing {
		return
	}
	for _, key := range typingKeys {
		for mods := range (ui.Shift | ui.Ctrl | ui.Alt | ui.Super) + 1 {
			if !keySend.is(mods, key) && c.Shortcut(mods, key) {
				a.hold.keyed = a.now()
			}
		}
	}
}

func (a *App) pointerDown(ev ui.InputEvent) bool {
	if ev.Kind == ui.InputPointerDown {
		a.hold.typing = false
		a.sec.focusNext = false
	}
	return false
}

func (a *App) needAt(items []Need, key string) int {
	return slices.IndexFunc(items, func(n Need) bool { return needKey(n) == key })
}

func (a *App) openNeed(items []Need) string {
	if a.statusOld() && (a.hold.key == startNeed || a.hold.key == "" && a.needTop == startNeed) {
		return ""
	}
	a.noteArrivals(items)
	open := a.holdNeed(items)
	if open != a.hold.key {
		a.hold.fold = ""
		if open != "" && a.writing() {
			a.hold.fold, a.hold.tell = open, open
		}
	}
	a.hold.key = open
	delete(a.hold.news, open)
	a.hold.order = a.hold.order[:0]
	for _, n := range items {
		a.hold.order = append(a.hold.order, needKey(n))
	}
	return open
}

func (a *App) holdNeed(items []Need) string {
	top := needKey(items[0])
	newTop := top != a.needTop
	a.needTop = top
	if a.hold.key != "" {
		if i := a.needAt(items, a.hold.key); i >= 0 && a.needOpens(items[i]) {
			return a.hold.key
		}
		if next := a.nextInOrder(items, a.hold.key); next != "" {
			return next
		}
		if slices.Contains(a.hold.order, a.hold.key) {
			a.needClosedTop = top
			return ""
		}
	}
	if newTop && a.needOpens(items[0]) {
		a.needClosedTop = ""
	}
	if a.needClosedTop == top || !a.needOpens(items[0]) {
		return ""
	}
	return top
}

func (a *App) nextInOrder(items []Need, gone string) string {
	if at := slices.Index(a.hold.order, gone); at >= 0 {
		for _, key := range a.hold.order[at+1:] {
			if i := a.needAt(items, key); i >= 0 && a.needOpens(items[i]) {
				return key
			}
		}
		return ""
	}
	for _, n := range items {
		if a.needOpens(n) {
			return needKey(n)
		}
	}
	return ""
}

func (a *App) noteArrivals(items []Need) {
	known := make(map[string]bool, len(items))
	for _, n := range items {
		key := needKey(n)
		known[key] = a.needOpens(n)
		if a.hold.key != "" && a.hold.known != nil && known[key] && !a.hold.known[key] {
			if a.hold.news == nil {
				a.hold.news = map[string]bool{}
			}
			a.hold.news[key] = true
		}
	}
	for key := range a.hold.news {
		if _, ok := known[key]; !ok {
			delete(a.hold.news, key)
		}
	}
	a.hold.known = known
}

func (a *App) ticketNeed(items []Need, key string) Need {
	i := a.needAt(items, key)
	if i < 0 {
		return Need{}
	}
	n := items[i]
	if sup := a.Status.Supervisor; n.Kind == "blocked" && sup != nil && sup.Keys != nil {
		n.Keys = &NeedKeys{Digest: sup.Keys.Digest}
	}
	return n
}

func (a *App) ticketAim(items []Need, key string) string {
	digest := ""
	if n := a.ticketNeed(items, key); n.Keys != nil && (n.Kind == "worker" || n.Kind == "blocked") {
		digest = n.Keys.Digest
	}
	return a.Fleet.ID + "\x00" + key + "\x00" + digest
}

func (n Need) names(ref string) bool {
	return ref != "" && slices.Contains([]string{n.Decision, n.Report, n.Ref, n.Attempt}, ref)
}

func (a *App) aim(items []Need, open string) {
	key := ""
	if len(items) > 0 {
		key = a.focusKey(items, open)
	}
	a.railFocus = key
	was, noted := a.hold.was, a.hold.noted
	a.hold.was, a.hold.noted = a.ticketNeed(items, key), false
	aimed := a.ticketAim(items, key)
	if aimed == a.hold.aimed {
		return
	}
	if a.hold.aimed != "" || key != "" {
		a.hold.change = a.now()
		a.hold.own = was.names(a.hold.did)
		a.hold.did = ""
		if noted {
			a.hold.typing, a.hold.keyed = true, a.now()
		}
		a.focusSend, a.focusNote = false, false
		a.cleanArm, a.noteArm = "", ""
	}
	a.hold.aimed = aimed
}

func (a *App) chooseNeed(key string) {
	a.hold.key, a.hold.fold = key, ""
	a.needClosedTop = ""
	a.takeAim(key)
	a.scroll.Y = math.MaxFloat32
}

func (a *App) writing() bool {
	return a.composerWas && (a.Draft != "" || a.composing)
}

func (a *App) folded() bool {
	return a.railOpen != "" && a.hold.fold == a.railOpen
}

func (a *App) unfolded() string {
	if a.folded() {
		return ""
	}
	return a.railOpen
}

func (a *App) unfoldNeed() {
	a.chooseNeed(a.railOpen)
	a.boardFocus = true
}

func (a *App) takeAim(key string) {
	a.railFocus = key
	a.hold.aimed = a.ticketAim(a.visibleNeeds(), key)
	a.hold.change, a.hold.moved = time.Time{}, time.Time{}
	a.hold.typing = false
	delete(a.hold.news, key)
}

func (a *App) noteList(items []Need) {
	list := make([]string, 0, len(items))
	for _, n := range items {
		list = append(list, needKey(n))
	}
	if a.allClear() {
		done, _ := a.deliveredToday()
		for _, r := range a.workers() {
			list = append(list, workerFocus+r.Ref)
		}
		for _, r := range done {
			list = append(list, deliveredFocus+r.Ref)
		}
	}
	if a.hold.drawn && !slices.Equal(list, a.hold.list) {
		a.hold.shifted = a.now()
	}
	a.hold.list, a.hold.drawn = list, true
}

func (a *App) rowAt(key string) *ui.Handle {
	h := a.rowBoxes[key]
	if h == nil {
		if a.rowBoxes == nil {
			a.rowBoxes = map[string]*ui.Handle{}
		}
		h = &ui.Handle{}
		a.rowBoxes[key] = h
	}
	return h
}

func (a *App) noteRows(c *ui.Context) {
	w, h := c.Size()
	port, body := a.listPort.Bounds(c), a.listBody.Bounds(c)
	is := rowPlaces{size: [2]float32{w, h}, port: port.Y, end: scrollEnd{port.Y - body.Y, body.H - port.H}, at: map[string]float32{}}
	for key, row := range a.rowBoxes {
		if box := row.Bounds(c); box.H > 0 && slices.Contains(a.hold.list, key) {
			is.at[key] = box.Y - body.Y
		}
	}
	maps.DeleteFunc(a.rowBoxes, func(key string, _ *ui.Handle) bool { return !slices.Contains(a.hold.list, key) })
	was := a.hold.rows
	a.hold.rows = is
	if was.size != is.size || len(was.at) == 0 {
		return
	}
	pulled := was.end.pulled(is.end)
	for key, y := range is.at {
		if old, ok := was.at[key]; ok && (pulled || differ(old+was.port, y+is.port)) {
			a.hold.shifted = a.hold.built
			return
		}
	}
}

func (a *App) rowPressed(c *ui.Context) func(ui.InputEvent) bool {
	return func(ev ui.InputEvent) bool {
		a.pointerDown(ev)
		if ev.Kind != ui.InputPointerDown || ev.Button != 0 {
			return false
		}
		a.noteRows(c)
		return !a.stood()
	}
}

func (a *App) rowSeen(c *ui.Context, key string) bool {
	box, port := a.rowAt(key).Bounds(c), a.listPort.Bounds(c)
	return box.H > 0 && min(box.Y+box.H, port.Y+port.H)-max(box.Y, port.Y) >= min(box.H, port.H)-1
}

func differ(x, y float32) bool { return x-y > .5 || y-x > .5 }

func (a *App) stood() bool { return !a.fresh(a.hold.shifted) }

func (a *App) newsNeed(items []Need) (Need, bool) {
	if a.railOpen == "" {
		return Need{}, false
	}
	for _, n := range items {
		if key := needKey(n); key != a.railOpen && a.hold.news[key] && a.needOpens(n) {
			return n, true
		}
	}
	return Need{}, false
}

func waitingText(n Need) string {
	if n.Kind == "nosup" {
		return needName(n) + ": " + needLabel(n)
	}
	return needName(n) + " is waiting: " + needLabel(n)
}

func (a *App) newsRow(c *ui.Context, k kit.Colors, p palette, items []Need, n Need) {
	key := needKey(n)
	if a.hold.said != key {
		a.hold.said = key
		c.Announce(waitingText(n))
	}
	bg, _ := toneColors(needTone(n), p)
	ui.Row(c).Height(kit.Control-kit.Space8).Shrink(0).Gap(kit.Space8).Padding(0, 0, 0, kit.Space8).
		AlignItems(ui.Center).Radius(kit.RadiusMD).Background(bg).Label(strings.TrimSpace("New ticket " + n.Ref)).Children(func() {
		stateSign(c, k, needState(n)).Shrink(0)
		said := n.Ref + " is waiting"
		if n.Ref == "" {
			said = needWord(n.Kind)
		}
		ui.Text(c, said).FontSize(kit.Meta.Size).Bold().TextColor(k.FG).SingleLine()
		if a.triageButton(c, k, "news:"+key, strings.TrimSpace("Open "+n.Ref), "", false, nil) && a.stood() {
			a.toggleNeed(key, needKey(items[0]), false)
		}
	})
}
