package kit

import "github.com/egoist/mygo/ui"

const (
	BalloonMost   = 500
	balloonCorner = 14
	balloonBend   = 0.4477
	tailAt        = 14
	tailWide      = 11
	tailHigh      = 8
)

func BalloonCode(c Colors) ui.Color { return c.BG }

func Balloon(el ui.Element, right bool, fill, line ui.Color) {
	el.Draw(func(p *ui.Painter, b ui.Rect) {
		path := balloonPath(ui.Rect{X: b.X + 0.5, Y: b.Y + 0.5, W: b.W - 1, H: b.H - 1}, right)
		p.FillPath(path, fill)
		p.StrokePath(path, 1, line)
	})
}

func balloonPath(b ui.Rect, right bool) *ui.Path {
	r := float32(min(balloonCorner, b.H/2))
	bend := r * balloonBend
	x := func(v float32) float32 {
		if right {
			return b.X + b.W - v
		}
		return b.X + v
	}
	y := func(v float32) float32 { return b.Y + v }
	w, h := b.W, b.H
	p := &ui.Path{}
	p.MoveTo(x(r), y(0)).
		LineTo(x(w-r), y(0)).
		CubeTo(x(w-bend), y(0), x(w), y(bend), x(w), y(r)).
		LineTo(x(w), y(h-r)).
		CubeTo(x(w), y(h-bend), x(w-bend), y(h), x(w-r), y(h)).
		LineTo(x(tailAt+tailWide), y(h)).
		LineTo(x(tailAt), y(h+tailHigh)).
		LineTo(x(tailAt), y(h)).
		LineTo(x(r), y(h)).
		CubeTo(x(bend), y(h), x(0), y(h-bend), x(0), y(h-r)).
		LineTo(x(0), y(r)).
		CubeTo(x(0), y(bend), x(bend), y(0), x(r), y(0)).
		Close().Join(ui.RoundJoin)
	return p
}
