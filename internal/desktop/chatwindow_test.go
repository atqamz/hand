package desktop_test

import (
	"fmt"
	"image/color"
	"math"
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

func middleLine(t *testing.T, tt *ui.Tester) ui.Rect {
	t.Helper()
	v := viewport(t, tt)
	var best ui.Rect
	off := func(r ui.Rect) float32 { return max(r.Y-v.Y-v.H/2, v.Y+v.H/2-r.Y) }
	for _, s := range tt.Texts() {
		if !strings.HasPrefix(s, "wake ") {
			continue
		}
		if r, ok := seen(t, tt, s); ok && (best.H == 0 || off(r) < off(best)) {
			best = r
		}
	}
	if best.H == 0 {
		t.Fatalf("no line in view, among %q", tt.Texts())
	}
	return best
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
		if !strings.Contains(s, "\n") && (strings.HasPrefix(s, "wake ") || strings.HasPrefix(s, "ask ") || strings.HasPrefix(s, "answer ")) {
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

		_, tt = conversation(t, handTalk(1000), dark)
		scrollUntil(t, tt, -250, "wake 0900")
		tt.Advance(time.Second)
		r := middleLine(t, tt)
		tt.ClickAt(r.X+1, r.Y+r.H/2)
		for range 200 {
			tt.Key(ui.Shift, ui.KeyLeft)
		}
		tt.Frame()
		check("after many presses that select a few lines")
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
		tt.SetSize(1100, 1100)
		tt.Frame()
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
		for _, size := range [][2]int{{900, 600}, {1400, 900}, {1100, 1100}} {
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

func spread(entries []desktop.Entry) []desktop.Entry {
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	for i := range entries {
		at := base.Add(time.Duration(len(entries)-i) * 4 * time.Hour).Format(time.RFC3339)
		entries[i].At = at
		for w := range entries[i].Wakes {
			entries[i].Wakes[w].At = at
		}
	}
	return entries
}

func unbroken(t *testing.T, text string, entries []desktop.Entry, how string) {
	t.Helper()
	var lines []string
	for _, e := range slices.Backward(entries) {
		if e.Role != "wakes" {
			words := strings.Fields(e.Text)
			lines = append(lines, words[0]+" "+words[1])
		}
	}
	first, last, n := -1, -1, 0
	for i, line := range lines {
		if strings.Contains(text, line) {
			if first < 0 {
				first = i
			}
			last, n = i, n+1
		}
	}
	if n < 2 || n > 60 || n != last-first+1 {
		t.Errorf("%s: copied %d messages between %d and %d", how, n, first, last)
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

		_, tt = conversation(t, handTalk(300), dark)
		scrollUntil(t, tt, -250, "wake 0100")
		tt.Advance(time.Second)
		from, _ = seen(t, tt, "wake 0100")
		tt.ClickAt(from.X+1, from.Y+from.H/2)
		tt.Key(ui.Ctrl|ui.Shift, ui.KeyEnd)
		tt.Frame()
		lacks(t, copied(tt), 101, 299, "Ctrl+Shift+End")

		_, tt = conversation(t, handTalk(300), dark)
		from = scrollUntil(t, tt, -250, "wake 0100")
		tt.Advance(time.Second)
		from, _ = seen(t, tt, "wake 0100")
		tt.ClickAt(from.X+1, from.Y+from.H/2)
		to = scrollUntil(t, tt, 250, "wake 0200")
		tt.Advance(time.Second)
		to, _ = seen(t, tt, "wake 0200")
		tt.ClickAtWith(ui.Shift, to.X+to.W-1, to.Y+to.H/2)
		tt.Frame()
		for range 20 {
			scrollChat(t, tt, 600)
		}
		tt.Advance(time.Second)
		if _, ok := seen(t, tt, "wake 0299"); !ok {
			t.Fatal("the view did not reach the end")
		}
		tt.Key(ui.Shift, ui.KeyLeft)
		tt.Frame()
		lacks(t, copied(tt), 101, 199, "shortened from the end of the conversation")

		again := handTalk(300)
		_, tt = conversation(t, again, dark)
		for range 10 {
			scrollChat(t, tt, -400)
		}
		tt.Advance(time.Second)
		spot := middleLine(t, tt)
		tt.ClickAt(spot.X+1, spot.Y+spot.H/2)
		tt.Key(ui.Shift, ui.KeyDown)
		tt.Frame()
		tt.Advance(time.Second)
		tt.ClickAt(spot.X+1, spot.Y+spot.H/2)
		for range 10 {
			scrollChat(t, tt, -500)
		}
		tt.Advance(time.Second)
		for range 20 {
			tt.Key(ui.Shift, ui.KeyDown)
			tt.Frame()
		}
		unbroken(t, copied(tt), again, "Shift and arrow after an earlier selection was cleared")

		for name, entries := range map[string][]desktop.Entry{"lines": handTalk(300), "days and groups": spread(longTalk(300))} {
			for _, key := range []ui.Key{ui.KeyDown, ui.KeyUp} {
				for _, away := range []bool{false, true} {
					_, tt = conversation(t, entries, dark)
					for range 10 {
						scrollChat(t, tt, -400)
					}
					tt.Advance(time.Second)
					r := middleLine(t, tt)
					tt.ClickAt(r.X+1, r.Y+r.H/2)
					presses := 60
					if away {
						for range 10 {
							scrollChat(t, tt, -500)
						}
						tt.Advance(time.Second)
						presses = 20
					}
					for range presses {
						tt.Key(ui.Shift, key)
						tt.Frame()
					}
					unbroken(t, copied(tt), entries, fmt.Sprintf("%s, Shift and arrow %v, scrolled away %v", name, key, away))
				}
			}
		}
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

func put(entries []desktop.Entry, at int, e desktop.Entry) {
	old := &entries[len(entries)-1-at]
	e.Key, e.At = old.Key, old.At
	*old = e
}

func firstStop(t *testing.T, tt *ui.Tester, labels ...string) string {
	t.Helper()
	click(t, tt, "Message the supervisor")
	for range 200 {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		for _, label := range labels {
			if tt.Focused(label) {
				return label
			}
		}
	}
	t.Fatalf("tab reached none of %q", labels)
	return ""
}

func TestTabReachesEveryKindOfMessageFarFromTheView(t *testing.T) {
	said := func(role, text string) desktop.Entry { return desktop.Entry{Role: role, Ref: "s1", Text: text} }
	sent := said("operator", "here it is")
	sent.Shots = []desktop.Shot{{Name: sentImage, Label: "notes.txt", Kind: "file", Size: "1 KB"}}
	group := desktop.Entry{Role: "wakes", Wakes: []desktop.Entry{
		{Role: "hand", At: "2026-10-31T12:00:00Z", Text: "a1 started"},
		{Role: "hand", At: "2026-10-31T12:00:00Z", Text: "a1 reported"},
	}}
	stops := []struct {
		label string
		entry desktop.Entry
	}{
		{"https://example.com/in-a-line", said("hand", "see https://example.com/in-a-line")},
		{"https://example.com/asked", said("operator", "ask https://example.com/asked")},
		{"notes.txt", sent},
		{"the flow", said("supervisor", "![the flow](pics/flow.png)")},
		{"[1]", said("supervisor", "as noted[^why]\n\n[^why]: the reason")},
		{"2 wakes", group},
	}
	eachTheme(t, func(t *testing.T, dark bool) {
		entries := handTalk(500)
		var labels []string
		for i, s := range stops {
			put(entries, 70*(i+1), s.entry)
			labels = append(labels, s.label)
		}
		_, tt := conversation(t, entries, dark)
		if got := firstStop(t, tt, labels...); got != labels[0] {
			t.Fatalf("tab came first to %q", got)
		}
		for _, label := range labels[1:] {
			for n := 0; !tt.Focused(label); n++ {
				if n == 40 {
					t.Fatalf("tab never reached %q", label)
				}
				tt.Key(0, ui.KeyTab)
				tt.Frame()
			}
		}

		entries = handTalk(500)
		put(entries, 280, said("supervisor", "[later](https://example.com/later)"))
		app, tt := conversation(t, entries, dark)
		if got := firstStop(t, tt, "earlier", "later"); got != "later" {
			t.Fatalf("tab came first to %q", got)
		}
		changed := slices.Clone(entries)
		put(changed, 140, said("supervisor", "[earlier](https://example.com/earlier)"))
		app.Timeline = desktop.Timeline{Entries: changed}
		tt.Frame()
		if got := firstStop(t, tt, "earlier", "later"); got != "earlier" {
			t.Errorf("after a message changed, tab came first to %q", got)
		}

		const path = "/srv/p/design.md"
		entries = handTalk(500)
		put(entries, 140, said("hand", "wrote "+path))
		put(entries, 280, said("supervisor", "[later](https://example.com/later)"))
		app = newApp(t, pathFixture(t, map[string]string{path: "reports/t1/design.md"}, entries...))
		posted := make(chan func(), 64)
		app.Post = func(fn func()) { posted <- fn }
		tt = sized(t, app, 1100, 760, dark)
		drainUntil(t, posted, tt, func() bool {
			return len(app.Timeline.Entries) == 500 && firstStop(t, tt, path, "later") == path
		})
	})
}

func TestTheReadersLineMovesOnceForAScrollStep(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		app, tt := conversation(t, longTalk(300), dark)
		now := app.Now
		line, places := "", []float32(nil)
		app.Now = func() time.Time {
			if r, ok := tt.Find(line); ok && (len(places) == 0 || max(places[len(places)-1]-r.Y, r.Y-places[len(places)-1]) > 0.5) {
				places = append(places, r.Y)
			}
			return now()
		}
		for range 6 {
			scrollChat(t, tt, -600)
		}
		for step := range 16 {
			tt.Advance(time.Second)
			line, _ = topLine(t, tt)
			places = nil
			scrollChat(t, tt, -150)
			if len(places) != 2 {
				t.Errorf("step %d: %q was shown at %v", step, line, places)
			}
		}
	})
}

func TestAMessageThatGrowsWhileTheReaderIsAwayCoversNothing(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		entries := longTalk(300)
		app, tt := conversation(t, entries, dark)
		scrollUntil(t, tt, -100, "wake 0265")
		tt.Advance(time.Second)
		changed := slices.Clone(entries)
		changed[len(entries)-1-264].Text = "answer 0264" + strings.Repeat("\n\nmore", 8) + "\n\nthe very end"
		app.Timeline = desktop.Timeline{Entries: changed}
		tt.Frame()
		scrollChat(t, tt, -40)
		end, ok := tt.Find("the very end")
		below, found := tt.Find("wake 0265")
		if !ok || !found || end.H == 0 || below.H == 0 || end.Y+end.H > below.Y {
			t.Errorf("the grown message ends at %v over the line below at %v", end, below)
		}
	})
}

func atEnd(t *testing.T, app *desktop.App, when string) {
	t.Helper()
	if y, end := desktop.ChatScroll(app); end-y > 0.5 {
		t.Errorf("%s: the chat is at %v of %v, not at its end", when, y, end)
	}
}

func clickALine(t *testing.T, tt *ui.Tester) {
	t.Helper()
	r := middleLine(t, tt)
	tt.ClickAt(r.X+1, r.Y+r.H/2)
	tt.Frame()
}

func TestAShortChatScrollsUpFromItsEnd(t *testing.T) {
	for name, up := range map[string]func(t *testing.T, tt *ui.Tester){
		"a mouse wheel": func(t *testing.T, tt *ui.Tester) {
			v := viewport(t, tt)
			tt.Wheel(v.X+v.W/2, v.Y+v.H/2, 0, -100)
			tt.Advance(time.Second)
		},
		"a mouse wheel with the focus in the chat": func(t *testing.T, tt *ui.Tester) {
			clickALine(t, tt)
			v := viewport(t, tt)
			tt.Wheel(v.X+v.W/2, v.Y+v.H/2, 0, -100)
			tt.Advance(time.Second)
		},
		"a touchpad in small moves": func(t *testing.T, tt *ui.Tester) {
			for range 6 {
				scrollChat(t, tt, -10)
			}
		},
		"the arrow key": func(t *testing.T, tt *ui.Tester) {
			clickALine(t, tt)
			for range 2 {
				tt.Key(0, ui.KeyUp)
				tt.Frame()
			}
		},
		"the keyboard focus": func(t *testing.T, tt *ui.Tester) {
			click(t, tt, "Message the supervisor")
			for range 80 {
				tt.Key(ui.Shift, ui.KeyTab)
				tt.Frame()
				if tt.Focused("Older messages") {
					tt.Frame()
					return
				}
			}
			t.Fatal("Shift Tab never reached the older messages")
		},
		"the scroll bar": func(t *testing.T, tt *ui.Tester) {
			v := viewport(t, tt)
			x, y := v.X+v.W-4, v.Y+v.H-10
			tt.Move(x, y)
			tt.Frame()
			tt.Press(x, y)
			tt.Move(x, v.Y)
			tt.Release(x, v.Y)
			tt.Frame()
		},
	} {
		t.Run(name, func(t *testing.T) {
			eachTheme(t, func(t *testing.T, dark bool) {
				tried := 0
				for h := 768; h <= 807; h += 3 {
					app, _ := talk(t)
					app.Timeline = desktop.Timeline{Entries: handTalk(10), Older: 5}
					tt := sized(t, app, 1100, 760, dark)
					tt.SetSize(1100, h)
					_, over := desktop.ChatScroll(app)
					if over < 1 || over > 48 {
						continue
					}
					tried++
					atEnd(t, app, fmt.Sprintf("%d high, after the window changed size", h))
					up(t, tt)
					tt.Frame()
					if y, _ := desktop.ChatScroll(app); name != "the keyboard focus" && y > 0.5 {
						t.Errorf("%d high, overflow %v: the chat went back to %v from its top", h, over, y)
					}
					if _, ok := seen(t, tt, "Older messages"); !ok {
						t.Errorf("%d high, overflow %v: the older messages stay out of view", h, over)
					}
				}
				if tried < 12 {
					t.Errorf("only %d window heights overflow by 1 to 48", tried)
				}
			})
		})
	}
}

func TestAChatAtItsEndFollowsAndOneScrolledUpStays(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		for _, focused := range []bool{false, true} {
			app, tt := conversation(t, longTalk(40), dark)
			if focused {
				tt.Advance(time.Second)
				v := viewport(t, tt)
				tt.ClickAt(v.X+v.W/2, v.Y+v.H/2)
				tt.Frame()
			}
			say := func(i int) {
				app.Timeline.Entries = append([]desktop.Entry{{Key: fmt.Sprintf("late%d", i), Role: "supervisor", Ref: "s1", At: "2026-10-31T12:31:00Z", Text: "one"}}, app.Timeline.Entries...)
				tt.Frame()
			}
			grow := func() {
				app.Timeline.Entries[0].Text += strings.Repeat(" and more of the reply", 20)
				tt.Frame()
			}
			when := func(s string) string { return fmt.Sprintf("focus in the chat %v, %s", focused, s) }
			say(1)
			atEnd(t, app, when("after a message"))
			grow()
			atEnd(t, app, when("while a reply grows"))
			tt.SetSize(1100, 600)
			atEnd(t, app, when("in a lower window"))
			tt.SetSize(1100, 900)
			atEnd(t, app, when("in a higher window"))

			scrollChat(t, tt, -20)
			up, _ := desktop.ChatScroll(app)
			say(2)
			grow()
			tt.SetSize(1100, 880)
			if y, _ := desktop.ChatScroll(app); math.Abs(float64(y-up)) > 0.5 {
				t.Errorf("%s moved from %v to %v", when("scrolled up"), up, y)
			}

			for range 4 {
				scrollChat(t, tt, 1000)
			}
			say(3)
			grow()
			atEnd(t, app, when("back at the end"))
		}
	})
}

func TestTheKeyboardFocusLeavingTheViewShowsWhatItReaches(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		app, tt := conversation(t, longTalk(200), dark)
		click(t, tt, "Message the supervisor")
		end, _ := desktop.ChatScroll(app)
		for range 40 {
			tt.Key(ui.Shift, ui.KeyTab)
			tt.Frame()
			if y, _ := desktop.ChatScroll(app); math.Abs(float64(y-end)) > 0.5 {
				if y < end/2 {
					t.Fatalf("the focus jumped the chat from %v to %v", end, y)
				}
				return
			}
		}
		t.Fatal("Shift Tab never moved the chat")
	})
}

func TestResizingKeepsTheReadersPlaceInALongReply(t *testing.T) {
	paras := make([]string, 60)
	for i := range paras {
		paras[i] = strings.TrimSpace(fmt.Sprintf("p%02d %s", i, strings.Repeat("the redirect drops the cookie on the way back ", 4)))
	}
	long := desktop.Entry{Key: "long", Role: "supervisor", Ref: "s1", At: "2026-10-31T12:00:00Z", Text: strings.Join(paras, "\n\n")}
	_, tt := conversation(t, append([]desktop.Entry{long}, handTalk(40)...), false)
	for range 6 {
		scrollChat(t, tt, -400)
	}
	reading := ""
	for _, p := range paras {
		if r, ok := seen(t, tt, p); ok && r.Y >= viewport(t, tt).Y {
			reading = p
			break
		}
	}
	if reading == "" {
		t.Fatal("no paragraph in view")
	}
	for _, width := range []int{1920, 900, 1440, 1100} {
		tt.SetSize(width, 760)
		for range 4 {
			tt.Frame()
		}
		if _, ok := seen(t, tt, reading); !ok {
			t.Errorf("%d wide: %.3s, which was being read, left the view", width, reading)
		}
	}
}
