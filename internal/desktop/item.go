package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	itemShare = .66
	itemLeast = 160
	itemWant  = 320
)

type itemLook struct {
	shape     kit.ItemShape
	head      ui.Color
	line      ui.Color
	ink, slug ui.Color
	dash      bool
}

func lookOf(k kit.Colors, p palette, need Need) itemLook {
	l := itemLook{shape: kit.ItemShapeOf(stateIconName(needState(need))), head: k.Here, line: k.SayLine, ink: k.Muted, slug: k.Muted}
	tone := needTone(need)
	switch toneOf(tone) {
	case "fail":
		l.head, l.ink = toneColors(tone, p)
		l.line = k.Fail
	case "wait":
		l.head, l.ink = toneColors(tone, p)
		l.line = l.ink
	}
	if tone == "decision" {
		l.line = k.DecisionLine
	}
	if need.Kind == "nosup" {
		l.head, l.ink = toneColors("fail", p)
		l.line, l.dash = k.Fail, true
	}
	if l.ink != k.Muted {
		l.slug = l.ink.Mix(k.FG, 0.45)
	}
	return l
}

func (a *App) openItem(c *ui.Context, k kit.Colors, p palette, held float32) ui.Element {
	items := a.visibleNeeds()
	at := a.needAt(items, a.railOpen)
	if a.railOpen == "" || at < 0 {
		if a.narrow {
			a.hold.said, a.boardFocus = "", false
		}
		return ui.Element{}
	}
	if y := [2]float32{a.boardScroll.Y, a.scroll.Y}; y != a.view.y {
		a.view.y = y
		c.Invalidate()
	}
	if held <= 0 {
		_, held = c.Size()
	}
	most := max(min(held, max(held*itemShare, itemWant)), itemLeast)
	item := ui.Column(c.Key("item")).FillWidth().Shrink(0).Margin(kit.Space16, 0, 0).Gap(kit.Space8).Selectable()
	if items[at].Kind == "nosup" {
		most = max(held-kit.Space16, itemLeast)
		item.MaxWidth(startCard).AlignSelf(ui.Center)
	}
	item.MaxHeight(most)
	item.Children(func() {
		if a.narrow {
			if news, ok := a.newsNeed(items); ok {
				a.newsRow(c, k, p, items, news)
			} else {
				a.hold.said = ""
			}
		}
		head := func() { a.triageHead(c, k, items, at) }
		if most >= shortItem && !a.folded() {
			head()
			head = nil
		}
		a.needRow(c, k, p, items[at], most, head)
	})
	return item
}

func (a *App) needRow(c *ui.Context, k kit.Colors, p palette, need Need, height float32, short func()) {
	look, folded := lookOf(k, p, need), a.folded()
	card := ui.Column(c.Key("card")).Shrink(1).MinHeight(0).Bind(&a.cardBox)
	kit.Item(card, look.shape, k.Say, look.line, look.dash)
	veil := false
	if !folded && need.Kind == "decision" {
		card.DroppedFiles()
		veil = a.Decision.Decision.Ref == need.Decision && a.answerTarget(c, card, a.Decision)
	}
	card.Children(func() {
		if folded || short == nil {
			a.itemHead(c, k, p, need, look, folded)
		}
		a.boardScrollArea(c, "Open ticket").Shrink(bodyShrinkFirst).MinHeight(minItemRow).Hidden(folded).Children(func() {
			if !folded && short != nil {
				ui.Column(c).Padding(kit.Space8, kit.ItemInset).Children(short)
				a.itemHead(c, k, p, need, look, false)
			}
			a.needBody(c, k, p, need)
		})
		if answer := a.needAnswer(c, k, p, need); answer != nil {
			label := "Your answer"
			if need.Kind == "report" || need.Kind == "failure" {
				label = "Actions"
			}
			ui.Column(c.Key("answer-row")).Shrink(1).MinHeight(minAnswerRow).Hidden(folded).Children(func() {
				ui.Scroll(c.Key("answer:"+a.Fleet.ID+":"+needKey(need))).Label(label).TrackScroll(&a.answerScroll).
					MaxHeight(max(height/2, minAnswer)).Padding(kit.Space10, kit.ItemInset, kit.ItemInset).
					BorderWidth(1, 0, 0, 0).BorderColor(k.RowLine).Children(func() {
					ui.Column(c.Key("answer")).Gap(kit.Space8).IgnoreInput(a.changing()).HandleInput(a.itemPressed(c)).Children(answer)
				})
				ui.Box(c).Absolute().Top(-kit.Space8).Left(0).Right(0).Height(kit.Space8).
					Gradient(k.Say.Alpha(0), k.Say, 180).IgnoreInput(true)
			})
		}
		if veil {
			kit.DropVeil(c, k, "")
		}
	})
}

func (a *App) itemHead(c *ui.Context, k kit.Colors, p palette, need Need, look itemLook, folded bool) {
	head := ui.ButtonBase(c.Key("need:"+needKey(need))).Gap(kit.Space10).Label(needLabel(need)).Expanded(!folded).Shrink(0).
		Cursor(ui.CursorPointer).ContextMenu(a.needMenu(c, need)).Padding(kit.Space8, kit.ItemInset).AlignItems(ui.Center)
	if !folded {
		kit.ItemHead(head, look.shape, look.head)
	} else {
		head.Description(needName(need) + ", folded")
	}
	if folded && a.boardFocus {
		a.boardFocus = false
		head.Focus()
	}
	name := stateIconName(needState(need))
	head.Children(func() {
		if name != "close" {
			ui.Icon(c, kit.Sign(name, 28)).Size(28, 28).TextColor(kit.SignColor(k, name)).Shrink(0)
		}
		ui.Column(c).Grow(1).MinWidth(0).Gap(kit.Space2).Children(func() {
			title := ui.Text(c, needLabel(need)).FontSize(kit.Heading.Size).FixedLineHeight(kit.Heading.Line).Bold().TextColor(k.FG)
			if folded {
				title.SingleLine().Ellipsis("…")
				return
			}
			a.needSlug(c, k, p, need, look.slug)
		})
		if !folded {
			ui.Row(c).Shrink(0).Gap(kit.Space4).AlignItems(ui.Center).Children(func() {
				if word := a.needWord(need); word != "" {
					ui.Text(c, word).FontSize(kit.Meta.Size).Bold().TextColor(look.ink).SingleLine()
				}
				if need.Ref != "" {
					ui.Text(c, need.Ref).FontSize(kit.Meta.Size).TextColor(look.ink).SingleLine()
				}
			})
		}
		if need.DenyAt != "" {
			a.needCountdown(c, p, need)
		}
		if !folded {
			ui.Icon(c, kit.Icon("fold")).TextColor(k.FG).Shrink(0)
			return
		}
		ui.Row(c).Height(kit.Control-kit.Space4).Shrink(0).Padding(0, kit.Space8).Gap(kit.Space6).AlignItems(ui.Center).
			Radius(kit.RadiusMD).Background(k.Button).Children(func() {
			ui.Text(c, "Open").FontSize(kit.Body.Size).Bold().TextColor(k.FG).SingleLine()
			kit.Keys(c, k, keyTicketUnfold.label(a.Apple))
		})
	})
	if head.Clicked() {
		if folded {
			a.unfoldNeed()
		} else {
			a.hold.fold = needKey(need)
		}
	}
}

func (a *App) needSlug(c *ui.Context, k kit.Colors, p palette, need Need, ink ui.Color) {
	var parts []func()
	meta := func(line string) {
		if line != "" {
			parts = append(parts, func() { ui.Text(c, line).FontSize(kit.Meta.Size).TextColor(ink).SingleLine() })
		}
	}
	if need.Task != need.Ref && need.Task != "" {
		parts = append(parts, func() {
			ui.Text(c, need.Task).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(ink).SingleLine()
		})
	}
	if a.Status.Projects > 1 && need.Project != "" && (need.Kind == "decision" || need.Kind == "report") {
		parts = append(parts, func() {
			ui.Badge(c, taskProject(need.Project)).Background(p.neutralBG).TextColor(p.neutral).
				Label("project " + need.Project).Tooltip(need.Project).Shrink(0)
		})
	}
	sup, m := a.Status.Supervisor, need.AttemptMeta
	switch {
	case need.Decision != "":
		meta(at(need.CreatedAt))
	case need.Report != "":
		meta(joined(need.Attempt, need.Status))
		meta(at(need.CreatedAt))
	case need.Kind == "resume":
		if sup != nil {
			meta(joined(strings.TrimSpace(accountLabel(sup.Harness, sup.Account)+" "+sup.Model), a.unlessWord(need, sup.Status)))
			meta(at(sup.EndedAt))
		}
	case m != nil:
		meta(joined(strings.TrimSpace(accountLabel(m.Harness, m.Account)+" "+m.Model), a.unlessWord(need, m.Status)))
		meta(at(m.EndedAt))
	}
	if len(parts) == 0 {
		return
	}
	ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Wrap().Children(func() {
		for _, part := range parts {
			part()
		}
	})
}
