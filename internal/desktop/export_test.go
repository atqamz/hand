package desktop

import (
	"github.com/egoist/mygo/ui"
	"image"
	"strings"
	"time"
)

func SetBoardStartTimeout(d time.Duration) func() {
	old := boardStartTimeout
	boardStartTimeout = d
	return func() { boardStartTimeout = old }
}

func SetInitTimeout(d time.Duration) func() {
	old := initTimeout
	initTimeout = d
	return func() { initTimeout = old }
}

var LocalRoot = localRoot

func RemoteLinkField(a *App) string { return a.rf.link }

func DraftNote(a *App) string { return a.draftNote() }

func NeedChosen(a *App, key string) bool { return a.hold.key == key }

func SetLatestNew(a *App, n int) { a.latestNew = n }

func LatestNew(a *App) int { return a.latestNew }

const InstalledRefresh = installedRefresh

func ViewerName(a *App) string { return a.viewerName() }

func AckDisabled(a *App, ref string) bool { return a.ackDisabled(ref) }

func ViewerScroll(a *App) (y, maxY float32) { return a.viewerScroll.Y, a.viewerScroll.MaxY }

func PageReport(a *App) string { return a.pageReport }

func TabFor(a *App) string { return a.tabFor }

func ScrollTarget(a *App) string { return a.scrollTo }

func AsideScroll(a *App) (y, maxY float32) { return a.asideScroll.Y, a.asideScroll.MaxY }

func ChatScroll(a *App) (y, maxY float32) { return a.scroll.Y, a.scroll.MaxY }

func BoardScroll(a *App) (y, maxY float32) { return a.boardScroll.Y, a.boardScroll.MaxY }

func ChatWidth(pref, total, viewport float32) float32 { return chatWidth(pref, total, viewport) }

func SheetOpen(a *App) bool { return a.sheetOpen }

func ModelsGen(a *App) int { return a.modelsGen }

func ShowReceiptKept(a *App, receipt, warn, key string) bool {
	a.showReceipt(receipt, warn, key)
	return a.receiptKey != ""
}

func StoresCursor(c *HTTPClient, path string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.cursors {
		if strings.Contains(key, "\x00"+path) {
			return true
		}
	}
	return false
}

func DocShown(a *App) string {
	if a.doc.ok {
		return a.doc.doc.Path
	}
	return ""
}

func SetShotBudget(n int) func() {
	old := shotBudget
	shotBudget = n
	return func() { shotBudget = old }
}

func DrawBitmap(b []byte, most int64) (*ui.Bitmap, string) { return drawBitmap(b, most) }

func SetShotDecode(f func([]byte, int64) (*ui.Bitmap, string)) func() {
	old := shotDecode
	shotDecode = f
	return func() { shotDecode = old }
}

func NewFleetForm(a *App) (name, folder string) { return a.nf.name, a.nf.folder }

var (
	ShellJoin     = shellJoin
	CheckNewFleet = checkNewFleet
	TerminalName  = terminalName
	RunHand       = runHand
)

func NewFleetOpen(a *App) bool { return a.nfOpen }

func NewFleetBusy(a *App) bool { return a.nf.busy }
func PathsBusy(a *App) bool    { return a.pathBusy }
func PathGen(a *App) int       { return a.pathGen }

func SetRouterClock(r *Router, now func() time.Time) { r.now = now }

func RemoteLinkPending(a *App) bool { return a.rf.pending != nil }

func PhoneHeld(a *App) bool {
	return a.ph.data.App != nil || a.ph.appQR.link != ""
}

func QRImage(link string) (*image.Gray, bool) { return qrImage(link) }

var SupervisorWord = supervisorWord

var ToneOf = toneOf

const (
	OverflowIcon = overflowIcon
	OverflowTip  = overflowTip
)

func MenuRoom(window float32, anchor ui.Rect) float32 { return menuRoom(window, anchor) }

type ShortcutRow struct {
	Group, Does string
	Caps        [][]string
	AppleCaps   [][]string
	LinuxCaps   [][]string
	Keys        []ui.Key
	Mods        []ui.Modifiers
}

func ShortcutRows() []ShortcutRow {
	var out []ShortcutRow
	for _, s := range shortcuts {
		r := ShortcutRow{Group: s.Group, Does: s.Does, Caps: s.caps(false), AppleCaps: s.caps(true), LinuxCaps: s.listed(true).caps(false)}
		for _, ch := range s.Chords {
			r.Keys, r.Mods = append(r.Keys, ch.Key), append(r.Mods, ch.Mods)
		}
		out = append(out, r)
	}
	return out
}

func DocStepTip() string { return docStepTip() }

func SendHint(apple bool) string { return keySend.label(apple) }

type Chord = chord

func LabelOf(apple bool, chords ...chord) string { return shortcut{Chords: chords}.label(apple) }

func (a *App) OpenBoardLink(dest string) { a.openBoardLink(dest) }

func (a *App) SayWhy(why string) { a.answerWhy = why }

func (a *App) LoseAnswerPicture() { a.answerPics = a.answerPics[:len(a.answerPics)-1] }

func (a *App) AnswerPictures() int { return len(a.answerPics) }

func (a *App) AnswerPictureID(i int) int {
	if i < 0 || i >= len(a.answerPics) {
		return 0
	}
	return a.answerPics[i].id
}

func BoundChords(does string, apple bool) []Chord {
	for _, s := range shortcuts {
		if s.Does == does {
			return s.bound(apple)
		}
	}
	return nil
}

func NewWindow(a *App) { a.taskList, a.searchList = ui.ListState{}, ui.ListState{} }

type AlertBar struct {
	Frac, Pos, Height float32
	Slow, Unacked     bool
}

func AlertBars(rs []AlertReceipt, slow int, h float32) []AlertBar {
	var out []AlertBar
	for _, b := range alertBars(rs, slow, h) {
		out = append(out, AlertBar{b.frac, b.pos, b.height, b.slow, b.unack})
	}
	return out
}

func AlertSpan(rs []AlertReceipt) (oldest, newest string) {
	oldest, newest, _, _, _ = alertSpan(rs)
	return
}

type AttemptSpanBar struct {
	Ref         string
	Left, Width float32
	Live        bool
	Took        time.Duration
}

func AttemptBars(rows []AttemptRow, now time.Time) (bars []AttemptSpanBar, first, last time.Time) {
	got, first, last := attemptBars(rows, now)
	for _, b := range got {
		bars = append(bars, AttemptSpanBar{b.ref, b.left, b.width, b.live, b.took})
	}
	return bars, first, last
}

func SetTaskColumnWidth(a *App, id string, w float32) {
	if a.taskList.Columns.Widths == nil {
		a.taskList.Columns.Widths = map[string]float32{}
	}
	a.taskList.Columns.Widths[id] = w
}

func RailOpen(a *App) string { return a.railOpen }

func ComposerAsks(a *App) string { return a.composerAsks() }

func ListWaits(a *App) (int, string) { return a.listWaits() }

func DocPictureHeld(a *App) int { return a.docPictureHeld() }

func ReadFirstTicket(a *App) { a.hold.change = time.Time{} }

var (
	SecretHeld     = (*App).secretHeld
	SaveSecretCard = (*App).saveSecretCard
	LoadSecrets    = (*App).loadSecrets
)

func NewSecretName(a *App) string { return a.sec.name }

func ScreenOfSignIn(a *App) string { return a.si.now.Screen.Reveal() }

func ShowSignIn(a *App, now SignIn) {
	a.si = signInState{now: &now, focus: true, reveal: true}
}

func EndSignIn(a *App, now SignIn) { a.showSignIn(&now) }

func MiddleClickSignIn(a *App, svc ui.Services) bool {
	return a.signInPointed(svc, signInGrid{}, 1, ui.InputEvent{Kind: ui.InputPointerDown, Button: 2})
}
