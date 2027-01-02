package desktop

import (
	"fmt"
	"path"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
	"github.com/atqamz/hand/internal/markdown"
)

const pictureKey = "picture:"

func optionPicture(options []Option, key string) bool {
	for _, o := range options {
		if o.Key == key {
			return o.Picture != nil
		}
	}
	return false
}

func (a *App) pictureRow(c *ui.Context, ps []markdown.Picture) {
	k := kit.ColorsFor(c.Theme().Dark)
	ui.Row(c).Wrap().Gap(kit.Space8).AlignItems(ui.Start).Margin(kit.Space4, 0, kit.Space8, 0).Children(func() {
		for _, p := range ps {
			a.picture(c, k, p.Caption, p.Path, len(ps) == 2, a.balloonW > 0)
		}
	})
}

func (a *App) optionPicture(c *ui.Context, o Option) func() {
	if o.Picture == nil {
		return nil
	}
	return func() {
		a.picture(c, kit.ColorsFor(c.Theme().Dark), o.Picture.Caption, o.Picture.Path, false, false)
	}
}

func (a *App) picture(c *ui.Context, k kit.Colors, caption, rel string, pair, follow bool) {
	a.picSeq++
	key := fmt.Sprintf("picture:%d", a.picSeq)
	caption = shownText(caption)
	st := a.shotFor(pictureKey + rel)
	if st.bmp != nil && kit.Picture(c, k, key, st.bmp, caption, pair, follow) {
		a.OpenDoc(rel)
		return
	}
	if st.bmp != nil {
		return
	}
	name, meta := caption, rel
	if name == "" {
		name = path.Base(rel)
	}
	if !st.done {
		meta = "Loading…"
	}
	if kit.SentFile(c, k, key, "IMG", name, meta, false) {
		a.OpenDoc(rel)
	}
}
