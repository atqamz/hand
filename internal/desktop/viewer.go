package desktop

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

func (a *App) viewer(c *ui.Context, k kit.Colors, p palette) {
	var changed func()
	if st := &a.doc; a.Screen == DocScreen && st.changed && st.ok && st.err == "" && !st.follow.on {
		changed = a.reloadChangedDoc
		if !st.changedSaid {
			st.changedSaid = true
			c.Announce(a.docName() + " changed")
		}
	}
	kit.ViewerPage(c, k, kit.ViewerOptions{
		Name:      a.viewerName(),
		Strip:     a.viewerStrip(),
		Wide:      a.DocWide && a.Screen == DocScreen && a.docTextual(),
		OnBack:    a.Back,
		OnClose:   a.CloseViewer,
		OnChanged: changed,
		Changing:  a.docCancel != nil,
		Keys:      a.pageKeys,
		Notice: func(nc *ui.Context) {
			place(nc, func() {
				if a.OpenErr != "" {
					ui.Box(nc).Padding(kit.Space10, kit.Space20, 0).Children(func() {
						a.openCard(nc, p)
					})
				}
			})
		},
		Body: func(*ui.Context) {
			a.viewerBody(c, k, p)
		},
	})
}

func (a *App) pageKeys(e ui.Element) ui.Element {
	if !a.keysOpen {
		e = keyClosePage.on(e, a.CloseViewer)
	}
	e = keyBack.on(e, a.Back)
	if a.Screen == DocScreen {
		e = keyFind.on(e, a.focusFindBox)
		e = keyPrevDoc.on(e, func() { a.stepDoc(false) })
		e = keyNextDoc.on(e, func() { a.stepDoc(true) })
	}
	return e
}

func (a *App) viewerStrip() string {
	switch a.Screen {
	case TaskScreen, AttemptScreen, DecisionScreen:
		if a.Ref != "" {
			return shownText(a.Ref)
		}
	}
	return a.viewerName()
}

func (a *App) viewerName() string {
	switch a.Screen {
	case TaskScreen:
		if a.Task.Task.Ref == a.Ref && a.Task.Task.Title != "" {
			return shownText(a.Task.Task.Title)
		}
	case AttemptScreen:
		if a.Attempt.Attempt.Ref == a.Ref {
			if title := attemptTitle(a.Attempt); title != "" {
				return title
			}
		}
	case DecisionScreen:
		if a.Decision.Decision.Ref == a.Ref && a.Decision.Decision.Headline != "" {
			return shownText(a.Decision.Decision.Headline)
		}
	case DocScreen:
		return a.docName()
	}
	if a.Ref != "" {
		return shownText(a.Ref)
	}
	return "Page"
}

func (a *App) viewerBody(c *ui.Context, k kit.Colors, p palette) {
	if a.Err != "" && a.errScreen {
		a.pageScroll(c, func() {
			a.viewerError(c, p, a.Err)
		})
		return
	}
	switch a.Screen {
	case DocScreen:
		place(c, func() { a.actionCard(c, p) })
		a.docBody(c, k, p)
	case TaskScreen:
		if a.Task.Task.Ref != a.Ref {
			a.unreadPage(c, p)
			return
		}
		a.taskPage(c, k, p, a.workW >= kit.ViewerColumns)
	case AttemptScreen:
		if a.Attempt.Attempt.Ref != a.Ref {
			a.unreadPage(c, p)
			return
		}
		a.attemptPage(c, k, p, a.workW >= kit.ViewerColumns)
	case DecisionScreen:
		if a.Decision.Decision.Ref != a.Ref {
			a.unreadPage(c, p)
			return
		}
		page := ui.Column(c).Grow(1).MinHeight(0)
		veil := a.answerTarget(c, page, a.Decision)
		page.Children(func() {
			a.pageScroll(c, func() {
				a.actionCard(c, p)
				a.decisionPage(c, k, p)
			})
			if veil {
				kit.DropVeil(c, k, "")
			}
		})
	}
}

func (a *App) unreadPage(c *ui.Context, p palette) {
	msg := a.pageErr()
	if msg == "" {
		a.readingPage(c, p)
		return
	}
	a.pageScroll(c, func() { a.viewerError(c, p, msg) })
}

func (a *App) readingPage(c *ui.Context, p palette) {
	a.pageScroll(c, func() {
		ui.Text(c, "Reading "+shownText(a.Ref)+"…").FontSize(kit.Body.Size).TextColor(p.neutral)
	})
}

func (a *App) pageScroll(c *ui.Context, body func()) {
	screen := a.Screen
	a.restoreScroll()
	page := ui.Scroll(c).Grow(1).MinHeight(0).Padding(kit.Space16, kit.Space20, 32).
		Focusable().FocusRing(false).TrackScroll(&a.viewerScroll).Label("The page").
		Bind(&a.viewerPage)
	a.viewerTop = page.Bounds().Y
	page.Children(func() {
		ui.Column(c).Gap(kit.Space16).Selectable().Children(func() {
			body()
		})
	})
	if a.viewerFocus && a.Screen == screen {
		a.viewerFocus = false
		a.viewerPage.Focus(c)
	}
}

func (a *App) viewerError(c *ui.Context, p palette, msg string) {
	ui.Column(c).Gap(kit.Space10).Padding(kit.Space16).Radius(kit.RadiusLG).
		Background(p.failBG).Border(1, p.fail).Children(func() {
		ui.Text(c, "The page could not be read").FontSize(kit.Heading.Size).Bold().TextColor(p.fail)
		ui.Text(c, shownText(msg)).FontSize(kit.Body.Size)
		ui.Row(c).Gap(kit.Space8).Children(func() {
			if ui.Button(c.Key("viewer:error-close"), "Close").Width(100).Clicked() {
				a.CloseViewer()
			}
			if ui.Button(c.Key("viewer:error-retry"), "Retry").Width(100).Clicked() {
				a.Retry()
			}
			a.copyStart(c, msg)
		})
	})
}

func (a *App) taskPage(c *ui.Context, k kit.Colors, p palette, wide bool) {
	if wide {
		ui.Row(c).Grow(1).MinHeight(0).Gap(kit.ViewerAsideGap).Children(func() {
			a.taskMain(c, k, p, false)
			ui.Scroll(c).Width(kit.ViewerAside).FillHeight().
				Padding(kit.Space16, kit.Space20, 32, 0).TrackScroll(&a.asideScroll).
				Children(func() {
					ui.Column(c).Gap(kit.Space14).Selectable().Children(func() { a.taskAside(c, p) })
				})
		})
		return
	}
	a.taskMain(c, k, p, true)
}

func (a *App) taskMain(c *ui.Context, k kit.Colors, p palette, asideFirst bool) {
	screen := a.Screen
	a.restoreScroll()
	ui.Scroll(c).Grow(1).FillHeight().MinHeight(0).Padding(kit.Space16, kit.Space20, 32).
		Focusable().FocusRing(false).TrackScroll(&a.viewerScroll).Label("The page").
		Bind(&a.viewerPage).
		Children(func() {
			ui.Column(c).Gap(kit.Space14).Selectable().Children(func() {
				a.actionCard(c, p)
				a.taskHead(c, p)
				a.taskWaiting(c, p)
				a.attemptTimeline(c, p)
				if asideFirst {
					a.taskAside(c, p)
				}
				a.taskSections(c, p)
			})
		})
	if a.viewerFocus && a.Screen == screen {
		a.viewerFocus = false
		a.viewerPage.Focus(c)
	}
}

func (a *App) taskHead(c *ui.Context, p palette) {
	t := a.Task
	ui.Column(c).Gap(kit.Space6).Children(func() {
		ui.Text(c, "Fleets / "+shownText(fleetName(a.Fleet))+" / "+shownText(t.Task.Ref)).
			FontSize(kit.Body.Size).TextColor(p.neutral).SingleLine()
		ui.Text(c, shownText(t.Task.Title)).FontSize(kit.Display.Size).
			FixedLineHeight(kit.Display.Line).FontWeight(600)
		ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
			bg, fg := toneColors(t.Pill, p)
			ui.Badge(c, shownText(t.Task.Status)).Background(bg).TextColor(fg)
			if t.Task.Project != "" {
				ui.Text(c, shownText(t.Task.Project)).FontSize(kit.Meta.Size).
					FixedLineHeight(kit.Meta.Line).SingleLine()
			}
			if t.Task.Parent != "" {
				a.taskLink(c, p, "parent:"+t.Task.Parent, t.Task.Parent, "Sub-task of "+shownText(t.Task.Parent))
			}
			if t.Waits != nil {
				ui.Text(c, taskWaitsLine(*t.Waits)).FontSize(kit.Meta.Size).TextColor(p.neutral).SingleLine()
			}
			ui.Text(c, stamp(t.Task.CreatedAt)).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.neutral).
				FontFeatures("tnum")
		})
		ui.Box(c).Height(1).Background(p.line)
	})
}

func attemptTitle(at AttemptDetail) string {
	if at.Task.Title != "" {
		return shownText(at.Task.Title)
	}
	return shownText(strings.TrimSpace(strings.Join([]string{accountLabel(at.Attempt.Harness, at.Attempt.Account), at.Attempt.Model, at.Attempt.Effort}, " ")))
}

func (a *App) attemptPage(c *ui.Context, k kit.Colors, p palette, wide bool) {
	if wide {
		ui.Row(c).Grow(1).MinHeight(0).Gap(kit.ViewerAsideGap).Children(func() {
			a.attemptMain(c, k, p, false)
			ui.Scroll(c).Width(kit.ViewerAside).FillHeight().
				Padding(kit.Space16, kit.Space20, 32, 0).TrackScroll(&a.asideScroll).
				Children(func() {
					ui.Column(c).Gap(kit.Space14).Selectable().Children(func() { a.attemptAside(c, p) })
				})
		})
		return
	}
	a.attemptMain(c, k, p, true)
}

func (a *App) attemptMain(c *ui.Context, k kit.Colors, p palette, asideFirst bool) {
	screen := a.Screen
	a.restoreScroll()
	ui.Scroll(c).Grow(1).FillHeight().MinHeight(0).Padding(kit.Space16, kit.Space20, 32).
		Focusable().FocusRing(false).TrackScroll(&a.viewerScroll).Label("The page").
		Bind(&a.viewerPage).
		Children(func() {
			ui.Column(c).Gap(kit.Space14).Selectable().Children(func() {
				a.actionCard(c, p)
				a.attemptHead(c, p)
				if asideFirst {
					a.attemptAside(c, p)
				}
				a.attemptSections(c, k, p)
			})
		})
	if a.viewerFocus && a.Screen == screen {
		a.viewerFocus = false
		a.viewerPage.Focus(c)
	}
}

func (a *App) attemptHead(c *ui.Context, p palette) {
	at := a.Attempt
	k := kit.ColorsFor(c.Theme().Dark)
	meta := attemptLine(AttemptRow{Attempt: at.Attempt})
	if d := shownText(at.Duration); d != "" {
		if meta != "" {
			meta += " · "
		}
		meta += d
	}
	ui.Column(c).Gap(kit.Space6).Children(func() {
		ui.Text(c, "Fleets / "+shownText(fleetName(a.Fleet))+" / "+shownText(at.Task.Ref)+" / "+shownText(at.Attempt.Ref)).
			FontSize(kit.Body.Size).TextColor(p.neutral).SingleLine()
		ui.Text(c, attemptTitle(at)).FontSize(kit.Display.Size).
			FixedLineHeight(kit.Display.Line).FontWeight(600)
		ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Wrap().Children(func() {
			bg, fg := toneColors(at.State, p)
			ui.Badge(c, shownText(at.Attempt.Status)).Background(bg).TextColor(fg)
			ui.Text(c, shownText(at.Attempt.Ref)).Font(kit.Mono).FontSize(kit.Meta.Size).
				TextColor(p.neutral)
			if meta != "" {
				ui.Text(c, meta).FontSize(kit.Meta.Size).TextColor(p.neutral).SingleLine()
			}
			task := ui.ButtonBase(c.Key("attempt-task:" + at.Task.Ref)).Cursor(ui.CursorPointer).
				Label("open task " + at.Task.Ref)
			task.Children(func() {
				ui.Text(c, "Open task "+shownText(at.Task.Ref)).FontSize(kit.Meta.Size).TextColor(p.accent).SingleLine()
			})
			if task.Clicked() {
				a.OpenRef(at.Task.Ref)
			}
		})
		if at.Attempt.Reason != "" {
			a.plain(c, shownText(at.Attempt.Reason)).FontSize(kit.Meta.Size).
				TextColor(p.neutral).SingleLine()
		}
		if at.Doing != nil && shownText(at.Doing.Text) != "" {
			ui.Row(c).Margin(kit.Space6, 0, kit.Space6).Padding(kit.Space10, kit.Space10, kit.Space10, 15).
				Gap(kit.Space12).AlignItems(ui.Center).Radius(kit.RadiusLG).Background(k.Card).
				Border(1, k.Line).Label("Now").Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(kit.Space2).Children(func() {
					ui.Text(c, shownText(at.Doing.Text)).FontSize(kit.Body.Size).Bold().MaxLines(2).Ellipsis("…")
					if age := doingAge(at.Doing.At, a.now()); age != "" {
						ui.Text(c, "Last sign of work "+age+" ago").FontSize(kit.Meta.Size).
							TextColor(p.neutral).SingleLine()
					}
				})
				if kit.Button(c, k, "attempt:ask", a.askLabel(at.Attempt.Ref), 0, false) {
					a.askAbout(at.Attempt.Ref)
				}
			})
		}
		ui.Box(c).Height(1).Background(p.line)
	})
}

func doingAge(at string, now time.Time) string {
	t, ok := parseAt(at)
	if !ok {
		return ""
	}
	d := max(now.Sub(t), 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%d m", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h", int(d/time.Hour))
	}
	return fmt.Sprintf("%d d", int(d/(24*time.Hour)))
}

func (a *App) askLabel(ref string) string {
	who := "the supervisor"
	if sup := a.Status.Supervisor; sup != nil && sup.Ref != "" {
		who = sup.Ref
	}
	return "Ask " + who + " about " + ref
}

func (a *App) askAbout(ref string) {
	line := "About " + ref + ": "
	if strings.TrimSpace(a.Draft) == "" {
		a.Draft = line
	} else {
		a.Draft = strings.TrimRight(a.Draft, " \n") + "\n" + line
	}
	a.saveDraft()
	a.focusMessage()
}

func (a *App) focusMessage() {
	if !a.boardShown() {
		return
	}
	if a.Screen != BoardScreen && (a.narrow || isBase(a.Screen)) {
		a.Show(BoardScreen)
	}
	a.messageSupervisor()
}

func (a *App) attemptAside(c *ui.Context, p palette) {
	at := a.Attempt
	a.asideHead(c, p, "Details")
	a.attemptFacts(c, p)
	if len(at.Delivered) > 0 {
		a.asideHead(c, p, "Delivered")
		ui.Column(c).Gap(kit.Space8).Children(func() {
			for i, d := range at.Delivered {
				a.deliveredAside(c, p, i, d)
			}
		})
	}
}

func (a *App) attemptFacts(c *ui.Context, p palette) {
	at := a.Attempt
	facts := []factRow{
		{"Harness", shownText(accountLabel(at.Attempt.Harness, at.Attempt.Account)), ""},
		{"Model", shownText(at.Attempt.Model), ""},
		{"Effort", shownText(at.Attempt.Effort), ""},
		{"Answered by", shownText(at.Transcript.Answered), ""},
		{"Started", stamp(at.Attempt.CreatedAt), ""},
	}
	if at.Attempt.EndedAt != "" {
		facts = append(facts,
			factRow{"Stopped", stamp(at.Attempt.EndedAt), ""},
			factRow{"Duration", shownText(at.Duration), ""})
	} else {
		facts = append(facts, factRow{"Running for", shownText(at.Duration), ""})
	}
	facts = append(facts,
		factRow{"Continues", shownText(at.Attempt.Continues), at.Attempt.Continues},
		factRow{"Branch", shownText(at.Attempt.Branch), ""})
	ui.Column(c).Gap(kit.Space4).Children(func() {
		for _, fact := range facts {
			if fact.value == "" {
				continue
			}
			label, value, open := fact.label, fact.value, fact.open
			ui.Row(c).Gap(kit.Space12).AlignItems(ui.Start).Children(func() {
				ui.Text(c, label).FontSize(kit.Meta.Size).TextColor(p.neutral).Width(88)
				if open == "" {
					ui.Text(c, value).FontSize(kit.Meta.Size).Grow(1).MinWidth(0)
					return
				}
				el := ui.ButtonBase(c.Key("attempt-fact:" + open)).Cursor(ui.CursorPointer).
					Label(label + " " + open)
				el.Children(func() {
					ui.Text(c, value).FontSize(kit.Meta.Size).TextColor(p.accent).SingleLine()
				})
				if el.Clicked() {
					a.OpenRef(open)
				}
			})
		}
	})
}

type factRow struct{ label, value, open string }

func (a *App) attemptSections(c *ui.Context, k kit.Colors, p palette) {
	at := a.Attempt
	if at.ModelNote != "" {
		a.warnLine(c, p, at.ModelNote)
	}
	a.mainHead(c, "Reports")
	if len(at.Reports) == 0 {
		a.quiet(c, p, "No reports yet.")
	}
	for _, r := range at.Reports {
		a.reportCard(c, p, r, false)
	}
	if at.MoreReports {
		more(c, p, "Older reports are not shown; run hand report list --attempt "+
			at.Attempt.Ref+" --limit 500.")
	}
	ui.Row(c).Gap(kit.Space8).AlignItems(ui.End).Children(func() {
		a.mainHead(c, "Brief")
		ui.Box(c).Grow(1)
		if at.Brief != "" {
			a.copyBrief(c, k, at.Attempt.Ref, at.Brief)
		}
	})
	if at.Brief == "" {
		a.quiet(c, p, "No brief is recorded for this attempt.")
	} else {
		a.briefBox(c, p, at.Brief)
	}
	if at.Transcript.Shown || at.Transcript.Note != "" {
		a.mainHead(c, "Transcript")
	}
	switch {
	case at.Transcript.Shown && len(at.Transcript.Turns) == 0:
		if note := at.Transcript.Note; note != "" {
			a.quiet(c, p, shownText(note))
		} else {
			a.quiet(c, p, "Nothing in the transcript yet.")
		}
	case at.Transcript.Shown:
		if at.Transcript.Model != "" {
			a.warnLine(c, p, at.Transcript.Model)
		}
		for _, turn := range at.Transcript.Turns {
			ui.Column(c).Gap(kit.Space2).Padding(0, 0, kit.Space8).Children(func() {
				ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, shownText(turn.Role)).FontSize(kit.Meta.Size).Bold().
						TextColor(p.neutral)
					ui.Text(c, stamp(turn.At)).Font(kit.Mono).FontSize(kit.Meta.Size).
						TextColor(p.neutral).FontFeatures("tnum")
					if turn.Queued {
						ui.Badge(c, "queued").Background(p.neutralBG).TextColor(p.neutral)
					}
				})
				if turn.Role == "tool" {
					ui.Text(c, shownText(turn.Text)).FontSize(kit.Body.Size)
				} else {
					a.markdown(c, shownText(turn.Text))
				}
			})
		}
		if at.Transcript.More {
			more(c, p, "Only the latest 50 entries are shown.")
		}
	default:
		if note := at.Transcript.Note; note != "" {
			a.quiet(c, p, shownText(note))
		}
	}
	a.mainHead(c, "Timeline")
	a.events(c, p, at.Events)
	if at.MoreEvents {
		more(c, p, "Only the latest 50 events are shown.")
	}
}

func (a *App) events(c *ui.Context, p palette, events []Event) {
	ui.Column(c).Gap(0).BorderWidth(1, 0, 0, 0).BorderColor(p.line).Children(func() {
		for _, e := range events {
			ui.Row(c).Gap(kit.Space12).AlignItems(ui.Start).Padding(kit.Space6, kit.Space4).
				BorderWidth(0, 0, 1, 0).BorderColor(p.line).Children(func() {
				ui.Text(c, stamp(e.At)).Font(kit.Mono).FontSize(kit.Meta.Size).
					TextColor(p.neutral).Width(96).FontFeatures("tnum")
				ui.Text(c, plainKind(e.Kind)).FontSize(kit.Meta.Size).Width(140)
				a.plain(c, shownText(e.Detail)).FontSize(kit.Meta.Size).
					TextColor(p.neutral).Grow(1).MinWidth(0)
			})
		}
	})
}

func (a *App) decisionPage(c *ui.Context, k kit.Colors, p palette) {
	d := a.Decision
	ui.Column(c.Key("decision-page")).Gap(kit.Space14).Children(func() {
		ui.Column(c).Gap(kit.Space6).Children(func() {
			ui.Text(c, "Fleets / "+shownText(fleetName(a.Fleet))+" / "+shownText(d.Task.Ref)+" / "+shownText(d.Decision.Ref)).
				FontSize(kit.Body.Size).TextColor(p.neutral).SingleLine()
			ui.Text(c, shownText(d.Decision.Headline)).FontSize(kit.Display.Size).
				FixedLineHeight(kit.Display.Line).FontWeight(600)
			ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
				bg, fg := toneColors(d.Decision.Pill, p)
				ui.Badge(c, shownText(d.Decision.Status)).Background(bg).TextColor(fg)
				ui.Text(c, shownText(d.Decision.Ref)).Font(kit.Mono).FontSize(kit.Meta.Size).
					TextColor(p.neutral)
				ui.Text(c, stamp(d.Decision.CreatedAt)).Font(kit.Mono).FontSize(kit.Meta.Size).
					TextColor(p.neutral).FontFeatures("tnum")
			})
			a.prLine(c, p, d.Decision.PR)
			if body := a.cardProse(d, decisionProse(d)); body != "" {
				a.markdown(c, body)
			}
			task := ui.ButtonBase(c.Key("decision-task:" + d.Task.Ref)).AlignSelf(ui.Start).
				Cursor(ui.CursorPointer).Label("open task " + d.Task.Ref)
			task.Children(func() {
				ui.Text(c, "for "+shownText(d.Task.Title)).FontSize(kit.Meta.Size).
					TextColor(p.accent).SingleLine()
			})
			if task.Clicked() {
				a.OpenRef(d.Task.Ref)
			}
			ui.Box(c).Height(1).Background(p.line)
		})
		a.useAnswer(d.Decision.Ref)
		a.holdShownDecision(d)
		if a.changing() {
			c.After(a.settlesIn())
		} else {
			a.choiceKeys(c, d, &a.viewerPage)
		}
		ui.Column(c).Gap(kit.Space14).IgnoreInput(a.changing()).Children(func() {
			a.answerOptions(c, k, p, d, &a.viewerPage)
			if a.answerOpen(d) {
				a.answerRow(c, k, p, d, &a.viewerPage)
			}
		})
	})
}

func decisionProse(d DecisionDetail) string {
	return shownText(questionBody(d.Body, "", d.Options))
}

func decisionAnswer(d DecisionDetail) (keys []string, note string) {
	first, rest, _ := strings.Cut(d.Decision.Answer, "\n")
	if d.Decision.PR != nil && d.Decision.PR.NoteBelow {
		return nil, strings.TrimSpace(d.Decision.Answer)
	}
	for _, o := range d.Options {
		if strings.TrimSpace(o.Value) == strings.TrimSpace(first) {
			return []string{o.Key}, strings.TrimSpace(rest)
		}
	}
	if !d.Decision.Multi {
		if m := optionLine.FindStringSubmatch(first); m != nil && d.Decision.PR == nil {
			for _, o := range d.Options {
				if o.Key == m[1] {
					return []string{o.Key}, strings.TrimSpace(rest)
				}
			}
		}
		return nil, strings.TrimSpace(d.Decision.Answer)
	}
	rem := first
	for rem != "" {
		var best *Option
		for i := range d.Options {
			value := d.Options[i].Value
			if !strings.HasPrefix(rem, value) {
				continue
			}
			if len(rem) > len(value) && !strings.HasPrefix(rem[len(value):], "; ") {
				continue
			}
			if best == nil || len(value) > len(best.Value) {
				best = &d.Options[i]
			}
		}
		if best == nil {
			break
		}
		if !slices.Contains(keys, best.Key) {
			keys = append(keys, best.Key)
		}
		rem = strings.TrimPrefix(rem[len(best.Value):], "; ")
	}
	if len(keys) > 0 && rem == "" {
		return keys, strings.TrimSpace(rest)
	}
	return nil, strings.TrimSpace(d.Decision.Answer)
}

func (a *App) answeredDecision(c *ui.Context, k kit.Colors, p palette, d DecisionDetail) {
	keys, note := decisionAnswer(d)
	ui.Column(c).Gap(kit.Space12).Children(func() {
		if len(keys) > 0 && len(d.Options) > 0 {
			choices := make([]kit.Choice, 0, len(d.Options))
			for _, o := range d.Options {
				answered := slices.Contains(keys, o.Key)
				choices = append(choices, kit.Choice{
					Value: o.Value, Key: o.Key, Label: shownText(o.Label), Note: a.optionNote(c, o),
					Recommended: o.Recommended, Long: o.Long, Record: true,
					Picked: answered, Answer: answered,
				})
			}
			kit.ChoiceList(c, k, choices, d.Decision.Multi)
		}
		if note == "" {
			line := "Answered"
			if d.Decision.Status == "withdrawn" {
				line = "Withdrawn by the supervisor"
			}
			if d.Decision.Status != "withdrawn" && d.Decision.AnsweredBy != "" {
				line += " by " + shownText(d.Decision.AnsweredBy)
			}
			if at := stamp(d.Decision.ClosedAt); at != "" {
				line += " · " + at
			}
			a.quiet(c, p, line)
			return
		}
		ui.Row(c).Justify(ui.End).Children(func() {
			ui.Column(c).MaxWidthPercent(75).Border(1, p.accentBG).Radius(kit.RadiusLG).
				Background(p.accentBG).Clip().Children(func() {
				ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Padding(kit.Space6, kit.Space12).
					BorderWidth(0, 0, 1, 0).BorderColor(p.line).Children(func() {
					ui.Text(c, "you").FontSize(kit.Meta.Size).Bold().TextColor(p.accent)
					meta := "answered"
					if len(keys) > 0 {
						meta = "note"
					}
					if by := d.Decision.AnsweredBy; by != "" && by != "operator" {
						meta += " by " + shownText(by)
					}
					ui.Text(c, meta).FontSize(kit.Meta.Size).TextColor(p.neutral)
					ui.Spacer(c)
					if at := stamp(d.Decision.ClosedAt); at != "" {
						ui.Text(c, at).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.neutral).
							FontFeatures("tnum")
					}
				})
				ui.Box(c).Padding(kit.Space10, kit.Space12).Children(func() {
					ui.Column(c).Children(func() {
						a.written(c, shownText(note), func(t ui.Element) {
							t.FontSize(kit.Message.Size).FixedLineHeight(kit.Message.Line)
						})
					})
				})
			})
		})
	})
}

type attemptBar struct {
	ref, state string
	left       float32
	width      float32
	live       bool
	took       time.Duration
	row        AttemptRow
}

func attemptBars(rows []AttemptRow, now time.Time) (bars []attemptBar, first, last time.Time) {
	type span struct {
		row        AttemptRow
		start, end time.Time
		live       bool
	}
	var spans []span
	for _, r := range rows {
		start, ok := parseAt(r.CreatedAt)
		if !ok {
			continue
		}
		s := span{row: r, start: start, end: now, live: r.EndedAt == ""}
		if !s.live {
			s.end = start
			if end, ok := parseAt(r.EndedAt); ok {
				s.end = end
			}
		}
		if s.end.Before(start) {
			s.end = start
		}
		spans = append(spans, s)
	}
	slices.SortStableFunc(spans, func(x, y span) int { return x.start.Compare(y.start) })
	if len(spans) > 0 {
		first, last = spans[0].start, spans[0].end
	}
	for _, s := range spans {
		if s.end.After(last) {
			last = s.end
		}
	}
	total := last.Sub(first).Seconds()
	for _, s := range spans {
		b := attemptBar{ref: s.row.Ref, state: s.row.State, live: s.live, took: s.end.Sub(s.start), row: s.row}
		if total > 0 {
			b.left = float32(s.start.Sub(first).Seconds() / total)
			b.width = float32(s.end.Sub(s.start).Seconds() / total)
		}
		bars = append(bars, b)
	}
	return bars, first, last
}

func attemptElapsed(d time.Duration) string {
	m := int(d / time.Minute)
	switch {
	case m < 1:
		return "<1m"
	case m < 60:
		return strconv.Itoa(m) + "m"
	}
	return strconv.Itoa(m/60) + "h " + strconv.Itoa(m%60) + "m"
}

func (a *App) attemptTimeline(c *ui.Context, p palette) {
	bars, first, last := attemptBars(a.Task.Attempts, a.now())
	if len(bars) == 0 {
		return
	}
	live := false
	for _, b := range bars {
		live = live || b.live
	}
	end := stamp(last.Format(time.RFC3339))
	if live {
		end = "now"
	}
	ui.Column(c).Gap(kit.Space4).Label("attempts over time").Children(func() {
		a.asideHead(c, p, "Attempts over time")
		ui.Column(c).Gap(0).BorderWidth(1, 0, 0, 0).BorderColor(p.line).Children(func() {
			for _, b := range bars {
				a.attemptLane(c, p, b)
			}
		})
		ui.Row(c).Gap(kit.Space8).Children(func() {
			ui.Box(c).Width(kit.AttemptLabel).Shrink(0)
			ui.Row(c).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, stamp(first.Format(time.RFC3339))).Font(kit.Mono).FontSize(kit.Meta.Size).
					TextColor(p.neutral).FontFeatures("tnum")
				ui.Spacer(c)
				ui.Text(c, end).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.neutral).FontFeatures("tnum")
			})
			ui.Box(c).Width(kit.AttemptSpan).Shrink(0)
		})
	})
}

func (a *App) attemptLane(c *ui.Context, p palette, b attemptBar) {
	tip := shownText(b.ref) + " " + attemptLine(AttemptRow(b.row)) + ", " + attemptStatus(b.row) + ", " +
		attemptElapsed(b.took)
	if b.live {
		tip += " so far"
	}
	lane := ui.ButtonBase(c.Key("attempt-bar:"+b.ref)).FillWidth().Height(kit.AttemptLane).
		Gap(kit.Space8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.line).
		Cursor(ui.CursorPointer).Label("attempt bar " + b.ref + ", " + stateWord(b.state))
	lane.Children(func() {
		ui.Row(c).Width(kit.AttemptLabel).Shrink(0).Gap(kit.Space6).AlignItems(ui.Center).Children(func() {
			stateSign(c, kit.ColorsFor(p.dark), b.state)
			ui.Text(c, shownText(b.ref)).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.accent).SingleLine()
			ui.Text(c, stateWord(b.state)).FontSize(kit.Meta.Size).TextColor(p.neutral).SingleLine().
				Ellipsis("…").MinWidth(0)
		})
		ui.Box(c).Grow(1).MinWidth(0).Height(kit.AttemptLane).Clip().Children(func() {
			ui.Box(c).Absolute().Left(0).Right(0).Top((kit.AttemptLane - 1) / 2).Height(1).Background(p.line)
			ui.Box(c).Absolute().Top(0).Bottom(0).Left(0).Right(kit.AttemptMin).Children(func() {
				bar := ui.Box(c).Absolute().Top((kit.AttemptLane - kit.AttemptBar) / 2).Height(kit.AttemptBar).
					Radius(kit.RadiusXS).LeftPercent(b.left * 100).WidthPercent(b.width * 100).
					MinWidth(kit.AttemptMin).Tooltip(tip).Label(tip)
				if b.live {
					bg, fg := toneColors(b.state, p)
					bar.Background(bg).BorderWidth(1).BorderColor(fg)
				} else {
					bar.Background(stateColor(b.state, p))
				}
			})
		})
		ui.Text(c, attemptElapsed(b.took)).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.neutral).
			FontFeatures("tnum").Width(kit.AttemptSpan).Shrink(0).TextAlign(ui.End)
	})
	if lane.Clicked() {
		a.OpenRef(b.ref)
	}
}

func (a *App) taskWaiting(c *ui.Context, p palette) {
	t := a.Task
	if len(t.OpenDecisions) == 0 && len(t.Unread) == 0 {
		return
	}
	ui.Column(c).Gap(0).Children(func() {
		for _, d := range t.OpenDecisions {
			a.waitingRow(c, p, "DECISION", "decision", d.Ref, d.Headline, d.Ref)
		}
		for _, r := range t.Unread {
			a.waitingRow(c, p, "REPORT", "neutral", r.Ref, r.Summary, "")
		}
	})
}

func (a *App) waitingRow(c *ui.Context, p palette, word, tone, ref, title, open string) {
	ui.Row(c).MinHeight(kit.Row).Padding(kit.Space4).Gap(kit.Space8).
		AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.line).Children(func() {
		a.codeBadge(c, p, word, tone)
		ui.Text(c, shownText(ref)).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.neutral)
		ui.Text(c, shownText(title)).FontSize(kit.Body.Size).Bold().Grow(1).MinWidth(0).SingleLine()
		if open == "" {
			return
		}
		answer := ui.ButtonBase(c.Key("wait-open:"+ref)).Height(kit.Control).
			Padding(0, kit.Space8).Cursor(ui.CursorPointer).Label("Answer " + ref)
		answer.Children(func() {
			ui.Text(c, "Answer").FontSize(kit.Body.Size).TextColor(p.accent)
		})
		if answer.Clicked() {
			a.OpenRef(open)
		}
	})
}

func (a *App) codeBadge(c *ui.Context, p palette, word, tone string) {
	bg, fg := toneColors(tone, p)
	ui.Row(c).Height(kit.Badge).Padding(0, kit.Space8).Radius(kit.RadiusPill).
		Background(bg).AlignItems(ui.Center).Label(word).Children(func() {
		ui.Text(c, strings.ToUpper(word)).Font(kit.Mono).FontSize(kit.Meta.Size).
			Bold().LetterSpacing(.36).TextColor(fg)
	})
}

func (a *App) taskSections(c *ui.Context, p palette) {
	t := a.Task
	if t.Task.Goal != "" {
		ui.Column(c).Border(1, p.line).Radius(kit.RadiusLG).Clip().Children(func() {
			ui.Row(c).Padding(kit.Space6, kit.Space12).Background(p.card).
				BorderWidth(0, 0, 1, 0).BorderColor(p.line).Children(func() {
				ui.Text(c, "goal").FontSize(kit.Meta.Size).Bold()
			})
			ui.Box(c).Padding(kit.Space10, kit.Space12).Children(func() {
				a.markdownCopy(c, shownText(t.Task.Goal))
			})
		})
	}
	a.mainHead(c, "Reports")
	if len(t.Reports) == 0 {
		a.quiet(c, p, "No reports yet.")
	}
	target := a.scrollTo
	for _, r := range t.Reports {
		if r.Ref == target {
			a.scrollTo = ""
		}
		a.reportCard(c, p, r, r.Ref == target)
	}
	if r, ok := a.pageReportCard(); ok {
		if r.Ref == target {
			a.scrollTo = ""
		}
		a.reportCard(c, p, r, r.Ref == target)
	}
	if t.MoreReports {
		more(c, p, "Only the latest 50 reports are shown.")
	}
	a.mainHead(c, "Decisions")
	if len(t.Decisions) == 0 {
		a.quiet(c, p, "No decisions yet.")
	} else {
		ui.Column(c).Gap(0).BorderWidth(1, 0, 0, 0).BorderColor(p.line).Children(func() {
			for _, d := range t.Decisions {
				a.decisionLine(c, p, d)
			}
		})
	}
	a.mainHead(c, "Events")
	a.events(c, p, t.Events)
	if t.MoreEvents {
		more(c, p, "Only the latest 50 events are shown.")
	}
}

func (a *App) mainHead(c *ui.Context, title string) {
	ui.Text(c, title).FontSize(kit.Body.Size).Bold().Padding(kit.Space10, 0, 0)
}

func (a *App) quiet(c *ui.Context, p palette, text string) {
	ui.Text(c, text).FontSize(kit.Body.Size).TextColor(p.neutral)
}

func (a *App) warnLine(c *ui.Context, p palette, text string) {
	ui.Text(c, shownText(text)).FontSize(kit.Body.Size).TextColor(p.wait)
}

func (a *App) copyBrief(c *ui.Context, k kit.Colors, ref, brief string) {
	key, text, name := "brief:copy:"+ref, "Copy", "Copy the brief"
	if a.copiedKey == key && !a.copiedAt.IsZero() && c.Now().Sub(a.copiedAt) < copyReceipt {
		text, name = "Copied", "Copied"
	}
	if kit.LabeledButton(c, k, "brief:copy", text, name, 0, false) {
		c.WriteClipboard(brief)
		c.Announce("Copied")
		a.copiedKey, a.copiedAt = key, c.Now()
		c.After(copyReceipt)
	}
}

// briefMax is the brief box's 24em at the window's 12px Meta size.
var briefMax = 24 * kit.Meta.Size

func (a *App) briefBox(c *ui.Context, p palette, text string) {
	ui.Scroll(c).MaxHeight(briefMax).Padding(kit.Space10, kit.Space12).
		Border(1, p.line).Radius(kit.RadiusLG).Background(p.card).
		Focusable().Selectable().Label("The brief").Children(func() {
		a.markdown(c, shownText(text))
	})
}

func (a *App) reportCard(c *ui.Context, p palette, r Report, target bool) {
	bg, _ := toneColors(reportTone(r.Status), p)
	badgeBG, badgeFG := toneColors(reportBadgeTone(r.Status), p)
	menu := a.reportMenu(c, r)
	card := ui.Column(c).Border(1, p.line).Radius(kit.RadiusLG).Clip().
		Label("report " + r.Ref).ContextMenu(menu).Children(func() {
		ui.Column(c).Gap(kit.Space2).Padding(kit.Space6, kit.Space12).
			Background(bg).BorderWidth(0, 0, 1, 0).BorderColor(p.line).Children(func() {
			ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
				open := ui.ButtonBase(c.Key("open-report:" + r.Ref)).
					Cursor(ui.CursorPointer).Label("open report " + r.Ref)
				open.Children(func() {
					ui.Text(c, shownText(r.Ref)).Font(kit.Mono).FontSize(kit.Meta.Size).
						Bold().TextColor(p.accent)
				})
				if open.Clicked() {
					a.openReport(r.Ref)
				}
				ui.Text(c, shownText(r.Summary)).FontSize(kit.Body.Size).Bold().
					Grow(1).MinWidth(0).SingleLine().ContextMenu(selectableMenu(menu))
				a.ackControl(c, p, r)
			})
			ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
				if r.Attempt != "" {
					from := ui.ButtonBase(c.Key("report-attempt:" + r.Ref)).Cursor(ui.CursorPointer).
						Label("from " + r.Attempt)
					from.Children(func() {
						ui.Text(c, "from "+shownText(r.Attempt)).Font(kit.Mono).
							FontSize(kit.Meta.Size).TextColor(p.accent)
					})
					if from.Clicked() {
						a.OpenRef(r.Attempt)
					}
				}
				ui.Badge(c, shownText(r.Status)).Background(badgeBG).TextColor(badgeFG)
				ui.Text(c, stamp(r.CreatedAt)).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.neutral).
					FontFeatures("tnum")
			})
		})
		if rest := restBody(r.Body); rest != "" {
			ui.Box(c).Padding(kit.Space10, kit.Space12).Children(func() {
				a.markdownCopy(c, shownText(rest))
			})
		}
	})
	if target {
		card.ScrollIntoView()
	}
}

func (a *App) ackDisabled(ref string) bool {
	return a.Busy && a.ackRef == ref
}

func (a *App) ackControl(c *ui.Context, p palette, r Report) {
	if r.AckedAt != "" {
		ui.Text(c, "read by "+shownText(r.AckedBy)).FontSize(kit.Meta.Size).
			TextColor(p.neutral).SingleLine()
		return
	}
	label := "Mark read"
	if a.ackRef == r.Ref {
		label = "Marking read…"
	}
	el := ui.ButtonBase(c.Key("ack:"+r.Ref)).Height(kit.Control).Padding(0, kit.Space12).
		Border(1, p.lineStrong).Background(p.bg).Radius(kit.RadiusMD).Cursor(ui.CursorPointer).
		Label("Mark read " + r.Ref).Disabled(a.ackDisabled(r.Ref))
	el.Children(func() {
		ui.Text(c, label).FontSize(kit.Body.Size)
	})
	if el.Clicked() {
		a.Ack(r.Ref)
	}
}

func (a *App) decisionLine(c *ui.Context, p palette, d Decision) {
	menu := a.refMenu(c, d.Ref, "")
	ui.Column(c).Gap(kit.Space2).Padding(kit.Space6, kit.Space4).
		BorderWidth(0, 0, 1, 0).BorderColor(p.line).ContextMenu(menu).Children(func() {
		ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
			ref := ui.ButtonBase(c.Key("decision:" + d.Ref)).Cursor(ui.CursorPointer).
				Label("Open " + d.Ref)
			ref.Children(func() {
				ui.Text(c, shownText(d.Ref)).Font(kit.Mono).FontSize(kit.Meta.Size).
					TextColor(p.accent)
			})
			if ref.Clicked() {
				a.OpenRef(d.Ref)
			}
			ui.Text(c, shownText(d.Headline)).FontSize(kit.Body.Size).Bold().
				Grow(1).MinWidth(0).SingleLine().ContextMenu(selectableMenu(menu))
			if d.Answer == "" {
				answer := ui.ButtonBase(c.Key("answer:" + d.Ref)).Cursor(ui.CursorPointer).
					Label("Answer " + d.Ref)
				answer.Children(func() {
					ui.Text(c, "Answer").FontSize(kit.Body.Size).TextColor(p.accent)
				})
				if answer.Clicked() {
					a.OpenRef(d.Ref)
				}
			}
		})
		if d.Answer != "" {
			a.plain(c, shownText(d.Answer)).FontSize(kit.Body.Size).TextColor(p.neutral)
		}
	})
}

func (a *App) taskAside(c *ui.Context, p palette) {
	t := a.Task
	if len(t.Delivered) > 0 {
		a.asideHead(c, p, "Delivered")
		ui.Column(c).Gap(kit.Space8).Children(func() {
			for i, d := range t.Delivered {
				a.deliveredAside(c, p, i, d)
			}
		})
	}
	if len(t.Children) > 0 {
		a.asideHead(c, p, "Sub-tasks")
		ui.Column(c).Gap(0).Children(func() {
			for _, r := range t.Children {
				a.subtaskRow(c, p, r)
			}
		})
	}
	a.asideHead(c, p, "Attempts")
	if len(t.Attempts) == 0 {
		a.quiet(c, p, "No attempts yet.")
	}
	ui.Column(c).Gap(0).Children(func() {
		for _, at := range t.Attempts {
			a.asideAttempt(c, p, at)
		}
	})
	a.asideHead(c, p, "Details")
	a.taskFacts(c, p)
}

func (a *App) asideHead(c *ui.Context, p palette, title string) {
	ui.Text(c, title).FontSize(kit.Meta.Size).Bold().TextColor(p.neutral)
}

func (a *App) deliveredAside(c *ui.Context, p palette, i int, d Deliverable) {
	ui.Column(c).Gap(kit.Space2).Children(func() {
		dest, board := a.deliveredTarget(d)
		open := func() { a.openTarget(c, dest, board) }
		switch {
		case d.Kind == "file" && dest != "":
			el := ui.ButtonBase(c.Key("aside-file:" + strconv.Itoa(i))).MinHeight(kit.RowSM).
				AlignSelf(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("open " + dest)
			el.Children(func() {
				ui.Text(c, shownText(d.Ref)).Font(kit.Mono).FontSize(kit.Meta.Size).
					TextColor(p.accent).MinWidth(0)
			})
			if el.Clicked() {
				open()
			}
			return
		case d.Kind == "file":
		case dest != "":
			el := ui.ButtonBase(c.Key("aside-link:" + strconv.Itoa(i))).
				AlignSelf(ui.Start).Cursor(ui.CursorPointer).Label("open " + d.Ref)
			el.Children(func() {
				ui.Badge(c, shownText(d.Kind)).Background(p.accentBG).TextColor(p.accent)
			})
			if el.Clicked() {
				open()
			}
		default:
			ui.Row(c).Children(func() {
				ui.Badge(c, shownText(d.Kind)).Background(p.accentBG).TextColor(p.accent)
			})
		}
		ui.Text(c, shownText(d.Ref)).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.neutral)
	})
}

func (a *App) openTarget(c *ui.Context, dest string, board bool) {
	switch {
	case !board:
		c.OpenURL(dest)
	case a.openDocLink(dest):
	default:
		a.openBoardLink(dest)
	}
}

func (a *App) subtaskRow(c *ui.Context, p palette, r TaskRow) {
	el := ui.ButtonBase(c.Key("sub:" + r.Ref)).MinHeight(kit.Row).Padding(kit.Space4).
		Gap(kit.Space8).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("task " + r.Ref)
	el = el.ContextMenu(a.refMenu(c, r.Ref, ""))
	el.Children(func() {
		state := taskState(r)
		sign, word := a.taskSign(r, 0)
		stateSign(c, kit.ColorsFor(p.dark), sign).
			Label("state " + word)
		kit.Ref(c, shownText(r.Ref), p.accent)
		ui.Text(c, shownText(r.Title)).FontSize(kit.Body.Size).Grow(1).MinWidth(0).SingleLine()
		ui.Text(c, stateWord(state)).FontSize(kit.Meta.Size).TextColor(stateColor(sign, p))
	})
	if el.Clicked() {
		a.OpenRef(r.Ref)
	}
}

func (a *App) asideAttempt(c *ui.Context, p palette, at AttemptRow) {
	el := ui.ButtonBase(c.Key("attempt:"+at.Ref)).Padding(kit.Space6, kit.Space4).
		Gap(kit.Space8).AlignItems(ui.Start).Cursor(ui.CursorPointer).Label("attempt " + at.Ref)
	el = el.ContextMenu(a.refMenu(c, at.Ref, ""))
	el.Children(func() {
		stateSign(c, kit.ColorsFor(p.dark), at.State).
			Label("state " + stateWord(at.State))
		ui.Column(c).Grow(1).MinWidth(0).Gap(kit.Space2).Children(func() {
			ui.Row(c).Gap(kit.Space6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, shownText(at.Ref)).Font(kit.Mono).FontSize(kit.Meta.Size).
					TextColor(p.accent)
				ui.Text(c, attemptLine(at)).FontSize(kit.Body.Size).SingleLine().MinWidth(0)
			})
			ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, attemptStatus(at)).FontSize(kit.Meta.Size).TextColor(p.neutral).SingleLine()
				ui.Spacer(c)
				ui.Text(c, stamp(at.CreatedAt)).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.neutral).
					FontFeatures("tnum")
			})
		})
	})
	if el.Clicked() {
		a.OpenRef(at.Ref)
	}
}

func attemptLine(at AttemptRow) string {
	return strings.TrimSpace(strings.Join([]string{accountLabel(at.Harness, at.Account), at.Model, at.Effort}, " "))
}

func attemptStatus(at AttemptRow) string {
	if at.Reason != "" {
		return shownText(at.Status) + " · " + shownText(at.Reason)
	}
	return shownText(at.Status)
}

func (a *App) taskFacts(c *ui.Context, p palette) {
	t := a.Task
	facts := []struct{ label, value string }{
		{"Project", shownText(t.Task.Project)},
		{"Tokens", usageValue(t.Usage)},
		{"Waits until", waitsValue(t.Waits)},
		{"Created", stamp(t.Task.CreatedAt)},
		{"Updated", stamp(t.Task.UpdatedAt)},
		{"Finished", stamp(t.Task.FinishedAt)},
	}
	ui.Column(c).Gap(kit.Space4).Children(func() {
		for _, f := range facts {
			if f.value == "" {
				continue
			}
			ui.Row(c).Gap(kit.Space12).AlignItems(ui.Start).Children(func() {
				ui.Text(c, f.label).FontSize(kit.Meta.Size).TextColor(p.neutral).Width(88)
				ui.Text(c, f.value).FontSize(kit.Meta.Size).Grow(1).MinWidth(0)
			})
		}
	})
}

func usageValue(u *Usage) string {
	if u == nil {
		return ""
	}
	if !u.Known {
		return "unknown"
	}
	return fmt.Sprintf("%s (input %s, cache write %s, cache read %s, output %s)",
		usageTokens(u.Total), usageTokens(u.Input), usageTokens(u.CacheWrite), usageTokens(u.CacheRead), usageTokens(u.Output))
}

func usageTokens(n int64) string {
	if n >= 1000 {
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprint(n)
}

func waitsValue(w *Waits) string {
	if w == nil {
		return ""
	}
	line := taskDay(w.Due)
	if w.Note != "" {
		line += ": " + shownText(w.Note)
	}
	return line
}

func reportTone(status string) string {
	switch status {
	case "done":
		return "pass"
	case "blocked", "failed", "stuck":
		return "fail"
	}
	return "neutral"
}

func reportBadgeTone(status string) string {
	if status == "progress" {
		return "wait"
	}
	return reportTone(status)
}

func restBody(s string) string {
	_, rest, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(rest)
}

func plainKind(kind string) string {
	return strings.TrimSpace(strings.NewReplacer(".", " ", "_", " ").Replace(kind))
}

func bidi(r rune) bool {
	return r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 ||
		r == 0x200E || r == 0x200F || r == 0x061C
}

// shownText is the Board's shown(): a control or bidirectional character
// shows as its code, so text from the board cannot draw itself as another.
func shownText(s string) string {
	var out strings.Builder
	for _, r := range strings.ReplaceAll(s, "\r\n", "\n") {
		if bidi(r) || unicode.IsControl(r) && r != '\n' && r != '\t' || r == 0x2028 || r == 0x2029 {
			fmt.Fprintf(&out, "U+%04X", r)
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}
