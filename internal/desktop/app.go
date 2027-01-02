package desktop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/atqamz/hand/internal/desktop/remote"
	"github.com/atqamz/hand/internal/gstreamer"
)

type Screen int

const (
	BoardScreen Screen = iota
	TasksScreen
	TaskScreen
	AttemptScreen
	DecisionScreen
	DocScreen
	SkillsScreen
	AlertsScreen
	HistoryScreen
	PhoneScreen
	AccountsScreen
)

func isBase(s Screen) bool {
	return s == BoardScreen || s == TasksScreen || s == SkillsScreen || s == AlertsScreen || s == HistoryScreen || s == PhoneScreen || s == AccountsScreen
}

// The auto-refresh intervals: short while the window has keyboard focus,
// long while it does not. A failed tick backs off to at most maxRefreshBackoff.
const (
	FocusedRefresh    = time.Second
	UnfocusedRefresh  = 5 * time.Second
	maxRefreshBackoff = 60 * time.Second
	StopWindow        = 4 * time.Second
	draftDelay        = 300 * time.Millisecond
)

// Clock schedules the auto-refresh tick; nil uses the wall clock.
type Clock interface {
	After(d time.Duration, fn func()) (stop func())
}

type wallClock struct{}

func (wallClock) After(d time.Duration, fn func()) (stop func()) {
	t := time.AfterFunc(d, fn)
	return func() { t.Stop() }
}

type App struct {
	Connect func() (ReadModel, error)
	// Start runs the verb that starts a Board when none answers, in the fleet
	// folder home (empty means the first fleet on this computer). Nil starts
	// nothing. It returns the command's last line on failure.
	Start   func(ctx context.Context, home string) (string, error)
	Model   ReadModel
	Context context.Context
	// Apple marks Apple hardware, where the send key reads ⌘ Enter; the
	// desktop starts only on Linux, so no shipped window sets it.
	Apple bool
	Linux bool
	// NameTimeout limits each fleet's name lookup; zero means two seconds.
	NameTimeout time.Duration
	// Clock schedules the auto-refresh tick; nil uses the wall clock.
	Clock Clock
	// Unfocused asks for the long refresh interval; SetFocused sets it.
	Unfocused bool
	Minimized bool
	// PollTimeout bounds each auto-refresh tick; zero means five seconds.
	PollTimeout time.Duration
	// Post runs fetched state on the window's thread and repaints it. Nil
	// reads inline, as the tests and Boot do.
	Post     func(func())
	OnTitle  func(string)
	OnBadge  func(int)
	OnFlash  func(bool)
	OnNotify func(Alert)
	NotifyOK func() bool
	Notify   bool
	// Now is the time the working line counts from; nil uses the wall clock.
	Now func() time.Time

	Fleets []Fleet
	Fleet  Fleet

	Screen      Screen
	Chat        float32
	Zoom        float32
	Tab         string
	WindowW     int
	WindowH     int
	sheetOpen   bool
	keysOpen    bool
	narrow      bool
	tabFor      string
	prefsTimer  func()
	prefsGen    int
	logBox      ui.Handle
	paneW       float32
	chatH       float32
	composerH   float32
	feedTop     float32
	feedBox     ui.Handle
	cardBox     ui.Handle
	listPort    ui.Handle
	listBody    ui.Handle
	rowBoxes    map[string]*ui.Handle
	fieldBox    ui.Handle
	noticeFor   [2]string
	StopArmed   bool
	TimelineErr string
	OlderErr    string
	Ref         string
	Loading     bool
	Busy        bool
	BusyAction  string

	hold heldTicket

	boards       map[string]seenBoard
	recalled     bool
	kept         bool
	statusRead   bool
	statusBehind bool
	tasksRead    bool
	tasksErr     string
	timelineRead bool

	needTop        string
	needClosedTop  string
	needReveal     string
	railFocus      string
	railReveal     string
	railOpen       string
	railFleet      string
	railSeen       []Need
	railGhosts     []railGhost
	ackDone        map[string]bool
	ackRef         string
	sentNeeds      map[string]sentRecord
	misreadOpen    map[string]*bool
	denyTimer      func()
	denyGen        int
	denyWatch      string
	denyFired      map[string]string
	focusSend      bool
	focusNote      bool
	composerTall   bool
	typingIn       int
	typingSecretAt string
	decTried       string
	decGen         int
	decErr         string
	attTried       string
	attGen         int
	attErr         string
	needAttempt    AttemptDetail
	cleanArm       string
	receipt        string
	receiptKey     string
	receiptWarn    string
	sk             skillsState
	sec            secretsState
	skillsTab      int
	acc            accountsState
	li             loginsState
	si             signInState
	secretValues   map[string]*string
	secretSeen     map[string]bool
	secretAt       secretPlace
	secretGen      int
	cardBusy       string
	cardErr        map[string]string
	hi             histState
	hq             string
	ph             phoneState
	gc             gcState
	al             alertsState
	au             audioState
	web            webState
	webGen         int
	notice         string
	noticeTitle    string
	noticeKey      string
	noticeError    bool
	installed      bool
	self           selfWatch
	installedTimer func()
	installedGen   int
	answerFor      string
	answerAsked    string
	answersOnDisk  map[string]string
	unseenPick     map[string]bool
	swept          map[string]bool
	keptNotes      []string
	notesUp        map[string]bool
	noteArm        string
	secretNotes    map[string]bool
	sending        map[string]int
	answers        map[string]keptAnswer

	AnswerChoice   string
	AnswerChoices  []string
	AnswerNote     string
	answerPics     []chip
	answerSay      string
	answerWhy      string
	answerChecking int
	ActionErr      string
	ActionWarn     bool
	OpenErr        string

	Chips      []chip
	chipSeq    int
	chipGen    int
	chipStop   context.CancelFunc
	attachNote string
	attachSay  string
	Pick       func() []string
	PickFolder func() string
	SaveAs     func(name string) string
	OpenFile   func(path string) error
	ShowFile   func(path string)
	VideoParts func(name string) gstreamer.Missing
	OpenWeb    func(DocFrame) (WebHandle, error)
	OpenAudio  func([]byte) (AudioPlayer, error)
	AudioErr   func() error
	DocWide    bool
	DocWrap    bool
	DocSource  bool
	NewFleet   func(context.Context, NewFleetRequest) (NewFleetResult, error)
	Remote     RemoteDesk
	RemoteOff  string

	shots     map[string]*shotState
	shotQueue []string
	shotBusy  bool
	shotGen   int
	picSeq    int
	balloonW  float32

	docPics      map[string]*docPicture
	docSizes     map[string]pictureSize
	viewerTop    float32
	docPicBusy   bool
	docPicGen    int
	docShownFrom string
	docShown     string
	recentDocs   []string

	Draft    string
	DraftDir string
	DraftErr string
	SendErr  string
	draftAt  time.Time

	draftRestored bool
	draftTimer    func()
	draftGen      int
	draftFleet    string
	draftText     string

	Status         Status
	Search         TaskSearch
	Alerts         AlertsData
	SearchQuery    TaskSearchQuery
	searched       bool
	SearchQ        string
	SearchStatus   string
	SearchProject  string
	SearchSince    string
	SearchUntil    string
	SearchErr      string
	SearchBusy     bool
	Projects       Projects
	searchGen      int
	searchFor      TaskSearchQuery
	searchStale    bool
	searchStaleErr string
	searchWait     retryWait
	searchAgain    bool
	projectsFor    string
	projectsWait   retryWait
	searchScroll   ui.ScrollState
	taskW, searchW float32
	taskList       ui.ListState
	searchList     ui.ListState
	base           Screen
	Models         Models
	modelErr       string
	modelOpen      bool
	modelsFor      string
	modelsBusy     bool
	modelsAgain    bool
	modelsGen      int
	change         pick
	picks          map[string]*pick
	startHarness   string
	startErr       string
	startSay       string
	Timeline       Timeline
	Tasks          Tasks
	Task           TaskDetail
	Attempt        AttemptDetail
	Decision       DecisionDetail
	pageReport     string
	pageTarget     Report
	pageTargetOK   bool
	pageTargetNeed pageTargetNeed
	pageTargetGen  int

	pageTargetWait    retryWait
	pageTargetFailGen int

	scrollTo string

	attn       map[string]Signal
	attnSel    bool
	seen       map[string]Signal
	flashed    map[string]bool
	flashing   bool
	notifyOK   bool
	notifyNote string
	notifyAt   map[string]time.Time
	notifyLast time.Time
	badge      int
	attnDown   bool
	attnSoon   bool
	attnFails  int
	attnGen    int
	attnBusy   bool
	attnTimer  func()
	attnCancel context.CancelFunc

	Err      string
	Starting bool
	StartErr string
	// Stale is the last auto-refresh failure; empty when the board answers.
	Stale         string
	title         string
	errStatus     bool
	errScreen     bool
	writer        *draftWriter
	md            markdown.Options
	refMemo       map[refKey]refVal
	pathMemo      map[string]map[string]pathAnswer
	pathCount     int
	pathFeat      map[string]pathFeat
	pathQueue     []pathKey
	pathQueued    map[pathKey]bool
	pathBusy      bool
	pathGen       int
	refMemoBytes  int
	loadID        int
	cancel        context.CancelFunc
	stop          context.CancelFunc
	gen           int
	back          []backStep
	doc           docState
	docGen        int
	docOp         int
	docCancel     context.CancelFunc
	stopTimer     func()
	stopGen       int
	stopRef       string
	scroll        ui.ScrollState
	viewerScroll  ui.ScrollState
	asideScroll   ui.ScrollState
	boardScroll   ui.ScrollState
	noticeScroll  ui.ScrollState
	boardFor      string
	answerScroll  ui.ScrollState
	view          answerView
	viewerPage    ui.Handle
	pager         [2]ui.Handle
	findBox       ui.Handle
	cmd           commandState
	lineBox       ui.Handle
	viewerFocus   bool
	restore       scrollMemo
	workW         float32
	winW          float32
	supCollapsed  bool
	openerRef     string
	focusBack     string
	refocus       string
	refocusAge    int
	boardFocus    bool
	wakesOpen     map[string]bool
	rows          chatWindow
	latestNew     int
	latestCount   int
	latestSpoken  int
	latestSince   time.Time
	focusComposer bool
	composerHeld  bool
	composerWas   bool
	composing     bool
	composerAt    composerPlace
	caretFrom     int
	caretTo       int
	auth          bool
	noFleets      bool
	wantStart     bool
	autoStarted   bool
	pendingFleet  string
	pendingWarn   string
	nf            newFleetForm
	nfOpen        bool
	nfGen         int
	rf            remoteForm
	rfOpen        bool
	rfGen         int
	hosts         []remote.Host
	hostsErr      error
	pendingLink   string
	copiedKey     string
	copiedAt      time.Time

	unsure     map[string]unsureSend
	polling    bool
	closed     bool
	pollGen    int
	tickGen    int
	pollTimer  func()
	pollCancel context.CancelFunc
	pollBusy   bool

	reads            [4]readState
	pollSkipped      [4]bool
	pollStatus       string
	pollScreenFor    string
	pollScreenCursor string
	pollTimeline     string
	pollTasks        string
}

const (
	readStatus = iota
	readScreen
	readTimeline
	readTasks
)

type readState struct {
	wait  retryWait
	err   string
	fresh bool
}

type retryWait struct {
	fails int
	until time.Time
}

type backStep struct {
	Screen    Screen
	Ref       string
	Report    string
	Target    Report
	HasTarget bool
	Page      int
	Scroll    float32
	Aside     float32
}

type found struct {
	Model   ReadModel
	Fleets  []Fleet
	Err     error
	Offline bool
	Auth    bool
}

func New(connect func() (ReadModel, error)) *App {
	return &App{Connect: connect, Context: context.Background(), Zoom: zoomDefault, Apple: runtime.GOOS == "darwin", Linux: runtime.GOOS == "linux"}
}

func (a *App) Boot() {
	a.loadPrefs()
	a.install(discover(a.Connect, a.Context, a.nameTimeout()), false)
}

// StartRefresh starts the per-fleet auto-refresh loop; the window calls it
// once Post is set. It does nothing until a fleet is selected.
func (a *App) StartRefresh() {
	a.polling, a.closed = true, false
	a.notifyOK = a.NotifyOK != nil && a.NotifyOK()
	a.armPoll()
	a.armAttention()
	a.armInstalled()
	a.watchDeny()
	a.maybeStart()
}

// Close stops the auto-refresh loop and cancels a poll in flight.
func (a *App) Close() {
	a.flushDraft()
	a.keepAnswer()
	a.flushPrefs()
	a.savePrefs()
	a.polling, a.closed = false, true
	a.releaseMedia()
	a.resetPoll()
	a.resetAttention()
	a.resetDeny()
	a.resetInstalled()
	a.clearAttention()
	if a.writer != nil {
		a.writer.retryAnswers()
	}
}

func (a *App) SetMinimized(minimized bool) {
	if a.Minimized == minimized {
		return
	}
	a.Minimized = minimized
	a.resetAttention()
	if minimized {
		a.flushDraft()
	} else {
		a.setFlash(false)
	}
	a.armAttention()
	if !a.pollBusy {
		a.armPoll()
	}
}

// SetFocused switches the loop between the focused and unfocused intervals.
func (a *App) SetFocused(focused bool) {
	if focused {
		a.setFlash(false)
	}
	if a.Unfocused == !focused {
		return
	}
	a.Unfocused = !focused
	if !a.pollBusy {
		a.armPoll()
	}
	if focused && a.Screen == DocScreen && len(a.doc.missing.Packages) > 0 {
		a.loadDoc()
	}
}

func (a *App) Refresh() {
	a.invalidate()
	dctx, stop := context.WithCancel(a.Context)
	a.stop = stop
	post, connect, wait := a.Post, a.Connect, a.nameTimeout()
	if post == nil {
		f := discover(connect, dctx, wait)
		stop()
		a.install(f, true)
		a.maybeStart()
		return
	}
	a.gen++
	gen := a.gen
	a.setErr("")
	a.auth = false
	a.Loading = true
	post(func() {})
	go func() {
		f := discover(connect, dctx, wait)
		stop()
		post(func() {
			if gen != a.gen {
				return
			}
			a.Loading = false
			a.install(f, true)
			a.maybeStart()
		})
	}()
}

func (a *App) OpenFleet(ref string) {
	if f, ok := a.findFleet(ref); ok {
		a.SelectFleet(f.ID)
		return
	}
	if a.Model == nil || len(a.Fleets) == 0 {
		a.pendingFleet = ref
		return
	}
	a.setErr(fmt.Sprintf("no registered fleet is named %q", ref))
}

func (a *App) findFleet(ref string) (Fleet, bool) {
	for _, f := range a.Fleets {
		if f.ID == ref || f.Name == ref {
			return f, true
		}
	}
	return Fleet{}, false
}

func (a *App) applyPending() {
	if a.Model == nil || len(a.Fleets) == 0 {
		return
	}
	if ref := a.pendingFleet; ref != "" {
		a.pendingFleet = ""
		a.OpenFleet(ref)
		if warn := a.pendingWarn; warn != "" {
			a.pendingWarn = ""
			a.ActionErr, a.ActionWarn = warn, true
		}
	}
	if link := a.pendingLink; link != "" {
		a.pendingLink = ""
		_ = a.OpenLink(link)
	}
}

func (a *App) hasFleet(id string) bool {
	_, ok := a.fleetByID(id)
	return ok
}

func (a *App) fleetByID(id string) (Fleet, bool) {
	for _, f := range a.Fleets {
		if f.ID == id {
			return f, true
		}
	}
	return Fleet{}, false
}

func (a *App) clearFleet() {
	a.saveBoard()
	a.resetPoll()
	a.Fleet = Fleet{}
	a.Screen, a.Ref, a.back = BoardScreen, "", nil
	a.base = BoardScreen
	a.resetDoc()
	a.recentDocs = nil
	a.pageReport, a.pageTarget, a.pageTargetOK, a.pageTargetNeed, a.scrollTo = "", Report{}, false, pageTargetSettled, ""
	a.tabFor = ""
	a.recallBoard()
	a.Task, a.Attempt, a.Decision = TaskDetail{}, AttemptDetail{}, DecisionDetail{}
	a.resetPhone()
	a.OpenErr = ""
}

func (a *App) SelectFleet(id string) {
	a.flushDraft()
	a.saveBoard()
	a.nfOpen = false
	a.rfOpen = false
	was := a.Fleet.ID
	a.resetPoll()
	if f, ok := a.fleetByID(id); ok {
		a.Fleet = f
	}
	a.Screen, a.Ref, a.back = BoardScreen, "", nil
	a.resetDoc()
	a.recentDocs = nil
	a.pageReport, a.pageTarget, a.pageTargetOK, a.pageTargetNeed, a.scrollTo = "", Report{}, false, pageTargetSettled, ""
	a.tabFor = ""
	a.scroll.Y, a.rows = math.MaxFloat32, chatWindow{}
	a.boardScroll, a.viewerScroll, a.asideScroll = ui.ScrollState{}, ui.ScrollState{}, ui.ScrollState{}
	a.openerRef, a.boardFocus = "", false
	a.disarmStop()
	a.recallBoard()
	a.Search, a.SearchQuery, a.searched = TaskSearch{}, TaskSearchQuery{}, false
	a.SearchQ, a.SearchStatus, a.SearchProject, a.SearchSince, a.SearchUntil = "", "", "", "", ""
	a.SearchErr, a.SearchBusy = "", false
	a.searchStale, a.searchStaleErr = false, ""
	a.searchWait, a.searchAgain = retryWait{}, false
	a.projectsWait = retryWait{}
	a.searchGen++
	a.searchFor, a.projectsFor = TaskSearchQuery{}, ""
	a.Projects = Projects{}
	a.searchScroll, a.taskList, a.searchList = ui.ScrollState{}, ui.ListState{}, ui.ListState{}
	a.resetSkills()
	a.resetSecrets()
	a.resetAccounts()
	a.resetLogins()
	a.resetSignIn()
	a.resetAlerts()
	a.resetHistory()
	a.resetPhone()
	a.base = BoardScreen
	a.Models, a.modelErr, a.modelOpen, a.modelsFor = Models{}, "", false, ""
	a.picks, a.change, a.modelsAgain, a.modelsBusy = nil, pick{}, false, false
	a.startHarness, a.startErr, a.startSay = "", "", ""
	a.modelsGen++
	a.hold = heldTicket{}
	if was != "" {
		a.hold = switchedTicket()
	}
	a.needTop, a.needClosedTop, a.needReveal, a.ackDone, a.sentNeeds = "", "", "", nil, nil
	a.railFocus, a.railOpen, a.railSeen, a.railGhosts = "", "", nil, nil
	a.misreadOpen = nil
	a.resetDeny()
	a.focusSend, a.focusNote = false, false
	a.decTried, a.decErr, a.attTried, a.attErr = "", "", "", ""
	a.needAttempt, a.cleanArm = AttemptDetail{}, ""
	a.TimelineErr, a.OlderErr = "", ""
	a.Task, a.Attempt, a.Decision = TaskDetail{}, AttemptDetail{}, DecisionDetail{}
	a.ActionErr, a.ActionWarn, a.OpenErr = "", false, ""
	a.DraftErr, a.SendErr, a.Busy, a.BusyAction = "", "", false, ""
	if a.writer != nil {
		a.writer.Flush()
	}
	a.shots, a.shotQueue, a.shotBusy = nil, nil, false
	a.pathQueue, a.pathQueued = nil, nil
	a.shotGen++
	if was != a.Fleet.ID || a.Draft == "" {
		a.Draft = a.drafts().Load(a.Fleet.ID)
		a.draftAt, a.draftRestored = time.Time{}, a.Draft != ""
	}
	if was != a.Fleet.ID {
		a.dropChips()
		a.restoreChips()
	}
	if a.writer != nil {
		if u, ok := a.writer.unsaved(a.Fleet.ID); ok {
			a.Draft = u.text
			a.DraftErr = draftNotSaved
			a.draftRestored = false
		}
	}
	a.Reload()
	a.armPoll()
	a.syncAttention()
}

func (a *App) install(f found, keep bool) {
	defer a.syncAttention()
	a.resetAttention()
	defer a.armAttention()
	a.setErr("")
	a.auth = f.Auth
	if f.Model == nil || len(f.Fleets) == 0 {
		a.newFleetUnlisted()
	}
	if f.Err != nil {
		a.setErr(friendly(f.Err))
	}
	if f.Model == nil {
		a.resetPoll()
		a.resetPhone()
		a.attn = nil
		a.Model, a.Fleets = nil, nil
		a.wantStart = !a.autoStarted && a.Start != nil && (errors.Is(f.Err, ErrNoBoard) || f.Offline)
		return
	}
	a.Model, a.Fleets = f.Model, f.Fleets
	a.pruneBoards()
	a.loadHosts()
	a.hostsErr = nil
	if h, ok := f.Model.(interface{ HostsErr() error }); ok {
		a.hostsErr = h.HostsErr()
	}
	a.pruneAttention()
	a.attnFails, a.attnDown, a.attnSoon = 0, false, true
	a.noFleets = len(a.Fleets) == 0
	if !a.noFleets && !a.nfOpen && !a.nf.busy {
		a.resetNewFleet()
	}
	if f.Offline && a.Start != nil && !a.autoStarted {
		a.wantStart = true
		if !slices.ContainsFunc(a.Fleets, func(f Fleet) bool { return f.Host != "" }) {
			a.clearFleet()
			a.setErr("no board is answering; start it with `hand board start` in a fleet")
			return
		}
	}
	switch {
	case len(a.Fleets) == 0:
		a.clearFleet()
	case a.hasFleet(a.Fleet.ID) && keep:
		a.Fleet, _ = a.fleetByID(a.Fleet.ID)
		a.Reload()
		if a.Screen == PhoneScreen && !a.ph.loaded {
			a.loadPhone()
		}
		a.armPoll()
	case a.hasFleet(a.Fleet.ID):
		a.SelectFleet(a.Fleet.ID)
	default:
		a.SelectFleet(a.Fleets[0].ID)
	}
	a.applyPending()
}

const viewerStackMax = 20

func (a *App) Show(s Screen) {
	if a.Screen == PhoneScreen && s != PhoneScreen {
		a.resetPhone()
	}
	a.nfOpen = false
	a.closeRemoteForm()
	a.clearSecrets()
	a.sec.focusNext = false
	a.Screen, a.Ref, a.back = s, "", nil
	a.resetDoc()
	if s == AlertsScreen {
		a.resetAlerts()
	}
	if isBase(s) {
		a.base = s
	}
	a.pageReport, a.pageTarget, a.pageTargetOK, a.pageTargetNeed, a.scrollTo = "", Report{}, false, pageTargetSettled, ""
	a.tabFor = ""
	a.viewerFocus = false
	if isBase(s) {
		a.viewerScroll, a.asideScroll = ui.ScrollState{}, ui.ScrollState{}
	}
	if s == TasksScreen {
		a.searchScroll, a.searchList = ui.ScrollState{}, ui.ListState{}
	}
	a.Reload()
	if s == TasksScreen {
		a.openTasks()
	}
	if s == SkillsScreen {
		if a.skillsTab == secretsTab {
			a.openSecrets()
		} else {
			a.openSkills()
		}
	}
	if s == AccountsScreen {
		a.openAccounts()
		a.openLogins()
	}
	if s == PhoneScreen {
		a.openPhone()
	}
	if s == HistoryScreen {
		a.openHistory()
	}
}

// OpenRef opens the page of a ref: over the Board it is the viewer's first
// page, and inside the viewer it pushes one deeper. The stack is capped at
// 20 pages, so the next link replaces the top one. A report has no page of
// its own: its ref opens the task page at the report's card.
func (a *App) OpenRef(ref string) {
	if ref == "" || a.Fleet.ID == "" {
		return
	}
	if strings.HasPrefix(ref, "r") {
		a.openReport(ref)
		return
	}
	s, ok := refScreen(ref)
	if !ok {
		return
	}
	a.openPage(s, ref, "", nil, ref)
}

// openReport opens a report where the Board draws it: on its task's page,
// scrolled to the report's card. The page address is the task and the
// report's ref, so Back steps to the page the report was read from.
func (a *App) openReport(ref string) {
	if ref == "" || a.Fleet.ID == "" {
		return
	}
	if task, report := a.reportTask(ref); task != "" {
		a.openPage(TaskScreen, task, ref, report, ref)
		return
	}
	a.loadReportTask(ref)
}

func (a *App) openPage(s Screen, ref, report string, target *Report, opener string) {
	if a.Screen == s && a.Ref == ref && a.pageReport == report {
		return
	}
	if isBase(a.Screen) {
		if a.Screen == PhoneScreen {
			a.resetPhone()
		}
		a.base = a.Screen
		a.focusBack = opener
	}
	a.clearSecrets()
	a.sec.focusNext = false
	a.viewerFocus = true
	if a.base == BoardScreen {
		a.tabFor = ref
	} else {
		a.tabFor = ""
	}
	if a.Screen == BoardScreen {
		a.openerRef = opener
	}
	if !isBase(a.Screen) {
		a.pushBack()
	}
	a.Screen, a.Ref, a.pageReport, a.scrollTo = s, ref, report, report
	a.pageTarget, a.pageTargetOK, a.pageTargetNeed = Report{}, false, pageTargetSettled
	a.pageTargetGen++
	if target != nil {
		a.pageTarget, a.pageTargetOK, a.pageTargetNeed = *target, true, pageTargetOwed
	}
	a.viewerScroll, a.asideScroll, a.restore = ui.ScrollState{}, ui.ScrollState{}, scrollMemo{}
	a.Reload()
}

func (a *App) pushBack() {
	scroll, aside := a.viewerScroll.Y, a.asideScroll.Y
	if a.restore.on {
		scroll, aside = a.restore.page, a.restore.aside
	}
	a.back = append(a.back, backStep{Screen: a.Screen, Ref: a.Ref, Report: a.pageReport,
		Target: a.pageTarget, HasTarget: a.pageTargetOK, Page: a.doc.page,
		Scroll: scroll, Aside: aside})
	if len(a.back) > viewerStackMax-1 {
		a.back = a.back[len(a.back)-(viewerStackMax-1):]
	}
}

type scrollMemo struct {
	on          bool
	page, aside float32
}

func (a *App) restoreScroll() {
	if !a.restore.on || !a.pageReady() {
		return
	}
	a.viewerScroll.Y, a.asideScroll.Y = a.restore.page, a.restore.aside
	a.restore = scrollMemo{}
}

func (a *App) pageReady() bool {
	switch a.Screen {
	case TaskScreen:
		return a.Task.Task.Ref == a.Ref
	case AttemptScreen:
		return a.Attempt.Attempt.Ref == a.Ref
	case DecisionScreen:
		return a.Decision.Decision.Ref == a.Ref
	case DocScreen:
		return a.doc.ok || a.doc.err != ""
	}
	return false
}

func (a *App) reportTask(ref string) (string, *Report) {
	for _, n := range a.Status.Needs.Items {
		if n.Report == ref || n.Ref == ref && n.Kind == "report" {
			if n.Task != "" {
				return n.Task, nil
			}
		}
	}
	for _, r := range a.Task.Unread {
		if r.Ref == ref {
			report := r
			return a.Task.Task.Ref, &report
		}
	}
	for _, r := range a.Task.Reports {
		if r.Ref == ref {
			report := r
			return a.Task.Task.Ref, &report
		}
	}
	for _, r := range a.Attempt.Reports {
		if r.Ref == ref {
			report := r
			return a.Attempt.Task.Ref, &report
		}
	}
	return "", nil
}

type pageTargetNeed int

const (
	pageTargetSettled pageTargetNeed = iota
	pageTargetOwed
	pageTargetOwedAfterLoad
)

func (a *App) pageReportCard() (Report, bool) {
	ref := a.pageReport
	if ref == "" {
		return Report{}, false
	}
	if _, ok := reportIn(a.Task.Reports, ref); ok {
		return Report{}, false
	}
	if r, ok := reportIn(a.Task.Unread, ref); ok {
		return r, true
	}
	if a.pageTargetOK && a.pageTarget.Ref == ref {
		return a.pageTarget, true
	}
	return Report{}, false
}

func reportIn(list []Report, ref string) (Report, bool) {
	for _, r := range list {
		if r.Ref == ref {
			return r, true
		}
	}
	return Report{}, false
}

func (a *App) applyTask(t TaskDetail) {
	ref := a.pageReport
	if a.pageTargetNeed == pageTargetOwedAfterLoad {
		a.pageTargetNeed = pageTargetOwed
	}
	_, unreadBefore := reportIn(a.Task.Unread, ref)
	_, reportsBefore := reportIn(a.Task.Reports, ref)
	dropped := a.pageTargetOK && ref != "" && (unreadBefore || reportsBefore)
	a.Task = t
	if !a.pageTargetOK || ref == "" || a.pageTarget.Ref != ref {
		a.pageTargetNeed = pageTargetSettled
		return
	}
	if r, ok := reportIn(t.Unread, ref); ok {
		a.pageTarget, a.pageTargetGen = r, a.pageTargetGen+1
		a.pageTargetNeed = pageTargetSettled
		return
	}
	if r, ok := reportIn(t.Reports, ref); ok {
		a.pageTarget, a.pageTargetGen = r, a.pageTargetGen+1
		a.pageTargetNeed = pageTargetSettled
		return
	}
	if dropped || a.pageTargetNeed == pageTargetOwed {
		a.pageTargetNeed = pageTargetOwed
		a.refreshPageReport(ref)
	}
}

func (a *App) refreshPageReport(ref string) {
	if a.Model == nil || a.Fleet.ID == "" {
		return
	}
	post := a.Post
	model, fleet, gen := a.Model, a.Fleet.ID, a.pageTargetGen
	ctx, cancel := context.WithTimeout(a.Context, a.pollTimeout())
	apply := func(r Report, err error) {
		if a.Fleet.ID != fleet || a.pageReport != ref || a.pageTargetGen != gen {
			return
		}
		if err != nil {
			if a.pageTargetNeed == pageTargetOwedAfterLoad {
				a.pageTargetNeed = pageTargetOwed
				if a.pageTargetFailGen != gen {
					a.pageTargetWait, a.pageTargetFailGen = retryWait{}, gen
				}
				a.backOff(&a.pageTargetWait)
			}
			return
		}
		a.pageTarget, a.pageTargetOK, a.pageTargetNeed = r, true, pageTargetSettled
		a.pageTargetWait = retryWait{}
	}
	fetch := func() {
		r, err := model.Report(ctx, fleet, ref)
		cancel()
		if post == nil {
			apply(r.Report, err)
			return
		}
		post(func() { apply(r.Report, err) })
	}
	if post == nil {
		fetch()
		return
	}
	go fetch()
}

func (a *App) loadReportTask(ref string) {
	if a.Model == nil || a.Fleet.ID == "" {
		return
	}
	id, ctx, cancel := a.nextLoad()
	post := a.Post
	model, fleet := a.Model, a.Fleet.ID
	done := func(r ReportDetail, err error) {
		if id != a.loadID {
			return
		}
		if err != nil {
			a.noticeTitle = "The report could not be read"
			a.notice = friendly(err)
			a.noticeKey = "report-open:" + ref
			a.noticeError = true
			return
		}
		a.openPage(TaskScreen, r.Task.Ref, ref, &r.Report, ref)
	}
	if post == nil {
		r, err := model.Report(ctx, fleet, ref)
		cancel()
		done(r, err)
		return
	}
	go func() {
		r, err := model.Report(ctx, fleet, ref)
		cancel()
		post(func() { done(r, err) })
	}()
}

// CloseViewer closes the whole stack in one step, as Escape and the close
// button do.
func (a *App) CloseViewer() {
	if a.Screen == BoardScreen {
		return
	}
	if a.openerRef != "" && !a.liveRef(a.openerRef) || a.Screen == DocScreen && a.base == BoardScreen && !strings.HasPrefix(a.focusBack, deliveredFocus) {
		a.boardFocus = true
	} else if a.rowShown(a.focusBack) {
		a.refocus, a.refocusAge = a.focusBack, 0
	} else if a.base == BoardScreen {
		a.boardFocus = true
	}
	a.focusBack = ""
	a.openerRef = ""
	a.tabFor = ""
	a.Screen, a.Ref, a.back = a.base, "", nil
	a.resetDoc()
	a.pageReport, a.pageTarget, a.pageTargetOK, a.pageTargetNeed, a.scrollTo = "", Report{}, false, pageTargetSettled, ""
	a.viewerScroll, a.asideScroll, a.restore = ui.ScrollState{}, ui.ScrollState{}, scrollMemo{}
	a.viewerFocus = false
	a.Reload()
	if a.Screen == PhoneScreen {
		a.openPhone()
	}
	if a.Screen == TasksScreen {
		a.refreshTaskSearch()
	}
}

func (a *App) rowShown(key string) bool {
	if ref, worker := strings.CutPrefix(key, workerFocus); worker {
		return slices.ContainsFunc(a.workers(), func(r TaskRow) bool { return r.Ref == ref })
	}
	if ref, done := strings.CutPrefix(key, deliveredFocus); done {
		rows, _ := a.deliveredToday()
		return slices.ContainsFunc(rows, func(r TaskRow) bool { return r.Ref == ref })
	}
	return a.taskRowRef(key)
}

func (a *App) taskRowRef(ref string) bool {
	if ref == "" {
		return false
	}
	for _, g := range a.Tasks.Groups {
		for _, r := range g.Tasks {
			if r.Ref == ref {
				return true
			}
		}
	}
	for _, g := range a.Search.Groups {
		for _, r := range g.Tasks {
			if r.Ref == ref {
				return true
			}
		}
	}
	return false
}

func (a *App) liveRef(ref string) bool {
	for _, n := range a.Status.Needs.Items {
		if needRef(n) == ref {
			return true
		}
	}
	for _, g := range a.Tasks.Groups {
		for _, r := range g.Tasks {
			if r.Ref == ref {
				return true
			}
		}
	}
	return false
}

func refScreen(ref string) (Screen, bool) {
	switch ref[0] {
	case 't':
		return TaskScreen, true
	case 'a':
		return AttemptScreen, true
	case 'd':
		return DecisionScreen, true
	}
	return 0, false
}

func (a *App) Back() {
	if len(a.back) == 0 {
		if a.viewerOpen() {
			a.CloseViewer()
		}
		return
	}
	step := a.back[len(a.back)-1]
	a.back = a.back[:len(a.back)-1]
	a.tabFor = ""
	a.Screen, a.Ref, a.pageReport, a.scrollTo = step.Screen, step.Ref, step.Report, ""
	a.pageTarget, a.pageTargetOK = step.Target, step.HasTarget
	a.pageTargetNeed = pageTargetSettled
	if step.HasTarget {
		a.pageTargetNeed = pageTargetOwed
	}
	a.pageTargetGen++
	a.viewerScroll, a.asideScroll = ui.ScrollState{}, ui.ScrollState{}
	a.restore = scrollMemo{true, step.Scroll, step.Aside}
	a.viewerFocus = true
	a.resetDoc()
	if step.Screen == DocScreen {
		a.doc = docState{path: step.Ref, page: step.Page, from: 1}
	}
	a.Reload()
}

func (a *App) Retry() {
	a.focusSecretCard()
	if a.Model == nil || a.Fleet.ID == "" {
		a.Refresh()
		return
	}
	a.Reload()
}

func (a *App) Older() {
	if a.Model == nil || a.Fleet.ID == "" || a.Timeline.Older <= 0 {
		return
	}
	id, ctx, cancel := a.nextLoad()
	post := a.Post
	model, fleet, before := a.Model, a.Fleet.ID, a.Timeline.Older
	apply := func(tl Timeline, err error) {
		if id != a.loadID {
			return
		}
		if err != nil {
			a.OlderErr = friendly(err)
			return
		}
		a.OlderErr = ""
		merged := a.Timeline
		merged.Entries = mergeTimelineEntries(merged.Entries, tl.Entries)
		merged.Older = tl.Older
		a.Timeline = merged
	}
	if post == nil {
		tl, err := model.Timeline(ctx, fleet, before)
		cancel()
		apply(tl, err)
		return
	}
	go func() {
		tl, err := model.Timeline(ctx, fleet, before)
		cancel()
		post(func() { apply(tl, err) })
	}()
}

func (a *App) Answer() {
	ref := a.Ref
	if a.Screen == BoardScreen {
		ref = a.Decision.Decision.Ref
	}
	if a.locked() || a.Model == nil || a.Fleet.ID == "" || a.Screen != DecisionScreen && a.Screen != BoardScreen || ref == "" {
		return
	}
	a.useAnswer(ref)
	a.answerAsks(a.Decision)
	choice, note := a.AnswerChoice, a.AnswerNote
	var choices []string
	if a.Decision.Decision.Multi {
		choice, choices = "", a.selectedChoices()
	}
	names, busy, broken := a.answerPicNames()
	if busy || broken || a.answerChecking > 0 {
		a.answerSay = "Wait for the pictures to attach, or remove the one that failed."
		a.answerWhy = a.answerSay
		return
	}
	if a.answerNeedsNote(choice, choices, note) {
		a.receipt = noteRequiredText
		a.receiptKey = "answer:" + ref
		a.focusNote = true
		return
	}
	id, ctx, cancel := a.nextLoad()
	post := a.Post
	model, fleet := a.Model, a.Fleet.ID
	a.Busy = true
	detail := func(ans Answered) {
		a.dropAnswer(fleet, ref)
		if id != a.loadID {
			return
		}
		a.Busy = false
		if ans.Decision.Ref != "" && a.Decision.Decision.Ref == ref {
			a.Decision = ans.DecisionDetail
		}
		if len(choices) > 0 {
			a.markSent(ref, "", sentLabel(choices...))
		} else {
			a.markSent(ref, "", sentLabel(choice))
		}
		a.showReceipt(ans.Receipt, ans.Warn, "answer:"+ref)
	}
	status := func(st Status) {
		if id != a.loadID {
			return
		}
		a.setStatus(st)
	}
	failed := func(err error) {
		if id != a.loadID {
			return
		}
		a.Busy = false
		var unread *AppliedUnread
		if errors.As(err, &unread) {
			a.noticeTitle = "The answer could not be read"
			a.notice = "the card refreshes itself"
		} else {
			a.noticeTitle = "The action did not go through"
			a.notice = friendly(err)
			if a.Decision.Secret != nil && !a.remoteFleet() {
				a.messageSupervisor()
			} else {
				a.focusSecretCard()
			}
		}
		a.noticeKey = "answer:" + ref
		a.noticeError = true
		a.Reload()
	}
	stale := func(err error) {
		if id != a.loadID {
			return
		}
		a.ActionErr = "the answer was saved, but the fleet status could not be read: " + friendly(err)
		a.ActionWarn = true
	}
	fetch := func() {
		ans, err := model.AnswerDecision(ctx, fleet, ref, choice, choices, note, names)
		if err != nil {
			cancel()
			if post == nil {
				failed(err)
			} else {
				post(func() { failed(err) })
			}
			return
		}
		if post == nil {
			detail(ans)
		} else {
			post(func() { detail(ans) })
		}
		st, serr := model.Status(ctx, fleet)
		cancel()
		if serr != nil {
			if post == nil {
				stale(serr)
			} else {
				post(func() { stale(serr) })
			}
			return
		}
		if post == nil {
			status(st)
		} else {
			post(func() { status(st) })
		}
	}
	if post == nil {
		fetch()
		return
	}
	post(func() {})
	go fetch()
}

func (a *App) Ack(ref string) {
	if a.locked() || a.Model == nil || a.Fleet.ID == "" || ref == "" {
		return
	}
	id, ctx, cancel := a.nextLoad()
	post := a.Post
	model, fleet := a.Model, a.Fleet.ID
	a.Busy = true
	a.ackRef = ref
	report := func(r Acked) {
		if id != a.loadID {
			return
		}
		a.Busy, a.ackRef = false, ""
		a.hold.did = ref
		if r.Report.Ref != "" {
			a.applyAck(ref, r.Report)
		}
		a.showReceipt(r.Receipt, r.Warn, "ack:"+ref)
		if a.ackDone == nil {
			a.ackDone = map[string]bool{}
		}
		a.ackDone[ref] = true
		a.syncAttention()
	}
	status := func(st Status) {
		if id != a.loadID {
			return
		}
		a.setStatus(st)
		a.reconcileAcked()
	}
	failed := func(err error) {
		if id != a.loadID {
			return
		}
		a.Busy, a.ackRef = false, ""
		var unread *AppliedUnread
		if errors.As(err, &unread) {
			a.noticeTitle = "The answer could not be read"
			a.notice = "the card refreshes itself"
		} else {
			a.noticeTitle = "The action did not go through"
			a.notice = friendly(err)
		}
		a.noticeKey = "ack:" + ref
		a.noticeError = true
		a.Reload()
	}
	stale := func(err error) {
		if id != a.loadID {
			return
		}
		a.noticeTitle = "The report was acknowledged"
		a.notice = "the fleet status could not be read: " + friendly(err)
		a.noticeKey = "ack-stale:" + ref
		a.noticeError = false
	}
	fetch := func() {
		r, err := model.AckReport(ctx, fleet, ref)
		if err != nil {
			cancel()
			if post == nil {
				failed(err)
			} else {
				post(func() { failed(err) })
			}
			return
		}
		if post == nil {
			report(r)
		} else {
			post(func() { report(r) })
		}
		st, serr := model.Status(ctx, fleet)
		cancel()
		if serr != nil {
			if post == nil {
				stale(serr)
			} else {
				post(func() { stale(serr) })
			}
			return
		}
		if post == nil {
			status(st)
		} else {
			post(func() { status(st) })
		}
	}
	if post == nil {
		fetch()
		return
	}
	post(func() {})
	go fetch()
}

// applyAck writes a report's new state where the window shows it, so the
// card reads "read by" before the next poll.
func (a *App) applyAck(ref string, r Report) {
	a.Task.Reports = ackedReports(a.Task.Reports, ref, r)
	a.Attempt.Reports = ackedReports(a.Attempt.Reports, ref, r)
	if ref == a.pageReport {
		a.pageTarget, a.pageTargetOK, a.pageTargetNeed = r, true, pageTargetSettled
		a.pageTargetGen++
	}
	kept := a.Task.Unread[:0:0]
	for _, u := range a.Task.Unread {
		if u.Ref != ref {
			kept = append(kept, u)
		}
	}
	a.Task.Unread = kept
	a.viewerFocus = a.viewerOpen()
}

func ackedReports(have []Report, ref string, r Report) []Report {
	if len(have) == 0 {
		return have
	}
	out := slices.Clone(have)
	for i := range out {
		if out[i].Ref == ref {
			out[i] = r
		}
	}
	return out
}

type unsureSend struct {
	text  string
	after int64
}

func lastInput(tl Timeline) int64 {
	var last int64
	for _, e := range tl.Entries {
		if e.Role == "operator" {
			last = max(last, e.Input)
		}
	}
	return last
}

func arrived(tl Timeline, after int64, text string, names []string) bool {
	plain := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	return slices.ContainsFunc(tl.Entries, func(e Entry) bool {
		return e.Role == "operator" && e.Input > after && plain(e.Text) == plain(text) && sameShots(e.Shots, names)
	})
}

func sameShots(shots []Shot, names []string) bool {
	if len(shots) != len(names) {
		return false
	}
	want := make(map[string]int, len(names))
	for _, name := range names {
		want[name]++
	}
	for _, s := range shots {
		if want[s.Name] == 0 {
			return false
		}
		want[s.Name]--
	}
	return true
}

func (a *App) Send() {
	text := a.Draft
	sentIDs, names := a.readyChips()
	failedIDs := a.failedChips()
	prose := strings.TrimSpace(text) != ""
	if a.Busy || a.Model == nil || a.Fleet.ID == "" || a.unsupervised() || a.attaching() > 0 || !prose && len(names) == 0 {
		return
	}
	body := text
	if !prose {
		body = ""
	}
	a.flushDraft()
	id, ctx, cancel := a.nextLoad()
	post := a.Post
	model, fleet, writer, gen := a.Model, a.Fleet.ID, a.draftWriter(), a.chipGen
	held, recheck := a.unsure[fleet]
	recheck = recheck && held.text == text && len(names) == 0
	if !recheck {
		held = unsureSend{text: text}
	}
	trackable := len(names) == 0
	matchText := prose
	a.Busy = true
	a.DraftErr, a.SendErr = "", ""
	if a.sending == nil {
		a.sending = map[string]int{}
	}
	a.sending[fleet]++
	var seen, baseline *Timeline
	applied := func(sent Sent) {
		a.sending[fleet]--
		delete(a.unsure, fleet)
		if a.Fleet.ID == fleet && a.Draft == text {
			a.Draft, a.draftAt, a.draftRestored = "", time.Time{}, false
		}
		a.sentChips(gen, fleet, sentIDs, failedIDs, names)
		if id != a.loadID {
			return
		}
		a.Busy = false
		if baseline != nil {
			a.takeTimeline(*baseline)
		}
		if !sent.Fresh {
			a.ActionErr = "the message was sent, but the conversation could not be read; refresh to see it"
			a.ActionWarn = true
			return
		}
		a.takeTimeline(sent.Timeline)
	}
	uncleared := func(err error) {
		if id != a.loadID {
			return
		}
		a.DraftErr = "the message was sent, but its stored draft could not be removed"
	}
	status := func(st Status) {
		if id != a.loadID {
			return
		}
		a.setStatus(st)
	}
	failed := func(err error) {
		a.sending[fleet]--
		if trackable {
			if a.unsure == nil {
				a.unsure = map[string]unsureSend{}
			}
			a.unsure[fleet] = held
		}
		if id != a.loadID {
			return
		}
		a.Busy = false
		a.SendErr = friendly(err)
		if seen != nil {
			a.takeTimeline(*seen)
		}
	}
	stale := func(err error) {
		if id != a.loadID {
			return
		}
		a.ActionErr = "the message was sent, but the fleet status could not be read: " + friendly(err)
		a.ActionWarn = true
	}
	fetch := func() {
		read := func() (Timeline, error) {
			tl, err := model.Timeline(ctx, fleet, 0)
			if err == nil {
				seen = &tl
			}
			return tl, err
		}
		deliver := func() (Sent, error) {
			if recheck {
				tl, err := read()
				if err != nil || arrived(tl, held.after, body, names) {
					return Sent{Timeline: tl, Fresh: true}, err
				}
				baseline = &tl
			} else if trackable || matchText {
				tl, err := read()
				if err != nil {
					trackable, matchText = false, false
				} else {
					held.after = lastInput(tl)
					baseline = &tl
				}
			}
			return model.SendMessage(ctx, fleet, body, names)
		}
		sent, err := deliver()
		if err != nil && matchText {
			if tl, rerr := read(); rerr == nil && arrived(tl, held.after, body, names) {
				sent, err = Sent{Timeline: tl, Fresh: true}, nil
			}
		}
		if err != nil {
			cancel()
			if post == nil {
				failed(err)
			} else {
				post(func() { failed(err) })
			}
			return
		}
		if err := writer.ClearIf(fleet, text); err != nil {
			if post == nil {
				uncleared(err)
			} else {
				post(func() { uncleared(err) })
			}
		}
		if post == nil {
			applied(sent)
		} else {
			post(func() { applied(sent) })
		}
		st, serr := model.Status(ctx, fleet)
		cancel()
		if serr != nil {
			if post == nil {
				stale(serr)
			} else {
				post(func() { stale(serr) })
			}
			return
		}
		if post == nil {
			status(st)
		} else {
			post(func() { status(st) })
		}
	}
	if post == nil {
		fetch()
		return
	}
	post(func() {})
	go fetch()
}

func (a *App) Supervise(action string) {
	if a.locked() || a.Model == nil || a.Fleet.ID == "" {
		return
	}
	sup := a.Status.Supervisor
	if sup == nil || !canSupervise(sup, action) {
		return
	}
	model, fleet, ref := a.Model, a.Fleet.ID, sup.Ref
	a.runControl(action, func(ctx context.Context) (Control, error) {
		return model.Supervise(ctx, fleet, action, ref)
	})
}

func (a *App) PressStop() {
	sup := a.Status.Supervisor
	if a.StopArmed && sup != nil && sup.Ref == a.stopRef {
		a.disarmStop()
		a.Supervise("stop")
		return
	}
	a.disarmStop()
	if a.locked() || sup == nil || !canSupervise(sup, "stop") {
		return
	}
	a.StopArmed, a.stopRef = true, sup.Ref
	if a.Clock == nil && a.Post == nil {
		return
	}
	a.stopGen++
	gen := a.stopGen
	disarm := func() {
		if gen == a.stopGen {
			a.StopArmed, a.stopTimer = false, nil
		}
	}
	a.stopTimer = a.clock().After(StopWindow, func() {
		if a.Post != nil {
			a.Post(disarm)
			return
		}
		disarm()
	})
}

// setStatus writes the status a read or a control answered and disarms Stop
// when the supervisor on screen is no longer the one it armed on.
func (a *App) setStatus(st Status) {
	a.Status, a.attnSel = st, false
	a.statusRead, a.recalled = true, false
	if rs := &a.reads[readStatus]; rs.err != "" {
		rs.err, rs.wait = "", retryWait{}
		a.statusBehind = false
		a.Stale = cmp.Or(a.reads[readScreen].err, a.reads[readTasks].err)
	}
	a.settleStart()
	a.sweepAnswers()
	a.nameFleet(st.FleetName)
	a.syncAttention()
	a.observe(a.Fleet.ID, a.signal())
	if a.StopArmed && (st.Supervisor == nil || st.Supervisor.Ref != a.stopRef) {
		a.disarmStop()
	}
}

func (a *App) nameFleet(name string) {
	if name == "" || name == a.Fleet.Name {
		return
	}
	a.Fleet.Name = name
	for i := range a.Fleets {
		if a.Fleets[i].ID == a.Fleet.ID {
			a.Fleets[i].Name = name
		}
	}
}

func (a *App) disarmStop() {
	a.StopArmed = false
	a.stopGen++
	if a.stopTimer != nil {
		a.stopTimer()
		a.stopTimer = nil
	}
}

func (a *App) Press(label string, keys ...string) {
	if a.locked() || a.Model == nil || a.Fleet.ID == "" {
		return
	}
	sup := a.Status.Supervisor
	if sup == nil || !sup.Blocked || sup.Keys == nil || len(keys) == 0 || slices.ContainsFunc(keys, func(k string) bool { return !supervisorKey(k) }) {
		return
	}
	guard, ref := *sup.Keys, sup.Ref
	need := Need{Kind: "blocked", Ref: ref}
	model, fleet := a.Model, a.Fleet.ID
	id, ctx, cancel := a.nextLoad()
	post := a.Post
	a.Busy, a.BusyAction = true, "key:"+strings.Join(keys, " ")
	a.disarmStop()
	sent := sentKeyLabel(label)
	applied := func(c Control) {
		if id != a.loadID {
			return
		}
		a.Busy, a.BusyAction = false, ""
		a.markSent(ref, guard.Digest, sent)
		a.showReceipt(c.Receipt, c.Warn, "key:"+ref+":"+sent)
		if c.Stale {
			return
		}
		a.setStatus(c.Status)
		a.watchDeny()
	}
	failed := func(err error) {
		if id != a.loadID {
			return
		}
		a.Busy, a.BusyAction = false, ""
		if isConflict(err) {
			a.receipt = "the screen moved; nothing was sent"
			a.receiptKey = "key:" + ref
			a.reopenNeed(need)
			a.Reload()
			return
		}
		a.ActionErr = friendly(err)
		a.ActionWarn = false
	}
	fetch := func() {
		st, err := model.PressKeys(ctx, fleet, keys, guard.Revision, guard.Digest, guard.Pressed, ref)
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
			applied(st)
		} else {
			post(func() { applied(st) })
		}
	}
	if post == nil {
		fetch()
		return
	}
	post(func() {})
	go fetch()
}

func isConflict(err error) bool {
	var api *APIError
	return errors.As(err, &api) && api.Status == 409
}

var supervisorControlKeys = []string{"enter", "esc", "up", "down", "1", "2", "3"}

func supervisorKey(key string) bool {
	for _, k := range supervisorControlKeys {
		if k == key {
			return true
		}
	}
	return false
}

func canSupervise(sup *Supervisor, action string) bool {
	switch action {
	case "start":
		return !sup.Live
	case "resume":
		return sup.Resumable
	case "stop", "interrupt":
		return sup.Status == "running"
	case "force":
		return sup.Blocked
	}
	return false
}

func (a *App) runControl(name string, call func(context.Context) (Control, error)) {
	id, ctx, cancel := a.nextLoad()
	post := a.Post
	a.Busy, a.BusyAction = true, name
	a.startErr = ""
	a.disarmStop()
	applied := func(c Control) {
		if id != a.loadID {
			return
		}
		a.Busy, a.BusyAction = false, ""
		a.showReceipt(c.Receipt, c.Warn, "control:"+name)
		if c.Stale {
			a.modelsFor = ""
			a.Reload()
			return
		}
		a.setStatus(c.Status)
		a.watchDeny()
		a.modelsFor = ""
		a.syncModels()
	}
	failed := func(err error) {
		if id != a.loadID {
			return
		}
		a.Busy, a.BusyAction = false, ""
		a.ActionErr = friendly(err)
		a.ActionWarn = false
		if name == "start" {
			a.startFailed()
		}
	}
	fetch := func() {
		st, err := call(ctx)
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
			applied(st)
		} else {
			post(func() { applied(st) })
		}
	}
	if post == nil {
		fetch()
		return
	}
	post(func() {})
	go fetch()
}

func (a *App) drafts() Drafts {
	return Drafts{Dir: a.DraftDir}
}

func (a *App) draftWriter() *draftWriter {
	if a.writer == nil {
		a.writer = newDraftWriter(a.drafts(), a.draftSaved, a.Post == nil)
	}
	return a.writer
}

func (a *App) saveDraft() {
	if a.Fleet.ID == "" {
		return
	}
	a.attachNote = ""
	if a.Draft == "" {
		a.draftAt, a.draftRestored = time.Time{}, false
	}
	if a.Post == nil {
		a.draftWriter().Save(a.Fleet.ID, a.Draft)
		return
	}
	a.draftGen++
	gen, fleet, text := a.draftGen, a.Fleet.ID, a.Draft
	a.draftFleet, a.draftText = fleet, text
	if a.draftTimer != nil {
		a.draftTimer()
	}
	a.draftTimer = a.clock().After(draftDelay, func() {
		post := a.Post
		if post == nil {
			return
		}
		post(func() { a.landDraft(gen) })
	})
}

func (a *App) landDraft(gen int) {
	if gen != a.draftGen {
		return
	}
	a.draftTimer = nil
	fleet, text := a.draftFleet, a.draftText
	a.draftFleet, a.draftText = "", ""
	if fleet != "" {
		a.draftWriter().Save(fleet, text)
	}
}

func (a *App) flushDraft() {
	if a.draftTimer != nil {
		a.draftTimer()
		a.draftTimer = nil
	}
	if a.draftFleet == "" {
		return
	}
	a.draftGen++
	fleet, text := a.draftFleet, a.draftText
	a.draftFleet, a.draftText = "", ""
	a.draftWriter().Save(fleet, text)
}

// FlushDrafts writes the draft still waiting for its quiet moment and waits
// until every queued draft write has run.
func (a *App) FlushDrafts() {
	a.flushDraft()
	a.keepAnswer()
	if a.writer != nil {
		a.writer.Flush()
	}
}

func (a *App) draftSaved(k draftKey, text string, err error) {
	fleet := k.fleet
	if k.ref != "" {
		if err == nil {
			return
		}
		why := draftNotSaved
		if errors.Is(err, errAnswerTooLong) {
			why = draftTooLong
		}
		if a.Post != nil {
			a.Post(func() { a.answerNotSaved(answerKey(k.fleet, k.ref), why) })
			return
		}
		a.answerNotSaved(answerKey(k.fleet, k.ref), why)
		return
	}
	if a.Post != nil {
		a.Post(func() { a.applyDraftSave(fleet, text) })
		return
	}
	a.applyDraftSave(fleet, text)
}

func (a *App) applyDraftSave(fleet, text string) {
	if fleet != a.Fleet.ID {
		return
	}
	if u, ok := a.draftWriter().unsaved(fleet); ok {
		if a.Draft == u.text {
			a.DraftErr = draftNotSaved
			a.draftAt = time.Time{}
		}
		return
	}
	a.DraftErr = ""
	if a.Draft == "" {
		a.draftAt, a.draftRestored = time.Time{}, false
		return
	}
	if a.Draft == text {
		a.draftAt, a.draftRestored = a.now(), false
	}
}

func (a *App) Reload() {
	if a.Model == nil || a.Fleet.ID == "" {
		return
	}
	id, ctx, cancel := a.nextLoad()
	a.setErr("")
	post := a.Post
	if post == nil {
		a.Loading = false
		l := fetch(a.Model, ctx, a.Fleet.ID, a.Screen, a.Ref)
		cancel()
		a.apply(l)
		a.reloadDoc()
		return
	}
	a.Loading = true
	post(func() {})
	model, fleet, screen, ref := a.Model, a.Fleet.ID, a.Screen, a.Ref
	go func() {
		l := fetch(model, ctx, fleet, screen, ref)
		cancel()
		post(func() {
			if id != a.loadID {
				return
			}
			a.Loading = false
			a.apply(l)
		})
	}()
	a.reloadDoc()
}

func (a *App) nextLoad() (int, context.Context, context.CancelFunc) {
	if a.cancel != nil {
		a.cancel()
	}
	ctx, cancel := context.WithCancel(a.Context)
	a.cancel = cancel
	a.loadID++
	if a.Loading {
		for i := range a.reads {
			a.reads[i].fresh = true
		}
	}
	a.Loading = false
	a.Busy = false
	a.BusyAction = ""
	a.ackRef = ""
	a.ActionErr = ""
	a.ActionWarn = false
	a.OpenErr = ""
	return a.loadID, ctx, cancel
}

func (a *App) invalidate() {
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	if a.stop != nil {
		a.stop()
		a.stop = nil
	}
	a.loadID++
}

func (a *App) clock() Clock {
	if a.Clock != nil {
		return a.Clock
	}
	return wallClock{}
}

func (a *App) pollTimeout() time.Duration {
	if a.PollTimeout > 0 {
		return a.PollTimeout
	}
	return 5 * time.Second
}

func (a *App) pollDelay() time.Duration {
	d := FocusedRefresh
	if a.Unfocused {
		d = UnfocusedRefresh
	}
	return d
}

// resetPoll cancels the armed tick and the request in flight, and forgets
// the backoff; the next loop starts clean for the fleet just selected.
func (a *App) resetPoll() {
	a.pollGen++
	a.tickGen++
	if a.pollTimer != nil {
		a.pollTimer()
		a.pollTimer = nil
	}
	if a.pollCancel != nil {
		a.pollCancel()
		a.pollCancel = nil
	}
	a.pollBusy = false
	a.reads, a.pollSkipped = [4]readState{{fresh: true}, {fresh: true}, {fresh: true}, {fresh: true}}, [4]bool{}
	a.pollStatus, a.pollScreenFor, a.pollScreenCursor, a.pollTimeline = "", "", "", ""
	a.pollTasks = ""
	a.Stale = ""
}

func (a *App) armPoll() {
	a.tickGen++
	if a.pollTimer != nil {
		a.pollTimer()
		a.pollTimer = nil
	}
	if !a.polling || a.closed || a.Minimized || a.pollBusy || a.Model == nil || a.Fleet.ID == "" || (a.Clock == nil && a.Post == nil) {
		return
	}
	gen, tick := a.pollGen, a.tickGen
	a.pollTimer = a.clock().After(a.pollDelay(), func() { a.pollAt(gen, tick) })
}

func (a *App) pollAt(gen, tick int) {
	if post := a.Post; post != nil {
		post(func() { a.pollOnce(gen, tick) })
		return
	}
	a.pollOnce(gen, tick)
}

func (a *App) pollOnce(gen, tick int) {
	if gen != a.pollGen || tick != a.tickGen || a.closed || a.pollBusy || a.Model == nil || a.Fleet.ID == "" {
		return
	}
	if a.Busy || a.Loading {
		a.armPoll()
		return
	}
	model, fleet, screen, ref := a.Model, a.Fleet.ID, a.Screen, a.Ref
	load := a.loadID
	key := pollScreenID(screen, ref)
	since := PollCursors{Worker: !a.Status.Screens && slices.ContainsFunc(a.Status.Needs.Items, func(n Need) bool { return n.Kind == "worker" })}
	cursors := [4]*ReadCursor{&since.Status, &since.Screen, &since.Timeline, &since.Tasks}
	held := [4]string{a.pollStatus, "", a.pollTimeline, a.pollTasks}
	if a.pollScreenFor == key {
		held[readScreen] = a.pollScreenCursor
	}
	for i, rc := range cursors {
		rs := &a.reads[i]
		if i == readTasks && screen == BoardScreen {
			a.pollSkipped[i] = true
			continue
		}
		a.pollSkipped[i] = a.waiting(rs.wait)
		switch {
		case a.pollSkipped[i]:
			rc.Skip = true
		case rs.fresh, !a.tasksRead && (i == readTasks || i == readScreen && screen == BoardScreen):
			rc.Fresh = true
		case i == readStatus && since.Worker:
		default:
			rc.Since = held[i]
		}
	}
	if screen == AlertsScreen && a.al.old {
		since.Screen.Skip = true
		a.pollSkipped[readScreen] = true
	}
	if a.pollSkipped == [4]bool{true, true, true, true} {
		a.armPoll()
		return
	}
	ctx := a.Context
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, a.pollTimeout())
	a.pollCancel, a.pollBusy = cancel, true
	post := a.Post
	fetch := func() {
		p, err := model.Poll(ctx, fleet, screen, ref, since)
		cancel()
		if post == nil {
			a.polled(gen, load, fleet, screen, ref, key, p, err)
			return
		}
		post(func() { a.polled(gen, load, fleet, screen, ref, key, p, err) })
	}
	if post == nil {
		fetch()
		return
	}
	go fetch()
}

func pollScreenID(screen Screen, ref string) string {
	return fmt.Sprintf("%d/%s", screen, ref)
}

func (a *App) polled(gen, load int, fleet string, screen Screen, ref, key string, p Poll, err error) {
	if gen != a.pollGen || a.closed {
		return
	}
	a.pollBusy, a.pollCancel = false, nil
	if load != a.loadID {
		a.armPoll()
		return
	}
	if errors.Is(err, context.Canceled) {
		return
	}
	errs := [4]error{p.StatusErr, p.ScreenErr, p.TimelineErr, p.TasksErr}
	read := [4]bool{p.StatusRead, p.ScreenRead, p.TimelineRead, p.TasksRead}
	for i := range a.reads {
		switch {
		case read[i]:
			a.reads[i] = readState{}
		case a.pollSkipped[i]:
		case errs[i] != nil || err != nil:
			e := errs[i]
			if e == nil {
				e = err
			}
			a.failRead(i, e)
		}
	}
	if screen == BoardScreen && p.ScreenRead {
		a.reads[readTasks] = readState{}
	}
	tasks := readTasks
	if screen == BoardScreen {
		tasks = readScreen
	}
	switch {
	case read[tasks]:
		a.tasksErr = ""
	case !a.pollSkipped[tasks] && (errs[tasks] != nil || err != nil):
		a.tasksErr = a.reads[tasks].err
	}
	a.statusBehind = a.reads[readStatus].err != ""
	a.Stale = a.reads[readStatus].err
	if a.Stale == "" {
		a.Stale = a.reads[readScreen].err
	}
	if a.Stale == "" {
		a.Stale = a.reads[readTasks].err
	}
	statusFresh, tasksFresh, screenFresh := false, false, false
	moved := false
	if a.Fleet.ID == fleet && p.StatusFresh {
		moved = p.StatusCursor == "" || p.StatusCursor != a.pollStatus
		a.setStatus(p.Status)
		a.pollStatus, statusFresh = p.StatusCursor, true
		a.reconcileAcked()
		a.watchDeny()
		a.syncModels()
	}
	if a.Fleet.ID == fleet && a.Screen == TasksScreen {
		if a.projectsFor == "" {
			a.retryProjects()
		}
		switch {
		case p.StatusFresh && moved:
			a.refreshTaskSearch()
		case a.searchStale:
			a.retryStaleSearch()
		}
	}
	if a.Fleet.ID == fleet && a.Screen == PhoneScreen {
		a.pollPhone()
	}
	if a.Fleet.ID == fleet && a.Screen == SkillsScreen {
		a.pollSecrets()
	}
	if a.Fleet.ID == fleet && a.Screen == AccountsScreen {
		a.pollAccounts()
		a.pollLogins()
	}
	if a.Fleet.ID == fleet {
		a.watchSignIn()
	}
	if a.Fleet.ID == fleet && a.Screen == HistoryScreen {
		if p.TimelineErr != nil && a.hi.loaded && a.hi.stale == "" {
			a.historyFailed(p.TimelineErr)
		}
		a.pollHistory(p.StatusFresh && moved || p.TimelineFresh)
	}
	if a.Fleet.ID == fleet && p.TasksFresh {
		a.Tasks, a.pollTasks, a.tasksRead = p.Tasks, p.TasksCursor, true
		tasksFresh = true
	}
	a.resolveTab(tasksFresh)
	if a.Fleet.ID == fleet && p.TimelineFresh {
		a.takeTimeline(p.Timeline)
		a.pollTimeline = p.TimelineCursor
	}
	if a.Fleet.ID == fleet {
		a.TimelineErr = a.reads[readTimeline].err
	}
	if a.Fleet.ID == fleet && a.Screen == screen && a.Ref == ref && p.ScreenFresh {
		a.setScreen(screen, key, &p)
		screenFresh = true
	}
	if a.Fleet.ID == fleet && a.Screen == screen && a.Ref == ref && p.ScreenRead && !p.ScreenFresh &&
		a.pageTargetOK && a.pageTargetNeed == pageTargetOwed && a.pageReport != "" {
		if a.pageTargetFailGen != a.pageTargetGen || !a.waiting(a.pageTargetWait) {
			a.pageTargetNeed = pageTargetOwedAfterLoad
			a.refreshPageReport(a.pageReport)
		}
	}
	if (a.errStatus || a.errScreen) && (!a.errStatus || statusFresh) && (!a.errScreen || screenFresh) {
		a.setErr("")
	}
	if a.Screen == DocScreen && a.doc.lost != "" && p.StatusRead && a.docCancel == nil && !a.waiting(a.doc.wait) {
		a.reloadDoc()
	}
	if p.StatusRead {
		a.checkDoc()
	}
	a.syncAttention()
	a.armPoll()
}

func (a *App) pageErr() string {
	if a.Loading {
		return ""
	}
	return cmp.Or(a.Err, a.reads[readScreen].err, a.reads[readStatus].err)
}

func (a *App) failRead(i int, err error) {
	rs := &a.reads[i]
	rs.err = friendly(err)
	a.backOff(&rs.wait)
}

func (a *App) backOff(w *retryWait) {
	w.fails++
	w.until = a.now().Add(min(a.pollDelay()<<min(w.fails, 16), maxRefreshBackoff))
}

func (a *App) waiting(w retryWait) bool {
	return a.now().Before(w.until)
}

func (a *App) setScreen(screen Screen, key string, p *Poll) {
	switch screen {
	case BoardScreen:
		a.Tasks, a.tasksRead = p.Tasks, true
	case TaskScreen:
		if a.Task.Task.Ref == p.Task.Task.Ref && ackedBetween(a.Task.Reports, p.Task.Reports) && a.typingIn == typingNowhere && !a.modelOpen {
			a.viewerFocus = true
		}
		a.applyTask(p.Task)
	case AttemptScreen:
		a.Attempt = p.Attempt
	case DecisionScreen:
		a.Decision = p.Decision
	case AlertsScreen:
		a.Alerts, a.al.loaded = p.Alerts, true
	}
	a.pollScreenFor, a.pollScreenCursor = key, p.ScreenCursor
}

// ackedBetween reports whether a report that was unread in have is read in
// next: its Mark read button is gone from the page.
func ackedBetween(have, next []Report) bool {
	was := make(map[string]bool, len(have))
	for _, r := range have {
		was[r.Ref] = r.AckedAt != ""
	}
	for _, r := range next {
		if r.AckedAt != "" && !was[r.Ref] {
			return true
		}
	}
	return false
}

func (a *App) takeTimeline(tl Timeline) {
	next := mergeTimeline(a.Timeline, tl)
	if a.away() {
		a.latestNew += newSupervisorReplies(a.Timeline, next)
	} else {
		a.latestNew = 0
	}
	a.timelineRead = true
	a.Timeline = next
}

func mergeTimeline(have, next Timeline) Timeline {
	if have.Older >= next.Older {
		return next
	}
	oldest := ""
	seen := map[string]bool{}
	for _, entry := range next.Entries {
		seen[entryKey(entry)] = true
		if entry.At != "" && (oldest == "" || entry.At < oldest) {
			oldest = entry.At
		}
	}
	if oldest == "" || !slices.ContainsFunc(have.Entries, func(e Entry) bool { return seen[entryKey(e)] }) {
		return next
	}
	held := false
	for _, entry := range have.Entries {
		if !seen[entryKey(entry)] && entry.At != "" && entry.At <= oldest {
			next.Entries = append(next.Entries, entry)
			held = true
		}
	}
	if held {
		next.Older = have.Older
	}
	return next
}

func entryKey(e Entry) string {
	switch {
	case e.Key != "":
		return e.Key
	case e.Input != 0:
		return fmt.Sprintf("i%d", e.Input)
	}
	return fmt.Sprintf("%s/%s/%s", e.Role, e.At, e.Text)
}

func (a *App) nameTimeout() time.Duration {
	if a.NameTimeout > 0 {
		return a.NameTimeout
	}
	return 2 * time.Second
}

func discover(connect func() (ReadModel, error), ctx context.Context, wait time.Duration) found {
	m, err := connect()
	if err != nil {
		return found{Err: err, Offline: errors.Is(err, ErrNoBoard)}
	}
	fleets := m.Fleets()
	f := found{Model: m, Fleets: fleets}
	names := map[string]string{}
	for i := range fleets {
		if ctx.Err() != nil {
			break
		}
		lookup, cancel := context.WithTimeout(ctx, wait)
		name, err := m.Name(lookup, fleets[i].ID)
		cancel()
		switch {
		case err == nil && name != "":
			fleets[i].Name = name
			names[fleets[i].ID] = name
		case fleets[i].Host != "":
		case isAuth(err):
			f.Auth = true
		case isOffline(err):
			f.Offline = true
		}
	}
	if n, ok := m.(interface{ LearnNames(map[string]string) }); ok {
		n.LearnNames(names)
	}
	return f
}

func isAuth(err error) bool {
	var api *APIError
	return errors.As(err, &api) && api.Status == http.StatusUnauthorized
}

func isOffline(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var api *APIError
	return !errors.As(err, &api)
}

type loaded struct {
	Screen   Screen
	StatusOK bool
	Auth     bool
	Status   Status
	Timeline Timeline
	Tasks    Tasks
	Task     TaskDetail
	Attempt  AttemptDetail
	Decision DecisionDetail
	Alerts   AlertsData
	AlertsOK bool
	Old      bool
	Err      string

	TimelineOK  bool
	TimelineErr string
	TasksOK     bool
	TasksErr    string
}

func fetch(model ReadModel, ctx context.Context, fleet string, screen Screen, ref string) loaded {
	l := loaded{Screen: screen}
	if screen == AlertsScreen {
		l.Old = alertsOld(ctx, model, fleet)
	}
	st, err := model.Status(ctx, fleet)
	if err != nil {
		if ctx.Err() == nil {
			l.Err, l.Auth = friendly(err), isAuth(err)
		}
		return l
	}
	l.StatusOK, l.Status = true, st
	if ctx.Err() != nil {
		return l
	}
	var tasksErr error
	l.Tasks, tasksErr = model.Tasks(ctx, fleet, true)
	l.TasksOK = tasksErr == nil
	if tasksErr != nil && ctx.Err() == nil {
		l.TasksErr = friendly(tasksErr)
		if screen == BoardScreen {
			l.Err = l.TasksErr
		}
	}
	switch screen {
	case TaskScreen:
		l.Task, err = model.Task(ctx, fleet, ref)
	case AttemptScreen:
		l.Attempt, err = model.Attempt(ctx, fleet, ref)
	case DecisionScreen:
		l.Decision, err = model.Decision(ctx, fleet, ref)
	case AlertsScreen:
		if !l.Old {
			l.Alerts, err = model.Alerts(ctx, fleet)
			l.AlertsOK = err == nil
		}
	}
	if err != nil && ctx.Err() == nil {
		l.Err = friendly(err)
	}
	if ctx.Err() != nil {
		return l
	}
	tl, err := model.Timeline(ctx, fleet, 0)
	if err != nil {
		l.TimelineErr = friendly(err)
		return l
	}
	l.Timeline, l.TimelineOK = tl, true
	return l
}

func (a *App) apply(l loaded) {
	defer a.syncAttention()
	a.Err, a.errStatus, a.errScreen = l.Err, l.Err != "" && !l.StatusOK, l.Err != "" && l.StatusOK
	a.auth = l.Auth
	a.statusBehind = !l.StatusOK
	a.TimelineErr = l.TimelineErr
	a.Stale, a.reads = cmp.Or(l.Err, l.TasksErr), [4]readState{}
	if l.TasksOK || l.TasksErr != "" {
		a.tasksErr = l.TasksErr
	}
	for i := range a.reads {
		a.reads[i].fresh = l.Err != "" || i == readTimeline && l.TimelineErr != ""
	}
	if l.Screen == AlertsScreen {
		a.al.old = l.Old
	}
	if !l.StatusOK {
		return
	}
	a.setStatus(l.Status)
	a.reconcileAcked()
	a.watchDeny()
	a.syncModels()
	a.timelineRead = a.timelineRead || l.TimelineOK
	switch {
	case l.TimelineOK && len(a.Timeline.Entries) == 0:
		a.Timeline = l.Timeline
	case l.TimelineOK:
		a.Timeline = mergeTimeline(a.Timeline, l.Timeline)
	}
	switch l.Screen {
	case TaskScreen:
		a.applyTask(l.Task)
	case AttemptScreen:
		a.Attempt = l.Attempt
	case DecisionScreen:
		a.Decision = l.Decision
	case AlertsScreen:
		if l.AlertsOK {
			a.Alerts, a.al.loaded = l.Alerts, true
		}
	}
	if l.TasksOK {
		a.Tasks, a.tasksRead = l.Tasks, true
	}
	a.resolveTab(l.TasksOK)
}

func (a *App) setErr(msg string) {
	a.Err, a.errStatus, a.errScreen = msg, false, false
}

func friendly(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "the board did not answer in time"
	}
	var api *APIError
	if errors.As(err, &api) {
		switch api.Status {
		case 401:
			return "the board did not accept this fleet's token; stop the board with `hand board stop`, then start it again with `hand board start`"
		case 403:
			if api.Code == "csrf_required" || api.Remote {
				return api.Message
			}
			return "the board's API answers only on its loopback address"
		}
		return api.Message
	}
	return err.Error()
}
