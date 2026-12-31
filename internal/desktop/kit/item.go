package kit

import "github.com/egoist/mygo/ui"

type ItemShape int

const (
	ItemPaper ItemShape = iota
	ItemRound
	ItemCut
)

const (
	ItemInset    = 14
	itemLine     = 1.5
	itemCorner   = 14
	itemPaper    = 3
	itemTailAt   = 20
	itemTailWide = 12
	itemTailHigh = 9
)

func ItemShapeOf(sign string) ItemShape {
	switch sign {
	case SignBlocked, SignFailed, SignNosup, SignWait:
		return ItemCut
	case SignDecision:
		return ItemRound
	}
	return ItemPaper
}

func Item(el ui.Element, shape ItemShape, fill, line ui.Color) {
	inset := func(b ui.Rect) ui.Rect {
		return ui.Rect{X: b.X + itemLine/2, Y: b.Y + itemLine/2, W: b.W - itemLine, H: b.H - itemLine}
	}
	el.Draw(func(p *ui.Painter, b ui.Rect) { p.FillPath(itemPath(inset(b), shape, true), fill) })
	el.DrawOver(func(p *ui.Painter, b ui.Rect) { p.StrokePath(itemPath(inset(b), shape, true), itemLine, line) })
}

func ItemHead(el ui.Element, shape ItemShape, fill ui.Color) {
	el.Draw(func(p *ui.Painter, b ui.Rect) {
		p.FillPath(itemPath(ui.Rect{X: b.X + itemLine/2, Y: b.Y + itemLine/2, W: b.W - itemLine, H: b.H - itemLine/2}, shape, false), fill)
	})
}

func itemPath(b ui.Rect, shape ItemShape, whole bool) *ui.Path {
	r, bend := float32(itemCorner), float32(itemCorner)
	switch shape {
	case ItemPaper:
		r, bend = itemPaper, itemPaper*balloonBend
	case ItemRound:
		bend = itemCorner * balloonBend
	}
	if most := min(b.W, b.H) / 2; r > most {
		r, bend = most, bend*most/r
	}
	x := func(v float32) float32 { return b.X + v }
	y := func(v float32) float32 { return b.Y + v }
	w, h := b.W, b.H
	p := &ui.Path{}
	corner := func(ax, ay, bx, by, toX, toY float32) {
		if shape == ItemCut {
			p.LineTo(x(toX), y(toY))
			return
		}
		p.CubeTo(x(ax), y(ay), x(bx), y(by), x(toX), y(toY))
	}
	p.MoveTo(x(r), y(0)).LineTo(x(w-r), y(0))
	corner(w-bend, 0, w, bend, w, r)
	if whole {
		p.LineTo(x(w), y(h-r))
		corner(w, h-bend, w-bend, h, w-r, h)
		p.LineTo(x(itemTailAt+itemTailWide), y(h)).
			LineTo(x(itemTailAt), y(h+itemTailHigh)).
			LineTo(x(itemTailAt), y(h)).
			LineTo(x(r), y(h))
		corner(bend, h, 0, h-bend, 0, h-r)
	} else {
		p.LineTo(x(w), y(h)).LineTo(x(0), y(h))
	}
	p.LineTo(x(0), y(r))
	corner(0, bend, bend, 0, r, 0)
	return p.Close().Join(ui.RoundJoin)
}
