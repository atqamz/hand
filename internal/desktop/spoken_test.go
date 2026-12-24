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
				return when.Local().Format("Jan 2, 15:04")
			}
			return when.Local().Format("15:04")
		}
		put := func(i int, e desktop.Entry) {
			e.Key, e.At = entries[n-1-i].Key, entries[n-1-i].At
			entries[n-1-i] = e
		}
		long := strings.Repeat("and then the next step ", 1000) + "the very end"
		put(104, desktop.Entry{Role: "supervisor", Ref: "s2", Model: "sonnet low", Text: "# Head\n\n" +
			"first *para* with `code` and\n[a link](https://example.com)\n\n3. three\n4. four\n\n- [x] shipped\n- [ ] open\n- plain\n\n```\nfenced line\n```\n\n" +
			"| left | right |\n|---|---|\n| c1 | c2 |\n\n![the chart](docs/chart.png)\n\n" + long})
		put(108, desktop.Entry{Role: "operator", Text: "see [attachment 1] now", Delivery: "delivered", Delivered: "2026-10-31T12:03:00Z",
			Shots: []desktop.Shot{{N: 1, Name: "0-none.png", Label: "screen.png", Kind: "PNG", Image: true}, {N: 2, Name: "0-none.txt", Label: "notes.txt", Kind: "TXT"}}})
		put(116, desktop.Entry{Role: "operator", Text: "still waiting\u202e", Queued: true})
		_, tt := conversation(t, entries, dark)

		marker := func(i int) string {
			switch {
			case i == 104:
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
		check("at the end")
		spoken(at(104), "s2", "sonnet low", "Head", "first para with code and a link", "3. three", "4. four", "checked shipped", "not checked open", "• plain", "fenced line",
			"left", "right", "c1", "c2", "Picture the chart", long)
		spoken(at(108), "you", "delivered "+time.Date(2026, 10, 31, 12, 3, 0, 0, time.UTC).Local().Format("15:04"),
			"see", "Attached image screen.png", "now", "notes.txt")
		spoken(at(116), "you", "queued", "still waitingU+202E")
		spoken(at(117), "wake 0117")
		spoken(at(112), "6 wakes", at(112)+"–"+at(112))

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
