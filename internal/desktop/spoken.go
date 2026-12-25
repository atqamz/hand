package desktop

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/atqamz/hand/internal/inbox"
	pictures "github.com/atqamz/hand/internal/markdown"
)

type spokenText struct {
	from  spokenFrom
	text  string
	parts []spokenPart
}

type spokenPart struct {
	role  ui.Role
	level int
	label string
	parts []spokenPart
}

type spokenFrom struct {
	role, ref, at, text, model, delivery, delivered string
	dated, changed, queued, open                    bool
	wakes, shots, gone                              int
}

func (a *App) spoken(key string, r row) spokenText {
	if r.Day != "" {
		return spokenText{text: r.Day}
	}
	e := r.Entry
	from := spokenFrom{role: e.Role, ref: e.Ref, at: e.At, text: e.Text, model: e.Model, delivery: e.Delivery, delivered: e.Delivered,
		dated: r.Dated, changed: r.ModelChanged, queued: e.Queued, wakes: len(e.Wakes), shots: len(e.Shots)}
	for _, s := range e.Shots {
		if s.Missing {
			from.gone++
		}
	}
	if e.Role == "wakes" && len(e.Wakes) > 0 {
		from.open = a.wakesOpen["wakes/"+e.Wakes[0].At]
	}
	if v, ok := a.rows.said[key]; ok && v.from == from {
		return v
	}
	v := spokenText{from: from}
	parts := say(r, from.open)
	v.text = strings.Join(spokenWords(nil, parts), "\n")
	if slices.ContainsFunc(parts, func(p spokenPart) bool { return p.role != ui.RoleText }) {
		v.parts = parts
	}
	if a.rows.said == nil {
		a.rows.said = map[string]spokenText{}
	}
	a.rows.said[key] = v
	return v
}

func spokenWords(out []string, parts []spokenPart) []string {
	for _, p := range parts {
		if p.label != "" {
			out = append(out, p.label)
		}
		out = spokenWords(out, p.parts)
	}
	return out
}

func speak(c *ui.Context, box ui.Element, said spokenText, shaped bool) {
	if said.parts == nil || !shaped {
		box.Role(ui.RoleText).Label(said.text)
		return
	}
	box.Role(ui.RoleGroup).Children(func() { speakParts(c, said.parts) })
}

func speakParts(c *ui.Context, parts []spokenPart) {
	for _, p := range parts {
		el := ui.Box(c).Role(p.role).Label(p.label).Level(p.level)
		if p.parts != nil {
			el.Children(func() { speakParts(c, p.parts) })
		}
	}
}

func spokenLines(out []spokenPart, lines ...string) []spokenPart {
	for _, line := range lines {
		out = append(out, spokenPart{role: ui.RoleText, label: line})
	}
	return out
}

func say(r row, open bool) []spokenPart {
	e := r.Entry
	out := spokenLines(nil, clockOf(e.At, r.Dated))
	switch {
	case e.Role == "hand":
		return spokenLines(out, shownText(e.Text))
	case e.Role == "wakes" && len(e.Wakes) > 0:
		out = spokenLines(out, fmt.Sprintf("%d wakes", len(e.Wakes)), wakeSpan(e))
		if open {
			for _, w := range e.Wakes {
				out = spokenLines(out, clockOf(w.At, r.Dated), shownText(w.Text))
			}
		}
		return out
	}
	you := e.Role != "supervisor"
	out = spokenLines(out, roleName(e))
	if !you && r.ModelChanged {
		out = spokenLines(out, e.Model)
	}
	if you {
		switch {
		case e.Queued || e.Delivery == "queued":
			out = spokenLines(out, "queued")
		case e.Delivery != "":
			out = spokenLines(out, strings.TrimSpace(e.Delivery+" "+clockOf(e.Delivered, false)))
		}
	}
	placed := make([]bool, len(e.Shots))
	switch {
	case e.Text == "":
	case you:
		var parts []inlinePart
		parts, placed = inlineParts(e.Text, e.Shots)
		for _, part := range parts {
			if part.shot >= 0 {
				out = sayShot(out, e.Shots[part.shot])
				continue
			}
			for _, s := range pictures.Typed(part.text) {
				if s.Pictures != nil {
					out = sayPictures(out, s.Pictures)
				} else {
					out = spokenLines(out, shownText(s.Text))
				}
			}
		}
	default:
		for _, s := range pictures.Segments(shownText(e.Text)) {
			if s.Text != "" {
				out = sayMarkdown(out, s.Text)
			} else {
				out = sayPictures(out, s.Pictures)
			}
		}
	}
	for i, s := range e.Shots {
		if !placed[i] {
			out = sayShot(out, s)
		}
	}
	return out
}

func sayShot(out []spokenPart, s Shot) []spokenPart {
	meta := s.Kind
	if s.Size != "" {
		meta += " · " + s.Size
	}
	switch {
	case s.Missing || !inbox.Stored.MatchString(s.Name):
		meta = "no longer in inbox/"
	case s.Image:
		return spokenLines(out, "Attached image "+shownText(s.Label))
	}
	return spokenLines(out, s.Kind, shownText(s.Label), meta)
}

func sayPictures(out []spokenPart, ps []pictures.Picture) []spokenPart {
	for _, p := range ps {
		caption := shownText(p.Caption)
		if caption == "" {
			caption = path.Base(p.Path)
		}
		out = spokenLines(out, "Picture "+caption)
	}
	return out
}

type spokenDoc struct {
	*parser.Document
	notes map[string]int
}

func sayMarkdown(out []spokenPart, src string) []spokenPart {
	d := spokenDoc{parser.Parse(src), map[string]int{}}
	var notes []int
	for i := range d.Len() {
		if b := d.Block(i); b.Kind == parser.FootnoteDefinition {
			if label := parser.NormalizeLabel(b.Label()); d.notes[label] == 0 {
				d.notes[label] = len(d.notes) + 1
			}
			notes = append(notes, i)
		}
	}
	out = append(out, d.blocks(0)...)
	for _, i := range notes {
		out = append(out, numbered(fmt.Sprintf("%d. ", d.notes[parser.NormalizeLabel(d.Block(i).Label())]), d.blocks(i))...)
	}
	return out
}

func numbered(marker string, parts []spokenPart) []spokenPart {
	if len(parts) == 0 || parts[0].role != ui.RoleText {
		return append(spokenLines(nil, strings.TrimSpace(marker)), parts...)
	}
	parts[0].label = marker + parts[0].label
	return parts
}

func (d spokenDoc) blocks(parent int) []spokenPart {
	var out []spokenPart
	for i := parent + 1; i < d.Block(parent).Next; i = d.Block(i).Next {
		switch b := d.Block(i); b.Kind {
		case parser.Paragraph:
			out = spokenLines(out, d.line(i))
		case parser.Heading:
			out = append(out, spokenPart{role: ui.RoleHeading, level: b.Level, label: d.line(i)})
		case parser.CodeBlock, parser.HTMLBlock, parser.MathBlock:
			out = spokenLines(out, strings.TrimRight(d.Lines(i), "\n"))
		case parser.Quote:
			out = append(out, d.blocks(i)...)
		case parser.List:
			out = append(out, spokenPart{role: ui.RoleList, parts: d.items(i)})
		case parser.Table:
			out = append(out, spokenPart{role: ui.RoleTable, parts: d.tableRows(i)})
		}
	}
	return out
}

func (d spokenDoc) items(list int) []spokenPart {
	var out []spokenPart
	b := d.Block(list)
	for i, n := list+1, b.Number; i < b.Next; i, n = d.Block(i).Next, n+1 {
		marker := "• "
		switch task := d.Block(i).Task; {
		case task == parser.Checked:
			marker = "checked "
		case task == parser.Unchecked:
			marker = "not checked "
		case b.Ordered:
			marker = fmt.Sprintf("%d%c ", n, b.Marker)
		}
		parts := numbered(marker, d.blocks(i))
		out = append(out, spokenPart{role: ui.RoleListItem, label: parts[0].label, parts: parts[1:]})
	}
	return out
}

func (d spokenDoc) tableRows(table int) []spokenPart {
	var out []spokenPart
	for r := table + 1; r < d.Block(table).Next; r = d.Block(r).Next {
		role := ui.RoleCell
		if d.Block(r).Header {
			role = ui.RoleColumnHeader
		}
		row := spokenPart{role: ui.RoleRow}
		for i := r + 1; i < d.Block(r).Next; i = d.Block(i).Next {
			row.parts = append(row.parts, spokenPart{role: role, label: d.line(i)})
		}
		out = append(out, row)
	}
	return out
}

func (d spokenDoc) line(block int) string {
	var line strings.Builder
	for _, in := range d.Inlines(block) {
		switch in.Kind {
		case parser.Text, parser.Code, parser.HTML, parser.Math:
			line.WriteString(in.Text)
		case parser.FootnoteRef:
			label := in.Text
			if n := d.notes[parser.NormalizeLabel(label)]; n > 0 {
				label = strconv.Itoa(n)
			}
			line.WriteString("[" + label + "]")
		case parser.SoftBreak:
			line.WriteByte(' ')
		case parser.LineBreak:
			line.WriteByte('\n')
		}
	}
	return line.String()
}
