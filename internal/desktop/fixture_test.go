package desktop_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/atqamz/hand/internal/desktop"
)

const (
	fleetID  = "f00000000e0aa"
	secondID = "f00000000e00d"
)

type fixture struct {
	skills         desktop.Skills
	skillsErr      error
	skillsRun      desktop.SkillsRun
	skillsRunErr   error
	skillsOnRun    func(verb string, req desktop.SkillsRequest)
	skillsReads    int
	skillsGate     chan struct{}
	skillsEntered  chan struct{}
	skillsLog      []skillsCall
	sec            secretFake
	acc            accountFake
	li             loginFake
	si             signInFake
	loginLog       []desktop.LoginChange
	loginErr       error
	loginWarn      string
	loginUnread    bool
	gc             desktop.GC
	gcErr          error
	gcConflict     bool
	gcUnread       bool
	gcGate         chan struct{}
	gcEntered      chan struct{}
	gcLog          []desktop.GCRequest
	fleets         []desktop.Fleet
	status         map[string]desktop.Status
	timeline       map[string]desktop.Timeline
	older          map[string]desktop.Timeline
	olderErr       error
	tasks          map[string]desktop.Tasks
	search         map[desktop.TaskSearchQuery]desktop.TaskSearch
	searchErr      error
	searchBlock    chan struct{}
	searchEntered  chan desktop.TaskSearchQuery
	projects       map[string]desktop.Projects
	projectsErr    error
	task           map[string]desktop.TaskDetail
	taskExtra      map[string]desktop.TaskDetail
	attempt        map[string]desktop.AttemptDetail
	attemptRefs    map[string]desktop.AttemptDetail
	attemptErr     error
	decision       map[string]desktop.DecisionDetail
	extra          map[string]desktop.DecisionDetail
	report         map[string]desktop.ReportDetail
	fail           error
	action         error
	actionLands    bool
	actionShots    *[]string
	actionReply    string
	taskErr        error
	tasksErr       error
	keepNeeds      bool
	actionBlock    chan struct{}
	headBlock      map[string]chan struct{}
	headEntered    chan string
	headGone       map[string]bool
	actionEntered  chan struct{}
	choice         string
	choices        []string
	answerNote     string
	answerFiles    []string
	sentText       string
	sentFiles      []string
	controlStatus  *desktop.Status
	controlStale   bool
	controlRef     string
	keyStatus      *desktop.Status
	keyStale       bool
	keyRef         string
	keys           []string
	keyRevision    int64
	keyDigest      string
	keyAfter       int64
	attemptKey     string
	attemptKeyRef  string
	attemptKeyRev  int64
	attemptKeyAft  int64
	attemptScreen  string
	attemptKeyErr  error
	cleanRef       string
	cleanDiscard   bool
	cleanDigest    string
	cleanErr       error
	stale          bool
	stall          string
	stallOnce      bool
	nameIn         chan struct{}
	nameOut        chan error
	block          chan struct{}
	entered        chan struct{}
	attemptIn      chan chan error
	decisionIn     chan chan error
	pollBlock      chan struct{}
	pollEntered    chan struct{}
	pollExited     chan struct{}
	pollDone       chan struct{}
	pollErr        error
	statusErr      error
	statusSame     bool
	screenErr      error
	pollScreen     desktop.Screen
	pollRef        string
	mu             sync.Mutex
	calls          map[string]int
	accepted       bool
	warn           string
	receipt        string
	dropReceipt    bool
	models         map[string]desktop.Models
	modelsErr      error
	modelsBlock    chan struct{}
	modelsBlockFor string
	modelsEntered  chan struct{}
	startHarness   string
	startModel     string
	startEffort    string
	startAccount   string
	switchReq      desktop.Switch
	refreshWith    string
	refreshErr     error
	refreshStale   bool
	docs           map[string]desktop.Doc
	docLines       map[string][]string
	docBytes       map[string][]byte
	docErr         map[string]error
	rawHeld        string
	rawGate        chan struct{}
	docWindowSize  int
	linesServed    int
	inbox          map[string][]byte
	inboxGets      []string
	uploaded       []string
	uploadErr      error
	uploadBlock    chan struct{}
	uploadedTo     []string
	uploadEntered  chan struct{}
	attnErr        error
	fleetsAll      []desktop.Fleet
	attnGone       map[string]bool
	attnNeeds      map[string]desktop.Needs
	attnBlock      chan struct{}
	attnEntered    chan struct{}
	features       []string
	alerts         desktop.AlertsData
	alertsErr      error
	alertsReads    int
	featuresErr    error
	linkTable      map[string]desktop.Link
	linksErr       error
	linkReqs       [][]string
	linkOnly       string
	linksGate      chan struct{}
	linksEntered   chan struct{}
	linksTrim      int
}

func (f *fixture) Attention(ctx context.Context) ([]desktop.FleetSignal, error) {
	f.note("attention")
	if f.attnBlock != nil {
		f.attnEntered <- struct{}{}
		<-f.attnBlock
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.attnErr != nil {
		return nil, f.attnErr
	}
	var out []desktop.FleetSignal
	for _, fleet := range f.fleets {
		n := f.status[fleet.ID].Needs
		if o, ok := f.attnNeeds[fleet.ID]; ok {
			n = o
		}
		out = append(out, desktop.FleetSignal{Fleet: fleet.ID, Signal: desktop.Signal{
			OK: !f.attnGone[fleet.ID], Waiting: n.Waiting, Worst: n.Worst, WorstWord: n.WorstWord,
		}})
	}
	return out, nil
}

func (f *fixture) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[name]
}

func (f *fixture) note(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[name]++
}

func (f *fixture) Fleets() []desktop.Fleet { return append([]desktop.Fleet(nil), f.fleets...) }

func (f *fixture) Name(ctx context.Context, id string) (string, error) {
	f.note("name:" + id)
	if f.fail != nil {
		return "", f.fail
	}
	f.mu.Lock()
	stalled := f.stall == id
	if stalled && f.stallOnce {
		f.stall = ""
	}
	f.mu.Unlock()
	if stalled {
		if f.nameIn != nil {
			f.nameIn <- struct{}{}
		}
		<-ctx.Done()
		if f.nameOut != nil {
			f.nameOut <- ctx.Err()
		}
		return "", ctx.Err()
	}
	for _, fleet := range f.fleets {
		if fleet.ID == id {
			return fleet.Name, nil
		}
	}
	return "", errors.New("no such fleet")
}

func (f *fixture) Status(ctx context.Context, id string) (desktop.Status, error) {
	f.note("status:" + id)
	if f.block != nil {
		if f.entered != nil {
			f.entered <- struct{}{}
		}
		<-f.block
	}
	if f.fail != nil {
		return desktop.Status{}, f.fail
	}
	return f.status[id], nil
}

func (f *fixture) Timeline(ctx context.Context, id string, before int) (desktop.Timeline, error) {
	if f.fail != nil {
		return desktop.Timeline{}, f.fail
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if before > 0 {
		return f.older[id], f.olderErr
	}
	return f.timeline[id], nil
}

func (f *fixture) Tasks(ctx context.Context, id string, all bool) (desktop.Tasks, error) {
	f.note("tasks")
	if f.fail != nil {
		return desktop.Tasks{}, f.fail
	}
	if f.tasksErr != nil {
		return desktop.Tasks{}, f.tasksErr
	}
	return f.tasks[id], nil
}

func (f *fixture) TaskSearch(ctx context.Context, id string, q desktop.TaskSearchQuery) (desktop.TaskSearch, error) {
	f.note("search")
	if f.searchBlock != nil {
		if f.searchEntered != nil {
			f.searchEntered <- q
		}
		select {
		case <-f.searchBlock:
		case <-ctx.Done():
			return desktop.TaskSearch{}, ctx.Err()
		}
	}
	if f.searchErr != nil {
		return desktop.TaskSearch{}, f.searchErr
	}
	f.mu.Lock()
	s, ok := f.search[q]
	f.mu.Unlock()
	if ok {
		return s, nil
	}
	echo := desktop.TaskSearch{Q: q.Q, Status: q.Status, Project: q.Project, Since: q.Since, Until: q.Until, Page: q.Page, PageSize: 50}
	return echo, nil
}

func (f *fixture) Projects(ctx context.Context, id string) (desktop.Projects, error) {
	f.note("projects:" + id)
	if f.projectsErr != nil {
		return desktop.Projects{}, f.projectsErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.projects[id], nil
}

func (f *fixture) Task(ctx context.Context, id, ref string) (desktop.TaskDetail, error) {
	if f.fail != nil {
		return desktop.TaskDetail{}, f.fail
	}
	if f.taskErr != nil {
		return desktop.TaskDetail{}, f.taskErr
	}
	if d, ok := f.taskExtra[ref]; ok {
		return d, nil
	}
	d, ok := f.task[id]
	if !ok || (ref != "" && d.Task.Ref != ref) {
		return desktop.TaskDetail{}, &desktop.APIError{Status: 404, Code: "not_found", Message: "not found: task " + ref}
	}
	return d, nil
}

func (f *fixture) Attempt(ctx context.Context, id, ref string) (desktop.AttemptDetail, error) {
	f.note("attempt:" + ref)
	if f.attemptIn != nil {
		ch := make(chan error, 1)
		f.attemptIn <- ch
		if err := <-ch; err != nil {
			return desktop.AttemptDetail{}, err
		}
	}
	if f.attemptErr != nil {
		return desktop.AttemptDetail{}, f.attemptErr
	}
	if f.fail != nil {
		return desktop.AttemptDetail{}, f.fail
	}
	if d, ok := f.attemptRefs[ref]; ok {
		return d, nil
	}
	d, ok := f.attempt[id]
	if !ok || (ref != "" && d.Attempt.Ref != ref) {
		return desktop.AttemptDetail{}, &desktop.APIError{Status: 404, Code: "not_found", Message: "not found: attempt " + ref}
	}
	return d, nil
}

func (f *fixture) Decision(ctx context.Context, id, ref string) (desktop.DecisionDetail, error) {
	if f.decisionIn != nil {
		ch := make(chan error, 1)
		f.decisionIn <- ch
		if err := <-ch; err != nil {
			return desktop.DecisionDetail{}, err
		}
	}
	if f.fail != nil {
		return desktop.DecisionDetail{}, f.fail
	}
	if d, ok := f.extra[ref]; ok {
		return d, nil
	}
	d, ok := f.decision[id]
	if !ok || (ref != "" && d.Decision.Ref != ref) {
		return desktop.DecisionDetail{}, &desktop.APIError{Status: 404, Code: "not_found", Message: "not found: decision " + ref}
	}
	return d, nil
}

func (f *fixture) Report(ctx context.Context, id, ref string) (desktop.ReportDetail, error) {
	f.note("report:" + ref)
	if f.fail != nil {
		return desktop.ReportDetail{}, f.fail
	}
	d, ok := f.report[id]
	if !ok || (ref != "" && d.Report.Ref != ref) {
		return desktop.ReportDetail{}, &desktop.APIError{Status: 404, Code: "not_found", Message: "not found: report " + ref}
	}
	return d, nil
}

func (f *fixture) Poll(ctx context.Context, id string, screen desktop.Screen, ref string, since desktop.PollCursors) (desktop.Poll, error) {
	f.note("poll:" + id)
	f.mu.Lock()
	f.pollScreen, f.pollRef = screen, ref
	f.mu.Unlock()
	if f.pollBlock != nil {
		if f.pollEntered != nil {
			f.pollEntered <- struct{}{}
		}
		select {
		case <-f.pollBlock:
			if f.pollDone != nil {
				f.pollDone <- struct{}{}
			}
		case <-ctx.Done():
			if f.pollExited != nil {
				f.pollExited <- struct{}{}
			}
			return desktop.Poll{}, ctx.Err()
		}
	}
	if f.pollErr != nil {
		return desktop.Poll{}, f.pollErr
	}
	if f.fail != nil {
		return desktop.Poll{}, f.fail
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p := desktop.Poll{StatusFresh: true, StatusRead: true, ScreenRead: f.screenErr == nil, ScreenErr: f.screenErr, Status: f.status[id], TimelineFresh: true, TimelineRead: true, Timeline: f.timeline[id]}
	if screen != desktop.BoardScreen {
		p.TasksFresh, p.TasksRead, p.Tasks = true, true, f.tasks[id]
	}
	switch screen {
	case desktop.BoardScreen:
		p.ScreenFresh, p.Tasks = true, f.tasks[id]
	case desktop.TaskScreen:
		p.ScreenFresh, p.Task = true, f.task[id]
	case desktop.AttemptScreen:
		p.ScreenFresh, p.Attempt = true, f.attempt[id]
	case desktop.DecisionScreen:
		p.ScreenFresh, p.Decision = true, f.decision[id]
	case desktop.AlertsScreen:
		p.ScreenFresh, p.Alerts = true, f.alerts
	}
	switch {
	case f.tasksErr == nil:
	case screen == desktop.BoardScreen:
		p.ScreenRead, p.ScreenErr = false, f.tasksErr
	default:
		p.TasksFresh, p.TasksRead, p.TasksErr = false, false, f.tasksErr
	}
	p.ScreenFresh = p.ScreenFresh && p.ScreenRead
	switch {
	case since.Status.Skip:
		p.StatusFresh, p.StatusRead = false, false
	case f.statusErr != nil:
		p.StatusFresh, p.StatusRead, p.StatusErr = false, false, f.statusErr
	case f.statusSame:
		p.StatusFresh = false
	}
	return p, nil
}

func (f *fixture) stallAction() {
	if f.actionBlock != nil {
		if f.actionEntered != nil {
			f.actionEntered <- struct{}{}
		}
		<-f.actionBlock
	}
}

func (f *fixture) AnswerDecision(ctx context.Context, id, ref, choice string, choices []string, note string, attachments []string) (desktop.Answered, error) {
	f.note("answer:" + ref)
	f.mu.Lock()
	f.choice, f.choices, f.answerNote, f.answerFiles = choice, append([]string(nil), choices...), note, attachments
	receipt := f.receipt
	sup := f.status[id].Supervisor
	warn, drop := f.warn, f.dropReceipt
	f.mu.Unlock()
	receipt = answerReceipt(receipt, ref, sup)
	if drop {
		receipt = ""
	}
	f.stallAction()
	if f.action != nil {
		return desktop.Answered{}, f.action
	}
	if f.accepted {
		return desktop.Answered{Warn: warn, Receipt: receipt}, nil
	}
	d, ok := f.decision[id]
	if !ok || (ref != "" && d.Decision.Ref != ref) {
		return desktop.Answered{}, &desktop.APIError{Status: 404, Code: "not_found", Message: "not found: decision " + ref}
	}
	first := choice
	if len(choices) > 0 {
		first = strings.Join(choices, "; ")
	}
	d.Decision.Status = "answered"
	d.Decision.Pill = "passing"
	d.Decision.Answer = strings.TrimSpace(first + "\n\n" + note)
	d.Decision.AnsweredBy = "operator (desktop)"
	d.Decision.ClosedAt = "2026-11-01T05:00:00Z"
	f.decision[id] = d
	f.dropNeed(id, d.Decision.Ref)
	return desktop.Answered{DecisionDetail: d, Warn: warn, Receipt: receipt}, nil
}

func answerReceipt(override, ref string, sup *desktop.Supervisor) string {
	if override != "" {
		return override
	}
	if sup != nil && sup.Status == "running" {
		return ref + " answered · " + sup.Ref + " reads it now"
	}
	return ref + " answered · no supervisor is running; it waits"
}

func (f *fixture) AckReport(ctx context.Context, id, ref string) (desktop.Acked, error) {
	f.note("ack:" + ref)
	f.mu.Lock()
	receipt := f.receipt
	f.mu.Unlock()
	if receipt == "" {
		receipt = ref + " marked read"
	}
	f.stallAction()
	if f.action != nil {
		return desktop.Acked{}, f.action
	}
	if f.accepted {
		return desktop.Acked{Warn: f.warn, Receipt: receipt}, nil
	}
	d, ok := f.report[id]
	if !ok || (ref != "" && d.Report.Ref != ref) {
		return desktop.Acked{}, &desktop.APIError{Status: 404, Code: "not_found", Message: "not found: report " + ref}
	}
	d.Report.AckedAt = "2026-11-01T05:00:00Z"
	d.Report.AckedBy = "operator (desktop)"
	f.report[id] = d
	f.dropNeed(id, d.Report.Ref)
	return desktop.Acked{ReportDetail: d, Warn: f.warn, Receipt: receipt}, nil
}

func (f *fixture) SendMessage(ctx context.Context, id, text string, attachments []string) (desktop.Sent, error) {
	f.note("send:" + id)
	f.mu.Lock()
	f.sentText, f.sentFiles = text, append([]string(nil), attachments...)
	f.mu.Unlock()
	f.stallAction()
	if f.action != nil {
		if f.actionLands {
			f.mu.Lock()
			tl := f.timeline[id]
			next := int64(0)
			for _, e := range tl.Entries {
				if e.Role == "operator" {
					next = max(next, e.Input)
				}
			}
			shotNames := attachments
			if f.actionShots != nil {
				shotNames = *f.actionShots
			}
			shots := make([]desktop.Shot, len(shotNames))
			for i, name := range shotNames {
				shots[i] = desktop.Shot{N: i + 1, Name: name, Label: name, Kind: "file"}
			}
			entries := []desktop.Entry{{Role: "operator", Text: text, At: "2026-11-01T05:00:00Z", Input: next + 1, Queued: true, Shots: shots}}
			if f.actionReply != "" {
				entries = append(entries, desktop.Entry{Role: "supervisor", At: "2026-11-01T05:00:02Z", Text: f.actionReply})
			}
			tl.Entries = append(entries, tl.Entries...)
			f.timeline[id] = tl
			f.mu.Unlock()
		}
		return desktop.Sent{}, f.action
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	tl := f.timeline[id]
	tl.Entries = append([]desktop.Entry{{Role: "operator", Text: text, At: "2026-11-01T05:00:00Z", Queued: true}}, tl.Entries...)
	f.timeline[id] = tl
	return desktop.Sent{Timeline: tl, Fresh: !f.stale}, nil
}

func (f *fixture) Supervise(ctx context.Context, id, action, ref string) (desktop.Control, error) {
	f.note("control:" + action)
	f.mu.Lock()
	f.controlRef = ref
	override := f.receipt
	sup := f.status[id].Supervisor
	f.mu.Unlock()
	receipt := controlReceipt(override, action, sup)
	f.stallAction()
	if f.action != nil {
		return desktop.Control{}, f.action
	}
	f.mu.Lock()
	if f.controlStatus != nil {
		st := *f.controlStatus
		f.status[id] = st
		f.mu.Unlock()
		return desktop.Control{Status: st, Receipt: receipt, Warn: f.warn}, nil
	}
	st, stale := f.status[id], f.controlStale
	f.mu.Unlock()
	return desktop.Control{Status: st, Stale: stale, Receipt: receipt, Warn: f.warn}, nil
}

func controlReceipt(override, action string, sup *desktop.Supervisor) string {
	if override != "" {
		return override
	}
	name := "s1"
	if sup != nil && sup.Ref != "" {
		name = sup.Ref
	}
	switch action {
	case "stop":
		return name + " stopping"
	case "interrupt":
		return "Interrupt sent to " + name
	case "force":
		return "Typed into " + name
	}
	return "Starting the supervisor…"
}

func (f *fixture) Models(ctx context.Context, id string) (desktop.Models, error) {
	f.note("models:" + id)
	f.mu.Lock()
	block, blockFor := f.modelsBlock, f.modelsBlockFor
	entered := f.modelsEntered
	read := f.models[id]
	f.mu.Unlock()
	if block != nil && blockFor == id {
		if entered != nil {
			entered <- struct{}{}
		}
		<-block
	}
	if f.modelsErr != nil {
		return desktop.Models{}, f.modelsErr
	}
	return read, nil
}

func (f *fixture) StartWith(ctx context.Context, id, harness, model, effort, account string) (desktop.Control, error) {
	f.note("start:" + harness)
	f.mu.Lock()
	f.startHarness, f.startModel, f.startEffort, f.startAccount = harness, model, effort, account
	override := f.receipt
	f.mu.Unlock()
	receipt := override
	if receipt == "" {
		receipt = "Starting the supervisor…"
	}
	f.stallAction()
	if f.action != nil {
		return desktop.Control{}, f.action
	}
	f.mu.Lock()
	if f.controlStatus != nil {
		st := *f.controlStatus
		f.status[id] = st
		f.mu.Unlock()
		return desktop.Control{Status: st, Receipt: receipt, Warn: f.warn}, nil
	}
	st := f.status[id]
	f.mu.Unlock()
	return desktop.Control{Status: st, Receipt: receipt, Warn: f.warn}, nil
}

func (f *fixture) Switch(ctx context.Context, id string, sw desktop.Switch) (desktop.Control, error) {
	f.note("switch")
	f.mu.Lock()
	f.switchReq = sw
	override := f.receipt
	f.mu.Unlock()
	receipt := override
	if receipt == "" {
		switch {
		case sw.Cancel:
			receipt = "Switch canceled"
		case sw.Harness != "":
			receipt = "Switching to " + sw.Harness + "…"
		default:
			receipt = "Switch applied"
		}
	}
	f.stallAction()
	if f.action != nil {
		return desktop.Control{}, f.action
	}
	f.mu.Lock()
	if f.controlStatus != nil {
		st := *f.controlStatus
		f.status[id] = st
		f.mu.Unlock()
		return desktop.Control{Status: st, Receipt: receipt, Warn: f.warn}, nil
	}
	st := f.status[id]
	f.mu.Unlock()
	return desktop.Control{Status: st, Receipt: receipt, Warn: f.warn}, nil
}

func (f *fixture) RefreshModels(ctx context.Context, id, harness string) (desktop.Refreshed, error) {
	f.note("refresh:" + harness)
	f.mu.Lock()
	f.refreshWith = harness
	override := f.receipt
	f.mu.Unlock()
	receipt := override
	if receipt == "" {
		receipt = "Refreshing models…"
	}
	f.stallAction()
	if f.refreshErr != nil {
		return desktop.Refreshed{}, f.refreshErr
	}
	if f.action != nil {
		return desktop.Refreshed{}, f.action
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refreshStale {
		return desktop.Refreshed{Stale: true, Receipt: receipt, Warn: f.warn}, nil
	}
	return desktop.Refreshed{Models: f.models[id], Receipt: receipt, Warn: f.warn}, nil
}

func (f *fixture) PressKeys(ctx context.Context, id string, keys []string, revision int64, digest string, after int64, ref string) (desktop.Control, error) {
	f.note("keys:" + strings.Join(keys, " "))
	f.mu.Lock()
	f.keys, f.keyRevision, f.keyDigest, f.keyAfter, f.keyRef = append([]string(nil), keys...), revision, digest, after, ref
	override := f.receipt
	f.mu.Unlock()
	receipt := override
	if receipt == "" {
		receipt = "Sent " + strings.Join(keys, " ") + " to " + ref
	}
	f.stallAction()
	if f.action != nil {
		return desktop.Control{}, f.action
	}
	f.mu.Lock()
	if f.keyStatus != nil {
		st := *f.keyStatus
		f.status[id] = st
		f.mu.Unlock()
		return desktop.Control{Status: st, Receipt: receipt, Warn: f.warn}, nil
	}
	st, stale := f.status[id], f.keyStale
	f.mu.Unlock()
	return desktop.Control{Status: st, Stale: stale, Receipt: receipt, Warn: f.warn}, nil
}

func (f *fixture) PressAttemptKeys(ctx context.Context, id, ref, key string, revision, after int64, screen string) (desktop.Pressed, error) {
	f.note("akeys:" + ref + ":" + key)
	f.mu.Lock()
	f.attemptKey, f.attemptKeyRef, f.attemptKeyRev, f.attemptKeyAft, f.attemptScreen = key, ref, revision, after, screen
	override := f.receipt
	f.mu.Unlock()
	receipt := override
	if receipt == "" {
		receipt = "Sent " + key + " to " + ref
	}
	f.stallAction()
	if f.attemptKeyErr != nil {
		return desktop.Pressed{}, f.attemptKeyErr
	}
	if f.action != nil {
		return desktop.Pressed{}, f.action
	}
	if f.accepted {
		return desktop.Pressed{Warn: f.warn, Receipt: receipt}, nil
	}
	return desktop.Pressed{AttemptDetail: f.attempt[id], Warn: f.warn, Receipt: receipt}, nil
}

func (f *fixture) CleanAttempt(ctx context.Context, id, ref string, discard bool, digest string) (desktop.Pressed, error) {
	f.note("clean:" + ref)
	f.mu.Lock()
	f.cleanRef, f.cleanDiscard, f.cleanDigest = ref, discard, digest
	f.mu.Unlock()
	f.stallAction()
	if f.cleanErr != nil {
		return desktop.Pressed{}, f.cleanErr
	}
	if f.action != nil {
		return desktop.Pressed{}, f.action
	}
	f.dropNeed(id, ref)
	return desktop.Pressed{Warn: f.warn, Receipt: "Cleaned " + ref}, nil
}

func (f *fixture) dropNeed(id, ref string) {
	if f.keepNeeds {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.status[id]
	kept := make([]desktop.Need, 0, len(st.Needs.Items))
	for _, need := range st.Needs.Items {
		if need.Ref == ref || need.Report == ref || need.Decision == ref {
			continue
		}
		kept = append(kept, need)
	}
	st.Needs.Items = kept
	st.Needs.Waiting = len(kept)
	f.status[id] = st
}

func goldenFixture(t *testing.T) *fixture {
	t.Helper()
	load := func(name string, out any) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "board", "testdata", "api", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var env desktop.Envelope
		if err := json.Unmarshal(b, &env); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(env.Data, out); err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{
		fleets:   []desktop.Fleet{{ID: fleetID, Name: "golden"}, {ID: secondID, Name: "second"}},
		status:   map[string]desktop.Status{},
		timeline: map[string]desktop.Timeline{},
		tasks:    map[string]desktop.Tasks{},
		search:   map[desktop.TaskSearchQuery]desktop.TaskSearch{},
		projects: map[string]desktop.Projects{},
		task:     map[string]desktop.TaskDetail{},
		attempt:  map[string]desktop.AttemptDetail{},
		decision: map[string]desktop.DecisionDetail{},
		report:   map[string]desktop.ReportDetail{},
		models:   map[string]desktop.Models{},
	}
	var st desktop.Status
	var ms desktop.Models
	var tl desktop.Timeline
	var ts desktop.Tasks
	var td desktop.TaskDetail
	var ad desktop.AttemptDetail
	var af desktop.AttemptDetail
	var dd desktop.DecisionDetail
	var rd desktop.ReportDetail
	load("status", &st)
	for i := range st.Needs.Items {
		if st.Needs.Items[i].Kind == "failure" {
			st.Needs.Items = append([]desktop.Need(nil), st.Needs.Items...)
			st.Needs.Items[i].Next = "No worker runs for t2. s1 was told at 04:40 and has not started another one."
			break
		}
	}
	st.Gauge = desktop.Gauge{Text: "610K / 1M", Pct: 61}
	sup := *st.Supervisor
	sup.Pending = 1
	st.Supervisor = &sup
	load("timeline", &tl)
	load("tasks", &ts)
	load("task", &td)
	load("attempt-running", &ad)
	load("attempt-failed", &af)
	f.attemptRefs = map[string]desktop.AttemptDetail{af.Attempt.Ref: af}
	load("decision", &dd)
	load("report", &rd)
	load("models", &ms)
	td.Decisions = append([]desktop.Decision{{
		Ref: "d0", Task: "t1", Status: "answered", Pill: "pass",
		Headline:   "Rename the helper?",
		Question:   "Rename the helper?\n\n1. Yes\n2. No",
		Answer:     "Yes",
		CreatedAt:  "2026-10-31T04:40:00Z",
		ClosedAt:   "2026-10-31T05:00:00Z",
		AnsweredBy: "you",
	}}, td.Decisions...)
	second := st
	second.Line = "the second fleet's status"
	second.Pill = "ready"
	for _, id := range []string{fleetID, secondID} {
		f.status[id] = st
		f.models[id] = ms
		f.timeline[id] = tl
		f.tasks[id] = ts
		f.projects[id] = desktop.Projects{Projects: []string{"hand"}}
		f.task[id] = td
		f.attempt[id] = ad
		f.decision[id] = dd
		f.report[id] = rd
	}
	f.status[secondID] = second
	return f
}

func emptyFixture() *fixture {
	return &fixture{
		fleets:   []desktop.Fleet{{ID: fleetID, Name: "quiet"}},
		models:   map[string]desktop.Models{fleetID: firstRunModels()},
		status:   map[string]desktop.Status{fleetID: {AgentState: "idle", Pill: "ready", Line: "waiting", Needs: desktop.Needs{}}},
		timeline: map[string]desktop.Timeline{fleetID: {}},
		tasks:    map[string]desktop.Tasks{fleetID: {}},
		task:     map[string]desktop.TaskDetail{},
		attempt:  map[string]desktop.AttemptDetail{},
		decision: map[string]desktop.DecisionDetail{},
		report:   map[string]desktop.ReportDetail{},
	}
}

func clearFixture() *fixture {
	f := emptyFixture()
	st := f.status[fleetID]
	st.Supervisor = &desktop.Supervisor{Ref: "s1", Harness: "claude", Model: "sonnet", Effort: "low", Status: "running", Live: true}
	f.status[fleetID] = st
	return f
}

func errorFixture() *fixture {
	return &fixture{fleets: []desktop.Fleet{{ID: fleetID, Name: "golden"}}, fail: &desktop.APIError{
		Status: 401, Code: "unauthorized", Message: "this request needs the board's session cookie",
	}}
}

func noFleetsFixture() *fixture {
	return &fixture{
		status:   map[string]desktop.Status{},
		timeline: map[string]desktop.Timeline{},
		tasks:    map[string]desktop.Tasks{},
		task:     map[string]desktop.TaskDetail{},
		attempt:  map[string]desktop.AttemptDetail{},
		decision: map[string]desktop.DecisionDetail{},
		report:   map[string]desktop.ReportDetail{},
	}
}

func draftDir(t *testing.T, app *desktop.App) {
	t.Helper()
	app.DraftDir = t.TempDir()
	t.Cleanup(app.FlushDrafts)
}

func newApp(t *testing.T, f *fixture) *desktop.App {
	t.Helper()
	app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	draftDir(t, app)
	app.Boot()
	if app.Err != "" && f.fail == nil {
		t.Fatalf("boot: %s", app.Err)
	}
	return app
}

func newLandingApp(t *testing.T, f *fixture) *desktop.App {
	t.Helper()
	app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	draftDir(t, app)
	app.Boot()
	return app
}
