package desktop

import (
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

type Fill struct {
	Status      string     `json:"status"`
	Folder      string     `json:"folder"`
	From        string     `json:"from"`
	Files       []FillFile `json:"files"`
	Deny        []FillRule `json:"deny"`
	Ask         []FillRule `json:"ask"`
	Hooks       []FillHook `json:"hooks"`
	Attribution *FillRule  `json:"attribution,omitempty"`
	LeftOut     []string   `json:"left_out"`
	Receipt     string     `json:"-"`
	Warn        string     `json:"-"`
}

type FillFile struct {
	File  string `json:"file"`
	From  string `json:"from"`
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
}

type FillRule struct {
	Rule  string `json:"rule"`
	State string `json:"state"`
}

type FillHook struct {
	Event   string `json:"event"`
	Matcher string `json:"matcher"`
	Command string `json:"command"`
	State   string `json:"state"`
}

func (c *HTTPClient) Fill(ctx context.Context, fleet, harness, account string, apply bool) (Fill, error) {
	var out Fill
	if c.Paired {
		return out, errLoginsPaired
	}
	body := map[string]any{"harness": harness, "account": account, "apply": apply}
	env, err := c.post(context.WithValue(ctx, longWait{}, true), fleet, "/accounts/fill", body, &out)
	out.Receipt, out.Warn = env.Receipt, env.Warn
	return out, err
}

func (r *Router) Fill(ctx context.Context, fleet, harness, account string, apply bool) (Fill, error) {
	return route(r, fleet, func(m ReadModel) (Fill, error) { return m.Fill(ctx, fleet, harness, account, apply) })
}

type fillNext int

const (
	fillThenStay fillNext = iota
	fillThenSignIn
	fillThenUse
)

type fillOffer struct {
	key     string
	harness string
	account string
	project string
	next    fillNext
	plan    *Fill
	busy    bool
	err     string
	reveal  bool
	rows    ui.ListState
	at      int
}

func (o *fillOffer) who() string { return shareLabel(o.harness, o.account) }

func (o *fillOffer) writes() bool {
	return o.plan != nil && (o.plan.Status == "planned" || unfinished(o.plan.Status))
}

func unfinished(status string) bool { return status == "partly filled" || status == "not filled" }

func (a *App) lacks(harness, account string) []string {
	i := slices.IndexFunc(a.li.data.Accounts, func(l Login) bool { return l.Harness == harness && l.Name == account })
	if !a.li.fills || i < 0 || a.li.data.Accounts[i].Unlisted {
		return nil
	}
	return a.li.data.Accounts[i].Lacks
}

func lacking(parts []string) string {
	return "lacks " + shownText(strings.Join(parts, ", ")) + " of your own folder"
}

func (a *App) openFill(o *fillOffer) {
	if a.Model == nil || a.Fleet.ID == "" {
		return
	}
	if old := a.li.offer; old != nil && old.key != o.key {
		delete(a.li.picks, old.key)
	}
	a.li.offer, o.reveal, o.at = o, true, -1
	delete(a.li.failed, o.key)
	a.focusLogin(o.key + ":fill-no")
	read, fleet := a.Model, a.Fleet.ID
	a.offThreadFor(loginsWait, func(ctx context.Context) func() {
		got, err := read.Fill(ctx, fleet, o.harness, o.account, false)
		return func() {
			if a.Fleet.ID != fleet || a.li.offer != o {
				return
			}
			switch {
			case err != nil:
				o.err = "Hand could not read what is missing: " + skillsFriendly(err)
			case got.Status != "planned" && o.next != fillThenStay:
				a.closeFill()
			default:
				o.plan = &got
			}
			o.reveal = true
		}
	})
}

func (a *App) closeFill() {
	o := a.li.offer
	if o == nil {
		return
	}
	a.li.offer = nil
	switch o.next {
	case fillThenSignIn:
		a.startSignIn(o.harness, o.account, "")
	case fillThenUse:
		a.runLogins(o.key, LoginChange{Verb: loginDefault, Harness: o.harness, Account: o.account, Project: o.project})
	default:
		a.focusLogin(o.key + ":review")
	}
}

func (a *App) applyFill(o *fillOffer) {
	read, fleet, fleetName := a.Model, a.Fleet.ID, a.Fleet.Name
	o.busy, o.err = true, ""
	a.offThreadFor(loginsWait, func(ctx context.Context) func() {
		got, err := read.Fill(ctx, fleet, o.harness, o.account, true)
		return func() {
			o.busy = false
			here := a.Fleet.ID == fleet
			applied, refused, why := changeResult(err)
			switch {
			case !applied && !(here && a.Screen == AccountsScreen && a.li.offer == o):
				a.accountsNotice("The fill of "+o.who(), o.key, why, refused, fleet, fleetName)
			case applied && err == nil:
				a.showReceipt(got.Receipt, got.Warn, "accounts:"+o.key)
			}
			if !here {
				return
			}
			a.li.gen++
			a.li.busy = false
			switch {
			case a.li.offer != o:
			case !applied:
				o.err, a.acc.say = why, why
			case err != nil:
				o.err, a.acc.say = changeUnread, changeUnread
			case unfinished(got.Status):
				o.plan, o.err, a.acc.say = &got, shownText(got.Warn), got.Warn
			case o.next == fillThenStay:
				a.li.offer = nil
				a.focusLogin(o.key + ":more")
			default:
				a.closeFill()
			}
			a.loadLogins()
		}
	})
}

func (a *App) lacksLine(c *ui.Context, k kit.Colors, p palette, l Login) {
	key, parts := l.key(), a.lacks(l.Harness, l.Name)
	if l.Machine != "" || len(parts) == 0 {
		return
	}
	ui.Row(c).Gap(kit.Space12).Wrap().AlignItems(ui.Center).Children(func() {
		say := lacking(parts)
		ui.Text(c, strings.ToUpper(say[:1])+say[1:]+".").FontSize(kit.Meta.Size).TextColor(p.wait)
		busy := a.loginRun().key != "" || a.li.offer != nil && a.li.offer.busy
		review := kit.ButtonElement(c, k, key+":review", "Review", 0, busy).Label("Review what " + l.who() + " lacks")
		a.loginFocus(review, key+":review")
		if review.Clicked() {
			a.openFill(&fillOffer{key: key, harness: l.Harness, account: l.Name})
		}
	})
}

func (a *App) fillPanel(c *ui.Context, k kit.Colors, p palette, o *fillOffer) {
	title := "Fill " + o.who() + " from your own folder"
	panel := ui.Column(c.Key(o.key+":fill")).Gap(kit.Space8).Padding(kit.Space12).Radius(kit.RadiusLG).Border(1, p.line).
		Label(title)
	if o.reveal {
		panel.ScrollIntoView()
		o.reveal = false
	}
	panel.Children(func() {
		ui.Text(c, title).FontSize(kit.Body.Size).Bold()
		switch {
		case o.writes():
			ui.Text(c, "Hand writes only what is marked new, into "+shownText(o.plan.Folder)+", from "+shownText(o.plan.From)+
				". Nothing that is there is overwritten or removed.").FontSize(kit.Meta.Size)
			fillList(c, k, p, o)
			ui.Text(c, "A session of "+o.who()+" that runs loads all of it after a restart.").FontSize(kit.Meta.Size).TextColor(p.neutral)
		case o.plan != nil:
			ui.Text(c, "There is nothing to add.").FontSize(kit.Meta.Size)
			if slices.ContainsFunc(o.plan.Files, func(r FillFile) bool { return r.State == "left" || r.Why != "" }) {
				fillList(c, k, p, o)
			}
		case o.err == "":
			ui.Text(c, "Reading what your own folder has…").FontSize(kit.Meta.Size).TextColor(p.neutral)
		}
		if o.err != "" {
			ui.Text(c, o.err).FontSize(kit.Body.Size).TextColor(p.fail)
		}
		a.fillButtons(c, k, o)
	})
}

func (a *App) fillButtons(c *ui.Context, k kit.Colors, o *fillOffer) {
	yes, no := "Fill", "Close"
	switch o.next {
	case fillThenSignIn:
		yes, no = "Fill and sign in", "Sign in without"
	case fillThenUse:
		yes, no = "Fill and use", "Use as it is"
	}
	if o.busy {
		yes = "Filling…"
	}
	off := o.busy || a.loginRun().key != "" || a.si.starting != ""
	ui.Row(c).Gap(kit.Space8).Wrap().Children(func() {
		if o.plan == nil || o.writes() {
			if kit.PrimaryButton(c, k, o.key+":fill-yes", yes, 0, off || !o.writes()) {
				a.applyFill(o)
			}
		}
		dismiss := kit.ButtonElement(c, k, o.key+":fill-no", no, 0, off)
		a.loginFocus(dismiss, o.key+":fill-no")
		if dismiss.Clicked() {
			a.closeFill()
		}
		if o.next == fillThenUse && kit.Button(c, k, o.key+":fill-cancel", "Cancel", 80, off) {
			a.li.offer, a.li.picks = nil, nil
			a.focusLogin(o.key)
		}
	})
}

func fillMark(state, why string) string {
	mark := shownText(state)
	switch state {
	case "failed":
		return "failed: " + shownText(why)
	case "kept":
		if why != "" {
			return "left as it is: " + shownText(why)
		}
		return "already there"
	case "made":
		mark = "written"
	case "left":
		mark = "missing, not written"
	}
	if why != "" {
		mark += " (" + shownText(why) + ")"
	}
	return mark
}

type fillEntry struct{ title, head, code, state, why string }

const (
	fillInline     = 40
	fillListHeight = 420
)

func fillList(c *ui.Context, k kit.Colors, p palette, o *fillOffer) {
	f := o.plan
	var files, deny, ask, hooks, attribution []fillEntry
	for _, row := range f.Files {
		files = append(files, fillEntry{head: shownText(row.File) + ", from your " + shownText(row.From), state: row.State, why: row.Why})
	}
	for _, row := range f.Deny {
		deny = append(deny, fillEntry{code: shownText(row.Rule), state: row.State})
	}
	for _, row := range f.Ask {
		ask = append(ask, fillEntry{code: shownText(row.Rule), state: row.State})
	}
	for _, h := range f.Hooks {
		matcher := "no matcher"
		if h.Matcher != "" {
			matcher = "matcher " + shownText(h.Matcher)
		}
		hooks = append(hooks, fillEntry{head: shownText(h.Event) + ", " + matcher, code: shownText(h.Command), state: h.State})
	}
	if f.Attribution != nil {
		why := ""
		if f.Attribution.State == "kept" {
			why = "the account keeps its own"
		}
		attribution = []fillEntry{{code: shownText(f.Attribution.Rule), state: f.Attribution.State, why: why}}
	}
	groups := []struct {
		title string
		rows  []fillEntry
	}{{"Files and links", files}, {"Deny rules", deny}, {"Ask rules", ask}, {"Hooks", hooks}, {"Attribution", attribution}}
	var long []fillEntry
	for _, group := range groups {
		if len(group.rows) > 0 {
			long = append(append(long, fillEntry{title: group.title}), group.rows...)
		}
	}
	ui.Column(c).Gap(kit.Space12).Label("What the fill writes").Children(func() {
		if len(long) > fillInline {
			o.rows.Selected = &o.at
			ui.List(c.Key("entries"), &o.rows, len(long), func(i int) { fillRow(c, k, p, long[i], i == o.at) }).
				Gap(kit.Space4).Height(fillListHeight).Label("Entries of the fill")
		} else {
			for _, group := range groups {
				if len(group.rows) == 0 {
					continue
				}
				ui.Column(c.Key(group.title)).Gap(kit.Space4).Label(group.title).Children(func() {
					fillRow(c, k, p, fillEntry{title: group.title}, false)
					for _, row := range group.rows {
						fillRow(c, k, p, row, false)
					}
				})
			}
		}
		if len(f.LeftOut) > 0 {
			ui.Text(c, "Stays behind: "+shownText(strings.Join(f.LeftOut, ", "))+
				". Hand never copies or shows their values.").FontSize(kit.Meta.Size)
		}
	})
}

func fillRow(c *ui.Context, k kit.Colors, p palette, row fillEntry, chosen bool) {
	if row.title != "" {
		ui.Text(c, row.title).FontSize(kit.Meta.Size).Bold()
		return
	}
	tone := k.FG
	switch row.state {
	case "kept":
		tone = p.neutral
	case "failed":
		tone = p.fail
	case "left":
		tone = p.wait
	}
	mark := fillMark(row.state, row.why)
	text := func(s string) ui.Element {
		t := ui.Text(c, s).FontSize(kit.Meta.Size)
		if !chosen {
			t.TextColor(tone)
		}
		return t
	}
	ui.Column(c).Gap(kit.Space2).Children(func() {
		code := row.code
		if row.head != "" {
			text(row.head + " · " + mark)
		} else {
			code += " · " + mark
		}
		if code != "" {
			text(code).Font(kit.Mono)
		}
	})
}
