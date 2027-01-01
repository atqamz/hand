package desktop_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

func queued(app *desktop.App) chan func() {
	posted := make(chan func(), 64)
	app.Post = func(fn func()) { posted <- fn }
	return posted
}

func selectUnanswered(t *testing.T, f *fixture, app *desktop.App, posted chan func(), fleet string) (answer func()) {
	t.Helper()
	return unanswered(t, f, posted, func() { app.SelectFleet(fleet) })
}

func unanswered(t *testing.T, f *fixture, posted chan func(), act func()) (answer func()) {
	t.Helper()
	f.block, f.entered = make(chan struct{}), make(chan struct{}, 64)
	act()
	pumpUntil(t, posted, func() bool { return len(f.entered) > 0 })
	return func() {
		close(f.block)
		settle(t, posted)
	}
}

func bothThemes(tt *ui.Tester, check func()) {
	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		tt.Frame()
		check()
	}
}

func TestAFleetReadBeforeIsShownBeforeTheBoardAnswers(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	app.SelectFleet(secondID)
	app.SelectFleet(fleetID)
	entries, needs, groups := len(app.Timeline.Entries), len(app.Status.Needs.Items), len(app.Tasks.Groups)
	if entries == 0 || needs == 0 || groups == 0 {
		t.Fatalf("the fixture has %d messages, %d needs and %d task groups", entries, needs, groups)
	}
	title := app.Title()
	app.SelectFleet(secondID)
	posted := queued(app)
	tt := newTesterAt(app, 1400, 900)
	answer := selectUnanswered(t, f, app, posted, fleetID)
	bothThemes(tt, func() {
		if len(app.Timeline.Entries) != entries || len(app.Status.Needs.Items) != needs || len(app.Tasks.Groups) != groups {
			t.Errorf("with no read answered the window holds %d messages, %d needs and %d task groups",
				len(app.Timeline.Entries), len(app.Status.Needs.Items), len(app.Tasks.Groups))
		}
		mustText(t, tt, "Stale · retrying")
		for _, s := range []string{"Reading the board", "Reading the conversation", "No messages", "unknown", "since the turn began", "live"} {
			mustNotText(t, tt, s)
		}
		if got := app.Title(); got != "Hand · golden" {
			t.Errorf("title = %q while the needs are from memory", got)
		}
	})
	answer()
	tt.Frame()
	mustNotText(t, tt, "Stale · retrying")
	mustText(t, tt, "since the turn began")
	if got := app.Title(); got != title {
		t.Errorf("title = %q after the board answered, want %q", got, title)
	}
}

func TestNothingIsSentFromARecalledBoard(t *testing.T) {
	blockedSupervisor := func(st *desktop.Status) {
		sup := *st.Supervisor
		sup.Blocked, sup.Keys = true, &desktop.Keys{}
		st.Supervisor = &sup
	}
	for _, tc := range []struct {
		name, request string
		status        func(*desktop.Status)
		act           func(f *fixture, app *desktop.App)
	}{
		{"answer", "answer:d1", nil, func(f *fixture, app *desktop.App) {
			app.Decision = f.decision[fleetID]
			app.AnswerChoice, app.AnswerNote = f.decision[fleetID].Options[0].Value, "go"
			app.Answer()
		}},
		{"acknowledge", "ack:r1", nil, func(_ *fixture, app *desktop.App) { app.Ack("r1") }},
		{"interrupt", "control:interrupt", nil, func(_ *fixture, app *desktop.App) { app.Supervise("interrupt") }},
		{"stop", "control:stop", nil, func(_ *fixture, app *desktop.App) { app.PressStop(); app.PressStop() }},
		{"keys", "keys:enter", blockedSupervisor, func(_ *fixture, app *desktop.App) { app.Press("Enter", "enter") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := goldenFixture(t)
			if tc.status != nil {
				st := f.status[fleetID]
				tc.status(&st)
				f.status[fleetID] = st
			}
			app := newApp(t, f)
			app.SelectFleet(secondID)
			posted := queued(app)
			answer := selectUnanswered(t, f, app, posted, fleetID)
			tc.act(f, app)
			if app.Busy || app.StopArmed {
				t.Errorf("an action started on the recalled board: busy %v, stop armed %v", app.Busy, app.StopArmed)
			}
			answer()
			if got := f.count(tc.request); got != 0 {
				t.Fatalf("%s was sent %d times from the recalled board", tc.request, got)
			}
			tc.act(f, app)
			settle(t, posted)
			if got := f.count(tc.request); got != 1 {
				t.Fatalf("%s was sent %d times once the board had answered, want 1", tc.request, got)
			}
		})
	}
}

func twoQuietFleets() *fixture {
	f := clearFixture()
	f.fleets = append(f.fleets, desktop.Fleet{ID: secondID, Name: "second"})
	f.status[secondID], f.timeline[secondID], f.tasks[secondID] = f.status[fleetID], desktop.Timeline{}, desktop.Tasks{}
	return f
}

func TestAnUnreadPaneSaysItIsBeingRead(t *testing.T) {
	empty := []string{"All clear", "No tasks", "No messages"}
	for _, tc := range []struct {
		name    string
		readOne bool
		width   int
		reading []string
	}{
		{"never read", false, 1400, []string{"Reading the board", "Reading the conversation"}},
		{"never read, narrow", false, 400, []string{"Reading the board"}},
		{"read and empty", true, 1400, []string{"Reading the tasks", "Reading the conversation"}},
		{"read and empty, narrow", true, 400, []string{"Reading the board"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := twoQuietFleets()
			app := newApp(t, f)
			if tc.readOne {
				app.SelectFleet(secondID)
				app.SelectFleet(fleetID)
			}
			posted := queued(app)
			tt := newTesterAt(app, tc.width, 900)
			app.Tab = "needs"
			answer := selectUnanswered(t, f, app, posted, secondID)
			bothThemes(tt, func() {
				mustText(t, tt, tc.reading...)
				for _, s := range empty {
					mustNotText(t, tt, s)
				}
			})
			answer()
			tt.Frame()
			for _, s := range tc.reading {
				mustNotText(t, tt, s)
			}
			mustText(t, tt, "All clear")
		})
	}
}

func TestTheMarkStaysUntilEveryKeptPartIsRead(t *testing.T) {
	send := func(app *desktop.App) {
		app.Draft = "go on"
		app.Send()
	}
	type markCase struct {
		name          string
		act           func(f *fixture, app *desktop.App)
		then          func(t *testing.T, f *fixture, app *desktop.App, posted chan func())
		marked        bool
		says, neverIn []string
	}
	cases := []markCase{
		{name: "a message", act: func(_ *fixture, app *desktop.App) { send(app) },
			marked: true, says: []string{"Reading the tasks"}, neverIn: []string{"No tasks"}},
		{name: "a message answered without the conversation", act: func(f *fixture, app *desktop.App) {
			f.stale = true
			send(app)
		}, marked: true, says: []string{"Reading the tasks", "All good."}, neverIn: []string{"No tasks", "No messages"}},
		{name: "back to the Board and a message before its load ends",
			act: func(_ *fixture, app *desktop.App) { app.Show(desktop.SkillsScreen) },
			then: func(t *testing.T, f *fixture, app *desktop.App, posted chan func()) {
				answer := unanswered(t, f, posted, func() { app.Show(desktop.BoardScreen) })
				send(app)
				answer()
			}, says: []string{"Fix login"}, neverIn: []string{"Reading the tasks", "No tasks"}},
		{name: "a document opened and refreshed before the load ends", act: func(_ *fixture, app *desktop.App) {
			if err := app.OpenLink("handboard://view/" + fleetID + "/doc/reports/t1/design.md"); err != nil {
				panic(err)
			}
			app.Reload()
		}},
	}
	for _, page := range []struct {
		name   string
		screen desktop.Screen
	}{
		{"Tasks", desktop.TasksScreen},
		{"Skills", desktop.SkillsScreen},
		{"Alerts", desktop.AlertsScreen},
		{"Conversation", desktop.HistoryScreen},
		{"Companion", desktop.PhoneScreen},
		{"Accounts", desktop.AccountsScreen},
	} {
		cases = append(cases,
			markCase{name: "a message on " + page.name + " before its load ends", act: func(_ *fixture, app *desktop.App) {
				app.Show(page.screen)
				send(app)
			}},
			markCase{name: page.name + " whose first load fails", act: func(f *fixture, app *desktop.App) {
				f.fail = &desktop.APIError{Status: 503, Code: "gone", Message: "the host is gone"}
				app.Show(page.screen)
			}, marked: true})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := withDocs(t, twoQuietFleets())
			f.timeline[fleetID] = desktop.Timeline{Live: true}
			app := newDesktop(func() (desktop.ReadModel, error) { return cachedCursors{f}, nil })
			draftDir(t, app)
			clock := newFakeClock()
			app.Clock, app.Now = clock, clock.Now
			app.Boot()
			app.StartRefresh()
			app.SelectFleet(secondID)
			golden := goldenFixture(t)
			f.tasks[fleetID], f.timeline[fleetID] = golden.tasks[fleetID], golden.timeline[fleetID]
			posted := queued(app)
			tt := newTesterAt(app, 1400, 900)
			answer := selectUnanswered(t, f, app, posted, fleetID)
			tt.Frame()
			if countExact(tt, "live") != 0 {
				t.Errorf("a conversation kept from before says live: %q", tt.Texts())
			}
			tc.act(f, app)
			answer()
			if tc.then != nil {
				tc.then(t, f, app, posted)
			}
			bothThemes(tt, func() {
				if tc.marked {
					mustText(t, tt, "Stale · retrying")
				} else {
					mustNotText(t, tt, "Stale · retrying")
				}
				for _, s := range tc.says {
					mustText(t, tt, s)
				}
				for _, s := range tc.neverIn {
					mustNotText(t, tt, s)
				}
			})
			f.stale, f.fail = false, nil
			clock.Advance(time.Minute)
			settle(t, posted)
			tt.Frame()
			mustNotText(t, tt, "Stale · retrying")
			if app.Screen != desktop.BoardScreen {
				app.Show(desktop.BoardScreen)
				settle(t, posted)
				tt.Frame()
				mustNotText(t, tt, "Stale · retrying")
			}
			if len(app.Tasks.Groups) == 0 || len(app.Timeline.Entries) == 0 {
				t.Errorf("the board answered and the window holds %d task groups and %d messages", len(app.Tasks.Groups), len(app.Timeline.Entries))
			}
		})
	}
}

func TestAKeptFleetsDocumentStaysWhenTheTasksCannotBeRead(t *testing.T) {
	f := withDocs(t, goldenFixture(t))
	app := newApp(t, f)
	app.SelectFleet(secondID)
	posted := queued(app)
	tt := newTesterAt(app, 1400, 900)
	answer := selectUnanswered(t, f, app, posted, fleetID)
	f.tasksErr = errors.New("the tasks read failed")
	if err := app.OpenLink("handboard://view/" + fleetID + "/doc/reports/t1/design.md"); err != nil {
		t.Fatal(err)
	}
	answer()
	app.Reload()
	settle(t, posted)
	tt.Frame()
	if app.Err != "" {
		t.Errorf("the document page shows the error %q", app.Err)
	}
	mustText(t, tt, "Nightly export pipeline: design")
}

func TestAPageWhoseLoadAMessageCutsOffIsReadByThePoll(t *testing.T) {
	for _, tc := range []struct {
		name, reading string
		open          func(app *desktop.App)
	}{
		{"Alerts", "Reading the alerts", func(app *desktop.App) { app.Show(desktop.AlertsScreen) }},
		{"a task", "Reading t1…", func(app *desktop.App) { app.OpenRef("t1") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := goldenFixture(t)
			app := newDesktop(func() (desktop.ReadModel, error) { return cachedCursors{f}, nil })
			draftDir(t, app)
			clock := newFakeClock()
			app.Clock, app.Now = clock, clock.Now
			app.Boot()
			app.StartRefresh()
			posted := queued(app)
			tt := newTesterAt(app, 1400, 900)
			answer := unanswered(t, f, posted, func() { tc.open(app) })
			app.Draft = "go on"
			app.Send()
			answer()
			tt.Frame()
			mustText(t, tt, tc.reading)
			clock.Advance(time.Minute)
			settle(t, posted)
			bothThemes(tt, func() { mustNotText(t, tt, tc.reading) })
		})
	}
}

func TestARecalledBoardThatCannotBeReadStaysMarked(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	entries := len(app.Timeline.Entries)
	app.SelectFleet(secondID)
	f.fail = &desktop.APIError{Status: 503, Code: "gone", Message: "the host is gone"}
	app.SelectFleet(fleetID)
	tt := newTesterAt(app, 1400, 900)
	mustText(t, tt, "Stale · retrying", "The board could not be read")
	mustNotText(t, tt, "No messages")
	if got := len(app.Timeline.Entries); got != entries {
		t.Errorf("the window holds %d of %d recalled messages", got, entries)
	}
	app.Ack("r1")
	if got := f.count("ack:r1"); got != 0 {
		t.Errorf("acknowledged %d times on a board that was never read again", got)
	}
}

func TestARecalledConversationHoldsTheNewestPage(t *testing.T) {
	f := goldenFixture(t)
	long := desktop.Timeline{}
	for i := 119; i >= 0; i-- {
		long.Entries = append(long.Entries, desktop.Entry{Role: "operator", Text: fmt.Sprint("message ", i), Input: int64(i + 1)})
	}
	f.timeline[fleetID] = long
	app := newApp(t, f)
	app.SelectFleet(secondID)
	posted := queued(app)
	answer := selectUnanswered(t, f, app, posted, fleetID)
	defer answer()
	if got, older := len(app.Timeline.Entries), app.Timeline.Older; got != 50 || older != 70 {
		t.Fatalf("recalled %d messages with %d older, want 50 and 70", got, older)
	}
	if got := app.Timeline.Entries[0].Text; got != "message 119" {
		t.Errorf("the first recalled message is %q, want the newest", got)
	}
}

func TestARecalledConversationJoinsNoGap(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	app.SelectFleet(secondID)
	f.timeline[fleetID] = desktop.Timeline{Older: 200, Entries: []desktop.Entry{{Role: "supervisor", Text: "much later", At: "2026-11-02T04:41:00Z"}}}
	app.SelectFleet(fleetID)
	if got := app.Timeline; len(got.Entries) != 1 || got.Older != 200 {
		t.Fatalf("%d messages with %d older, want only the newest page, so that the rest can be loaded", len(got.Entries), got.Older)
	}
}

type cachedCursors struct{ *fixture }

func (m cachedCursors) Poll(ctx context.Context, id string, screen desktop.Screen, ref string, since desktop.PollCursors) (desktop.Poll, error) {
	p, err := m.fixture.Poll(ctx, id, screen, ref, since)
	p.StatusFresh = p.StatusFresh && since.Status.Fresh
	p.ScreenFresh = p.ScreenFresh && since.Screen.Fresh
	p.TasksFresh = p.TasksFresh && since.Tasks.Fresh
	p.TimelineFresh = p.TimelineFresh && since.Timeline.Fresh
	return p, err
}

func TestALinkThatCancelsTheFirstReadStillReadsTheFleet(t *testing.T) {
	f := goldenFixture(t)
	f.status[secondID], f.timeline[secondID], f.tasks[secondID] = f.status[fleetID], f.timeline[fleetID], f.tasks[fleetID]
	app := newDesktop(func() (desktop.ReadModel, error) { return cachedCursors{f}, nil })
	draftDir(t, app)
	clock := newFakeClock()
	app.Clock, app.Now = clock, clock.Now
	app.Boot()
	app.StartRefresh()
	posted := queued(app)
	tt := newTesterAt(app, 1400, 900)
	if err := app.OpenLink("handboard://view/" + secondID + "/doc/reports/t2/design.md"); err != nil {
		t.Fatal(err)
	}
	settle(t, posted)
	tt.Frame()
	mustNotText(t, tt, "All clear")
	mustNotText(t, tt, "No messages")
	clock.Advance(time.Minute)
	settle(t, posted)
	if len(app.Status.Needs.Items) == 0 || len(app.Timeline.Entries) == 0 || len(app.Tasks.Groups) == 0 {
		t.Fatalf("after a poll the window holds %d needs, %d messages and %d task groups",
			len(app.Status.Needs.Items), len(app.Timeline.Entries), len(app.Tasks.Groups))
	}
}

func TestALinkIntoTheOpenFleetKeepsItsBoard(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	posted := queued(app)
	reads := f.count("status:" + fleetID)
	for _, page := range []string{"doc/reports/t2/design.md", ""} {
		if err := app.OpenLink("handboard://view/" + fleetID + "/" + page); err != nil {
			t.Fatal(err)
		}
		if app.Status.Supervisor == nil || len(app.Timeline.Entries) == 0 {
			t.Fatalf("the link %q emptied the open fleet", page)
		}
	}
	settle(t, posted)
	if app.Screen != desktop.BoardScreen {
		t.Errorf("a link to the fleet left the window on screen %d", app.Screen)
	}
	if got := f.count("status:"+fleetID) - reads; got != 1 {
		t.Errorf("%d status reads, want only the one of the link to the board", got)
	}
}

func TestARemovedFleetIsForgotten(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	app.SelectFleet(secondID)
	app.SelectFleet(fleetID)
	both := f.fleets
	f.fleets = both[:1]
	app.Refresh()
	f.fleets = both
	app.Refresh()
	posted := queued(app)
	answer := selectUnanswered(t, f, app, posted, secondID)
	defer answer()
	if len(app.Timeline.Entries) != 0 || len(app.Tasks.Groups) != 0 || app.Status.Supervisor != nil {
		t.Fatal("a fleet that left the list still had its board")
	}
}
