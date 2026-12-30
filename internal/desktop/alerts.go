package desktop

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

type alertsState struct {
	loaded, old   bool
	scroll, table ui.ScrollState
}

type AlertStats struct {
	Total   int    `json:"total"`
	Unacked int    `json:"unacked"`
	Slow    int    `json:"slow"`
	P50     *int64 `json:"p50_seconds"`
	P95     *int64 `json:"p95_seconds"`
	Max     *int64 `json:"max_seconds"`
}

type AlertReceipt struct {
	Seq       int64  `json:"seq"`
	At        string `json:"at"`
	Kind      string `json:"kind"`
	Ref       string `json:"ref"`
	Text      string `json:"text"`
	FetchedAt string `json:"fetched_at"`
	AckedAt   string `json:"acked_at"`
	Delay     *int64 `json:"delay_seconds"`
	Slow      bool   `json:"slow"`
}

type AlertsData struct {
	Days      int            `json:"days"`
	SlowAfter int            `json:"slow_after_seconds"`
	Stats     AlertStats     `json:"stats"`
	Alerts    []AlertReceipt `json:"alerts"`
}

func (c *HTTPClient) Alerts(ctx context.Context, fleet string) (AlertsData, error) {
	var out AlertsData
	_, err := c.get(ctx, fleet, "/alerts", &out)
	return out, err
}

func (r *Router) Alerts(ctx context.Context, fleet string) (AlertsData, error) {
	return route(r, fleet, func(m ReadModel) (AlertsData, error) { return m.Alerts(ctx, fleet) })
}

func alertsOld(ctx context.Context, model ReadModel, fleet string) bool {
	fs, err := model.Features(ctx, fleet)
	return err == nil && !slices.Contains(fs, "alerts")
}

func alertDelay(secs int64) string {
	return (time.Duration(secs) * time.Second).String()
}

func alertShort(secs int) string {
	if secs > 0 && secs%60 == 0 {
		return strconv.Itoa(secs/60) + "m"
	}
	return alertDelay(int64(secs))
}

func alertRefLink(ref string) bool {
	if len(ref) < 2 || !strings.ContainsRune("tadr", rune(ref[0])) {
		return false
	}
	_, err := strconv.Atoi(ref[1:])
	return err == nil
}

func (a *App) alertsPage(c *ui.Context, k kit.Colors, p palette) {
	m := a.pageMargin(c)
	page := ui.Scroll(c).Key("alerts-scroll").Grow(1).Padding(kit.Space20, m, 32).
		TrackScroll(&a.al.scroll).Focusable().FocusRing(false).Label("Alerts")
	page.Children(func() {
		ui.Column(c).Gap(kit.Space16).Selectable().Children(func() {
			ui.Text(c, "Fleets / "+fleetName(a.Fleet)+" / alerts").FontSize(kit.Body.Size).TextColor(p.neutral)
			ui.Text(c, "Alerts").FontSize(kit.Display.Size).Bold()
			a.alertsBody(c, p)
		})
	})
}

func (a *App) alertsBody(c *ui.Context, p palette) {
	switch {
	case a.al.old:
		a.emptyCard(c, p, "This host is too old for Alerts", "Update hand on the host and restart its Board to see its alert receipts here.")
		return
	case !a.al.loaded && a.pageErr() != "":
		a.errorCardFor(c, p, a.pageErr())
		return
	case !a.al.loaded:
		a.emptyCard(c, p, "Reading the alerts", "")
		return
	}
	d := a.Alerts
	days := d.Days
	if days == 0 {
		days = 7
	}
	slow := d.SlowAfter
	if slow == 0 {
		slow = 60
	}
	limit := alertDelay(int64(slow))
	if slow == 60 {
		limit = "1 minute"
	}
	ui.Textf(c, "The last %d days, as the Hand app reads them. Delay is the time from raised to acknowledged. Over %s counts as slow.", days, limit).
		FontSize(kit.Meta.Size).TextColor(p.neutral)
	a.alertStats(c, p, d.Stats)
	if len(d.Alerts) == 0 {
		a.emptyCard(c, p, "No alerts", fmt.Sprintf("No alerts in the last %d days.", days))
		return
	}
	a.alertChart(c, p, d.Alerts, slow)
	scale := alertScale(d.Alerts, slow)
	table := func() ui.Element {
		t := ui.Column(c).Gap(0).Label("alert receipts")
		t.Children(func() {
			a.alertHead(c, p)
			for _, r := range d.Alerts {
				a.alertRow(c, p, r, scale)
			}
		})
		return t
	}
	if a.pageWidth(c)-2*a.pageMargin(c) >= alertTableMin {
		table()
		return
	}
	theme := *c.Theme()
	theme.Scrollbar = p.neutral
	ui.Themed(c, &theme).Shrink(0).Children(func() {
		wide := ui.ScrollHorizontal(c.Key("alerts-table")).TrackScroll(&a.al.table).Shrink(0).Padding(kit.Space12, 0, 0)
		if h := wide.Bounds().H; h > kit.Space12 {
			wide.ScrollbarInsets(0, 0, h-kit.Space12, 0)
		}
		wide.DrawOver(func(paint *ui.Painter, r ui.Rect) {
			paint.Scrollbar(ui.Scrollbar{Box: ui.Rect{X: r.X, Y: r.Y, W: r.W, H: kit.Space12}, Horizontal: true,
				View: r.W, Content: alertTableMin, Offset: a.al.table.X}, ui.ScrollbarState{})
		})
		wide.Children(func() { table().Width(alertTableMin).Shrink(0) })
	})
}

func (a *App) alertStats(c *ui.Context, p palette, s AlertStats) {
	fig := func(n, label string, warn bool) {
		fg := p.neutral
		if warn {
			fg = p.wait
		}
		ui.Column(c).Gap(kit.Space2).Label(label + " " + n).Children(func() {
			ui.Text(c, n).Font(kit.Mono).Bold().FontSize(kit.Heading.Size).FontFeatures("tnum").TextColor(fg)
			ui.Text(c, label).FontSize(kit.Meta.Size).TextColor(p.neutral)
		})
	}
	ui.Row(c).Gap(kit.Space24).AlignItems(ui.Start).Wrap().Label("alert stats").Children(func() {
		fig(strconv.Itoa(s.Total), "alerts", false)
		fig(strconv.Itoa(s.Unacked), "not acknowledged", s.Unacked > 0)
		fig(strconv.Itoa(s.Slow), "slow", s.Slow > 0)
		if s.P50 != nil {
			fig(alertDelay(*s.P50), "median delay", false)
		}
		if s.P95 != nil {
			fig(alertDelay(*s.P95), "95th percentile delay", false)
		}
		if s.Max != nil {
			fig(alertDelay(*s.Max), "longest delay", false)
		}
	})
}

const (
	alertChartH    = 72
	alertBarW      = 7
	alertBarMin    = 2
	alertUnackedH  = 6
	alertDelayBarW = 48
	alertSlots     = 48
)

type alertBar struct {
	frac   float32
	pos    float32
	height float32
	slow   bool
	unack  bool
	label  string
}

func alertScale(rs []AlertReceipt, slow int) float64 {
	top := float64(slow) * 2
	for _, r := range rs {
		if r.Delay != nil {
			top = max(top, float64(*r.Delay))
		}
	}
	return top
}

func alertSpan(rs []AlertReceipt) (first, last string, firstT, lastT time.Time, times []time.Time) {
	times = make([]time.Time, len(rs))
	for i, r := range rs {
		t, ok := parseAt(r.At)
		if !ok {
			continue
		}
		times[i] = t
		if firstT.IsZero() || t.Before(firstT) {
			firstT, first = t, r.At
		}
		if t.After(lastT) {
			lastT, last = t, r.At
		}
	}
	return
}

func alertSlot(taken []bool, want int) int {
	for s := want; s >= 0; s-- {
		if !taken[s] {
			return s
		}
	}
	for s := want + 1; s < len(taken); s++ {
		if !taken[s] {
			return s
		}
	}
	return want
}

func alertBars(rs []AlertReceipt, slow int, h float32) []alertBar {
	_, _, first, last, times := alertSpan(rs)
	span := last.Sub(first).Seconds()
	scale := alertScale(rs, slow)
	var out []alertBar
	for i, r := range rs {
		if times[i].IsZero() {
			continue
		}
		b := alertBar{frac: 0.5, label: r.Kind + " " + r.Ref}
		if span > 0 {
			b.frac = float32(times[i].Sub(first).Seconds() / span)
		}
		switch {
		case r.Delay == nil:
			b.unack, b.height = true, alertUnackedH
			b.label += " not acknowledged"
		default:
			b.slow = r.Slow
			b.height = max(alertBarMin, float32(float64(*r.Delay)/scale)*h)
			b.label += " " + alertDelay(*r.Delay)
		}
		out = append(out, b)
	}
	n := max(alertSlots, len(out))
	order := make([]int, len(out))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(x, y int) int { return cmp.Compare(out[y].frac, out[x].frac) })
	taken := make([]bool, n)
	for _, i := range order {
		s := alertSlot(taken, int(math.Round(float64(out[i].frac)*float64(n-1))))
		taken[s] = true
		out[i].pos = float32(s) / float32(n-1)
	}
	return out
}

func (a *App) alertChart(c *ui.Context, p palette, rs []AlertReceipt, slow int) {
	bars := alertBars(rs, slow, alertChartH)
	if len(bars) == 0 {
		return
	}
	oldest, newest, _, _, _ := alertSpan(rs)
	slowH := float32(float64(slow) / alertScale(rs, slow) * alertChartH)
	ui.Column(c).Gap(kit.Space4).Label("delay per alert").Children(func() {
		ui.Box(c).Height(alertChartH+kit.Space16).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.lineStrong).Children(func() {
			ui.Box(c).Absolute().Left(0).Right(0).Bottom(slowH).Height(1).Background(p.wait)
			ui.Text(c, alertShort(slow)+" slow").Absolute().Left(kit.Space16).Bottom(slowH + kit.Space2).
				Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.wait)
			ui.Box(c).Absolute().Top(0).Bottom(0).Left(0).Right(alertBarW).Children(func() {
				for _, b := range bars {
					e := ui.Box(c).Absolute().Bottom(0).Width(alertBarW).Height(b.height).Radius(1).
						LeftPercent(b.pos * 100).Label(b.label).Tooltip(b.label)
					switch {
					case b.unack:
						e.BorderWidth(1).BorderColor(p.neutral)
					case b.slow:
						e.Background(p.wait)
					default:
						e.Background(p.neutral)
					}
				}
			})
		})
		ui.Row(c).Children(func() {
			ui.Row(c).Label("oldest " + stamp(oldest)).Children(func() {
				ui.Text(c, stamp(oldest)).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.neutral)
			})
			ui.Spacer(c)
			ui.Row(c).Label("newest " + stamp(newest)).Children(func() {
				ui.Text(c, stamp(newest)).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.neutral)
			})
		})
	})
}

type alertCol struct {
	title string
	width float32
}

const alertTableMin = 832

var alertCols = []alertCol{{"Sent", 104}, {"Kind", 140}, {"Ref", 40}, {"Alert", 0}, {"Delay", 140}, {"Fetched", 104}, {"Read", 104}}

func alertCell(c *ui.Context, i int) ui.Element {
	e := ui.Row(c).AlignItems(ui.Center).Gap(kit.Space6)
	if w := alertCols[i].width; w > 0 {
		return e.Width(w).Padding(0, kit.Space4)
	}
	return e.Grow(1).Padding(0, kit.Space4)
}

func (a *App) alertHead(c *ui.Context, p palette) {
	ui.Row(c).Height(kit.Control).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.lineStrong).Label("alert columns").Children(func() {
		for i, col := range alertCols {
			alertCell(c, i).Children(func() {
				ui.Text(c, col.title).FontSize(kit.Meta.Size).Bold().TextColor(p.neutral)
			})
		}
	})
}

func (a *App) alertRow(c *ui.Context, p palette, r AlertReceipt, scale float64) {
	key := strconv.FormatInt(r.Seq, 10)
	var menu, textMenu func(m *ui.Menu)
	if alertRefLink(r.Ref) {
		menu = a.refMenu(c, r.Ref, "")
		textMenu = selectableMenu(menu)
	}
	row := ui.Row(c).MinHeight(kit.Control).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.line).
		Role(ui.RoleListItem).Label("alert " + key)
	if menu != nil {
		row = row.ContextMenu(menu)
	}
	row.Children(func() {
		alertCell(c, 0).Children(func() {
			text := ui.Text(c, stamp(r.At)).Font(kit.Mono).FontSize(kit.Meta.Size).FontFeatures("tnum").TextColor(p.neutral).SingleLine()
			if textMenu != nil {
				text.ContextMenu(textMenu)
			}
		})
		alertCell(c, 1).Children(func() {
			text := ui.Text(c, r.Kind).Font(kit.Mono).FontSize(kit.Meta.Size).SingleLine().Ellipsis("…")
			if textMenu != nil {
				text.ContextMenu(textMenu)
			}
		})
		alertCell(c, 2).Children(func() {
			if alertRefLink(r.Ref) {
				a.taskLink(c, p, "alert-ref:"+key, r.Ref, r.Ref)
			} else if r.Ref != "" {
				ui.Text(c, r.Ref).Font(kit.Mono).FontSize(kit.Meta.Size).TextColor(p.neutral)
			}
		})
		alertCell(c, 3).Children(func() {
			text := shownText(r.Text)
			if len(a.literal(text)) == 0 {
				t := ui.Text(c, text).FontSize(kit.Body.Size).SingleLine().Ellipsis("…").Tooltip(text)
				if textMenu != nil {
					t.ContextMenu(textMenu)
				}
				return
			}
			a.plain(c, text).FontSize(kit.Body.Size).Padding(kit.Space4, 0).Grow(1).MinWidth(0)
		})
		alertCell(c, 4).Children(func() {
			switch {
			case r.Delay == nil:
				ui.Text(c, "unread").FontSize(kit.Meta.Size).TextColor(p.neutral)
			default:
				tone := p.neutral
				if r.Slow {
					tone = p.wait
				}
				w := max(float32(alertBarMin), float32(float64(*r.Delay)/scale)*alertDelayBarW)
				ui.Box(c).Width(w).Height(6).Radius(kit.RadiusXS).Background(tone)
				ui.Text(c, alertDelay(*r.Delay)).Font(kit.Mono).FontSize(kit.Meta.Size).FontFeatures("tnum").TextColor(tone).SingleLine()
				if r.Slow {
					ui.Text(c, "slow").FontSize(kit.Meta.Size).Bold().TextColor(p.wait)
				}
			}
		})
		alertCell(c, 5).Children(func() {
			text := ui.Text(c, alertWhen(r.FetchedAt)).Font(kit.Mono).FontSize(kit.Meta.Size).FontFeatures("tnum").TextColor(p.neutral).SingleLine()
			if textMenu != nil {
				text.ContextMenu(textMenu)
			}
		})
		alertCell(c, 6).Children(func() {
			text := ui.Text(c, alertWhen(r.AckedAt)).Font(kit.Mono).FontSize(kit.Meta.Size).FontFeatures("tnum").TextColor(p.neutral).SingleLine()
			if textMenu != nil {
				text.ContextMenu(textMenu)
			}
		})
	})
}

func alertWhen(at string) string {
	if at == "" {
		return "–"
	}
	return stamp(at)
}

func (a *App) resetAlerts() {
	a.Alerts, a.al = AlertsData{}, alertsState{}
}
