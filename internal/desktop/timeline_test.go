package desktop_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

func wake(at, text string) desktop.Entry { return desktop.Entry{Role: "hand", At: at, Text: text} }

func talk(t *testing.T) (*desktop.App, *time.Time) {
	t.Helper()
	f := goldenFixture(t)
	tl := f.timeline[fleetID]
	tl.Entries = []desktop.Entry{
		{Role: "supervisor", Ref: "s1", Model: "sonnet low", No: 12, At: "2026-10-31T12:02:00Z", Text: "Looking at **t1** now."},
		wake("2026-10-31T12:01:00Z", "wake: a1 reported"),
		{Role: "operator", No: 10, At: "2026-10-31T11:00:00Z", Text: "status?", Queued: true},
		{Role: "wakes", No: 9, At: "2026-10-30T13:34:00Z", Wakes: []desktop.Entry{
			wake("2026-10-30T13:30:00Z", "a1 started"), wake("2026-10-30T13:32:00Z", "a1 working"), wake("2026-10-30T13:34:00Z", "a1 reported"),
		}},
		{Role: "supervisor", Ref: "s1", Model: "sonnet low", No: 8, At: "2026-10-30T12:31:00Z", Text: "Morning. Three tasks are in the inbox:\n\n- t4 Write docs\n- t5 Add dark mode toggle\n- t6 Rename the cookie\n\nWant me to start one?"},
		{Role: "operator", No: 7, At: "2026-10-30T11:50:00Z", Text: "start on the login bug first: people get logged out after the SSO redirect, mostly on Safari"},
		wake("2026-10-30T11:40:00Z", "s1 started · claude sonnet low"),
		{Role: "operator", No: 5, At: "2026-10-30T11:35:00Z", Text: "morning"},
	}
	tl.Working = &desktop.Working{Ref: "s1", Since: "2026-10-31T12:00:00Z", Last: "2026-10-31T12:02:00Z", On: "since the turn began"}
	f.timeline[fleetID] = tl
	now := time.Date(2026, 10, 31, 12, 4, 12, 0, time.UTC)
	app := newApp(t, f)
	app.Now = func() time.Time { return now }
	return app, &now
}

func states(t *testing.T) (*desktop.App, *time.Time) {
	t.Helper()
	f := goldenFixture(t)
	st := f.status[fleetID]
	st.Needs = desktop.Needs{}
	f.status[fleetID] = st
	tl := f.timeline[fleetID]
	tl.Entries = []desktop.Entry{
		{Role: "supervisor", Ref: "s1", Model: "sonnet low", No: 9, At: "2026-10-31T12:06:00Z", Text: "Pushed both. **t1** is green."},
		{Role: "operator", No: 8, At: "2026-10-31T12:05:00Z", Text: "run the tests", Delivery: "delivered", Delivered: "2026-10-31T12:05:00Z"},
		{Role: "operator", No: 7, At: "2026-10-31T12:04:00Z", Text: "and lint, despite the block", Delivery: "typed anyway", Delivered: "2026-10-31T12:04:00Z"},
		{Role: "operator", No: 6, At: "2026-10-31T12:03:00Z", Text: "status?", Queued: true, Delivery: "queued"},
		{Role: "wakes", No: 5, At: "2026-10-31T12:02:00Z", Wakes: []desktop.Entry{
			wake("2026-10-31T12:00:00Z", "a1 started"), wake("2026-10-31T12:01:00Z", "a1 working"), wake("2026-10-31T12:02:00Z", "a1 reported"),
		}},
		{Role: "operator", No: 4, At: "2026-10-30T11:00:00Z", Text: "yesterday", Delivery: "delivered", Delivered: "2026-10-30T11:00:00Z"},
	}
	tl.Working = &desktop.Working{Ref: "s1", Since: "2026-10-31T12:00:00Z", Last: "2026-10-31T12:06:00Z", On: "since the turn began"}
	f.timeline[fleetID] = tl
	now := time.Date(2026, 10, 31, 12, 8, 0, 0, time.UTC)
	app := newApp(t, f)
	app.Now = func() time.Time { return now }
	return app, &now
}

func TestScenesTheConversationAsTheBoardDrawsIt(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			app, _ := states(t)
			tt := sized(t, app, 1100, 760, dark)
			mustText(t, tt, "Message from you", "Message from s1", "run the tests", "delivered 12:05",
				"typed anyway 12:04", "status?", "queued", "3 wakes", "12:00–12:02", "Sat, Oct 31",
				"· 8m · last output 2m ago · since the turn began")
			if !hasTextNode(tt, "live") {
				t.Fatal("no live badge")
			}
			mustNotText(t, tt, "a1 started")
			mustNotText(t, tt, "Fri, Oct 30")
			model, _ := tt.Find("sonnet low")
			said, _ := tt.Find("Message from s1")
			if at, ok := tt.Find("12:06"); !ok || model.H == 0 || model.Y+model.H > said.Y || at.Y < said.Y || at.Y+at.H > said.Y+said.H {
				t.Errorf("the model is at %v, the time at %v and the balloon at %v, want the model above the balloon and the time in it", model, at, said)
			}
			shotSized(t, tt, "23-conversation-"+name, 1100, 760)

			collapsed, _ := tt.Find("3 wakes")
			click(t, tt, "3 wakes")
			mustText(t, tt, "a1 started", "a1 working", "a1 reported", "12:00")
			wake, _ := tt.Find("a1 started")
			if wake.X < collapsed.X+13 {
				t.Errorf("the unfolded wake starts at %.0f, want it indented 14 from %.0f", wake.X, collapsed.X)
			}
			shotSized(t, tt, "24-conversation-unfolded-"+name, 1100, 760)
			click(t, tt, "3 wakes")
			mustNotText(t, tt, "a1 started")
		})
	}
}

func TestScenesScrolledUpTheLatestButtonReturnsToTheNewestEntry(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			app, _ := talk(t)
			tt := sized(t, app, 1100, 760, dark)
			mustNotText(t, tt, "Scroll to latest message")
			chat, _ := tt.Find("Supervisor")
			for range 4 {
				tt.Scroll(chat.X+100, chat.Y+150, 0, -400)
				tt.Frame()
			}
			mustText(t, tt, "Scroll to latest message", "morning")
			desktop.SetLatestNew(app, 2)
			tt.Frame()
			mustText(t, tt, "Scroll to latest, 2 new messages", "2")
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			shotSized(t, tt, "25-conversation-scrolled-"+name, 1100, 760)
			click(t, tt, "Scroll to latest, 2 new messages")
			tt.Advance(2 * time.Second)
			tt.Frame()
			mustNotText(t, tt, "Scroll to latest")
			if got := desktop.LatestNew(app); got != 0 {
				t.Errorf("the count is %d after returning to the bottom", got)
			}
			if r, ok := tt.Find("Looking at t1 now."); !ok || r.Y+r.H > 760 || r.H == 0 {
				t.Fatalf("the newest entry is at %v after the button", r)
			}
		})
	}
}

func TestTheWorkingLineCountsOnTheWindowsClock(t *testing.T) {
	app, now := talk(t)
	tt := sized(t, app, 1100, 760, false)
	mustText(t, tt, "· 4m · last output 2m ago")
	if !hasTextNode(tt, "live") {
		t.Fatal("the working row has no live badge")
	}
	*now = now.Add(3 * time.Minute)
	tt.Frame()
	mustText(t, tt, "· 7m · last output 5m ago")
}

func TestEachVoiceKeepsItsOwnSide(t *testing.T) {
	app, _ := talk(t)
	app.Timeline = desktop.Timeline{Entries: []desktop.Entry{
		{Role: "supervisor", Ref: "s1", No: 2, At: "2026-10-31T12:02:00Z", Text: "All clear."},
		{Role: "operator", No: 1, At: "2026-10-31T12:00:00Z", Text: "status?"},
	}}
	tt := sized(t, app, 1100, 760, false)
	composer, _ := tt.Find("Composer")
	you, _ := tt.Find("Message from you")
	sup, _ := tt.Find("Message from s1")
	if d := sup.X - composer.X; d < -1 || d > 1 {
		t.Errorf("the supervisor's balloon starts at %.1f, the column at %.1f", sup.X, composer.X)
	}
	if d := you.X + you.W - composer.X - composer.W; d < -1 || d > 1 {
		t.Errorf("the operator's balloon ends at %.1f, the column at %.1f", you.X+you.W, composer.X+composer.W)
	}
}

func TestTheTimeEndsTheLastLineOfABalloon(t *testing.T) {
	var full string
	ui.NewTester(func(c *ui.Context) {
		for w := float32(0); w < 1440-sideColumns-2*kit.Space16-96; w, _ = c.MeasureText(1e6, ui.Span{Text: full, Size: kit.Chat.Size, Font: kit.Sans}) {
			full += "m"
		}
	}, 10, 10)
	for _, tc := range []struct {
		name, role, text, last string
		beside                 bool
	}{
		{"a short reply", "supervisor", "Pushed both.", "Pushed both.", true},
		{"a short message", "operator", "run the tests", "run the tests", true},
		{"a reply that ends with a sentence", "supervisor", "- one\n\nThat is all.", "That is all.", true},
		{"a reply that ends with a list", "supervisor", "Two things:\n\n- one\n- two", "two", false},
		{"a reply that ends with code", "supervisor", "Run this:\n\n```\nmake test\n```", "make test", false},
		{"a last line with no room", "operator", full, full, false},
		{"a right-to-left message", "operator", "שלום", "שלום", false},
		{"a reply that ends right to left", "supervisor", "Done.\n\nمرحبا", "مرحبا", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := talk(t)
			app.Chat = 900
			app.Timeline = desktop.Timeline{Entries: []desktop.Entry{{Role: tc.role, Ref: "s1", No: 1, At: "2026-10-31T12:00:00Z", Text: tc.text}}}
			tt := sized(t, app, 1440, 900, false)
			label := "Message from you"
			if tc.role == "supervisor" {
				label = "Message from s1"
			}
			box, _ := tt.Find(label)
			last, ok := tt.Find(tc.last)
			at, timed := tt.Find("Oct 31 12:00")
			var width float32
			ui.NewTester(func(c *ui.Context) {
				width, _ = c.MeasureText(1e6, ui.Span{Text: tc.last, Size: kit.Chat.Size, Font: kit.Sans})
			}, 10, 10)
			if !ok || !timed || at.X < box.X || at.Y < box.Y || at.X+at.W > box.X+box.W || at.Y+at.H > box.Y+box.H {
				t.Fatalf("the time is at %v and the text at %v, want both in the balloon at %v", at, last, box)
			}
			if tc.beside && (at.Y >= last.Y+last.H || at.X < last.X+width) {
				t.Errorf("the time is at %v, want it after the last line %v", at, last)
			}
			if !tc.beside && at.Y < last.Y+last.H {
				t.Errorf("the time is at %v, want a line of its own under %v", at, last)
			}
		})
	}
}

func TestALongBalloonFillsTheColumnAndAShortOneHugsItsWords(t *testing.T) {
	long := strings.Repeat("measure ", 200)
	for _, tc := range []struct {
		name, text string
		fills      bool
	}{{"long", long, true}, {"short", "ok", false}} {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := talk(t)
			app.Timeline = desktop.Timeline{Entries: []desktop.Entry{
				{Role: "supervisor", Ref: "s1", No: 2, At: "2026-10-31T12:02:00Z", Text: tc.text},
				{Role: "operator", No: 1, At: "2026-10-31T12:00:00Z", Text: tc.text},
			}}
			tt := sized(t, app, 1920, 900, false)
			column := float32(1920 - sideColumns - 2*kit.Space16)
			for _, label := range []string{"Message from s1", "Message from you"} {
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("no %q", label)
				}
				if tc.fills && (r.W > column-24 || r.W < column-64) {
					t.Errorf("%q is %.0f wide in a %.0f column, want all of it but a small indent", label, r.W, column)
				}
				if !tc.fills && r.W > 250 {
					t.Errorf("%q is %.0f wide, want it to hug its words", label, r.W)
				}
			}
		})
	}
}

func TestMessageTextIs16OnA22Line(t *testing.T) {
	app, _ := talk(t)
	run := strings.Repeat("W", 12)
	var width float32
	ui.NewTester(func(c *ui.Context) {
		width, _ = c.MeasureText(1e6, ui.Span{Text: run, Size: kit.Chat.Size, Font: kit.Sans})
	}, 10, 10)
	for _, tc := range []struct {
		role, text string
		lines      float32
	}{{"operator", run + "\nx", 2}, {"supervisor", run, 1}} {
		app.Timeline = desktop.Timeline{Entries: []desktop.Entry{
			{Role: tc.role, Ref: "s1", No: 1, At: "2026-10-31T12:00:00Z", Text: tc.text},
		}}
		tt := sized(t, app, 1100, 760, false)
		r, ok := tt.Find(tc.text)
		if d := r.H - tc.lines*kit.Chat.Line; !ok || d < -0.5 || d > 0.5 {
			t.Fatalf("the %s text box is %v, want %v px lines", tc.role, r, kit.Chat.Line)
		}
		if tc.role == "operator" {
			if d := r.W - width; d < -3 || d > 3 {
				t.Errorf("the run is %.0f wide, want %.0f at %v px", r.W, width, kit.Chat.Size)
			}
		}
	}
}

func TestTheConversationFillsItsPane(t *testing.T) {
	app, _ := talk(t)
	app.Chat = 900
	tt := sized(t, app, 1800, 1400, false)
	for _, page := range []bool{false, true} {
		width := float32(1800 - sideColumns)
		if page {
			app.OpenRef("t3")
			tt.Frame()
			tt.Frame()
			width = app.Chat
		}
		composer, _ := tt.Find("Composer")
		sup, _ := tt.Find("Message from s1")
		you, _ := tt.Find("Message from you")
		if d := composer.W - (width - 2*kit.Space16); d < -1 || d > 1 {
			t.Errorf("page %v: the composer is %.0f wide in a %.0f pane, want %d beside it", page, composer.W, width, kit.Space16)
		}
		if d := sup.X - composer.X; d < -1 || d > 1 {
			t.Errorf("page %v: the supervisor's balloon starts at %.1f, the column at %.1f", page, sup.X, composer.X)
		}
		if d := you.X + you.W - composer.X - composer.W; d < -1 || d > 1 {
			t.Errorf("page %v: the operator's balloon ends at %.1f, the column at %.1f", page, you.X+you.W, composer.X+composer.W)
		}
	}
}

func TestLiveShowsWithoutATurn(t *testing.T) {
	app, _ := talk(t)
	app.Timeline.Working = nil
	app.Timeline.Live = true
	tt := sized(t, app, 1100, 760, false)
	if !hasTextNode(tt, "live") {
		t.Fatalf("live is true with no turn, and the conversation has no live badge in %q", tt.Texts())
	}
	sup := *app.Status.Supervisor
	sup.Status, sup.Live = "exited", false
	app.Status.Supervisor = &sup
	tt.Frame()
	if hasTextNode(tt, "live") {
		t.Fatalf("the supervisor has ended and the conversation still says live: %q", tt.Texts())
	}
}

func TestTheModelShowsOnlyWhenItChanged(t *testing.T) {
	app, _ := talk(t)
	app.Timeline = desktop.Timeline{Entries: []desktop.Entry{
		{Role: "supervisor", Ref: "s1", Model: "sonnet low", No: 4, At: "2026-10-31T12:04:00Z", Text: "fourth"},
		{Role: "supervisor", Ref: "s1", Model: "sonnet low", No: 3, At: "2026-10-31T12:03:00Z", Text: "third"},
		{Role: "supervisor", Ref: "s2", Model: "opus high", No: 2, At: "2026-10-31T12:02:00Z", Text: "second"},
	}}
	tt := sized(t, app, 1100, 760, false)
	if n := countText(t, tt, "sonnet low"); n != 1 {
		t.Errorf("sonnet low shows %d times, want once", n)
	}
	if n := countText(t, tt, "opus high"); n != 1 {
		t.Errorf("opus high shows %d times, want once", n)
	}
	mustText(t, tt, "fourth", "third", "second")
}

func TestTheOperatorTimeCarriesTheDeliveryState(t *testing.T) {
	app, _ := talk(t)
	app.Timeline = desktop.Timeline{Entries: []desktop.Entry{
		{Role: "operator", No: 3, At: "2026-10-31T12:03:00Z", Text: "later", Delivery: "delivered", Delivered: "2026-10-31T12:07:00Z"},
		{Role: "operator", No: 2, At: "2026-10-31T12:02:00Z", Text: "anyway", Delivery: "typed anyway", Delivered: "2026-10-31T12:03:00Z"},
		{Role: "operator", No: 1, At: "2026-10-31T12:01:00Z", Text: "waiting", Delivery: "queued"},
	}}
	tt := sized(t, app, 1100, 760, false)
	mustText(t, tt, "12:03 · delivered 12:07", "12:02 · typed anyway 12:03", "12:01 · queued")
}

func TestTheLatestCountIsSpokenOnceItHolds(t *testing.T) {
	app, now := talk(t)
	tt := sized(t, app, 1100, 760, false)
	chat, _ := tt.Find("Supervisor")
	for range 4 {
		tt.Scroll(chat.X+100, chat.Y+150, 0, -400)
		tt.Frame()
	}
	desktop.SetLatestNew(app, 2)
	tt.Frame()
	for _, said := range tt.Announcements() {
		if said == "2 new messages" {
			t.Fatal("the count was spoken before it had held")
		}
	}
	*now = now.Add(time.Second)
	tt.Frame()
	said := tt.Announcements()
	if len(said) != 1 || said[0] != "2 new messages" {
		t.Fatalf("announcements = %q, want the count once", said)
	}
	tt.Frame()
	for _, again := range tt.Announcements() {
		if again == "2 new messages" {
			t.Fatal("the count was spoken again on a later frame")
		}
	}
}

func TestTheLatestButtonMovesTheFocusToTheMessageBoxOnAKeyboardClick(t *testing.T) {
	app, _ := talk(t)
	tt := sized(t, app, 1100, 760, false)
	chat, _ := tt.Find("Supervisor")
	for range 4 {
		tt.Scroll(chat.X+100, chat.Y+150, 0, -400)
		tt.Frame()
	}
	click(t, tt, "Message the supervisor")
	for range 3 {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused("Scroll to latest message") {
			break
		}
	}
	if !tt.Focused("Scroll to latest message") {
		t.Fatal("Tab from the message box did not reach the latest button")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	if !tt.Focused("Message the supervisor") {
		t.Fatal("a keyboard activation left the focus on the button, not the message box")
	}
}

func TestTheLatestButtonKeepsTheKeyboardFocusOnAPointerClick(t *testing.T) {
	app, _ := talk(t)
	tt := sized(t, app, 1100, 760, false)
	chat, _ := tt.Find("Supervisor")
	for range 4 {
		tt.Scroll(chat.X+100, chat.Y+150, 0, -400)
		tt.Frame()
	}
	click(t, tt, "Message the supervisor")
	if !tt.Focused("Message the supervisor") {
		t.Fatal("the message box did not take the focus")
	}
	click(t, tt, "Scroll to latest message")
	if !tt.Focused("Message the supervisor") {
		t.Fatal("the pointer click on the latest button moved the focus")
	}
}

func TestADayDividerKeepsTimesShortAfterIt(t *testing.T) {
	app, _ := talk(t)
	tt := sized(t, app, 1100, 760, false)
	mustText(t, tt, "Oct 30 11:35", "Sat, Oct 31", "11:00", "12:02")
	if n := countText(t, tt, "Sat, Oct 31"); n != 1 {
		t.Errorf("the day divider shows %d times, want once", n)
	}
	mustNotText(t, tt, "Oct 31 11:00")
	mustNotText(t, tt, "Oct 31 12:02")
}

func filled(t *testing.T, n int) (*desktop.App, *ui.Tester) {
	t.Helper()
	app, _ := talk(t)
	entries := make([]desktop.Entry, 0, n)
	for i := range n {
		entries = append(entries, desktop.Entry{Role: "hand", At: "2026-10-31T12:00:00Z", Text: fmt.Sprintf("filler %02d", n-1-i)})
	}
	app.Timeline = desktop.Timeline{Entries: entries}
	return app, sized(t, app, 1100, 760, false)
}

func TestANewEntryArrivingWhilePinnedStaysInView(t *testing.T) {
	app, tt := filled(t, 40)
	mustNotText(t, tt, "Scroll to latest message")
	app.Timeline.Entries = append([]desktop.Entry{
		{Role: "supervisor", Ref: "s1", No: 99, At: "2026-11-01T09:00:00Z", Text: "arrived while pinned"},
	}, app.Timeline.Entries...)
	tt.Frame()
	view, ok := tt.Find("The conversation")
	if !ok {
		t.Fatal("no conversation viewport")
	}
	r, ok := tt.Find("arrived while pinned")
	if !ok || r.H == 0 || r.Y < view.Y || r.Y+r.H > view.Y+view.H {
		t.Fatalf("the new entry is at %v, outside the viewport %v", r, view)
	}
	mustNotText(t, tt, "Scroll to latest message")
}

func TestAnEntryArrivingWhileScrolledUpMovesNothing(t *testing.T) {
	app, tt := filled(t, 40)
	chat, _ := tt.Find("Supervisor")
	for range 4 {
		tt.Scroll(chat.X+100, chat.Y+150, 0, -400)
		tt.Frame()
	}
	mustText(t, tt, "Scroll to latest message")
	before, ok := tt.Find("filler 05")
	if !ok || before.H == 0 {
		t.Fatalf("filler 05 is at %v, want it in view", before)
	}
	app.Timeline.Entries = append([]desktop.Entry{
		{Role: "supervisor", Ref: "s1", No: 100, At: "2026-11-01T10:00:00Z", Text: "arrived while scrolled up"},
	}, app.Timeline.Entries...)
	tt.Frame()
	after, _ := tt.Find("filler 05")
	if after != before {
		t.Errorf("filler 05 moved from %v to %v as an entry arrived", before, after)
	}
	mustText(t, tt, "Scroll to latest message")
}

func TestScenesRefsInAReplyAreLinks(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			app, _ := states(t)
			f := goldenFixture(t)
			tl := f.timeline[fleetID]
			tl.Entries = []desktop.Entry{{Role: "supervisor", Ref: "s1", Model: "sonnet low", No: 9, At: "2026-10-31T12:06:00Z",
				Text: "Task t1 is green: attempt a1 reported in r1, and decision d1 waits for you.\n\n- `t1` stays code, as does a2 in `a2`\n- see [the report](https://example.com/t1) and w5, #6"}}
			f.timeline[fleetID] = tl
			app = newApp(t, f)
			tt := sized(t, app, 1100, 760, dark)
			mustText(t, tt, "t1", "a1", "r1", "d1")
			shotSized(t, tt, "77-reply-refs-"+name, 1100, 760)
		})
	}
}
