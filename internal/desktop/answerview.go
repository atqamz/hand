package desktop

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	shortItem  = 320
	minAnswer  = 88
	minItemRow = 44
	minNote    = 200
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

func inView(c *ui.Context, h, port *ui.Handle) bool {
	box, view := h.Bounds(c), port.Bounds(c)
	if box.H <= 0 || view.H <= 0 {
		return false
	}
	return min(box.Y+box.H, view.Y+view.H)-max(box.Y, view.Y) >= min(box.H, view.H)-1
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
		return inView(c, a.answerAt(of, value), port) || d.Decision.Multi && a.view.walked[value]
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
