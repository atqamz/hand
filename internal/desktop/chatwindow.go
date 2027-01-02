package desktop

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/atqamz/hand/internal/desktop/kit"
	pictures "github.com/atqamz/hand/internal/markdown"
)

const (
	chatStops = 3
	chatStill = 2
	chatShape = 100
)

type chatWindow struct {
	height    map[string]float32
	built     map[string]bool
	anchor    string
	anchorTop float32
	anchorH   float32
	anchorAt  float32
	column    float32
	reflow    int
	lead      float32
	offset    float32
	still     int
	headH     float32
	ends      selectionEnds
	pinFrom   string
	pinTo     string
	focus     string
	toEnd     bool
	stops     map[string]stopText
	stopGen   int
	said      map[string]spokenText
	parts     int
	first     bool
	stamp     uint64
}

type stopText struct {
	text string
	held bool
}

type selectionEnds struct {
	from, to   uint64
	start, end int
}

func (a *App) chatRows(c *ui.Context, k kit.Colors, p palette, column float32, log, lead, older ui.Element, rows []row) {
	w := &a.rows
	n := len(rows)
	if w.height == nil {
		w.height = map[string]float32{}
	}
	if column != w.column {
		w.column, w.reflow = column, chatStill
	} else if w.reflow > 0 {
		w.reflow--
	}
	head := float32(0)
	if a.Timeline.Older > 0 {
		if h := older.Bounds().H; h > 0 {
			w.headH = h
		}
		head = w.headH
	}
	keys := make([]string, n)
	at := make(map[string]int, n)
	boxes := make([]ui.Element, n)
	inner := make([]ui.Element, n)
	heights := make([]float32, n)
	tops := make([]float32, n+1)
	seen := make(map[string]int, n)
	quiet := false
	for i, r := range rows {
		line := r.Day == "" && (r.Entry.Role == "hand" || r.Entry.Role == "wakes")
		gap := float32(kit.Space14)
		if line && quiet {
			gap = kit.Space6
		}
		quiet = line
		key := rowKey(r)
		if seen[key]++; seen[key] > 1 {
			key += "#" + strconv.Itoa(seen[key])
		}
		keys[i], at[key] = key, i
		boxes[i] = ui.Column(c.Key("row:"+key)).Margin(gap, 0, 0).Shrink(0)
		if w.built[key] {
			boxes[i].Children(func() { inner[i] = ui.Column(c).Shrink(0) })
			if h := inner[i].Bounds().H; h > 0 {
				w.height[key] = h
			}
		}
		h, ok := w.height[key]
		if !ok {
			h = a.estimateRow(r, column)
		}
		heights[i], tops[i+1] = h, tops[i]+gap+h
	}

	if w.toEnd {
		switch {
		case a.scroll.Scrolling():
			a.scroll.ScrollTo(0, math.MaxFloat32, ui.Smooth)
		case a.scroll.Y >= w.offset:
			a.scroll.Y, w.toEnd = math.MaxFloat32, false
		default:
			w.toEnd = false
		}
	}
	view := a.chatH
	if view <= 0 {
		_, view = c.Size()
	}
	pinned := !a.away()
	if a.scroll.Y == w.offset {
		w.still++
	} else {
		w.still = 0
	}
	var from, to float32
	if pinned {
		w.anchor, w.lead = "", 0
		from, to = tops[n]-2*view, tops[n]
	} else {
		if i, ok := at[w.anchor]; ok {
			w.lead -= head + tops[i] - w.anchorTop
			if w.reflow > 0 && w.anchorH > 0 {
				w.lead -= w.anchorAt * (heights[i]/w.anchorH - 1)
			}
		}
		if w.lead != 0 && !w.toEnd && (w.still >= chatStill || a.scroll.Y < view) {
			a.scroll.Y = max(a.scroll.Y-w.lead, 0)
			w.lead = 0
		}
		y := a.scroll.Y - w.lead - head
		from, to = y-view, y+2*view
		w.anchor = ""
		for i := range rows {
			if rows[i].Day == "" && tops[i+1] > y {
				w.anchor, w.anchorTop = keys[i], head+tops[i]
				w.anchorH, w.anchorAt = heights[i], max(y-(tops[i+1]-heights[i]), 0)
				break
			}
		}
		if w.lead != 0 {
			c.Invalidate()
		}
	}
	w.offset = a.scroll.Y
	lead.Margin(w.lead, 0, 0)

	build := make([]bool, n)
	first, last := -1, -1
	for i := range rows {
		if tops[i+1] >= from && tops[i] <= to {
			build[i] = true
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	build[0], build[n-1] = true, true
	a.keepStops(rows, keys, build, 0, 1, 1)
	a.keepStops(rows, keys, build, n-1, -1, 1)

	focused := -1
	var parts []ui.SelectedText
	if log.FocusWithin() {
		parts = log.SelectedTexts()
		for i := range boxes {
			if boxes[i].FocusWithin() {
				focused = i
				break
			}
		}
	}
	if focused >= 0 {
		build[focused], build[max(focused-1, 0)], build[min(focused+1, n-1)] = true, true, true
		a.keepStops(rows, keys, build, focused+1, 1, chatStops)
		a.keepStops(rows, keys, build, focused-1, -1, chatStops)
	}
	if len(parts) == 0 {
		w.ends, w.pinFrom, w.pinTo, w.parts = selectionEnds{}, "", "", 0
	} else {
		start, stop := parts[0], parts[len(parts)-1]
		if ends := (selectionEnds{start.ID, stop.ID, start.Start, stop.End}); ends != w.ends {
			w.ends = ends
			lo, hi := first, last
			for _, key := range []string{w.pinFrom, w.pinTo, w.focus} {
				if i, ok := at[key]; ok {
					lo, hi = min(lo, i), max(hi, i)
				}
			}
			if focused >= 0 {
				lo, hi = min(lo, focused), max(hi, focused)
			}
			whole := c.Modifiers()&(ui.Ctrl|ui.Cmd) != 0 ||
				len(parts) >= len(w.built) && slices.ContainsFunc(parts, func(t ui.SelectedText) bool { return t.ID == w.stamp })
			if whole || lo < 0 {
				lo, hi = 0, n-1
			}
			pad := 0
			if c.Modifiers()&ui.Shift != 0 && len(parts) != w.parts {
				pad = 1
			}
			w.pinFrom, w.pinTo = keys[max(lo-pad, 0)], keys[min(hi+pad, n-1)]
			w.parts = len(parts)
		}
		lo, okFrom := at[w.pinFrom]
		hi, okTo := at[w.pinTo]
		if okFrom && okTo {
			for i := lo; i <= hi; i++ {
				build[i] = true
			}
		}
	}
	w.focus = ""
	if focused >= 0 {
		w.focus = keys[focused]
	}

	services := c.Services()
	built := make(map[string]bool, len(w.built))
	for i, r := range rows {
		if !build[i] {
			speak(c, boxes[i].Height(heights[i]), a.spoken(keys[i], r), i >= first-chatShape && i <= last+chatShape)
			continue
		}
		boxes[i].Role(ui.RoleGroup)
		if !w.built[keys[i]] {
			boxes[i].Children(func() { inner[i] = ui.Column(c).Shrink(0) })
		}
		built[keys[i]] = true
		h := heights[i]
		if !pinned {
			boxes[i].Height(h)
		}
		inner[i].Draw(func(_ *ui.Painter, got ui.Rect) {
			if got.H-h > 0.5 || h-got.H > 0.5 {
				services.Invalidate()
			}
		})
		inner[i].Children(func() {
			seq := a.picSeq
			a.picSeq = 0
			w.first = i == 0
			a.timelineRow(c, k, p, column, r)
			w.first = false
			a.picSeq = seq
		})
	}
	w.built = built
}

func (a *App) keepStops(rows []row, keys []string, build []bool, from, step, count int) {
	for i := from; i >= 0 && i < len(rows) && count > 0; i += step {
		if a.mayHoldStop(keys[i], rows[i]) {
			build[i] = true
			count--
		}
	}
}

func (a *App) mayHoldStop(key string, r row) bool {
	e := r.Entry
	switch {
	case r.Day != "":
		return false
	case e.Role == "wakes" || len(e.Shots) > 0:
		return true
	}
	w := &a.rows
	if w.stops == nil || w.stopGen != a.pathGen {
		w.stops, w.stopGen = map[string]stopText{}, a.pathGen
	}
	st, ok := w.stops[key]
	if !ok || st.text != e.Text {
		st = stopText{e.Text, a.textHoldsStop(e)}
		w.stops[key] = st
	}
	return st.held
}

func (a *App) textHoldsStop(e Entry) bool {
	switch e.Role {
	case "hand":
		return len(a.literal(shownText(e.Text))) > 0
	case "supervisor":
		for _, s := range pictures.Segments(shownText(e.Text)) {
			if s.Text == "" || markdownHoldsStop(a.linked(s.Text)) {
				return true
			}
		}
		return false
	}
	for _, s := range pictures.Typed(e.Text) {
		if s.Pictures != nil || len(a.literal(shownText(s.Text))) > 0 {
			return true
		}
	}
	return false
}

func markdownHoldsStop(src string) bool {
	doc := parser.Parse(src)
	for i := range doc.Len() {
		if b := doc.Block(i); b.Kind == parser.CodeBlock && !b.Open {
			return true
		}
		for _, in := range doc.Inlines(i) {
			if in.Kind == parser.Link || in.Kind == parser.FootnoteRef {
				return true
			}
		}
	}
	return false
}

func rowKey(r row) string {
	switch {
	case r.Day != "":
		return "day/" + r.Day
	case r.Entry.Role == "wakes" && len(r.Entry.Wakes) > 0:
		return "wakes/" + r.Entry.Wakes[0].At
	}
	return entryKey(r.Entry)
}

func (a *App) estimateRow(r row, column float32) float32 {
	e := r.Entry
	line := float32(kit.Caption.Line + kit.Space6)
	switch {
	case r.Day != "":
		return kit.Caption.Line
	case e.Role == "hand":
		return line
	case e.Role == "wakes" && len(e.Wakes) > 0:
		if a.wakesOpen["wakes/"+e.Wakes[0].At] {
			return float32(1+len(e.Wakes)) * (line + kit.Space6)
		}
		return line
	case e.Text == "" && len(e.Shots) == 0:
		return line
	}
	perLine := max(int(column-balloonIndent-2*sideInset)/8, 20)
	lines := 1 + strings.Count(e.Text, "\n") + len(e.Text)/perLine
	h := kit.Space8 + 9 + float32(lines)*kit.Chat.Line
	if r.ModelChanged {
		h += line + kit.Space6
	}
	return h
}
