package desktop

import (
	"fmt"
	"path"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"

	pictures "github.com/atqamz/hand/internal/markdown"
)

type spokenText struct {
	from spokenFrom
	text string
}

type spokenFrom struct {
	role, ref, at, text, model, delivery, delivered string
	dated, changed, queued, open                    bool
	wakes, shots                                    int
}

func (a *App) spoken(key string, r row) string {
	if r.Day != "" {
		return r.Day
	}
	e := r.Entry
	from := spokenFrom{role: e.Role, ref: e.Ref, at: e.At, text: e.Text, model: e.Model, delivery: e.Delivery, delivered: e.Delivered,
		dated: r.Dated, changed: r.ModelChanged, queued: e.Queued, wakes: len(e.Wakes), shots: len(e.Shots)}
	if e.Role == "wakes" && len(e.Wakes) > 0 {
		from.open = a.wakesOpen["wakes/"+e.Wakes[0].At]
	}
	if v, ok := a.rows.said[key]; ok && v.from == from {
		return v.text
	}
	text := strings.Join(say(r, from.open), "\n")
	if a.rows.said == nil {
		a.rows.said = map[string]spokenText{}
	}
	a.rows.said[key] = spokenText{from, text}
	return text
}

func say(r row, open bool) []string {
	e := r.Entry
	out := []string{clockOf(e.At, r.Dated)}
	switch {
	case e.Role == "hand":
		return append(out, shownText(e.Text))
	case e.Role == "wakes" && len(e.Wakes) > 0:
		out = append(out, fmt.Sprintf("%d wakes", len(e.Wakes)), wakeSpan(e))
		if open {
			for _, w := range e.Wakes {
				out = append(out, clockOf(w.At, r.Dated), shownText(w.Text))
			}
		}
		return out
	}
	you := e.Role != "supervisor"
	out = append(out, roleName(e))
	if !you && r.ModelChanged {
		out = append(out, e.Model)
	}
	if you {
		switch {
		case e.Queued || e.Delivery == "queued":
			out = append(out, "queued")
		case e.Delivery != "":
			out = append(out, strings.TrimSpace(e.Delivery+" "+clockOf(e.Delivered, false)))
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
				out = append(out, sayShot(e.Shots[part.shot]))
				continue
			}
			for _, s := range pictures.Typed(part.text) {
				if s.Pictures != nil {
					out = sayPictures(out, s.Pictures)
				} else {
					out = append(out, shownText(s.Text))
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
			out = append(out, sayShot(s))
		}
	}
	return out
}

func sayShot(s Shot) string {
	if s.Image {
		return "Attached image " + shownText(s.Label)
	}
	return shownText(s.Label)
}

func sayPictures(out []string, ps []pictures.Picture) []string {
	for _, p := range ps {
		caption := shownText(p.Caption)
		if caption == "" {
			caption = path.Base(p.Path)
		}
		out = append(out, "Picture "+caption)
	}
	return out
}

func sayMarkdown(out []string, src string) []string {
	doc := parser.Parse(src)
	items := map[int]int{}
	marker := ""
	for i := range doc.Len() {
		switch b := doc.Block(i); b.Kind {
		case parser.Item:
			switch list := doc.Block(b.Parent); {
			case b.Task == parser.Checked:
				marker = "checked "
			case b.Task == parser.Unchecked:
				marker = "not checked "
			case list.Ordered:
				marker = fmt.Sprintf("%d%c ", list.Number+items[b.Parent], list.Marker)
			default:
				marker = "• "
			}
			items[b.Parent]++
		case parser.CodeBlock, parser.HTMLBlock, parser.MathBlock:
			out, marker = append(out, marker+strings.TrimRight(doc.Lines(i), "\n")), ""
		case parser.Paragraph, parser.Heading, parser.TableCell:
			var line strings.Builder
			line.WriteString(marker)
			marker = ""
			for _, in := range doc.Inlines(i) {
				switch in.Kind {
				case parser.Text, parser.Code, parser.HTML, parser.Math, parser.FootnoteRef:
					line.WriteString(in.Text)
				case parser.SoftBreak:
					line.WriteByte(' ')
				case parser.LineBreak:
					line.WriteByte('\n')
				}
			}
			out = append(out, line.String())
		}
	}
	return out
}
