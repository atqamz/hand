package desktop_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop"
)

func TestAScreenReaderHasEveryMessage(t *testing.T) {
	eachTheme(t, func(t *testing.T, dark bool) {
		const n = 300
		entries := spread(longTalk(n))
		at := func(i int) string {
			when, err := time.Parse(time.RFC3339, entries[n-1-i].At)
			if err != nil {
				t.Fatal(err)
			}
			if i < 4 {
				return when.Local().Format("Jan 2 15:04")
			}
			return when.Local().Format("15:04")
		}
		put := func(i int, e desktop.Entry) {
			e.Key, e.At = entries[n-1-i].Key, entries[n-1-i].At
			entries[n-1-i] = e
		}
		long := strings.Repeat("and then the next step ", 1000) + "the very end"
		put(236, desktop.Entry{Role: "supervisor", Ref: "s2", Model: "sonnet low", Text: "# Head\n\n" +
			"first *para* with `code` and\n[a link](https://example.com)\n\n3. three\n4. four\n   - nested\n\n- [x] shipped\n- [ ] open\n- plain\n\n> quoted\n\n```\nfenced line\n```\n\n" +
			"| left | right |\n|---|---|\n| c1 | c2 |\n\n![the chart](docs/chart.png)\n\nas said[^a] and[^b]\n\n[^b]: second\n\n[^a]: first\n\n" + long})
		put(40, desktop.Entry{Role: "supervisor", Ref: "s2", Model: "sonnet low", Text: "# Far head\n\n- far item\n\nfar end"})
		put(108, desktop.Entry{Role: "operator", Text: "see [attachment 1] now", Delivery: "delivered", Delivered: "2026-10-31T12:03:00Z",
			Shots: []desktop.Shot{{N: 1, Name: sentImage, Label: "screen.png", Kind: "PNG", Image: true}, {N: 2, Name: sentLog, Label: "notes.txt", Kind: "TXT", Size: "2 KB"}}})
		put(116, desktop.Entry{Role: "operator", Text: "still waiting\u202e", Queued: true})
		app, tt := conversation(t, entries, dark)

		marker := func(i int) string {
			switch {
			case i == 40:
				return "far end"
			case i == 236:
				return "the very end"
			case i == 108:
				return "Attached image screen.png"
			case i == 116:
				return "still waiting"
			case i%32 == 16:
				return ""
			case i%8 == 0:
				return fmt.Sprintf("answer %04d", i)
			case i%8 == 4:
				return fmt.Sprintf("ask %04d", i)
			}
			return fmt.Sprintf("wake %04d", i)
		}
		check := func(when string) {
			t.Helper()
			texts := tt.Texts()
			all := strings.Join(texts, "\n")
			from, groups := 0, 0
			for i := range n {
				m := marker(i)
				if m == "" {
					continue
				}
				if i != 108 && strings.Count(all, m) != 1 {
					t.Fatalf("%s: %q is read %d times", when, m, strings.Count(all, m))
				}
				pos := strings.Index(all[from:], m)
				if pos < 0 {
					t.Fatalf("%s: %q is missing or out of order", when, m)
				}
				from += pos
			}
			for _, s := range texts {
				switch {
				case s == "6 wakes":
					groups++
				case strings.Contains(s, "\n6 wakes\n"):
					groups += 2
				}
			}
			if groups != 2*9 {
				t.Errorf("%s: wake groups read %v times, not 9", when, float32(groups)/2)
			}
			day := time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC).Local()
			for range 40 {
				if label := day.Format("Mon, Jan 2"); len(slices.DeleteFunc(slices.Clone(texts), func(s string) bool { return s != label })) != 1 {
					t.Fatalf("%s: day line %q is not read once", when, label)
				}
				day = day.AddDate(0, 0, 1)
			}
		}
		spoken := func(parts ...string) {
			t.Helper()
			if _, ok := tt.Find(strings.Join(parts, "\n")); !ok {
				i := slices.IndexFunc(tt.Texts(), func(s string) bool { return strings.HasPrefix(s, parts[0]+"\n"+parts[1]) })
				got := ""
				if i >= 0 {
					got = tt.Texts()[i]
				}
				t.Errorf("no message reads %.300q; got %.300q", strings.Join(parts, "\n"), got)
			}
		}
		apart := func(parts ...string) {
			t.Helper()
			texts := tt.Texts()
			for i := range len(texts) - len(parts) + 1 {
				if slices.Equal(texts[i:i+len(parts)], parts) {
					return
				}
			}
			i := max(slices.Index(texts, parts[0]), 0)
			t.Errorf("no message reads as the elements %.300q; got %.300q", parts, texts[i:min(i+len(parts), len(texts))])
		}
		delivered := "delivered " + time.Date(2026, 10, 31, 12, 3, 0, 0, time.UTC).Local().Format("15:04")
		check("at the end")
		apart("s2", "sonnet low", "Head", "first para with code and a link", "3. three", "4. four", "• nested", "checked shipped", "not checked open", "• plain", "quoted", "fenced line",
			"left", "right", "c1", "c2", "Picture the chart", "as said[2] and[1]", long, "1. second", "2. first", at(236))
		spoken("s2", "sonnet low", "Far head", "• far item", "far end", at(40))
		spoken("you", "see", "Attached image screen.png", "now", "TXT", "notes.txt", "TXT · 2 KB", at(108)+" · "+delivered)
		spoken("you", "still waitingU+202E", at(116)+" · queued")
		spoken(at(117), "wake 0117")
		spoken(at(112), "6 wakes", at(112)+"–"+at(112))

		gone := slices.Clone(entries)
		e := &gone[n-1-108]
		e.Shots = slices.Clone(e.Shots)
		e.Shots[0].Missing, e.Shots[1].Missing = true, true
		app.Timeline = desktop.Timeline{Entries: gone}
		tt.Frame()
		spoken("you", "see", "PNG", "screen.png", "no longer in inbox/", "now", "TXT", "notes.txt", "no longer in inbox/", at(108)+" · "+delivered)
		app.Timeline = desktop.Timeline{Entries: entries}
		tt.Frame()

		for range 60 {
			scrollChat(t, tt, -600)
		}
		tt.Advance(time.Second)
		if _, ok := seen(t, tt, "wake 0001"); !ok {
			t.Fatal("the view did not reach the oldest messages")
		}
		check("at the top")
	})
}
