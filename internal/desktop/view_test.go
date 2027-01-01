package desktop_test

import (
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
	"github.com/egoist/mygo/ui"
)

const (
	windowWidth  = 1100
	windowHeight = 760
	splitWidth   = 1512
)

var sceneNow = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func newDesktop(connect func() (desktop.ReadModel, error)) *desktop.App {
	app := desktop.New(connect)
	app.Now = func() time.Time { return sceneNow }
	return app
}

func later(app *desktop.App, tt *ui.Tester) {
	tt.Frame()
	at := app.Now().Add(time.Second)
	app.Now = func() time.Time { return at }
	tt.Frame()
	tt.Frame()
}

func closeNeed(t *testing.T, tt *ui.Tester) {
	t.Helper()
	click(t, tt, "Close")
	tt.Frame()
}

func newTester(app *desktop.App) *ui.Tester {
	desktop.NewWindow(app)
	return readFirstTicket(app, ui.NewTester(app.View, windowWidth, windowHeight))
}

func newSplitTester(app *desktop.App) *ui.Tester {
	desktop.NewWindow(app)
	return readFirstTicket(app, ui.NewTester(app.View, splitWidth, windowHeight))
}

func readFirstTicket(app *desktop.App, tt *ui.Tester) *ui.Tester {
	desktop.ReadFirstTicket(app)
	tt.Frame()
	return tt
}

func shot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	shotSized(t, tt, name, windowWidth, windowHeight)
}

func shotSized(t *testing.T, tt *ui.Tester, name string, width, height int) {
	t.Helper()
	img := tt.Image()
	if img == nil {
		t.Fatal("no frame")
	}
	if img.Bounds().Dx() != width || img.Bounds().Dy() != height {
		t.Fatalf("frame is %v, want %dx%d", img.Bounds(), width, height)
	}
	dir := os.Getenv("DESKTOP_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func mustText(t *testing.T, tt *ui.Tester, want ...string) {
	t.Helper()
	for _, s := range want {
		if !tt.HasText(s) && !inDocMenu(tt, s) {
			t.Errorf("missing %q in %q", s, tt.Texts())
		}
	}
}

func mustNotText(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	if tt.HasText(want) || inDocMenu(tt, want) {
		t.Errorf("unexpected %q in %q", want, tt.Texts())
	}
}

func inDocMenu(tt *ui.Tester, label string) bool {
	if !docMenuItems[label] || tt.Click("More document actions") != nil {
		return false
	}
	found := tt.HasText(label)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	return found
}

var docMenuItems = map[string]bool{"Copy contents": true, "Copy window": true, "Copied": true, "Download": true, "Wide": true, "Wrap": true}

func click(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	err := tt.Click(text)
	if err != nil && docMenuItems[text] {
		if oerr := tt.Click("More document actions"); oerr != nil {
			t.Fatalf("open the document menu: %v", oerr)
		}
		err = tt.Click(text)
	}
	if err != nil && tt.HasText("Triage") {
		if oerr := tt.Click("Close"); oerr != nil {
			t.Fatalf("leave triage: %v", oerr)
		}
		err = tt.Click(text)
	}
	if err != nil {
		t.Fatalf("click %q: %v", text, err)
	}
}

func menu(t *testing.T, tt *ui.Tester, item string) {
	t.Helper()
	click(t, tt, "More")
	click(t, tt, item)
}

func TestFleetSwitch(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	mustText(t, tt, "golden", "second")
	click(t, tt, "second")
	mustText(t, tt, "second")
	mustNotText(t, tt, secondID)
	mustNotText(t, tt, "f00000000e0aa")
	if app.Fleet.ID != secondID {
		t.Fatalf("fleet = %s, want %s", app.Fleet.ID, secondID)
	}
}

func TestThePanesShowNeedsTasksAndTheSupervisor(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	mustText(t, tt, "Waiting on you", "Working", "Tasks", "s1", "sonnet · low", "Interrupt", "Stop", "status?", "Close")
	mustNotText(t, tt, "Status")
	mustNotText(t, tt, "Controls")
}

func statusWith(t *testing.T, change func(*desktop.Supervisor)) *fixture {
	t.Helper()
	f := goldenFixture(t)
	st := f.status[fleetID]
	sup := *st.Supervisor
	change(&sup)
	st.Supervisor = &sup
	f.status[fleetID] = st
	return f
}

func TestThePaneHeadShowsOnlyTheControlsThatApply(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*desktop.Supervisor)
		agent  string
		want   []string
		not    []string
	}{
		{"working", func(s *desktop.Supervisor) { s.Status, s.Live = "running", true }, "working",
			[]string{"Interrupt", "Stop"}, []string{"Start new", "Resume", "Force", "starting…"}},
		{"idle", func(s *desktop.Supervisor) { s.Status, s.Live = "running", true }, "ready",
			[]string{"Stop"}, []string{"Interrupt", "Start new", "Resume", "Force"}},
		{"blocked", func(s *desktop.Supervisor) { s.Status, s.Live, s.Blocked = "running", true, true }, "working",
			[]string{"Force", "Stop"}, []string{"Interrupt", "Start new", "Resume"}},
		{"resumable", func(s *desktop.Supervisor) { s.Status, s.Live, s.Resumable = "interrupted", false, true }, "",
			[]string{"Resume"}, []string{"Start new", "Stop", "Interrupt", "Force"}},
		{"stopped", func(s *desktop.Supervisor) { s.Status, s.Live = "stopped", false }, "",
			[]string{"Start new, same as s1"}, []string{"Resume", "Stop", "Interrupt", "Force"}},
		{"starting", func(s *desktop.Supervisor) { s.Status, s.Live = "starting", true }, "",
			[]string{"starting…"}, []string{"Start new", "Resume", "Stop", "Interrupt", "Force"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := statusWith(t, tc.change)
			st := f.status[fleetID]
			st.AgentState = tc.agent
			f.status[fleetID] = st
			tt := newTester(newApp(t, f))
			mustText(t, tt, tc.want...)
			for _, s := range tc.not {
				mustNotText(t, tt, s)
			}
		})
	}
}

func TestStopNeedsASecondPressWithinTheWindow(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	tt := newTester(app)
	click(t, tt, "Stop")
	mustText(t, tt, "Press again to stop")
	if f.count("control:stop") != 0 {
		t.Fatal("the first press stopped the supervisor")
	}
	clock.Advance(desktop.StopWindow - time.Millisecond)
	tt.Frame()
	mustText(t, tt, "Press again to stop")
	clock.Advance(time.Millisecond)
	tt.Frame()
	mustText(t, tt, "Stop")
	mustNotText(t, tt, "Press again to stop")
	click(t, tt, "Stop")
	click(t, tt, "Press again to stop")
	if f.count("control:stop") != 1 {
		t.Fatalf("Stop calls = %d after two presses", f.count("control:stop"))
	}
	mustNotText(t, tt, "Press again to stop")
}

func TestTheHeadsButtonsStartWithAnIcon(t *testing.T) {
	ended := func(resumable bool) func(*desktop.Supervisor) {
		return func(sup *desktop.Supervisor) {
			sup.Status, sup.Live, sup.Resumable, sup.Blocked, sup.Keys = "interrupted", false, resumable, false, nil
		}
	}
	for _, tc := range []struct {
		f       *fixture
		buttons []string
	}{
		{blockedFixture(t), []string{"Force", "Stop"}},
		{statusWith(t, ended(true)), []string{"Resume"}},
		{statusWith(t, ended(false)), []string{"Start new, same as s1"}},
	} {
		tt := sized(t, newApp(t, tc.f), 1100, 760, false)
		for _, label := range tc.buttons {
			if w := firstInk(tt.Image(), buttonRect(t, tt, label)); w < 6 || w > 16 {
				t.Errorf("%q starts with a mark %d wide, want an icon of at most 16", label, w)
			}
		}
	}
	tt := sized(t, newApp(t, goldenFixture(t)), 1100, 760, false)
	click(t, tt, "Stop")
	tt.Frame()
	armed := buttonRect(t, tt, "Press again to stop")
	if w := firstInk(tt.Image(), armed); w < 6 || w > 16 {
		t.Errorf("armed Stop starts with a mark %d wide, want an icon of at most 16", w)
	}
	if armed.W > 130 {
		t.Errorf("Stop keeps %.0f for a short label", armed.W)
	}
}

func firstInk(img *image.RGBA, r ui.Rect) int {
	x0, x1 := int(r.X)+3, int(r.X+r.W)-3
	y0, y1 := int(r.Y)+3, int(r.Y+r.H)-3
	fill := img.RGBAAt(x0, y0+(y1-y0)/2)
	first, last := -1, -1
	for x := x0; x < x1; x++ {
		for y := y0; y < y1; y++ {
			if img.RGBAAt(x, y) == fill {
				continue
			}
			if first >= 0 && x-last > 4 {
				return last - first + 1
			}
			if first < 0 {
				first = x
			}
			last = x
			break
		}
	}
	return last - first + 1
}

func TestAResumeRunsOnOnePress(t *testing.T) {
	f := statusWith(t, func(sup *desktop.Supervisor) {
		sup.Status, sup.Live, sup.Resumable, sup.Blocked, sup.Keys = "interrupted", false, true, false, nil
	})
	tt := newTester(newApp(t, f))
	click(t, tt, "Resume")
	if f.count("control:resume") != 1 {
		t.Fatalf("Resume calls = %d", f.count("control:resume"))
	}
}

func blockedFixture(t *testing.T) *fixture {
	t.Helper()
	f := statusWith(t, func(sup *desktop.Supervisor) {
		sup.Status, sup.Live, sup.Resumable, sup.Blocked = "running", true, false, true
		sup.Keys = &desktop.Keys{Revision: 6, Digest: "0123456789abcdef0123456789abcdef", Pressed: 2}
	})
	st := f.status[fleetID]
	st.AgentState, st.Pill, st.Line = "blocked", "failing", "blocked"
	f.status[fleetID] = st
	return f
}

func TestABlockedSupervisorShowsTheKeys(t *testing.T) {
	f := blockedFixture(t)
	st := f.status[fleetID]
	st.Needs.Items = append([]desktop.Need{{Kind: "blocked", Ref: "s1", Word: "BLOCKED", Tone: "fail"}}, st.Needs.Items...)
	f.status[fleetID] = st
	app := newApp(t, f)
	tt := newTester(app)
	mustText(t, tt, "Enter", "Esc", "↑", "↓", "1", "2", "3")
	esc, _ := tt.Find("Esc")
	tt.ClickAt(esc.X-40, esc.Y+esc.H/2)
	if f.count("keys:enter") != 1 {
		t.Fatalf("key calls = %d", f.count("keys:enter"))
	}
	f.mu.Lock()
	keys, revision, digest, after, ref := append([]string(nil), f.keys...), f.keyRevision, f.keyDigest, f.keyAfter, f.keyRef
	f.mu.Unlock()
	if len(keys) != 1 || keys[0] != "enter" || revision != 6 || digest != "0123456789abcdef0123456789abcdef" || after != 2 || ref != "s1" {
		t.Fatalf("pressed %q at revision %d digest %q after %d for %q", keys, revision, digest, after, ref)
	}
	click(t, tt, "Force")
	if f.count("control:force") != 1 {
		t.Fatalf("Force calls = %d", f.count("control:force"))
	}
}

func stop(t *testing.T, tt *ui.Tester) {
	t.Helper()
	click(t, tt, "Stop")
	click(t, tt, "Press again to stop")
}

func askFixture(t *testing.T) *fixture {
	t.Helper()
	f := blockedFixture(t)
	st := f.status[fleetID]
	sup := *st.Supervisor
	sup.Ask = &desktop.Ask{Question: "Do you want to proceed?", Options: []desktop.AskOption{
		{Label: "Yes", Keys: []string{"1"}},
		{Label: "Yes, and do not ask again", Keys: []string{"down", "enter"}},
		{Label: "No", Keys: []string{"esc"}},
	}}
	st.Supervisor = &sup
	st.Needs.Items = append([]desktop.Need{{Kind: "blocked", Ref: "s1", Word: "BLOCKED", Tone: "fail"}}, st.Needs.Items...)
	f.status[fleetID] = st
	return f
}

func TestABlockedSupervisorShowsItsQuestionAndOptions(t *testing.T) {
	f := askFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	mustText(t, tt, "Do you want to proceed?", "Yes", "Yes, and do not ask again", "No")
	mustNotText(t, tt, "Keys")
	click(t, tt, "Yes, and do not ask again")
	f.mu.Lock()
	keys, revision, digest, after, ref := append([]string(nil), f.keys...), f.keyRevision, f.keyDigest, f.keyAfter, f.keyRef
	f.mu.Unlock()
	if !slices.Equal(keys, []string{"down", "enter"}) || revision != 6 || digest != "0123456789abcdef0123456789abcdef" || after != 2 || ref != "s1" {
		t.Fatalf("pressed %q at revision %d digest %q after %d for %q", keys, revision, digest, after, ref)
	}
}

func TestAStaleAskPressIsRefusedAndTheAskStays(t *testing.T) {
	f := askFixture(t)
	f.action = &desktop.APIError{Status: 409, Code: "conflict", Message: "the screen changed since revision 6; nothing was sent"}
	app := newApp(t, f)
	tt := newTester(app)
	before := f.count("status:" + fleetID)
	click(t, tt, "Yes")
	tt.Frame()
	mustText(t, tt, "the screen moved; nothing was sent", "Do you want to proceed?", "Yes")
	mustNotText(t, tt, "The action did not go through")
	if f.count("status:"+fleetID) <= before {
		t.Fatalf("the refusal re-read the status %d times, want more than %d", f.count("status:"+fleetID), before)
	}
}

func TestTheBlockedPromptShowsOnceInTheNeeds(t *testing.T) {
	app := newApp(t, askFixture(t))
	tt := newTester(app)
	if n := countText(t, tt, "Do you want to proceed?"); n != 1 {
		t.Fatalf("the ask is shown %d times, want once in the card", n)
	}
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("screen = %v", app.Screen)
	}
}

func TestASupervisorControlIsBusyAndKeepsTheScreenOnError(t *testing.T) {
	f := statusWith(t, func(sup *desktop.Supervisor) {
		sup.Status, sup.Live, sup.Resumable, sup.Blocked, sup.Keys = "running", true, false, false, nil
	})
	app := newApp(t, f)
	tt := newTester(app)
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	f.actionBlock, f.actionEntered = make(chan struct{}), make(chan struct{}, 1)
	stop(t, tt)
	waitPost(t, posted)()
	tt.Frame()
	mustText(t, tt, "Stopping…")
	select {
	case <-f.actionEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("the window never stopped the supervisor")
	}
	close(f.actionBlock)
	waitPost(t, posted)()
	tt.Frame()
	mustNotText(t, tt, "Stopping…")

	app.Post = nil
	f.action = &desktop.APIError{Status: 409, Code: "conflict", Message: "supervisor s1 is not running"}
	stop(t, tt)
	tt.Frame()
	mustText(t, tt, "The action did not go through", "supervisor s1 is not running", "sonnet · low")
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("screen = %v", app.Screen)
	}
}

func TestASupervisorControlAppliesTheReturnedStatus(t *testing.T) {
	f := statusWith(t, func(sup *desktop.Supervisor) {
		sup.Status, sup.Live, sup.Resumable, sup.Blocked, sup.Keys = "running", true, false, false, nil
	})
	stopped := f.status[fleetID]
	stopped.Line = "stopped by the test"
	stopped.Supervisor = &desktop.Supervisor{Ref: "s1", Harness: "claude", Status: "stopped"}
	f.controlStatus = &stopped
	app := newApp(t, f)
	before := f.count("status:" + fleetID)
	tt := newTester(app)
	stop(t, tt)
	tt.Frame()
	mustText(t, tt, "Start")
	if app.Status.Line != "stopped by the test" || app.Status.Supervisor.Status != "stopped" {
		t.Fatalf("status = %+v", app.Status)
	}
	if got := f.count("status:" + fleetID); got != before {
		t.Fatalf("the window re-read the status: %d reads, want %d", got, before)
	}
}

func TestASupervisorControlWarnsWhenTheStatusCannotBeRead(t *testing.T) {
	f := statusWith(t, func(sup *desktop.Supervisor) {
		sup.Status, sup.Live, sup.Resumable, sup.Blocked, sup.Keys = "running", true, false, false, nil
	})
	f.controlStale = true
	f.warn = "the action went through, but the status could not be read: the store went away; refresh to see it"
	app := newApp(t, f)
	before := f.count("status:" + fleetID)
	tt := newTester(app)
	stop(t, tt)
	tt.Frame()
	mustText(t, tt, "s1 stopping", f.warn)
	if app.ActionErr != "" {
		t.Errorf("a warn that the board sent became the window's own banner: %q", app.ActionErr)
	}
	if app.Status.Supervisor == nil || app.Status.Supervisor.Status != "running" || app.Busy {
		t.Fatalf("status = %+v, busy = %v", app.Status.Supervisor, app.Busy)
	}
	f.mu.Lock()
	ref := f.controlRef
	f.mu.Unlock()
	if ref != "s1" {
		t.Fatalf("the control sent ref %q", ref)
	}
	if got := f.count("status:" + fleetID); got != before+1 {
		t.Fatalf("the window read the status %d times, want %d: an accepted control asks for a refresh", got, before+1)
	}
}

func TestTheBoardScreenListsTheNeeds(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	click(t, tt, "Chat")
	mustText(t, tt, "Waiting on you", "Failed a2", "Decision d1", "Report r1",
		"Keep the old cookie name?",
		"Flaky test in the nightly pipeline on the arm64 macOS runner after the dependency bump",
		"Cookie fixed")
}

func TestABlockedNeedShowsItsTitleAndItsScreen(t *testing.T) {
	const rule = "────────────────────────"
	f := goldenFixture(t)
	st := f.status[fleetID]
	st.Needs.Items = append([]desktop.Need{{Kind: "blocked", Ref: "s1", Word: "BLOCKED", Tone: "fail", Title: "Bash: rm -f x · Proceed?", Excerpt: rule + "\n Bash command\n  rm -f x"}}, st.Needs.Items...)
	st.Needs.Waiting = len(st.Needs.Items)
	f.status[fleetID] = st
	tt := newTester(newApp(t, f))
	click(t, tt, "Chat")
	mustText(t, tt, "Bash: rm -f x · Proceed?", rule+"\n Bash command\n  rm -f x")
}

func TestNeedsOpensADecisionInPlace(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Keep the old cookie name?")
	mustText(t, tt, "d1", "Yes, keep it", "No, rename it", "Send answer", "Open d1")
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("a Needs row left the Board screen for %v", app.Screen)
	}
	click(t, tt, "Open d1")
	mustText(t, tt, "Options", "for Fix login")
}

func TestTheConversationShowsItsEntriesAndTheWorkingLine(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	mustText(t, tt, "Conversation", "since the turn began", "All good.", "status?", "you", "s1 started")
}

func TestComposerSendsWithCtrlEnter(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("hello there")
	tt.Key(ui.Ctrl, ui.KeyEnter)
	tt.Frame()
	if f.count("send:"+fleetID) != 1 || f.sentText != "hello there" {
		t.Fatalf("send calls = %d, sent %q", f.count("send:"+fleetID), f.sentText)
	}
	mustText(t, tt, "hello there")
	if app.Draft != "" {
		t.Fatalf("draft = %q after a send", app.Draft)
	}
	click(t, tt, "Message the supervisor")
	tt.Type("again")
	tt.Key(ui.Super, ui.KeyEnter)
	tt.Frame()
	if f.sentText != "again" {
		t.Fatalf("the second send was %q", f.sentText)
	}
	mustNotText(t, tt, "Sending…")
}

func TestComposerShiftEnterBreaksTheLine(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("one")
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Type("two")
	tt.Frame()
	if got := f.count("send:" + fleetID); got != 0 {
		t.Fatalf("Shift+Enter sent the message %d times", got)
	}
	if app.Draft != "one\ntwo" {
		t.Fatalf("draft = %q, want a newline", app.Draft)
	}
	click(t, tt, "Send")
	if f.sentText != "one\ntwo" {
		t.Fatalf("sent %q", f.sentText)
	}
}

func TestAFailedSendKeepsTheDraft(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("keep this text")
	f.action = &desktop.APIError{Status: 500, Code: "internal", Message: "the supervisor is gone"}
	click(t, tt, "Send")
	tt.Frame()
	mustText(t, tt, "The action did not go through", "the supervisor is gone")
	if app.Draft != "keep this text" {
		t.Fatalf("draft = %q after a failed send", app.Draft)
	}
}

func TestTheComposerIsDisabledWhileSending(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("one moment")
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	f.actionBlock, f.actionEntered = make(chan struct{}), make(chan struct{}, 1)
	click(t, tt, "Send")
	waitPost(t, posted)()
	tt.Frame()
	mustText(t, tt, "Sending…")
	select {
	case <-f.actionEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("the window never sent the message")
	}
	close(f.actionBlock)
	waitPost(t, posted)()
	waitPost(t, posted)()
	tt.Frame()
	mustText(t, tt, "one moment")
	mustNotText(t, tt, "Sending…")
}

func TestTheDraftSurvivesAReopenAndFleetSwitch(t *testing.T) {
	dir := t.TempDir()
	f := goldenFixture(t)
	app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	app.DraftDir = dir
	app.Boot()
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("half a message")
	tt.Frame()
	app.FlushDrafts()
	if got := (desktop.Drafts{Dir: dir}).Load(fleetID); got != "half a message" {
		t.Fatalf("saved draft = %q", got)
	}
	click(t, tt, "second")
	if app.Draft != "" {
		t.Fatalf("the second fleet inherited the draft %q", app.Draft)
	}
	click(t, tt, "golden")
	if app.Draft != "half a message" {
		t.Fatalf("the draft did not come back: %q", app.Draft)
	}

	again := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	again.DraftDir = dir
	again.Boot()
	if again.Draft != "half a message" {
		t.Fatalf("a reopened window loaded %q", again.Draft)
	}
	tt = newTester(again)
	if again.Draft != "half a message" {
		t.Fatalf("the reopened composer has %q", again.Draft)
	}
	mustText(t, tt, "Message", "Send")
}

func TestSendingClearsTheStoredDraft(t *testing.T) {
	dir := t.TempDir()
	f := goldenFixture(t)
	app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	app.DraftDir = dir
	app.Boot()
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("send me")
	tt.Frame()
	click(t, tt, "Send")
	if got := (desktop.Drafts{Dir: dir}).Load(fleetID); got != "" {
		t.Fatalf("the stored draft = %q after a send", got)
	}
}

func TestTheComposerSendsTheDraftTextAsWritten(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("  indented\n\nand trailing\n")
	tt.Frame()
	click(t, tt, "Send")
	if want := "  indented\n\nand trailing\n"; f.sentText != want {
		t.Fatalf("sent %q, want %q", f.sentText, want)
	}
	if app.Draft != "" {
		t.Fatalf("draft = %q after a send", app.Draft)
	}
}

func TestASendWhoseTimelineCannotBeReadClearsTheDraft(t *testing.T) {
	f := goldenFixture(t)
	f.stale = true
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("sent once")
	tt.Frame()
	click(t, tt, "Send")
	tt.Frame()
	if got := f.count("send:" + fleetID); got != 1 {
		t.Fatalf("the message was sent %d times", got)
	}
	if app.Draft != "" {
		t.Fatalf("draft = %q after an accepted send", app.Draft)
	}
	mustText(t, tt, "The action went through", "the message was sent, but the conversation could not be read")
	mustNotText(t, tt, "The action did not go through")
}

func TestTheDraftWhoseSaveFailedSurvivesAFleetSwitch(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := goldenFixture(t)
	app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	app.DraftDir = blocked
	app.Boot()
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("keep this draft")
	tt.Frame()
	mustText(t, tt, "the draft was not saved")
	click(t, tt, "second")
	if app.Draft != "" {
		t.Fatalf("the second fleet inherited the draft %q", app.Draft)
	}
	click(t, tt, "golden")
	if app.Draft != "keep this draft" {
		t.Fatalf("the unsaved draft did not come back: %q", app.Draft)
	}
	mustText(t, tt, "the draft was not saved")
}

func TestADraftThatCannotBeRemovedAfterASendIsNotASendFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, fleetID+".txt", "kept"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := goldenFixture(t)
	app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	app.DraftDir = dir
	app.Boot()
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("sent anyway")
	tt.Frame()
	click(t, tt, "Send")
	mustText(t, tt, "the message was sent, but its stored draft could not be removed")
	if app.ActionErr != "" {
		t.Fatalf("a failed draft cleanup became a failed send: %q", app.ActionErr)
	}
	if app.Draft != "" {
		t.Fatalf("draft = %q after a send", app.Draft)
	}
}

func pump(t *testing.T, posted <-chan func(), until func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !until() {
		select {
		case fn := <-posted:
			fn()
		case <-deadline:
			t.Fatal("the window never settled")
		}
	}
}

func TestTheSentDraftIsClearedAfterANavigation(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("sent once")
	tt.Frame()
	posted := make(chan func(), 64)
	app.Post = func(fn func()) { posted <- fn }
	f.actionBlock, f.actionEntered = make(chan struct{}), make(chan struct{}, 1)
	click(t, tt, "Send")
	waitPost(t, posted)()
	select {
	case <-f.actionEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("the window never sent the message")
	}
	app.Show(desktop.BoardScreen)
	close(f.actionBlock)
	deadline := time.After(5 * time.Second)
	for app.Draft != "" {
		select {
		case fn := <-posted:
			fn()
		case <-deadline:
			t.Fatalf("the sent draft stayed: %q", app.Draft)
		}
	}
}

func TestASaveFailureIsRestoredBeforeItsReport(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := goldenFixture(t)
	app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	app.DraftDir = blocked
	app.Boot()
	posted := make(chan func(), 64)
	app.Post = func(fn func()) { posted <- fn }
	tt := newTester(app)
	pump(t, posted, func() bool { return !app.Loading })
	tt.Frame()
	click(t, tt, "Message the supervisor")
	tt.Type("keep this draft")
	click(t, tt, "second")
	click(t, tt, "golden")
	if app.Draft != "keep this draft" {
		t.Fatalf("the unsaved draft did not come back: %q", app.Draft)
	}
}

func TestAFailureSupersededByASaveIsForgotten(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "drafts")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := goldenFixture(t)
	app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	app.DraftDir = blocked
	app.Boot()
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("a")
	tt.Frame()
	mustText(t, tt, "the draft was not saved")
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	tt.Type("b")
	tt.Frame()
	mustNotText(t, tt, "the draft was not saved")
	click(t, tt, "second")
	click(t, tt, "golden")
	if app.Draft != "ab" {
		t.Fatalf("the restored draft = %q", app.Draft)
	}
}

func TestASendKeepsANewerDraft(t *testing.T) {
	dir := t.TempDir()
	f := goldenFixture(t)
	app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	app.DraftDir = dir
	app.Boot()
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("the older draft")
	tt.Frame()
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	f.actionBlock, f.actionEntered = make(chan struct{}), make(chan struct{}, 1)
	click(t, tt, "Send")
	waitPost(t, posted)()
	select {
	case <-f.actionEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("the window never sent the message")
	}
	if err := (desktop.Drafts{Dir: dir}).Save(fleetID, "a newer draft"); err != nil {
		t.Fatal(err)
	}
	close(f.actionBlock)
	waitPost(t, posted)()
	waitPost(t, posted)()
	tt.Frame()
	if got := (desktop.Drafts{Dir: dir}).Load(fleetID); got != "a newer draft" {
		t.Fatalf("the send left %q", got)
	}
	if app.Draft != "" {
		t.Fatalf("draft = %q after a send", app.Draft)
	}
}

func TestTasksOpenTheirDetail(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	click(t, tt, "Tasks")
	tt.Frame()
	mustText(t, tt, "Fix login", "Write docs", "Active", "Inbox")
	click(t, tt, "Fix login")
	mustText(t, tt, "Fleets / golden / t1", "Cookie fixed",
		"Keep the old cookie name?", "a1")
	click(t, tt, "Close the viewer")
	mustText(t, tt, "Write docs")
	if app.Screen != desktop.TasksScreen {
		t.Fatalf("the close left %v", app.Screen)
	}
}

func TestAttemptScreen(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	click(t, tt, "Fix login")
	click(t, tt, "attempt a1")
	mustText(t, tt, "Brief", "x", "20m", "Cookie fixed", "Reports")
}

func TestAReportCardCarriesTheTasksMarkReadAndBody(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Cookie fixed")
	click(t, tt, "Open r1")
	if app.Screen != desktop.TaskScreen || app.Ref != "t1" {
		t.Fatalf("the report opened %v %q, want the task", app.Screen, app.Ref)
	}
	mustText(t, tt, "Fleets / golden / t1", "report r1", "Cookie fixed", "All tests pass.", "Mark read r1")
}

func TestAnswerDecision(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenRef("t1")
	app.OpenRef("d1")
	tt.Frame()
	click(t, tt, "Yes, keep it")
	click(t, tt, "Send answer")
	if f.count("answer:d1") != 1 {
		t.Fatalf("answer calls = %d, want 1", f.count("answer:d1"))
	}
	if f.choice != "1. Yes, keep it" || f.answerNote != "" {
		t.Fatalf("sent choice %q note %q", f.choice, f.answerNote)
	}
	mustText(t, tt, "answered", "Your answer", "Yes, keep it", "Answered by operator (desktop)")
	mustNotText(t, tt, "Send answer")
}

func TestAnswerDecisionWithANote(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenRef("t1")
	app.OpenRef("d1")
	tt.Frame()
	click(t, tt, "No, rename it")
	click(t, tt, "Note")
	tt.Type("the old name is in the docs")
	click(t, tt, "Send answer")
	if f.choice != "2. No, rename it" || f.answerNote != "the old name is in the docs" {
		t.Fatalf("sent choice %q note %q", f.choice, f.answerNote)
	}
	mustText(t, tt, "answered", "Your answer", "No, rename it", "the old name is in the docs")
}

func TestARefusedAnswerKeepsTheItemOpenAndSaysWhy(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Keep the old cookie name?")
	before := f.count("status:" + fleetID)
	f.action = &desktop.APIError{Status: 409, Code: "conflict", Message: "decision d1 is answered"}
	click(t, tt, "Yes, keep it")
	click(t, tt, "Send answer")
	tt.Frame()
	mustText(t, tt, "The action did not go through", "decision d1 is answered",
		"Keep the old cookie name?", "Yes, keep it", "Send answer")
	if f.count("status:"+fleetID) <= before {
		t.Error("the refusal did not refresh the fleet")
	}
	if app.Screen != desktop.BoardScreen || app.Decision.Decision.Ref != "d1" {
		t.Fatalf("the error left %v %q", app.Screen, app.Decision.Decision.Ref)
	}
}

func TestAnAnswerWithNoDetailKeepsTheDecisionAndShowsTheWarn(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenRef("t1")
	app.OpenRef("d1")
	tt.Frame()
	warn := "the answer was saved, but its decision could not be read: the store went away; refresh to see it"
	f.accepted, f.warn = true, warn
	f.receipt = "d1 answered · no supervisor is running; it waits"
	click(t, tt, "Yes, keep it")
	click(t, tt, "Send answer")
	tt.Frame()
	if app.Busy {
		t.Fatal("the window is still reading")
	}
	if app.Decision.Decision.Ref != "d1" || app.Decision.Decision.Status != "open" {
		t.Fatalf("the accepted answer replaced the decision: %+v", app.Decision.Decision)
	}
	mustNotText(t, tt, "Reading d1…")
	mustText(t, tt, "d1 answered · no supervisor is running; it waits", warn)
	r, ok := tt.Find("d1 answered · no supervisor is running; it waits")
	if !ok {
		t.Fatal("no receipt toast")
	}
	img, tone := tt.Image(), kit.ColorsFor(false).Wait
	edged := false
	for y := int(r.Y) - 40; y < int(r.Y) && !edged; y++ {
		run := 0
		for x := int(r.X); x < int(r.X+r.W) && run < 50; x++ {
			if sameInk(img.RGBAAt(x, y), tone) {
				run++
			} else {
				run = 0
			}
		}
		edged = run >= 50
	}
	if !edged {
		t.Errorf("the warn toast has no %v top border above %q", tone, "d1 answered · no supervisor is running; it waits")
	}
}

func TestAWarnWithNoReceiptBecomesTheToastsTitle(t *testing.T) {
	const warn = "the answer was saved, but its decision could not be read: the store went away; refresh to see it"
	f := goldenFixture(t)
	f.accepted, f.warn, f.dropReceipt = true, warn, true
	tt := newTester(newApp(t, f))
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Yes, keep it")
	click(t, tt, "Send answer")
	tt.Frame()
	if _, ok := tt.Find(warn); !ok {
		t.Fatalf("a warn with no receipt is not the toast's title; the window shows %q", tt.Texts())
	}
	mustNotText(t, tt, "d1 answered · no supervisor is running; it waits")
}

func TestAPickWithANoteSaysThatNothingIsApproved(t *testing.T) {
	const warn = `this answer approves no merge, because a note is below the picked option: the answer "1. Yes, keep it" with no note would; ask the question again`
	f := goldenFixture(t)
	f.warn = warn
	tt := newTester(newApp(t, f))
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Yes, keep it")
	click(t, tt, "Note")
	tt.Type("not yet")
	tt.Frame()
	click(t, tt, "Send answer")
	tt.Frame()
	if f.answerNote != "not yet" {
		t.Fatalf("the answer went with the note %q", f.answerNote)
	}
	mustText(t, tt, "d1 answered · s1 reads it now", warn)
}

func TestASuccessfulAnswerWithNoReceiptShowsNoToast(t *testing.T) {
	f := goldenFixture(t)
	f.dropReceipt = true
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Yes, keep it")
	click(t, tt, "Send answer")
	tt.Frame()
	if n := f.count("answer:d1"); n != 1 {
		t.Fatalf("the answer ran %d times", n)
	}
	mustNotText(t, tt, "d1 answered · no supervisor is running; it waits")
	if desktop.ShowReceiptKept(app, "", "", "answer:d1") {
		t.Fatal("showReceipt kept a toast for an action with no receipt and no warn")
	}
}

func TestAnAckWithNoDetailKeepsTheReportAndShowsTheWarn(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenRef("r1")
	tt.Frame()
	warn := "the report was marked read, but its detail could not be read: the store went away; refresh to see it"
	f.accepted, f.warn = true, warn
	click(t, tt, "Mark read r1")
	tt.Frame()
	if app.Busy {
		t.Fatal("the window is still reading")
	}
	if app.Task.Reports[0].AckedAt != "" {
		t.Fatalf("the accepted ack applied its empty report: %+v", app.Task.Reports[0])
	}
	if app.Task.Reports[0].Ref != "r1" {
		t.Fatalf("a zero detail replaced the report: %+v", app.Task.Reports[0])
	}
	mustText(t, tt, "r1 marked read", warn)
}

func TestAckReport(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenRef("r1")
	tt.Frame()
	click(t, tt, "Mark read r1")
	if f.count("ack:r1") != 1 {
		t.Fatalf("ack calls = %d, want 1", f.count("ack:r1"))
	}
	mustText(t, tt, "read by operator (desktop)")
	if app.Task.Reports[0].AckedAt == "" {
		t.Fatal("the report is not acknowledged in the window")
	}
}

func TestAFailedAckKeepsTheScreen(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Cookie fixed")
	f.action = &desktop.APIError{Status: 409, Code: "conflict", Message: "report r1 is already acknowledged"}
	click(t, tt, "Mark read")
	mustText(t, tt, "The action did not go through", "report r1 is already acknowledged",
		"All tests pass.", "Mark read")
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("the error left screen %v", app.Screen)
	}
}

func TestTheAnswerButtonIsDisabledWhileSending(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Yes, keep it")
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	f.actionBlock, f.actionEntered = make(chan struct{}), make(chan struct{}, 1)
	click(t, tt, "Send answer")
	waitPost(t, posted)()
	tt.Frame()
	mustText(t, tt, "Sending…")
	select {
	case <-f.actionEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("the window never sent the answer")
	}
	close(f.actionBlock)
	waitPost(t, posted)()
	waitPost(t, posted)()
	tt.Frame()
	mustText(t, tt, "d1 answered · s1 reads it now")
	mustNotText(t, tt, "Sending…")
}

func TestBackFromAttemptRestoresTheTask(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	click(t, tt, "Fix login")
	click(t, tt, "attempt a1")
	mustText(t, tt, "Brief")
	click(t, tt, "Back")
	if app.Screen != desktop.TaskScreen || app.Ref != "t1" {
		t.Fatalf("Back left %v %q, want the task t1", app.Screen, app.Ref)
	}
	mustText(t, tt, "Events")
	mustNotText(t, tt, "The board could not be read")
	click(t, tt, "Close the viewer")
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("the close left %v", app.Screen)
	}
}

func TestBackFromTheDecisionTaskReturnsToTheDecision(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Open d1")
	click(t, tt, "for Fix login")
	mustText(t, tt, "Events")
	click(t, tt, "Back")
	if app.Screen != desktop.DecisionScreen || app.Ref != "d1" {
		t.Fatalf("Back left %v %q, want the decision d1", app.Screen, app.Ref)
	}
	mustText(t, tt, "Options", "d1")
	click(t, tt, "Close the viewer")
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("the close left %v, want the Board screen", app.Screen)
	}
	mustText(t, tt, "Failed a2")
	mustNotText(t, tt, "The board could not be read")
}

func TestBackFromAReportReturnsToTheTask(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	app.OpenRef("t1")
	app.OpenRef("r1")
	tt.Frame()
	mustText(t, tt, "All tests pass.")
	click(t, tt, "Back")
	if app.Screen != desktop.TaskScreen || app.Ref != "t1" {
		t.Fatalf("Back left %v %q, want the task t1", app.Screen, app.Ref)
	}
	mustText(t, tt, "Events")
	mustNotText(t, tt, "The board could not be read")
}

func TestBackFromATaskDecisionReturnsToTheTask(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTesterAt(app, 1800, 900)
	click(t, tt, "Fix login")
	tt.Scroll(400, 400, 0, 160)
	tt.Frame()
	click(t, tt, "Open d1")
	mustText(t, tt, "Options")
	click(t, tt, "Back")
	if app.Screen != desktop.TaskScreen || app.Ref != "t1" {
		t.Fatalf("Back left %v %q, want the task t1", app.Screen, app.Ref)
	}
	mustText(t, tt, "Events")
	mustNotText(t, tt, "The board could not be read")
}

func TestBackFromAnAttemptReportReturnsToTheAttempt(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	click(t, tt, "Fix login")
	click(t, tt, "attempt a1")
	click(t, tt, "open report r1")
	if app.Screen != desktop.TaskScreen || app.Ref != "t1" {
		t.Fatalf("the report opened %v %q, want its task", app.Screen, app.Ref)
	}
	mustText(t, tt, "All tests pass.")
	click(t, tt, "Back")
	if app.Screen != desktop.AttemptScreen || app.Ref != "a1" {
		t.Fatalf("Back left %v %q, want the attempt a1", app.Screen, app.Ref)
	}
	mustText(t, tt, "Brief", "20m")
	mustNotText(t, tt, "The board could not be read")
}

func TestBackToATaskAtAReportsCardKeepsTheCard(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTesterAt(app, 1100, 900)
	click(t, tt, "Chat")
	click(t, tt, "Cookie fixed")
	click(t, tt, "Open r1")
	tt.Frame()
	atCard, _ := desktop.ViewerScroll(app)
	click(t, tt, "from a1")
	if app.Screen != desktop.AttemptScreen || app.Ref != "a1" {
		t.Fatalf("from a1 left %v %q", app.Screen, app.Ref)
	}
	app.Back()
	if app.Screen != desktop.TaskScreen || app.Ref != "t1" || desktop.PageReport(app) != "r1" {
		t.Fatalf("Back left %v %q at %q, want the task at r1's card",
			app.Screen, app.Ref, desktop.PageReport(app))
	}
	if target := desktop.ScrollTarget(app); target != "" {
		t.Fatalf("Back left the reveal target %q beside the restored scroll", target)
	}
	tt.Frame()
	tt.Frame()
	if y, _ := desktop.ViewerScroll(app); y != atCard {
		t.Fatalf("Back put the page at %v, want %v where the card was", y, atCard)
	}
	mustText(t, tt, "report r1", "All tests pass.")
	mustNotText(t, tt, "The board could not be read")
}

func TestRefreshReadsTheScreenAgain(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTesterAt(app, 1440, 900)
	st := f.status[fleetID]
	st.Needs.Items = append(st.Needs.Items, desktop.Need{Kind: "decision", Ref: "d9", Decision: "d9", Title: "A brand new need", Word: "DECISION", Tone: "wait"})
	f.status[fleetID] = st
	menu(t, tt, "Refresh now")
	mustText(t, tt, "A brand new need")
}

func TestRefreshUpdatesTheWindowTitle(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	var pushed []string
	app.OnTitle = func(s string) { pushed = append(pushed, s) }
	f.fleets[0].Name = "renamed"
	tt := newTester(app)
	menu(t, tt, "Refresh now")
	if want := "Hand · renamed"; len(pushed) == 0 || !strings.Contains(pushed[len(pushed)-1], want) {
		t.Fatalf("pushed %q, want last containing %q", pushed, want)
	}
	mustText(t, tt, "renamed")
}

func waitPost(t *testing.T, posted <-chan func()) func() {
	t.Helper()
	select {
	case fn := <-posted:
		return fn
	case <-time.After(5 * time.Second):
		t.Fatal("the window never posted the load")
		return nil
	}
}

func TestAHungBoardDoesNotFreezeTheWindow(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	posted := make(chan func(), 4)
	app.Post = func(fn func()) { posted <- fn }
	f.block, f.entered = make(chan struct{}), make(chan struct{}, 1)
	menu(t, tt, "Refresh now")
	waitPost(t, posted)()
	mustText(t, tt, "Waiting on you", "since the turn began")
	waitPost(t, posted)()
	select {
	case <-f.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the window never read the board")
	}
	close(f.block)
	waitPost(t, posted)()
	waitPost(t, posted)()
	tt.Frame()
	mustText(t, tt, "Waiting on you", "since the turn began")
	mustNotText(t, tt, "Reading the board")
}

func TestAFailedFetchShowsTheErrorOffTheRenderPath(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	posted := make(chan func(), 4)
	app.Post = func(fn func()) { posted <- fn }
	f.fail = &desktop.APIError{Status: 503, Code: "unavailable", Message: "the board is restarting"}
	menu(t, tt, "Refresh now")
	waitPost(t, posted)()
	mustText(t, tt, "Waiting on you", "since the turn began")
	waitPost(t, posted)()
	waitPost(t, posted)()
	waitPost(t, posted)()
	tt.Frame()
	mustText(t, tt, "the board is restarting")
	mustNotText(t, tt, "Reading the board")
}

func TestEmptyStates(t *testing.T) {
	app := newApp(t, clearFixture())
	tt := newTester(app)
	click(t, tt, "Chat")
	mustText(t, tt, "All clear")
	mustText(t, tt, "No messages")
	mustText(t, tt, "No worker is running.")
}

func TestErrorState(t *testing.T) {
	app := newApp(t, errorFixture())
	tt := newTester(app)
	mustText(t, tt, "The Board refused this window.", "The Board answers, but it did not accept this fleet's token. In a terminal run hand board stop, then hand board start, then try again.")
	mustNotText(t, tt, "Back")
	click(t, tt, "Try again")
	mustText(t, tt, "The Board refused this window.")
}

func TestScenes(t *testing.T) {
	type scene struct {
		name string
		app  *desktop.App
		play func(*testing.T, *ui.Tester)
	}
	errFleet := goldenFixture(t)
	errApp := newApp(t, errFleet)
	sceneNow := func() time.Time { return time.Date(2026, 11, 1, 14, 32, 0, 0, time.UTC) }
	errApp.Now = sceneNow
	composer := newApp(t, goldenFixture(t))
	composer.Now = sceneNow
	blocked := blockedFixture(t)
	delivered := goldenFixture(t)
	td := delivered.task[fleetID]
	td.Delivered = []desktop.Deliverable{
		{Ref: "https://github.com/example/hand/pull/42", Kind: "PR"},
		{Ref: "https://docs.example.com/q3-review", Kind: "link"},
		{Ref: "design.md", Kind: "file", Href: "/" + fleetID + "/doc/reports/t1/design.md"},
		{Ref: "export.csv", Kind: "file"},
	}
	delivered.task[fleetID] = td
	openErr := newApp(t, goldenFixture(t))
	openErr.OpenBoardLink("/" + fleetID + "/task/d3")
	opened := newApp(t, goldenFixture(t))
	if err := opened.OpenLink("handboard://open/" + secondID + "/decision/d1"); err != nil {
		t.Fatal(err)
	}
	scenes := []scene{
		{"01-fleet-switch", newApp(t, goldenFixture(t)), func(t *testing.T, tt *ui.Tester) {
			click(t, tt, "second")
		}},
		{"02-panes", newApp(t, goldenFixture(t)), nil},
		{"06-detail", newApp(t, goldenFixture(t)), func(t *testing.T, tt *ui.Tester) {
			click(t, tt, "Fix login")
		}},
		{"07-empty", newApp(t, emptyFixture()), func(t *testing.T, tt *ui.Tester) {
			click(t, tt, "Chat")
		}},
		{"08-error", newApp(t, errorFixture()), nil},
		{"09-decision-answer", newApp(t, goldenFixture(t)), func(t *testing.T, tt *ui.Tester) {
			click(t, tt, "Chat")
			click(t, tt, "Keep the old cookie name?")
			click(t, tt, "Yes, keep it")
		}},
		{"10-report-ack", newApp(t, goldenFixture(t)), func(t *testing.T, tt *ui.Tester) {
			click(t, tt, "Chat")
			click(t, tt, "Cookie fixed")
		}},
		{"11-composer", composer, func(t *testing.T, tt *ui.Tester) {
			click(t, tt, "Message the supervisor")
			tt.Type("Please look at the cookie rename after the docs pass.")
		}},
		{"12-composer-error", errApp, func(t *testing.T, tt *ui.Tester) {
			click(t, tt, "Message the supervisor")
			tt.Type("This text stays when the send fails.")
			errFleet.action = &desktop.APIError{Status: 500, Code: "internal", Message: "the supervisor is gone"}
			click(t, tt, "Send")
		}},
		{"13-supervisor-controls", newApp(t, blocked), nil},
		{"16-blocked-ask", newApp(t, askFixture(t)), nil},
		{"14-open-error", openErr, nil},
		{"15-delivered", newApp(t, delivered), func(t *testing.T, tt *ui.Tester) {
			click(t, tt, "Fix login")
		}},
		{"17-open-link", opened, nil},
		{"18-overflow-menu", newApp(t, goldenFixture(t)), func(t *testing.T, tt *ui.Tester) {
			click(t, tt, "More")
		}},
		{"19-stop-armed", newApp(t, goldenFixture(t)), func(t *testing.T, tt *ui.Tester) {
			click(t, tt, "Stop")
		}},
	}
	for _, sc := range scenes {
		t.Run(sc.name, func(t *testing.T) {
			tt := newTester(sc.app)
			if sc.play != nil {
				sc.play(t, tt)
			}
			shot(t, tt, sc.name)
		})
	}
}

func TestFrameIsNotBlank(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	img := tt.Image()
	bg := img.RGBAAt(0, 0)
	varied := 0
	for y := 0; y < img.Bounds().Dy(); y += 4 {
		for x := 0; x < img.Bounds().Dx(); x += 4 {
			if img.RGBAAt(x, y) != bg {
				varied++
			}
		}
	}
	if varied < 100 {
		t.Fatalf("the frame is blank: %d sampled pixels differ from %v", varied, bg)
	}
}

func TestBootWithoutABoard(t *testing.T) {
	app := newDesktop(func() (desktop.ReadModel, error) { return nil, desktop.ErrNoBoard })
	app.Boot()
	tt := newTester(app)
	mustText(t, tt, "The board could not be read", "no board is running; the window reads a fleet through its board, so start one with `hand board start` in a fleet")
	mustNotText(t, tt, "hand open")
	click(t, tt, "Retry")
	mustText(t, tt, "The board could not be read")
}

func hasTextNode(tt *ui.Tester, want string) bool {
	for _, text := range tt.Texts() {
		if text == want {
			return true
		}
	}
	return false
}

func countText(t *testing.T, tt *ui.Tester, want string) int {
	t.Helper()
	n := 0
	for _, text := range tt.Texts() {
		n += strings.Count(text, want)
	}
	return n
}

func countNode(t *testing.T, tt *ui.Tester, want string) int {
	t.Helper()
	n := 0
	for _, text := range tt.Texts() {
		if text == want {
			n++
		}
	}
	return n
}

func TestEachFleetGetsItsOwnNameLookup(t *testing.T) {
	f := goldenFixture(t)
	f.stall = fleetID
	app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	app.NameTimeout = 40 * time.Millisecond
	app.Boot()
	app.OpenFleet("second")
	if app.Fleet.ID != secondID {
		t.Fatalf("fleet = %q (%s), want the second fleet by name", app.Fleet.Name, app.Fleet.ID)
	}
}

func TestRetryDoesNotBlockTheWindow(t *testing.T) {
	first := true
	block := make(chan struct{})
	app := newDesktop(func() (desktop.ReadModel, error) {
		if first {
			first = false
			return nil, desktop.ErrNoBoard
		}
		select {
		case <-block:
		case <-time.After(3 * time.Second):
		}
		return nil, desktop.ErrNoBoard
	})
	app.Boot()
	posted := make(chan func(), 4)
	app.Post = func(fn func()) { posted <- fn }
	tt := newTester(app)
	click(t, tt, "Retry")
	waitPost(t, posted)()
	tt.Frame()
	mustText(t, tt, "Reading the board")
	close(block)
	waitPost(t, posted)()
	tt.Frame()
	mustText(t, tt, "no board is running")
	mustNotText(t, tt, "Reading the board")
}

func TestSelectingAFleetClearsTheStatus(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	posted := make(chan func(), 4)
	app.Post = func(fn func()) { posted <- fn }
	tt := newTester(app)
	f.block, f.entered = make(chan struct{}), make(chan struct{}, 1)
	click(t, tt, "second")
	if app.Status.Tasks.Active != 0 || app.Status.Line != "" || app.Status.Supervisor != nil {
		t.Fatalf("status = %+v, want it cleared while the fleet loads", app.Status)
	}
	close(f.block)
	waitPost(t, posted)()
	waitPost(t, posted)()
	if app.Fleet.ID != secondID {
		t.Fatalf("fleet = %s, want %s", app.Fleet.ID, secondID)
	}
}

func TestRefreshDiscoversAgainAndKeepsTheScreen(t *testing.T) {
	first := goldenFixture(t)
	second := goldenFixture(t)
	second.fleets = append(second.fleets, desktop.Fleet{ID: "f00000000e0ac", Name: "third"})
	calls := 0
	app := newDesktop(func() (desktop.ReadModel, error) {
		calls++
		if calls == 1 {
			return first, nil
		}
		return second, nil
	})
	app.Boot()
	tt := newTester(app)
	menu(t, tt, "Refresh now")
	if app.Model != desktop.ReadModel(second) {
		t.Fatal("Refresh did not discover the board again")
	}
	if app.Screen != desktop.BoardScreen || app.Fleet.ID != fleetID {
		t.Fatalf("Refresh left %v %s, want the Board screen of %s", app.Screen, app.Fleet.ID, fleetID)
	}
	mustText(t, tt, "third", "All good.")
}

func TestASupersededReloadStartsNoDetailRequest(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	tt := newTester(app)
	before := f.count("tasks")
	f.block, f.entered = make(chan struct{}), make(chan struct{}, 2)
	click(t, tt, "Chat")
	select {
	case <-f.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the window never read the board")
	}
	click(t, tt, "Chat")
	select {
	case <-f.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the second read never started")
	}
	close(f.block)
	deadline := time.After(5 * time.Second)
	for f.count("tasks") == before {
		select {
		case fn := <-posted:
			fn()
		case <-deadline:
			t.Fatal("no reload read the task list")
		}
	}
	if got := f.count("tasks") - before; got != 1 {
		t.Fatalf("the two reloads read the task list %d times, want only the last", got)
	}
	tt.Frame()
	mustText(t, tt, "Conversation")
}

func TestAPageThatFailsShowsTheErrorInTheViewer(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Fix login")
	f.taskErr = &desktop.APIError{Status: 503, Code: "unavailable", Message: "the board is restarting"}
	app.Retry()
	tt.Frame()
	mustText(t, tt, "The page could not be read", "the board is restarting")
	click(t, tt, "Close")
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("the close left %v", app.Screen)
	}
}

func TestOlderMessagesReadTheEarlierPage(t *testing.T) {
	f := goldenFixture(t)
	tl := f.timeline[fleetID]
	tl.Older = 42
	f.timeline[fleetID] = tl
	f.older = map[string]desktop.Timeline{fleetID: {
		Entries: []desktop.Entry{{Role: "operator", Text: "the earlier message", At: "2026-10-31T04:40:00Z"}},
	}}
	app := newApp(t, f)
	tt := newTester(app)
	mustText(t, tt, "Older messages")
	click(t, tt, "Older messages")
	mustText(t, tt, "the earlier message", "All good.")
	mustNotText(t, tt, "Older messages")
}

func TestTaskShowsDecisionHistory(t *testing.T) {
	f := goldenFixture(t)
	td := f.task[fleetID]
	f.extra = map[string]desktop.DecisionDetail{"d0": {Decision: td.Decisions[0], Task: td.Task, Body: td.Decisions[0].Question}}
	app := newApp(t, f)
	tt := newTesterAt(app, 2248, 900)
	click(t, tt, "Fix login")
	mustText(t, tt, "Rename the helper?", "Yes")
	click(t, tt, "Answer d1")
	if app.Screen != desktop.DecisionScreen || app.Ref != "d1" {
		t.Fatalf("the waiting row opened %v %q, want d1", app.Screen, app.Ref)
	}
	click(t, tt, "Back")
	click(t, tt, "Open d0")
	if app.Screen != desktop.DecisionScreen || app.Ref != "d0" {
		t.Fatalf("the history row opened %v %q, want d0", app.Screen, app.Ref)
	}
}

func TestAnOmittedTranscriptIsNoticed(t *testing.T) {
	f := goldenFixture(t)
	ad := f.attempt[fleetID]
	ad.Transcript = desktop.Transcript{Shown: true, More: true, Turns: []desktop.Turn{
		{Role: "supervisor", Text: "the last turn", At: "2026-11-01T04:41:00Z"},
	}}
	f.attempt[fleetID] = ad
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Fix login")
	click(t, tt, "attempt a1")
	mustText(t, tt, "the last turn", "Only the latest 50 entries are shown.")
}

func TestDecisionOptionsAreShownOnce(t *testing.T) {
	f := goldenFixture(t)
	dd := f.decision[fleetID]
	dd.Decision.Question = "Keep the old cookie name?\n\nWe made this earlier.\n\n1. Yes, keep it\n2. No, rename it\n\n1. Then update the docs."
	f.decision[fleetID] = dd
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Keep the old cookie name?")
	mustText(t, tt, "We made this earlier.", "Then update the docs.")
	for _, want := range []string{"Yes, keep it", "No, rename it"} {
		if n := countText(t, tt, want); n != 1 {
			t.Fatalf("%q is shown %d times, want once", want, n)
		}
	}
}

func TestARefreshErrorSurvivesAStaleLoad(t *testing.T) {
	f := goldenFixture(t)
	first := true
	app := newDesktop(func() (desktop.ReadModel, error) {
		if first {
			first = false
			return f, nil
		}
		return nil, desktop.ErrNoBoard
	})
	app.Boot()
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	tt := newTester(app)
	f.block, f.entered = make(chan struct{}), make(chan struct{}, 1)
	click(t, tt, "Chat")
	select {
	case <-f.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the window never read the board")
	}
	menu(t, tt, "Refresh now")
	deadline := time.After(5 * time.Second)
	for app.Err != desktop.ErrNoBoard.Error() {
		select {
		case fn := <-posted:
			fn()
		case <-deadline:
			t.Fatalf("the refresh error never arrived; the window shows %q", tt.Texts())
		}
	}
	tt.Frame()
	mustText(t, tt, "no board is running")
	close(f.block)
	waitPost(t, posted)()
	tt.Frame()
	mustText(t, tt, "no board is running")
	mustNotText(t, tt, "Nothing to show")
}

func TestRefreshCancelsTheEarlierDiscovery(t *testing.T) {
	f := goldenFixture(t)
	app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	app.Boot()
	f.stall, f.stallOnce = fleetID, true
	f.nameIn = make(chan struct{}, 1)
	f.nameOut = make(chan error, 1)
	app.NameTimeout = time.Hour
	base := f.count("name:" + secondID)
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	tt := newTester(app)
	menu(t, tt, "Refresh now")
	select {
	case <-f.nameIn:
	case <-time.After(5 * time.Second):
		t.Fatal("the first discovery never started")
	}
	menu(t, tt, "Refresh now")
	select {
	case err := <-f.nameOut:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("the earlier discovery ended with %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the earlier discovery was never canceled")
	}
	for i := 0; i < 6; i++ {
		waitPost(t, posted)()
	}
	if got := f.count("name:" + secondID); got != base+1 {
		t.Fatalf("the canceled discovery looked up %d later fleets, want 1", got-base)
	}
}

func TestACSRFRefusalShowsTheBoardMessage(t *testing.T) {
	f := goldenFixture(t)
	f.action = &desktop.APIError{Status: 403, Code: "csrf_required",
		Message: "the X-Hand-CSRF header is missing or wrong; read the session's token first"}
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Yes, keep it")
	click(t, tt, "Send answer")
	mustText(t, tt, "the X-Hand-CSRF header is missing or wrong")
	mustNotText(t, tt, "the board's API answers only on its loopback address")
}

func TestAStaleStatusLeavesTheAnswerSent(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Yes, keep it")
	f.fail = &desktop.APIError{Status: 503, Code: "unavailable", Message: "the board is restarting"}
	click(t, tt, "Send answer")
	mustText(t, tt, "Sent 1 · waiting…", "the answer was saved, but the fleet status could not be read", "the board is restarting")
	mustNotText(t, tt, "Send answer")
	if app.Busy {
		t.Fatal("the window is still busy after the answer was saved")
	}
	if app.Decision.Decision.Status != "answered" {
		t.Errorf("the decision is %q, want answered", app.Decision.Decision.Status)
	}
	mustText(t, tt, "Refresh")
}

func TestAnOtherOptionAsksForItsNote(t *testing.T) {
	f := goldenFixture(t)
	d := f.decision[fleetID]
	d.Options = append(d.Options, desktop.Option{Key: "3", Label: "Other", Value: "3. Other", Other: true})
	f.decision[fleetID] = d
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Other")
	mustText(t, tt, "Write your answer: that option asks for one.")
	click(t, tt, "Note")
	tt.Type("my own answer")
	mustNotText(t, tt, "Write your answer: that option asks for one.")
}

func TestAnAckLeavesTheOtherFleetsNeedsAlone(t *testing.T) {
	f := goldenFixture(t)
	before := len(f.status[secondID].Needs.Items)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Cookie fixed")
	click(t, tt, "Mark read")
	if got := len(f.status[secondID].Needs.Items); got != before {
		t.Fatalf("the second fleet lost a need: %d, want %d", got, before)
	}
}

func TestComposerEnterBreaksTheLineAndShowsNoHint(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Message the supervisor")
	tt.Type("one")
	tt.Key(0, ui.KeyEnter)
	tt.Type("two")
	tt.Frame()
	if got := f.count("send:" + fleetID); got != 0 {
		t.Fatalf("Enter sent the message %d times", got)
	}
	if app.Draft != "one\ntwo" {
		t.Fatalf("draft = %q, want a newline", app.Draft)
	}
	mustNotText(t, tt, "Enter sends · Shift+Enter starts a new line.")
}

func TestTheConversationReadsOldestFirstWithTheComposerBelow(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	texts := tt.Texts()
	at := func(s string) int {
		for i, x := range texts {
			if x == s {
				return i
			}
		}
		t.Fatalf("%q not on screen in %q", s, texts)
		return -1
	}
	e := app.Timeline.Entries
	if len(e) < 2 {
		t.Fatalf("fixture has %d entries", len(e))
	}
	if at(e[len(e)-1].Text) > at(e[0].Text) {
		t.Fatalf("the oldest message is below the newest in %q", texts)
	}
	if at("Message the supervisor") < at(e[0].Text) {
		t.Fatalf("the composer is above the messages in %q", texts)
	}
}

func TestTheWindowOpensOnTheTwoPanesAndAFleetSwitchKeepsThem(t *testing.T) {
	app := newLandingApp(t, goldenFixture(t))
	tt := newTester(app)
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("screen = %v, want the Board screen", app.Screen)
	}
	mustText(t, tt, "Keep the old cookie name?")
	click(t, tt, "second")
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("a fleet switch landed on %v, want the Board screen", app.Screen)
	}
}

func TestAQuietFleetOpensOnTheTwoPanesToo(t *testing.T) {
	f := goldenFixture(t)
	for id, st := range f.status {
		st.Needs = desktop.Needs{}
		f.status[id] = st
	}
	app := newLandingApp(t, f)
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("screen = %v, want the Board screen", app.Screen)
	}
	mustText(t, newTester(app), "All clear")
}

func TestAnAnswerMovesToTheNextNeed(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Yes, keep it")
	click(t, tt, "Send answer")
	mustText(t, tt, "Mark read")
	mustNotText(t, tt, "Send answer")
	if app.Screen != desktop.BoardScreen {
		t.Fatalf("an answer left the Board screen for %v", app.Screen)
	}
}

func TestTheLastReadReturnsToAnEmptyNeeds(t *testing.T) {
	f := goldenFixture(t)
	for id, st := range f.status {
		var keep []desktop.Need
		for _, n := range st.Needs.Items {
			if n.Report == "r1" {
				keep = append(keep, n)
			}
		}
		st.Needs.Items, st.Needs.Waiting = keep, len(keep)
		f.status[id] = st
	}
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Mark read")
	mustText(t, tt, "All clear")
}

func TestAnAnswerBeforeABlockedSupervisorRowReturnsToNeeds(t *testing.T) {
	f := goldenFixture(t)
	st := f.status[fleetID]
	st.Needs.Items = append([]desktop.Need{{Kind: "blocked", Ref: "s1", Word: "BLOCKED", Tone: "fail"}}, st.Needs.Items...)
	st.Needs.Waiting = len(st.Needs.Items)
	f.status[fleetID] = st
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Yes, keep it")
	click(t, tt, "Send answer")
	if app.Screen != desktop.BoardScreen || app.Ref != "" {
		t.Fatalf("moved to %v %q, want the Board screen", app.Screen, app.Ref)
	}
}

func TestAFailedAnswerOrReadDoesNotMove(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Yes, keep it")
	f.action = errors.New("boom")
	click(t, tt, "Send answer")
	mustText(t, tt, "Send answer")
	click(t, tt, "Cookie fixed")
	click(t, tt, "Mark read")
	mustText(t, tt, "Mark read")
	mustNotText(t, tt, "View a2")
}

func TestAStatusStillListingTheAnsweredItemIsSkipped(t *testing.T) {
	f := goldenFixture(t)
	f.keepNeeds = true
	st := f.status[fleetID]
	for i, n := range st.Needs.Items {
		if n.Decision == "d1" {
			st.Needs.Items[0], st.Needs.Items[i] = st.Needs.Items[i], st.Needs.Items[0]
		}
	}
	f.status[fleetID] = st
	app := newApp(t, f)
	tt := newTester(app)
	click(t, tt, "Chat")
	click(t, tt, "Yes, keep it")
	click(t, tt, "Send answer")
	mustText(t, tt, "View a2")
	mustNotText(t, tt, "Send answer")
}

func TestTheWorkingBannerSitsBelowTheLastMessage(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	texts := tt.Texts()
	idx := func(s string) int {
		for i, x := range texts {
			if strings.Contains(x, s) {
				return i
			}
		}
		t.Fatalf("%q not on screen in %q", s, texts)
		return -1
	}
	e := app.Timeline.Entries
	if idx("since the turn began") < idx(e[0].Text) || idx("since the turn began") > idx("Message the supervisor") {
		t.Fatalf("banner is not between the last message and the composer in %q", texts)
	}
}

func TestTheRailCountsTheWaitingNeeds(t *testing.T) {
	f := goldenFixture(t)
	st := f.status[fleetID]
	st.Needs.Waiting = 13
	f.status[fleetID] = st
	tt := newTester(newApp(t, f))
	mustText(t, tt, "13")
}

func TestTheConversationDotFollowsTheAgent(t *testing.T) {
	dot := func(f *fixture) bool {
		r, ok := newTester(newApp(t, f)).Find("Working")
		return ok && samePx(r.W, 6)
	}
	if !dot(goldenFixture(t)) {
		t.Error("no working dot while the agent works")
	}
	if dot(emptyFixture()) {
		t.Error("working dot while the agent is idle")
	}
}

func TestTheMastheadContextFigureIsMutedMono(t *testing.T) {
	tt := newTester(newApp(t, goldenFixture(t)))
	r, ok := tt.Find("Context 61%, 610K / 1M")
	if !ok {
		t.Fatalf("no figure in %q", tt.Texts())
	}
	if r.W < 60 {
		t.Errorf("figure is %v wide, a proportional face", r.W)
	}
	img := tt.Image()
	darkest := uint32(0xffff)
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			if red, _, _, _ := img.At(x, y).RGBA(); red < darkest {
				darkest = red
			}
		}
	}
	if got := darkest >> 8; got < uint32(kit.ColorsFor(false).ChatMuted.R) {
		t.Errorf("figure ink is %#x, darker than the muted tone", got)
	}
}

func railBadgeFill(t *testing.T, worst string) [3]uint8 {
	t.Helper()
	f := goldenFixture(t)
	st := f.status[fleetID]
	st.Needs.Waiting, st.Needs.Worst = 13, worst
	f.status[fleetID] = st
	tt := newTester(newApp(t, f))
	r, ok := tt.Find("13")
	if !ok {
		t.Fatalf("no badge in %q", tt.Texts())
	}
	red, green, blue, _ := tt.Image().At(int(r.X)-2, int(r.Y+r.H/2)).RGBA()
	return [3]uint8{uint8(red >> 8), uint8(green >> 8), uint8(blue >> 8)}
}

func TestTheRailBadgeIsTonedByTheWorstNeed(t *testing.T) {
	k := kit.ColorsFor(false)
	for worst, want := range map[string]ui.Color{"failure": k.FailBG, "decision": k.DecisionBG, "": k.NeutralBG} {
		if got := railBadgeFill(t, worst); got != [3]uint8{want.R, want.G, want.B} {
			t.Errorf("worst=%q: badge fill %v, want %v", worst, got, want)
		}
	}
}

func TestTheOverflowButtonIsTheGearAndSaysWhatItHolds(t *testing.T) {
	if desktop.OverflowIcon != "gear" {
		t.Errorf("overflow icon = %q", desktop.OverflowIcon)
	}
	tt := newTester(newApp(t, goldenFixture(t)))
	more, ok := tt.Find("More")
	if !ok {
		t.Fatalf("no More in %q", tt.Texts())
	}
	tt.Move(more.X+more.W/2, more.Y+more.H/2)
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText(desktop.OverflowTip) {
		t.Errorf("no tooltip on the overflow button in %q", tt.Texts())
	}
	if desktop.OverflowTip != "Refresh, models, notifications" || strings.Contains(strings.ToLower(desktop.OverflowTip), "browser") {
		t.Errorf("overflow tip = %q", desktop.OverflowTip)
	}
}

func rectInk(img *image.RGBA, r ui.Rect) int {
	x0, y0, x1, y1 := int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H)
	bg := img.RGBAAt(x0, y0)
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if img.RGBAAt(x, y) != bg {
				n++
			}
		}
	}
	return n
}

func TestTheOverflowButtonDrawsTheGearNotTheDots(t *testing.T) {
	k := kit.ColorsFor(false)
	ref := func(name string) int {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Row(c).Size(kit.Control, kit.Control).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, kit.Icon(name)).TextColor(k.Muted)
			})
		}, 60, 60)
		tt.Frame()
		return rectInk(tt.Image(), ui.Rect{W: 60, H: 60})
	}
	gear, dots := ref("gear"), ref("more")
	if gear == dots {
		t.Fatalf("gear and dots draw the same ink: %d", gear)
	}
	tt := sized(t, newApp(t, goldenFixture(t)), windowWidth, windowHeight, false)
	more, ok := tt.Find("More")
	if !ok {
		t.Fatalf("no More in %q", tt.Texts())
	}
	got := rectInk(tt.Image(), more)
	if d, o := abs(got-gear), abs(got-dots); d >= o {
		t.Errorf("the overflow button has %d inked pixels; the gear has %d and the dots %d", got, gear, dots)
	}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func TestTabReachesTheFleetNameAndShowsItsID(t *testing.T) {
	app := newApp(t, goldenFixture(t))
	tt := newTester(app)
	for i := 0; i < 20 && !tt.HasText(kit.FleetTip(app.Fleet.ID)); i++ {
		tt.Key(0, ui.KeyTab)
		tt.Advance(time.Second)
		tt.Frame()
	}
	if !tt.HasText(kit.FleetTip(app.Fleet.ID)) {
		t.Errorf("no fleet ID tip on focus, in %q", tt.Texts())
	}
}
