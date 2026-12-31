package desktop

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	shortItem    = 352
	minAnswer    = 88
	minItemRow   = 44
	minNote      = 200
	minAnswerRow = kit.Control + 2*kit.Space10 + 1
	minItem      = kit.Space6 + kit.Space10 + 2 + minItemRow + minAnswerRow
	minItemPane  = minItem + 2*kit.Space12 + 1
	aroundItem   = 300
	underLabel   = kit.Space6

	bodyShrinkFirst = 1e6
)

type answerView struct {
	of     string
	at     map[string]*ui.Handle
	show   string
	shown  time.Time
	walked map[string]bool
	y      float32

	force   ui.Handle
	forcing bool
}

func (a *App) answerAt(of, name string) *ui.Handle {
	if a.view.of != of || a.view.at == nil {
		a.view = answerView{of: of, at: map[string]*ui.Handle{}, y: a.view.y}
	}
	h := a.view.at[name]
	if h == nil {
		h = &ui.Handle{}
		a.view.at[name] = h
	}
	return h
}

func (a *App) inView(c *ui.Context, h, port *ui.Handle) bool {
	box, view := h.Bounds(c), port.Bounds(c)
	top, end := view.Y, view.Y+view.H
	if port != &a.viewerPage {
		card := a.itemCard.Bounds(c)
		top, end = max(top, card.Y), min(end, card.Y+card.H)
	}
	_, window := c.Size()
	end = min(end, window+underLabel)
	if box.H <= 0 || end <= top {
		return false
	}
	return min(box.Y+box.H, end)-max(box.Y, top) >= min(box.H, view.H)-1
}

func (a *App) placeAnswer(el ui.Element, of, name string) {
	el.Bind(a.answerAt(of, name))
	if a.showsAnswer(of, name) {
		el.ScrollIntoView()
	}
}

func (a *App) answerSeen(c *ui.Context, of, name string, port *ui.Handle) bool {
	if a.answerPaused() {
		return false
	}
	if a.inView(c, a.answerAt(of, name), port) {
		return true
	}
	a.showAnswer(name)
	return false
}

func (a *App) pressed(c *ui.Context, b ui.Element, of, name string, port *ui.Handle) bool {
	a.placeAnswer(b, of, name)
	enter, space := b.Shortcut(0, ui.KeyEnter), b.Shortcut(0, ui.KeySpace)
	if enter || space {
		return !a.locked() && !a.settling() && a.answerSeen(c, of, name, port)
	}
	return b.Clicked()
}

func (a *App) showAnswer(name string) {
	a.view.show, a.view.shown = name, a.now()
}

func (a *App) showsAnswer(of, name string) bool {
	if a.view.of != of || a.view.show != name {
		return false
	}
	a.view.show = ""
	return true
}

func (a *App) answerPaused() bool {
	if !a.fresh(a.view.shown) {
		return false
	}
	a.view.shown = a.now()
	return true
}

func (a *App) picked() []string {
	if a.Decision.Decision.Multi {
		return a.selectedChoices()
	}
	if a.AnswerChoice != "" {
		return []string{a.AnswerChoice}
	}
	return nil
}

func (a *App) unseenPicks(c *ui.Context, d DecisionDetail, port *ui.Handle) []string {
	of := answerKey(a.Fleet.ID, d.Decision.Ref)
	return slices.DeleteFunc(a.picked(), func(value string) bool {
		return a.inView(c, a.answerAt(of, value), port) || d.Decision.Multi && a.view.walked[value]
	})
}

func (a *App) answerByKey(c *ui.Context, d DecisionDetail, port *ui.Handle) {
	if a.answerPaused() {
		return
	}
	unseen := a.unseenPicks(c, d, port)
	if len(unseen) == 0 {
		a.Answer()
		return
	}
	walked := map[string]bool{unseen[0]: true}
	for _, value := range a.picked() {
		if !slices.Contains(unseen, value) {
			walked[value] = true
		}
	}
	a.view.walked = walked
	a.showAnswer(unseen[0])
}
