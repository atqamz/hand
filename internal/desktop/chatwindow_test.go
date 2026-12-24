package desktop_test

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

func longTalk(n int) []desktop.Entry {
	out := make([]desktop.Entry, 0, n)
	for i := n - 1; i >= 0; i-- {
		e := desktop.Entry{Key: fmt.Sprintf("k%04d", i), At: "2026-10-31T12:00:00Z"}
		switch {
		case i%32 == 16:
			e.Role = "wakes"
			for w := range 6 {
				at := fmt.Sprintf("2026-10-31T%02d:%02d:00Z", 10+i/60, i%60)
				e.At = at
				e.Wakes = append(e.Wakes, desktop.Entry{Role: "hand", At: at, Text: fmt.Sprintf("grouped %04d-%d", i, w)})
			}
		case i%8 == 0:
			e.Role, e.Ref, e.Text = "supervisor", "s1", fmt.Sprintf("answer %04d %s", i, strings.Repeat("the redirect drops the cookie ", 8))
		case i%8 == 4:
			e.Role, e.Text = "operator", fmt.Sprintf("ask %04d", i)
		default:
			e.Role, e.Text = "hand", fmt.Sprintf("wake %04d", i)
		}
		out = append(out, e)
	}
	return out
}

func handTalk(n int) []desktop.Entry {
	out := make([]desktop.Entry, 0, n)
	for i := n - 1; i >= 0; i-- {
		out = append(out, desktop.Entry{Key: fmt.Sprintf("k%04d", i), At: "2026-10-31T12:00:00Z", Role: "hand", Text: fmt.Sprintf("wake %04d", i)})
	}
	return out
}

func conversation(t *testing.T, entries []desktop.Entry, dark bool) (*desktop.App, *ui.Tester) {
	t.Helper()
	app, _ := talk(t)
	app.Timeline = desktop.Timeline{Entries: entries}
	return app, sized(t, app, 1100, 760, dark)
}

func viewport(t *testing.T, tt *ui.Tester) ui.Rect {
	t.Helper()
	v, ok := tt.Find("The conversation")
	if !ok {
		t.Fatal("no conversation viewport")
	}
	return v
}

func seen(t *testing.T, tt *ui.Tester, label string) (ui.Rect, bool) {
	t.Helper()
	v := viewport(t, tt)
	r, ok := tt.Find(label)
	return r, ok && r.H > 0 && r.Y > v.Y && r.Y+r.H < v.Y+v.H
}

func scrollChat(t *testing.T, tt *ui.Tester, dy float32) {
	t.Helper()
	v := viewport(t, tt)
	tt.Scroll(v.X+v.W/2, v.Y+v.H/2, 0, dy)
	tt.Frame()
}

func scrollUntil(t *testing.T, tt *ui.Tester, dy float32, label string) ui.Rect {
	t.Helper()
	for range 200 {
		if r, ok := seen(t, tt, label); ok {
			return r
		}
		scrollChat(t, tt, dy)
	}
	t.Fatalf("%q never came into view, among %q", label, tt.Texts())
	return ui.Rect{}
}

func topLine(t *testing.T, tt *ui.Tester) (string, float32) {
	t.Helper()
	best, y := "", float32(0)
	for _, s := range tt.Texts() {
		if !strings.HasPrefix(s, "wake ") {
			continue
		}
		if r, ok := seen(t, tt, s); ok && (best == "" || r.Y < y) {
			best, y = s, r.Y
		}
	}
	if best == "" {
		t.Fatalf("no line in view, among %q", tt.Texts())
	}
	return best, y - viewport(t, tt).Y
}

func stays(t *testing.T, tt *ui.Tester, line string, at float32, after string) {
	t.Helper()
	r, ok := tt.Find(line)
	if got := r.Y - viewport(t, tt).Y; !ok || got-at > 1 || at-got > 1 {
		t.Errorf("after %s, %q moved from %v to %v in the view (found %v)", after, line, at, got, ok)
	}
}

func laidOut(tt *ui.Tester) int {
	n := 0
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, "wake ") || strings.HasPrefix(s, "ask ") || strings.HasPrefix(s, "answer ") {
			n++
		}
	}
	return n
}

func TestOnlyTheMessagesNearTheViewAreLaidOut(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		app, tt := conversation(t, longTalk(1000), dark)
		check := func(when string) {
			t.Helper()
			if n := laidOut(tt); n == 0 || n > 150 {
				t.Errorf("%s, %d of 1000 messages are laid out", when, n)
			}
		}
		check("at the end")
		click(t, tt, "Message the supervisor")
		tt.Type("a")
		check("after a letter")
		for range 20 {
			scrollChat(t, tt, -400)
		}
		check("reading further up")
		topLine(t, tt)
		if app.Draft != "a" {
			t.Errorf("draft %q", app.Draft)
		}
	})
}

func TestLoadingOlderMessagesKeepsTheReaderInPlace(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		for _, atTop := range []bool{false, true} {
			f := goldenFixture(t)
			tl := f.timeline[fleetID]
			tl.Entries, tl.Older = longTalk(120), 1
			f.timeline[fleetID] = tl
			older := handTalk(60)
			for i := range older {
				older[i].Key, older[i].At, older[i].Text = "old"+older[i].Key, "2026-10-31T09:00:00Z", "older "+older[i].Text
			}
			f.older = map[string]desktop.Timeline{fleetID: {Entries: older}}
			app := newApp(t, f)
			tt := sized(t, app, 1100, 760, dark)
			if atTop {
				scrollUntil(t, tt, -600, "Older messages")
			} else {
				for range 5 {
					scrollChat(t, tt, -400)
				}
			}
			line, at := topLine(t, tt)
			if atTop {
				click(t, tt, "Older messages")
			} else {
				app.Older()
			}
			tt.Frame()
			if len(app.Timeline.Entries) != 180 {
				t.Fatalf("%d entries after loading older ones", len(app.Timeline.Entries))
			}
			stays(t, tt, line, at, fmt.Sprintf("older messages loaded, at the top %v", atTop))
			scrollUntil(t, tt, -200, "older wake 0059")
		}
	})
}

func TestAChangeAboveOrBelowKeepsTheReaderInPlace(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		app, tt := conversation(t, longTalk(1000), dark)
		for range 8 {
			scrollChat(t, tt, -400)
		}
		line, at := topLine(t, tt)

		app.Timeline.Entries = append([]desktop.Entry{{Key: "new", Role: "supervisor", Ref: "s1", At: "2026-10-31T12:30:00Z", Text: "arrived while reading"}}, app.Timeline.Entries...)
		tt.Frame()
		stays(t, tt, line, at, "a message arrived")
		mustText(t, tt, "Scroll to latest message")

		var index int
		if _, err := fmt.Sscanf(line, "wake %d", &index); err != nil {
			t.Fatal(err)
		}
		entries := slices.Clone(app.Timeline.Entries)
		for i, e := range entries {
			if e.Role == "supervisor" && e.Key < fmt.Sprintf("k%04d", index) {
				entries[i].Text += "\n\nand one more paragraph\n\nand another"
			}
		}
		app.Timeline.Entries = entries
		tt.Frame()
		stays(t, tt, line, at, "messages above grew")

		var wrapped string
		for _, s := range tt.Texts() {
			if _, ok := seen(t, tt, s); ok && strings.HasPrefix(s, "answer ") {
				wrapped = s
			}
		}
		before, _ := tt.Find(wrapped)
		for _, size := range [][2]int{{900, 600}, {1400, 900}, {1100, 760}} {
			tt.SetSize(size[0], size[1])
			tt.Frame()
			stays(t, tt, line, at, fmt.Sprintf("the window became %d wide", size[0]))
			if size[0] == 900 {
				if after, _ := tt.Find(wrapped); after.H == before.H {
					t.Fatalf("no message wrapped differently: %v then %v", before, after)
				}
			}
		}

	})
}

func TestTheLatestButtonReachesTheNewestMessage(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		for _, reduced := range []bool{false, true} {
			app, tt := conversation(t, longTalk(300), dark)
			tt.SetPreferences(ui.Preferences{ReduceMotion: reduced})
			tt.SetDark(dark)
			for range 8 {
				scrollChat(t, tt, -400)
			}
			line, at := topLine(t, tt)
			newest := ""
			for i := range 12 {
				newest = strings.Repeat("WWWWWW ", 30) + fmt.Sprintf("end of reply %d", i)
				app.Timeline.Entries = append([]desktop.Entry{{Key: fmt.Sprintf("late%d", i), Role: "supervisor", Ref: "s1", At: "2026-10-31T12:31:00Z", Text: newest}}, app.Timeline.Entries...)
			}
			tt.Frame()
			stays(t, tt, line, at, "messages arrived")
			click(t, tt, "Scroll to latest message")
			tt.Advance(time.Second)
			if r, ok := seen(t, tt, newest); !ok {
				t.Errorf("reduced motion %v: the newest message is at %v after the jump to the end", reduced, r)
			}
			mustNotText(t, tt, "Scroll to latest message")
			if reduced {
				continue
			}
			scrollChat(t, tt, -1200)
			click(t, tt, "Scroll to latest message")
			tt.Advance(20 * time.Millisecond)
			scrollChat(t, tt, -900)
			tt.Advance(time.Second)
			mustText(t, tt, "Scroll to latest message")
		}
	})
}

func TestOpeningAGroupKeepsTheReaderInPlace(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		_, tt := conversation(t, longTalk(300), dark)
		const group = "14:32–14:32"
		scrollUntil(t, tt, -200, group)
		scrollChat(t, tt, -100)
		line, at := topLine(t, tt)
		head, ok := seen(t, tt, group)
		if !ok || head.Y-viewport(t, tt).Y <= at {
			t.Fatalf("the group head at %v is not below %q", head, line)
		}
		tt.ClickAt(head.X+head.W/2, head.Y+head.H/2)
		tt.Frame()
		stays(t, tt, line, at, "a group below opened")
		mustText(t, tt, "grouped 0272-5")

		scrollUntil(t, tt, -150, "wake 0201")
		scrollUntil(t, tt, 150, "grouped 0272-5")
	})
}

func TestAPictureThatLoadsAboveKeepsTheReaderInPlace(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		f := goldenFixture(t)
		f.inbox = map[string][]byte{sentImage: stripes(t, 480, 270, color.RGBA{0x40, 0x7a, 0xcc, 255}, color.RGBA{0xc4, 0x2b, 0x32, 255})}
		entries := longTalk(300)
		entries[20] = desktop.Entry{Key: "shot", Role: "operator", At: "2026-10-31T12:00:00Z", Text: "see the phone",
			Shots: []desktop.Shot{{Name: sentImage, Label: attachImage, Kind: "PNG", Size: "212 KiB", Image: true}}}
		tl := f.timeline[fleetID]
		tl.Entries = entries
		f.timeline[fleetID] = tl
		app, posted := asyncApp(t, f)
		tt := sized(t, app, 1100, 760, dark)
		for range 2 {
			scrollChat(t, tt, -300)
		}
		line, at := topLine(t, tt)
		label := "Attached image " + attachImage
		if _, ok := tt.Find(label); ok {
			t.Fatal("the picture loaded before it was let through")
		}
		applyUntil(t, posted, "the picture to load", func() bool {
			tt.Frame()
			_, ok := tt.Find(label)
			return ok
		})
		if r, _ := tt.Find(label); r.Y+r.H > viewport(t, tt).Y+1 {
			t.Fatalf("the picture at %v is not above the view %v", r, viewport(t, tt))
		}
		stays(t, tt, line, at, "a picture above loaded")
		scrollUntil(t, tt, -100, label)
	})
}

func copied(tt *ui.Tester) string {
	tt.SetClipboard("")
	tt.Key(ui.Cmd, ui.KeyC)
	return tt.Clipboard()
}

func lacks(t *testing.T, text string, from, to int, how string) {
	t.Helper()
	for i := from; i <= to; i++ {
		if !strings.Contains(text, fmt.Sprintf("wake %04d", i)) {
			t.Errorf("%s: line %d is missing from %d copied bytes", how, i, len(text))
			return
		}
	}
}

func TestASelectionHoldsTheMessagesScrolledAway(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		_, tt := conversation(t, handTalk(300), dark)
		from := scrollUntil(t, tt, -100, "wake 0290")
		tt.ClickAt(from.X+1, from.Y+from.H/2)
		to := scrollUntil(t, tt, -250, "wake 0050")
		if _, ok := tt.Find("wake 0170"); ok {
			t.Fatal("the lines between are laid out before the selection asks for them")
		}
		tt.ClickAtWith(ui.Shift, to.X+to.W-1, to.Y+to.H/2)
		tt.Frame()
		lacks(t, copied(tt), 51, 289, "shift-click")
		for range 10 {
			scrollChat(t, tt, -500)
		}
		lacks(t, copied(tt), 51, 289, "shift-click, scrolled further")

		_, tt = conversation(t, handTalk(300), dark)
		from = scrollUntil(t, tt, -100, "wake 0290")
		tt.Press(from.X+from.W-1, from.Y+from.H/2)
		v := viewport(t, tt)
		for range 30 {
			scrollChat(t, tt, -300)
		}
		tt.Move(from.X+1, v.Y+v.H/2)
		tt.Release(from.X+1, v.Y+v.H/2)
		tt.Frame()
		line, _ := topLine(t, tt)
		var top int
		if _, err := fmt.Sscanf(line, "wake %d", &top); err != nil || top > 100 {
			t.Fatalf("the drag scrolled only to %q", line)
		}
		lacks(t, copied(tt), top+30, 289, "drag")

		_, tt = conversation(t, handTalk(300), dark)
		click(t, tt, "wake 0299")
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Frame()
		lacks(t, copied(tt), 0, 299, "select all by keys")

		_, tt = conversation(t, handTalk(300), dark)
		if err := tt.RightClick("wake 0299"); err != nil {
			t.Fatal(err)
		}
		if err := tt.ChooseMenuItem("Select All"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		lacks(t, copied(tt), 0, 299, "select all by the menu")
	})
}

func TestTabReachesALinkFarFromTheView(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		entries := handTalk(300)
		for i, text := range map[int]string{
			294: "[newest log](https://example.com/newest)",
			249: "    hand orient\n\nthen wait",
			199: "mail ops@example.com",
			149: "[oldest log](https://example.com/oldest)",
		} {
			entries[i].Role, entries[i].Ref, entries[i].Text = "supervisor", "s1", text
		}
		_, tt := conversation(t, entries, dark)
		tab := func(mods ui.Modifiers, label string) {
			t.Helper()
			for range 40 {
				if tt.Focused(label) {
					return
				}
				tt.Key(mods, ui.KeyTab)
				tt.Frame()
			}
			t.Fatalf("tab never reached %q", label)
		}
		click(t, tt, "Message the supervisor")
		tab(ui.Shift, "oldest log")
		tab(ui.Shift, "ops@example.com")
		tab(ui.Shift, "Copy code")
		tab(ui.Shift, "newest log")
		v := viewport(t, tt)
		if r, ok := tt.Find("newest log"); !ok || r.H < 18 || r.Y < v.Y || r.Y+r.H > v.Y+v.H {
			t.Errorf("the focused link is at %v, out of view", r)
		}
		tab(0, "Copy code")
		tab(0, "ops@example.com")
		tab(0, "oldest log")
	})
}
