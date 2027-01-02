package kit

import "github.com/egoist/mygo/ui"

const (
	PictureWidth  = 480
	PictureHeight = 360
	PairWidth     = 280
	PairHeight    = 210
)

func DocFigure(c *ui.Context, k Colors, key string, img *ui.Bitmap, w, h float32, caption string) (clicked bool) {
	ui.Column(c).Gap(Space4).AlignSelf(ui.Stretch).MinWidth(0).Children(func() {
		el := ui.ButtonBase(c.Key(key)).AlignSelf(ui.Start).MaxWidthPercent(100).Radius(RadiusMD).Border(1, k.Line).
			Background(k.Card).Clip().Cursor(ui.CursorPointer).Label("Picture " + caption)
		el.Children(func() {
			var in ui.Element
			if img != nil {
				in = ui.Image(c, img)
			} else {
				in = ui.Box(c)
			}
			in.Width(w).MaxWidthPercent(100).AspectRatio(w / h)
		})
		clicked = el.Clicked()
		if caption != "" {
			ui.Text(c, caption).FontSize(Meta.Size).TextColor(k.Muted)
		}
	})
	return clicked
}

func Picture(c *ui.Context, k Colors, key string, img ui.ImageSource, caption string, pair, follow bool) (clicked bool) {
	iw, ih := ui.ImageSize(img)
	if iw <= 0 || ih <= 0 {
		return false
	}
	w, h := float32(PictureWidth), float32(PictureHeight)
	if pair {
		w, h = PairWidth, PairHeight
	}
	if follow {
		w = iw + 2
	}
	scale := min(1, (w-2)/iw, (h-2)/ih)
	ui.Column(c).Gap(Space4).MinWidth(0).Children(func() {
		el := ui.ButtonBase(c.Key(key)).AlignSelf(ui.Start).MaxWidthPercent(100).Radius(RadiusMD).Border(1, k.Line).Background(k.Card).Clip().
			Cursor(ui.CursorPointer).Label("Picture " + caption)
		el.Children(func() { ui.Image(c, img).Width(iw * scale).MaxWidthPercent(100).AspectRatio(iw / ih) })
		clicked = el.Clicked()
		if caption != "" {
			ui.Text(c, caption).FontSize(Meta.Size).TextColor(k.Muted).MaxWidth(iw*scale + 2)
		}
	})
	return clicked
}
