package desktop

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	signInRows = 24
	signInCols = 80
	signInFont = 12
	signInLine = 17
)

type screenInk struct {
	fg, bg    ui.Color
	bold      bool
	underline bool
	inverse   bool
}

type screenCell struct {
	r   rune
	ink screenInk
}

func signInScreen(text Secret) [][]screenCell {
	rows := screenCells(text.Reveal())
	for len(rows) < signInRows {
		rows = append(rows, nil)
	}
	return rows
}

var ansi16 = [16]string{
	"#8b96a8", "#ff8a80", "#7fd99a", "#f0c674", "#8ab4ff", "#d7a6ff", "#7fd6e0", "#d6dce2",
	"#8b96a8", "#ffa79f", "#a0e8b5", "#ffdc96", "#adc9ff", "#e5c4ff", "#a5e8ef", "#ffffff",
}

func ansiColor(n int) ui.Color {
	n = min(max(n, 0), 255)
	if n < 16 {
		return ui.Hex(ansi16[n])
	}
	if n >= 232 {
		g := uint8(8 + 10*(n-232))
		return ui.RGB(g, g, g)
	}
	level := func(v int) uint8 {
		if v == 0 {
			return 0
		}
		return uint8(55 + 40*v)
	}
	n -= 16
	return ui.RGB(level(n/36), level(n/6%6), level(n%6))
}

func (s screenInk) sgr(codes string) screenInk {
	var f []int
	for _, code := range strings.Split(codes, ";") {
		n, _ := strconv.Atoi(code)
		f = append(f, n)
	}
	for i := 0; i < len(f); i++ {
		switch n := f[i]; {
		case n == 0:
			s = screenInk{}
		case n == 1, n == 22:
			s.bold = n == 1
		case n == 4, n == 24:
			s.underline = n == 4
		case n == 7, n == 27:
			s.inverse = n == 7
		case n >= 30 && n <= 37:
			s.fg = ansiColor(n - 30)
		case n >= 90 && n <= 97:
			s.fg = ansiColor(n - 82)
		case n == 39:
			s.fg = ui.Color{}
		case n >= 40 && n <= 47:
			s.bg = ansiColor(n - 40)
		case n >= 100 && n <= 107:
			s.bg = ansiColor(n - 92)
		case n == 49:
			s.bg = ui.Color{}
		case n == 38 || n == 48:
			var c ui.Color
			switch rest := f[i+1:]; {
			case len(rest) >= 2 && rest[0] == 5:
				c, i = ansiColor(rest[1]), i+2
			case len(rest) >= 4 && rest[0] == 2:
				c, i = ui.RGB(uint8(rest[1]), uint8(rest[2]), uint8(rest[3])), i+4
			default:
				return s
			}
			if n == 38 {
				s.fg = c
			} else {
				s.bg = c
			}
		}
	}
	return s
}

func screenCells(text string) [][]screenCell {
	rows, ink := [][]screenCell{nil}, screenInk{}
	for text != "" {
		if rest, ok := strings.CutPrefix(text, "\x1b["); ok {
			end := strings.IndexFunc(rest, func(r rune) bool { return r >= '@' && r <= '~' })
			if end < 0 {
				break
			}
			if rest[end] == 'm' {
				ink = ink.sgr(rest[:end])
			}
			text = rest[end+1:]
			continue
		}
		for i, r := range text {
			if i > 0 {
				text = text[i:]
				break
			}
			switch {
			case r == '\n' && len(rows) == signInRows:
				return rows
			case r == '\n':
				rows = append(rows, nil)
			case r >= ' ' && r != 0x7f:
				rows[len(rows)-1] = append(rows[len(rows)-1], screenCell{r: r, ink: ink})
			}
			if len(text) == len(string(r)) {
				text = ""
			}
		}
	}
	return rows
}

func (cell screenCell) span(p palette) ui.Span {
	s := ui.Span{Font: kit.Mono, Size: signInFont, Color: cell.ink.fg, Background: cell.ink.bg, Underline: cell.ink.underline}
	if s.Color == (ui.Color{}) {
		s.Color = p.screenFG
	}
	if cell.ink.inverse {
		s.Color, s.Background = cell.ink.bg, s.Color
		if s.Color == (ui.Color{}) {
			s.Color = p.screen
		}
	}
	if cell.ink.bold {
		s.Weight = 600
	}
	return s
}

func screenSpans(p palette, cells []screenCell) []ui.Span {
	var out []ui.Span
	var text strings.Builder
	for i, cell := range cells {
		text.WriteRune(cell.r)
		if i+1 == len(cells) || cells[i+1].ink != cell.ink {
			s := cell.span(p)
			s.Text = text.String()
			out = append(out, s)
			text.Reset()
		}
	}
	return out
}

func (a *App) drawSignInScreen(c *ui.Context, p palette, rows [][]screenCell, cursor *SignInCursor, focused bool) {
	if cursor != nil && focused && cursor.Line >= 0 && cursor.Line < len(rows) && cursor.Column >= 0 && cursor.Column <= signInCols {
		row := slices.Clone(rows[cursor.Line])
		for len(row) <= cursor.Column {
			row = append(row, screenCell{r: ' '})
		}
		if row[cursor.Column].r == ' ' {
			ui.Box(c).Absolute().Left(screenWidth(c, cursor.Column)).Top(float32(cursor.Line) * signInLine).
				Width(screenWidth(c, 1)).Height(signInLine).Background(p.screenFG)
		}
		row[cursor.Column].ink.inverse = !row[cursor.Column].ink.inverse
		rows[cursor.Line] = row
	}
	for y, row := range rows {
		line := ui.RichText(c.Key(y)).Font(kit.Mono).FontSize(signInFont).FixedLineHeight(signInLine).Height(signInLine).SingleLine()
		if cursor != nil && cursor.Line == y && a.si.reveal {
			a.si.reveal = false
			line.ScrollIntoView()
		}
		if len(row) > 0 {
			line.Children(func() { ui.RichText(c, screenSpans(p, row)...) })
		}
	}
}

func screenWidth(c *ui.Context, columns int) float32 {
	w, _ := c.MeasureText(1e6, ui.Span{Text: strings.Repeat("0", columns), Font: kit.Mono, Size: signInFont})
	return w
}
