package desktop

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/atqamz/hand/internal/desktop/kit"
	"github.com/atqamz/hand/internal/inbox"
	pictures "github.com/atqamz/hand/internal/markdown"
)

const awayBy = 48

type row struct {
	Entry        Entry
	Day          string
	Dated        bool
	ModelChanged bool
}

func parseAt(at string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		t, err = time.Parse(time.RFC3339, at)
		if err != nil {
			return time.Time{}, false
		}
	}
	return t.Local(), true
}

func clockOf(at string, dated bool) string {
	t, ok := parseAt(at)
	switch {
	case !ok:
		return at
	case dated:
		return t.Format("Jan 2 15:04")
	}
	return t.Format("15:04")
}

func timelineRows(newest []Entry) []row {
	rows := make([]row, 0, len(newest)+2)
	prev, split := "", false
	ref, model := "", ""
	for i := len(newest) - 1; i >= 0; i-- {
		e := newest[i]
		if t, ok := parseAt(e.At); ok {
			day := t.Format(time.DateOnly)
			if prev != "" && day != prev {
				rows = append(rows, row{Day: t.Format("Mon, Jan 2")})
				split = true
			}
			prev = day
		}
		r := row{Entry: e, Dated: !split}
		if e.Role == "supervisor" {
			r.ModelChanged = e.Model != "" && (e.Ref != ref || e.Model != model)
			ref, model = e.Ref, e.Model
		}
		rows = append(rows, r)
	}
	return rows
}

func mergeTimelineEntries(have, added []Entry) []Entry {
	have = append([]Entry(nil), have...)
	for _, e := range added {
		key := entryKey(e)
		at, _ := parseAt(e.At)
		replaced := false
		for i := range have {
			if entryKey(have[i]) != key {
				continue
			}
			if e.Key == "" {
				e.Key = have[i].Key
			}
			have[i] = e
			replaced = true
			break
		}
		if replaced {
			continue
		}
		pos := len(have)
		for i := range have {
			other, ok := parseAt(have[i].At)
			if ok && at.After(other) {
				pos = i
				break
			}
		}
		have = append(have, Entry{})
		copy(have[pos+1:], have[pos:])
		have[pos] = e
	}
	return have
}

func (a *App) speakLatest(c *ui.Context) {
	n := a.latestNew
	if n == 0 {
		a.latestCount, a.latestSpoken, a.latestSince = 0, 0, time.Time{}
		return
	}
	if n != a.latestCount {
		a.latestCount, a.latestSince = n, a.now()
	}
	if n == a.latestSpoken || a.latestSince.IsZero() || a.now().Sub(a.latestSince) < time.Second {
		return
	}
	a.latestSpoken = n
	if n == 1 {
		c.Announce("1 new message")
		return
	}
	c.Announce(fmt.Sprintf("%d new messages", n))
}

func newSupervisorReplies(have, next Timeline) int {
	if len(have.Entries) == 0 {
		return 0
	}
	seen := make(map[string]bool, len(have.Entries))
	newest := ""
	for _, e := range have.Entries {
		seen[entryKey(e)] = true
		if e.Role == "supervisor" && (newest == "" || e.At > newest) {
			newest = e.At
		}
	}
	n := 0
	for _, e := range next.Entries {
		if e.Role == "supervisor" && !seen[entryKey(e)] && (newest == "" || e.At > newest) {
			n++
		}
	}
	return n
}

func elapsed(since string, now time.Time) string {
	t, ok := parseAt(since)
	if !ok {
		return ""
	}
	m := int(max(now.Sub(t), 0) / time.Minute)
	switch {
	case m < 1:
		return "<1m"
	case m < 60:
		return strconv.Itoa(m) + "m"
	}
	return strconv.Itoa(m/60) + "h " + strconv.Itoa(m%60) + "m"
}

func workingText(w *Working, now time.Time) string {
	parts := []string{elapsed(w.Since, now)}
	if w.Last != "" {
		parts = append(parts, "last output "+elapsed(w.Last, now)+" ago")
	}
	if from, ok := parseAt(w.From); ok && w.Input != 0 {
		parts = append(parts, "on your "+from.Format("15:04")+" message")
	} else {
		parts = append(parts, w.On)
	}
	return strings.Join(parts, " · ")
}

func wakeSpan(e Entry) string {
	return clockOf(e.Wakes[0].At, false) + "–" + clockOf(e.At, false)
}

func (a *App) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *App) timelineEntries(c *ui.Context, k kit.Colors, p palette, log ui.Element, column float32) {
	lead := ui.Box(c.Key("timeline:lead")).Height(0).Shrink(0)
	var older ui.Element
	if a.Timeline.Older > 0 {
		older = ui.Button(c.Key("timeline:older"), "Older messages")
		if older.Clicked() {
			a.Older()
		}
	}
	if len(a.Timeline.Entries) == 0 {
		note := a.Timeline.Note
		if note == "" {
			note = "Nothing yet: the conversation appears once the supervisor speaks."
		}
		switch {
		case a.TimelineErr != "":
		case !a.timelineRead:
			a.emptyCard(c, p, "Reading the conversation", "")
		default:
			a.emptyCard(c, p, "No messages", note)
		}
		a.working(c, p)
		return
	}
	for _, e := range a.Timeline.Entries {
		for _, s := range e.Shots {
			if s.Image && !s.Missing && inbox.Stored.MatchString(s.Name) {
				a.shotFor(s.Name)
			}
		}
	}
	a.chatRows(c, k, p, column, log, lead, older, timelineRows(a.Timeline.Entries))
	a.working(c, p)
}

const (
	captionGap = 9
	timeGap    = 13
	sideInset  = 14
)

func (a *App) timelineRow(c *ui.Context, k kit.Colors, p palette, column float32, r row) {
	e := r.Entry
	switch {
	case r.Day != "":
		a.dayDivider(c, p, r.Day)
	case e.Role == "hand":
		a.handLine(c, k, column, e.Text, e.At, r.Dated)
	case e.Role == "wakes" && len(e.Wakes) > 0:
		a.wakes(c, k, column, e, r.Dated)
	case e.Text == "" && len(e.Shots) == 0:
		a.textless(c, k, column, r)
	default:
		a.message(c, k, column, r)
	}
}

func (a *App) dayDivider(c *ui.Context, p palette, day string) {
	ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
		ui.Text(c, day).FontSize(kit.Caption.Size).FixedLineHeight(kit.Caption.Line).TextColor(p.neutral).SingleLine()
	})
}

func captionBox(c *ui.Context, k kit.Colors, column float32) ui.Element {
	return ui.Row(c).AlignSelf(ui.Start).MinWidth(0).MaxWidth(column).Gap(captionGap).Padding(3, 10).Radius(kit.RadiusXS).
		Background(k.Caption).TextColor(k.CaptionFG)
}

func (a *App) captionText(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(kit.Caption.Size).FixedLineHeight(kit.Caption.Line).SingleLine()
}

func (a *App) rowTime(c *ui.Context, text string) ui.Element {
	t := ui.Text(c, text).SingleLine().Shrink(0)
	if a.rows.first {
		a.rows.stamp = t.ID()
	}
	return t
}

func (a *App) captionTime(c *ui.Context, text string) {
	a.rowTime(c, text).FontSize(kit.Caption.Size).FixedLineHeight(kit.Caption.Line)
}

func (a *App) handLine(c *ui.Context, k kit.Colors, column float32, text, at string, dated bool) {
	captionBox(c, k, column).Children(func() {
		a.captionTime(c, clockOf(at, dated))
		a.handText(c, k, text)
	})
}

func (a *App) handText(c *ui.Context, k kit.Colors, text string) {
	a.plainCaption(c, k, text).FontSize(kit.Caption.Size).FixedLineHeight(kit.Caption.Line).MaxLines(1).MinWidth(0)
}

func (a *App) textless(c *ui.Context, k kit.Colors, column float32, r row) {
	e := r.Entry
	who := roleName(e)
	captionBox(c, k, column).Label("Message from " + who).Children(func() {
		a.captionTime(c, stampOf(r))
		a.captionText(c, who)
		if e.Role == "supervisor" && r.ModelChanged {
			a.captionText(c, e.Model)
		}
	})
}

func (a *App) wakes(c *ui.Context, k kit.Colors, column float32, e Entry, dated bool) {
	key := "wakes/" + e.Wakes[0].At
	open := a.wakesOpen[key]
	captionBox(c, k, column).Children(func() {
		a.captionTime(c, clockOf(e.At, dated))
		head := ui.ButtonBase(c.Key("wakes:" + key)).Height(kit.Caption.Line).Gap(captionGap).Justify(ui.Start).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Label(fmt.Sprintf("%d wakes", len(e.Wakes)))
		head.Children(func() {
			fg := k.CaptionFG
			if head.Hovered() {
				fg = k.FG
			}
			a.captionText(c, fmt.Sprintf("%d wakes", len(e.Wakes))).TextColor(fg)
			a.captionText(c, wakeSpan(e)).TextColor(fg)
		})
		if head.Clicked() {
			if a.wakesOpen == nil {
				a.wakesOpen = map[string]bool{}
			}
			a.wakesOpen[key] = !open
		}
	})
	if open {
		ui.Column(c).Gap(kit.Space6).Margin(kit.Space6, 0, 0, kit.Space14).Children(func() {
			for _, w := range e.Wakes {
				a.handLine(c, k, column-kit.Space14, w.Text, w.At, dated)
			}
		})
	}
}

func delivery(e Entry) string {
	switch {
	case e.Role == "supervisor":
		return ""
	case e.Queued || e.Delivery == "queued":
		return "queued"
	case e.Delivery != "":
		return strings.TrimSpace(e.Delivery + " " + clockOf(e.Delivered, false))
	}
	return ""
}

func stampOf(r row) string {
	stamp := clockOf(r.Entry.At, r.Dated)
	if d := delivery(r.Entry); d != "" {
		stamp += " · " + d
	}
	return stamp
}

func (a *App) message(c *ui.Context, k kit.Colors, column float32, r row) {
	e := r.Entry
	you := e.Role != "supervisor"
	who := roleName(e)
	fill, fg, line, soft := k.Say, k.SayFG, k.SayLine, k.SayTime
	if you {
		fill, fg, line, soft = k.You, k.YouFG, k.YouLine, k.YouTime
	}
	stamp := stampOf(r)
	var (
		parts  []inlinePart
		placed []bool
	)
	if you && e.Text != "" {
		parts, placed = inlineParts(e.Text, e.Shots)
	}
	reply := &markdown.Theme{
		FontSize: kit.Chat.Size, LineHeight: kit.Chat.Line / kit.Chat.Size,
		Text: fg, Link: k.Accent, CodeBlockBackground: kit.BalloonCode(k),
	}
	most := min(column, float32(kit.BalloonMost))
	var beside float32
	if spans := a.lastLine(c, e, parts, placed, reply); spans != nil && !rightToLeft(spans) {
		beside = besideTime(c, most-2*sideInset, spans, stamp)
	}
	if !you && r.ModelChanged {
		captionBox(c, k, column).Margin(0, 0, kit.Space6).Children(func() {
			a.captionText(c, who)
			a.captionText(c, e.Model)
		})
	}
	side := ui.Row(c).FillWidth().MinWidth(0)
	if you {
		side.Justify(ui.End)
	}
	side.Children(func() {
		box := ui.Column(c).MinWidth(0).MaxWidth(most).Padding(kit.Space8, sideInset, 9).TextColor(fg).Label("Message from " + who)
		if beside > 0 {
			box.MinWidth(min(float32(math.Ceil(float64(beside)))+2*sideInset, most))
		}
		kit.Balloon(box, you, fill, line)
		box.Children(func() {
			switch {
			case e.Text == "":
			case you:
				for i, part := range parts {
					if part.shot >= 0 {
						ui.Row(c).Children(func() {
							a.shot(c, k, fmt.Sprintf("shot:%s:%d:%d", entryKey(e), part.shot, i), e.Shots[part.shot])
						})
					} else {
						a.written(c, part.text, func(t ui.Element) {
							t.FontSize(kit.Chat.Size).FixedLineHeight(kit.Chat.Line)
						})
					}
				}
			default:
				a.markdownAt(c, e.Text, reply)
			}
			a.shotRow(c, k, e, placed)
			foot := func() ui.Element {
				return a.rowTime(c, stamp).FontSize(kit.Meta.Size).FixedLineHeight(kit.Meta.Line).TextColor(soft)
			}
			if beside > 0 {
				foot().Absolute().Right(sideInset).Bottom(11)
			} else {
				foot().AlignSelf(ui.End)
			}
		})
	})
}

func (a *App) lastLine(c *ui.Context, e Entry, parts []inlinePart, placed []bool, reply *markdown.Theme) []ui.Span {
	if e.Text == "" || slices.Contains(placed, false) || e.Role == "supervisor" && len(e.Shots) > 0 {
		return nil
	}
	if e.Role != "supervisor" {
		if parts[len(parts)-1].shot >= 0 {
			return nil
		}
		segments := pictures.Typed(parts[len(parts)-1].text)
		if len(segments) == 0 || segments[len(segments)-1].Pictures != nil {
			return nil
		}
		text := newlines.Replace(segments[len(segments)-1].Text)
		return []ui.Span{{Text: shownText(text), Font: kit.Sans, Size: kit.Chat.Size}}
	}
	segments := pictures.Segments(shownText(e.Text))
	if len(segments) == 0 || segments[len(segments)-1].Text == "" {
		return nil
	}
	d := parser.Parse(a.linked(segments[len(segments)-1].Text))
	last := 0
	for i := 1; i < d.Block(0).Next; i = d.Block(i).Next {
		if d.Block(i).Kind == parser.FootnoteDefinition {
			return nil
		}
		last = i
	}
	if last == 0 || d.Block(last).Kind != parser.Paragraph {
		return nil
	}
	a.md.Theme = reply
	th := a.mdTheme(c)
	a.md.Theme = nil
	in := d.Inlines(last)
	b := &mdBuild{th: &th, in: in}
	b.inlines(0, len(in), mdStyle{}, -1)
	var spans []ui.Span
	for _, piece := range b.pieces {
		spans = append(spans, piece.spans...)
	}
	return spans
}

var rightToLeftScripts = []*unicode.RangeTable{
	unicode.Hebrew, unicode.Arabic, unicode.Syriac, unicode.Thaana, unicode.Nko, unicode.Samaritan, unicode.Mandaic, unicode.Adlam,
}

func rightToLeft(spans []ui.Span) bool {
	var text strings.Builder
	for _, s := range spans {
		text.WriteString(s.Text)
	}
	last := text.String()
	for _, r := range last[strings.LastIndexByte(last, '\n')+1:] {
		switch {
		case unicode.In(r, rightToLeftScripts...):
			return true
		case unicode.IsLetter(r):
			return false
		}
	}
	return false
}

func besideTime(c *ui.Context, width float32, spans []ui.Span, stamp string) float32 {
	sw, _ := c.MeasureText(1e6, ui.Span{Text: stamp, Font: kit.Sans, Size: kit.Meta.Size})
	_, alone := c.MeasureText(width, spans...)
	w, with := c.MeasureText(width, append(slices.Clip(spans),
		ui.Span{Text: " ", Font: kit.Sans, Size: kit.Chat.Size},
		ui.Span{Text: "\uFFFC", ObjectWidth: float32(math.Ceil(float64(sw))) + timeGap, ObjectHeight: 1})...)
	if with > alone {
		return 0
	}
	return w
}

func (a *App) working(c *ui.Context, p palette) {
	if a.recalled || !a.timelineRead || a.statusBehind {
		return
	}
	w := a.Timeline.Working
	if word := a.supWord(); word != "" && word != "working" {
		w = nil
	}
	if w == nil {
		if a.liveNow() {
			ui.Row(c).FillWidth().Padding(kit.Space10, 0).Children(func() {
				ui.Spacer(c)
				ui.Badge(c, "live").Background(p.passBG).TextColor(p.pass)
			})
		}
		return
	}
	ui.Row(c).FillWidth().Gap(kit.Space8).Padding(kit.Space10, 0).AlignItems(ui.Start).Children(func() {
		ui.Box(c).Size(8, 8).Margin(5, 0, 0).Radius(kit.RadiusPill).Background(p.accent)
		ui.Text(c, w.Ref).FontSize(kit.Meta.Size).FixedLineHeight(kit.Meta.Line).Bold().SingleLine().Shrink(0)
		ui.Text(c, "· "+workingText(w, a.now())).FontSize(kit.Meta.Size).FixedLineHeight(kit.Meta.Line).TextColor(p.neutral).MinWidth(0)
		if a.liveNow() {
			ui.Spacer(c)
			ui.Badge(c, "live").Background(p.passBG).TextColor(p.pass)
		}
	})
}

func (a *App) liveNow() bool {
	sup := a.Status.Supervisor
	return a.Timeline.Live && a.known() && sup != nil && sup.Live
}

func (a *App) away() bool { return a.scroll.MaxY-a.scroll.Y > awayBy }

func (a *App) latest(c *ui.Context, k kit.Colors) {
	a.speakLatest(c)
	box := ui.Box(c).Absolute().Top(-kit.Control-13).Right(-1).Size(kit.Control, kit.Control)
	box.Children(func() {
		if !a.away() {
			return
		}
		label := "Scroll to latest message"
		switch n := a.latestNew; {
		case n == 1:
			label = "Scroll to latest, 1 new message"
		case n > 1:
			label = fmt.Sprintf("Scroll to latest, %d new messages", n)
		}
		b := ui.ButtonBase(c.Key("timeline:latest")).Size(kit.Control, kit.Control).
			Radius(kit.RadiusPill).Border(1, k.LineStrong).Background(k.BG).Justify(ui.Center).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).KeepFocus().Label(label).
			Transition(ui.ElementTransition{
				Duration: 150 * time.Millisecond, Position: true,
				Enter: &ui.Motion{Y: 8, Opacity: 0}, Exit: &ui.Motion{Y: 8, Opacity: 0},
			})
		b.Children(func() { ui.Icon(c, kit.Icon("down")).TextColor(k.FG) })
		if b.Clicked() {
			if b.Focused() {
				a.focusComposer = true
			}
			a.latestNew = 0
			a.scroll.ScrollTo(0, math.MaxFloat32, ui.Smooth)
			a.rows.toEnd = true
		}
		if n := a.latestNew; n > 0 {
			count := strconv.Itoa(n)
			if n > 99 {
				count = "99+"
			}
			ui.Badge(c, count).Absolute().Top(-6).Right(-8).Background(k.Primary).TextColor(k.OnPrimary)
		}
	})
}
