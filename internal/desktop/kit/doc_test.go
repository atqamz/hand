package kit

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func host(draw func(c *ui.Context)) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) {
		th := ui.LightTheme()
		th.Font = Sans
		c.SetTheme(th)
		ui.Column(c).Width(600).Label("host").Children(func() { draw(c) })
	}, 700, 400)
}

func rect(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("no %q in %q", label, tt.Texts())
	}
	return ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H}
}

func TestDocRowMatchesTheListing(t *testing.T) {
	tt := host(func(c *ui.Context) {
		DocRow(c, ColorsFor(false), "a", "MD", "design.md", "2 KiB", false, nil)
		DocRow(c, ColorsFor(false), "b", "TXT", "notes.txt", "1 B", false, nil)
	})
	if got := rect(t, tt, "host").H; got != 2*Tap {
		t.Errorf("two rows are %v tall, want %v", got, 2*Tap)
	}
	for _, kind := range []string{"MD", "TXT"} {
		if got := rect(t, tt, "kind "+kind).W; got != 48 {
			t.Errorf("the %s pill is %v wide, want 48", kind, got)
		}
	}
	if DocBadge != 48 {
		t.Errorf("DocBadge = %d", DocBadge)
	}
}

func TestDocNoticeMatchesTheBoardsNotice(t *testing.T) {
	tt := host(func(c *ui.Context) { DocNotice(c, ColorsFor(false), "A PDF opens in the Board's viewer.", nil) })
	if got, want := rect(t, tt, "host").H, float32(Body.Line+2*Space10+2); got != want {
		t.Errorf("a one-line notice is %v tall, want %v", got, want)
	}
}

func TestDocLinesMatchTheBoardsLines(t *testing.T) {
	tt := host(func(c *ui.Context) {
		DocLinesMarked(c, ColorsFor(false), 1, []string{"a", "b", "c"}, false, DocMarks{})
	})
	if got, want := rect(t, tt, "host").H, float32(3*Meta.Line+2*Space6+2); got != want {
		t.Errorf("three lines are %v tall, want %v", got, want)
	}
}

func TestDocStepMatchesTheBoardsNav(t *testing.T) {
	tt := host(func(c *ui.Context) { DocStep(c, ColorsFor(false), "notes.txt", true) })
	if got := rect(t, tt, "host").H; got != Control {
		t.Errorf("the step link is %v tall, want %v", got, Control)
	}
}

func TestDocRunCutsMatchesAtTheEdgesOfAFragment(t *testing.T) {
	run := docRun(ColorsFor(false), "one two one two one", []DocMatch{{From: 0, To: 3}, {From: 8, To: 11, Now: true}, {From: 16, To: 19}})
	for _, tc := range []struct {
		from, to int
		want     string
	}{
		{0, 19, "[one] two {one} two [one]"},
		{1, 10, "[ne] two {on}"},
		{3, 8, " two "},
		{10, 17, "{e} two [o]"},
		{11, 16, " two "},
		{19, 19, ""},
	} {
		var got strings.Builder
		for _, s := range run(tc.from, tc.to) {
			switch {
			case s.Weight == 700:
				got.WriteString("{" + s.Text + "}")
			case s.Underline:
				got.WriteString("[" + s.Text + "]")
			default:
				got.WriteString(s.Text)
			}
		}
		if got.String() != tc.want {
			t.Errorf("%d to %d drew %q, want %q", tc.from, tc.to, got.String(), tc.want)
		}
	}
}

func TestALinkKeepsTheKeyboardWhenTheLinesSlide(t *testing.T) {
	lines := []string{"https://a.example", "https://b.example", "https://c.example"}
	for _, mode := range []struct{ dark, wrap bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		first := 1
		var followed []string
		tt := host(func(c *ui.Context) {
			shown, links := lines[first-1:first+1], map[int][]TextLink{}
			for i, l := range shown {
				links[i] = []TextLink{{From: 0, To: len(l), Dest: l}}
			}
			DocLinesMarked(c, ColorsFor(mode.dark), first, shown, mode.wrap, DocMarks{Links: links, Follow: func(dest string) { followed = append(followed, dest) }})
		})
		onSecond := func() bool { return tt.Focused(lines[1]) && !tt.Focused(lines[0]) && !tt.Focused(lines[2]) }
		for range 6 {
			if onSecond() {
				break
			}
			tt.Key(0, ui.KeyTab)
		}
		if !onSecond() {
			t.Fatalf("%+v: Tab never reached the second link", mode)
		}
		first = 2
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		if !slices.Equal(followed, lines[1:2]) {
			t.Errorf("%+v: followed %q", mode, followed)
		}
	}
}
