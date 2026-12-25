package board

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

const (
	pageSize    = 50
	staleServer = "Luvus restarted; hand watch settles this"
	staleScreen = "the screen changed, try again"
	controlsOff = "supervisor controls work only on a board that listens on loopback"
)

type key struct{ Name, Label string }

var keyLabels = map[string]string{"enter": "Enter", "esc": "Esc", "up": "↑", "down": "↓"}

var digest = regexp.MustCompile(`^[0-9a-f]{32}$`)

var (
	circleOption = regexp.MustCompile(`^(?:[❯›]\s*)?([◯◉○●])\s*(.+)$`)
	circleFocus  = regexp.MustCompile(`^[❯›]\s`)
	askHint      = regexp.MustCompile(`↑/↓|\besc cancel\b|·\s*n note`)
	dialogFooter = regexp.MustCompile(`(?i)↑/↓|\bselect\b|\besc\b.{0,12}\bcancel\b|\btab\b.{0,12}\bamend\b`)
)

type askChoice struct{ Label, Field, Value string }

type askCard struct {
	Question string
	Options  []askChoice
}

func numberedAsk(p prompt, screen string) *askCard {
	var out []askChoice
	for _, o := range p.Options {
		if _, err := strconv.Atoi(o.Name); err != nil {
			continue
		}
		out = append(out, askChoice{Label: o.Label, Field: "key", Value: o.Name})
	}
	if len(out) == 0 {
		return nil
	}
	question := p.Headline
	lines := strings.Split(screen, "\n")
	var clean []int
	for i, raw := range lines {
		t := strings.TrimSpace(boxEdge.ReplaceAllString(raw, ""))
		if t == "" || strings.Trim(t, "─━╭╮╰╯┌┐└┘│┃ ") == "" || (!numbered.MatchString(t) && (hintLine.MatchString(t) || askHint.MatchString(t))) {
			continue
		}
		clean = append(clean, i)
	}
	text := func(k int) string { return strings.TrimSpace(boxEdge.ReplaceAllString(lines[clean[k]], "")) }
	end := -1
	for k := len(clean) - 1; k >= 0; k-- {
		if numbered.MatchString(text(k)) {
			end = k
			break
		}
	}
	if end >= 0 {
		start := end
		for start > 0 && numbered.MatchString(text(start-1)) {
			start--
		}
		if q := askQuestion(lines, clean[start]); q != "" {
			question = q
		}
	}
	if question == "" {
		return nil
	}
	return &askCard{Question: question, Options: out}
}

func circleAsk(screen string) *askCard {
	lines := strings.Split(screen, "\n")
	var clean []int
	for i, raw := range lines {
		t := strings.TrimSpace(boxEdge.ReplaceAllString(raw, ""))
		if t == "" || strings.Trim(t, "─━╭╮╰╯┌┐└┘│┃ ") == "" || boxRule.MatchString(t) || (!circleOption.MatchString(t) && (hintLine.MatchString(t) || askHint.MatchString(t))) {
			continue
		}
		clean = append(clean, i)
	}
	text := func(k int) string { return strings.TrimSpace(boxEdge.ReplaceAllString(lines[clean[k]], "")) }
	end := len(clean) - 1
	for end >= 0 && circleOption.FindStringSubmatch(text(end)) == nil {
		end--
	}
	if end < 0 {
		return nil
	}
	start := end
	for start > 0 && circleOption.FindStringSubmatch(text(start-1)) != nil {
		start--
	}
	focus := -1
	out := make([]askChoice, 0, end-start+1)
	for k := start; k <= end; k++ {
		t := text(k)
		m := circleOption.FindStringSubmatch(t)
		if circleFocus.MatchString(t) {
			focus = k - start
		}
		out = append(out, askChoice{Label: strings.TrimSpace(m[2])})
	}
	if focus < 0 {
		return nil
	}
	for i := range out {
		out[i].Field, out[i].Value = "keys", circleKeys(focus, i)
	}
	question := askQuestion(lines, clean[start])
	if question == "" {
		return nil
	}
	return &askCard{Question: question, Options: out}
}

func circleKeys(focus, row int) string {
	n, step := row-focus, "down"
	if n < 0 {
		n, step = -n, "up"
	}
	if n == 0 {
		return "enter"
	}
	return strings.TrimSpace(strings.Repeat(step+" ", n) + "enter")
}

func askQuestion(lines []string, stop int) string {
	var body []string
	for _, raw := range lines[:stop] {
		t := strings.TrimSpace(boxEdge.ReplaceAllString(raw, ""))
		if t == "" || strings.Trim(t, "─━╭╮╰╯┌┐└┘│┃ ") == "" || boxRule.MatchString(t) || hintLine.MatchString(t) || askHint.MatchString(t) || (!strings.HasSuffix(t, "?") && dialogFooter.MatchString(t)) {
			continue
		}
		body = append(body, t)
	}
	for i := len(body) - 1; i >= 0; i-- {
		if strings.HasSuffix(body[i], "?") {
			return body[i]
		}
	}
	if len(body) > 0 {
		return body[len(body)-1]
	}
	return ""
}

func ask(screen, status string) *askCard {
	if status == "blocked" {
		if card := numberedAsk(blockedPrompt(screen), screen); card != nil {
			return card
		}
		if card := circleAsk(screen); card != nil {
			return card
		}
	}
	return dialogAsk(screen)
}

func dialogAsk(screen string) *askCard {
	lines := strings.Split(screen, "\n")
	var clean []int
	for i, raw := range lines {
		t := strings.TrimSpace(boxEdge.ReplaceAllString(raw, ""))
		keep := numbered.MatchString(t) || circleOption.MatchString(t) || strings.HasSuffix(t, "?")
		if t == "" || strings.Trim(t, "─━╭╮╰╯┌┐└┘│┃ ") == "" || boxRule.MatchString(t) || (!keep && (hintLine.MatchString(t) || askHint.MatchString(t) || dialogFooter.MatchString(t))) {
			continue
		}
		clean = append(clean, i)
	}
	if len(clean) < 2 {
		return nil
	}
	text := func(k int) string { return strings.TrimSpace(boxEdge.ReplaceAllString(lines[clean[k]], "")) }
	option := func(k int) bool { return numbered.MatchString(text(k)) || circleOption.MatchString(text(k)) }
	end := len(clean) - 1
	for end >= 0 && !option(end) {
		end--
	}
	if end < 1 {
		return nil
	}
	start := end
	for start > 0 && option(start-1) {
		start--
	}
	if start < 1 || !strings.HasSuffix(text(start-1), "?") || !askFooter(lines, clean[end]) {
		return nil
	}
	var out []askChoice
	switch {
	case numbered.MatchString(text(start)):
		for k := start; k <= end; k++ {
			m := numbered.FindStringSubmatch(text(k))
			if m == nil || m[1] != strconv.Itoa(k-start+1) || !slices.Contains(state.SupervisorKeys, m[1]) {
				return nil
			}
			out = append(out, askChoice{Label: m[2], Field: "key", Value: m[1]})
		}
	case circleOption.MatchString(text(start)):
		focus := -1
		for k := start; k <= end; k++ {
			t := text(k)
			m := circleOption.FindStringSubmatch(t)
			if m == nil {
				return nil
			}
			if circleFocus.MatchString(t) {
				focus = k - start
			}
			out = append(out, askChoice{Label: strings.TrimSpace(m[2])})
		}
		if focus < 0 {
			return nil
		}
		for i := range out {
			out[i].Field, out[i].Value = "keys", circleKeys(focus, i)
		}
	default:
		return nil
	}
	if len(out) == 0 {
		return nil
	}
	return &askCard{Question: text(start - 1), Options: out}
}

func askFooter(lines []string, end int) bool {
	seen := false
	for _, raw := range lines[end+1:] {
		t := strings.TrimSpace(boxEdge.ReplaceAllString(raw, ""))
		switch {
		case t == "" || strings.Trim(t, "─━╭╮╰╯┌┐└┘│┃ ") == "":
			continue
		case askHint.MatchString(t) || dialogFooter.MatchString(t):
			seen = true
		default:
			return false
		}
	}
	return seen
}

func keyButtons() []key {
	out := make([]key, 0, len(state.SupervisorKeys))
	for _, k := range state.SupervisorKeys {
		label := k
		if l, ok := keyLabels[k]; ok {
			label = l
		}
		out = append(out, key{k, label})
	}
	return out
}

func lineWord(label string) string {
	switch label {
	case "launching":
		return "STARTING"
	}
	return strings.ToUpper(label)
}

func gauge(s transcript.Status) (string, string, int) {
	if s.Context <= 0 {
		return "", "", 0
	}
	text := short(s.Context)
	if s.Window <= 0 {
		return text, "", 0
	}
	pct := int(math.Round(float64(s.Context) * 100 / float64(s.Window)))
	text += " / " + short(s.Window)
	switch {
	case pct >= 90:
		return text + " · compact soon", "fail", pct
	case pct >= 80:
		return text, "warn", pct
	}
	return text, "", pct
}

func short(n int64) string {
	unit, f := "", float64(n)
	switch {
	case n >= 999_500:
		unit, f = "M", f/1e6
	case n >= 1000:
		unit, f = "K", f/1e3
	default:
		return strconv.FormatInt(n, 10)
	}
	d := 2
	if f >= 99.95 {
		d = 0
	} else if f >= 9.995 {
		d = 1
	}
	out := strconv.FormatFloat(f, 'f', d, 64)
	if strings.Contains(out, ".") {
		out = strings.TrimRight(strings.TrimRight(out, "0"), ".")
	}
	return out + unit
}

func pill(sup state.Supervisor, live paneState, held bool) (string, string) {
	switch {
	case sup.Status == state.AttemptRunning && live.Stale != "":
		return "failing", "unreachable"
	case live.Blocked:
		return "failing", "blocked"
	case held:
		return "failing", "held"
	case sup.Status == state.AttemptLaunching:
		return "neutral", "launching"
	case sup.Status == state.AttemptRunning && live.Agent == "working":
		return "working", "working"
	case sup.Status == state.AttemptRunning:
		return "ready", "ready"
	case sup.Status == state.AttemptStopped:
		return "neutral", sup.Status
	}
	return "failing", sup.Status
}

func hint(sup state.Supervisor, live paneState, held bool) (string, string) {
	ref := state.SupervisorRef(sup.ID)
	agent := "ready"
	if live.Agent == "working" {
		agent = "working"
	}
	switch {
	case sup.Status == state.AttemptLaunching:
		return "none", ref + " is starting; your message waits."
	case !sup.Live() && sup.Session != "":
		return "none", once(ref, "stopped", sup.Reason) + "; your message waits."
	case sup.Status != state.AttemptRunning:
		return "none", "No supervisor is running; your message waits."
	case live.Stale != "":
		return "none", "Luvus restarted; your message waits."
	case live.Blocked:
		return "blocked", ref + " is waiting on a screen in Needs; your message waits too."
	case sup.Switching():
		return agent, ref + " switches to " + sup.SwitchText() + " after this turn; your message waits."
	case held:
		return "blocked", ref + " did not answer the resume note; your message waits. Switch to another model from the model menu."
	}
	return agent, ""
}

type working struct {
	Ref, Since, Label, On, From, FromLabel, Last string
	Input                                        int64
}

func (b *Board) working(ctx context.Context, sup state.Supervisor) (working, error) {
	w := working{Ref: state.SupervisorRef(sup.ID), Since: sup.CreatedAt, On: "since the turn began"}
	e, ok, err := b.st.LatestEvent(ctx, "supervisor.delivered")
	if err != nil {
		return w, err
	}
	if ok && !parse(e.At).Before(parse(sup.CreatedAt)) {
		w.Since, w.On = e.At, "on a wake"
		ref, _, _ := strings.Cut(e.Detail, ": ")
		if id, err := strconv.ParseInt(strings.TrimPrefix(ref, "i"), 10, 64); err == nil && strings.HasPrefix(ref, "i") {
			in, err := b.st.SupervisorInput(ctx, id)
			if err != nil {
				return w, err
			}
			w.On, w.From, w.FromLabel, w.Input = "on your message from", in.CreatedAt, hmIn(b.zone(), in.CreatedAt), in.ID
		}
	}
	w.Label = elapsed(b.now().Sub(parse(w.Since)))
	return w, nil
}

func parse(stamp string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, stamp)
	return t
}

func elapsed(d time.Duration) string {
	m := int(d / time.Minute)
	switch {
	case m < 1:
		return "<1m"
	case m < 60:
		return strconv.Itoa(m) + "m"
	}
	return strconv.Itoa(m/60) + "h " + strconv.Itoa(m%60) + "m"
}

type modelView struct {
	Name, Text, Efforts string
	Unverified          bool
	Selected            bool
}

type modelGroup struct {
	Label  string
	Models []modelView
}

type harnessChoice struct {
	Name    string
	Groups  []modelGroup
	Efforts []string
	Note    string
	Missing string
	Model   string
	Effort  string
}

func (b *Board) choices() []harnessChoice {
	var out []harnessChoice
	for _, h := range state.Harnesses {
		if harness.CheckSupervisor(harness.Spec{Harness: h}) == nil {
			out = append(out, b.picker(h))
		}
	}
	return out
}

var modelSources = []harness.Source{harness.SourceBuiltin, harness.SourceDiscovered, harness.SourceCustom}

func (b *Board) picker(name string) harnessChoice {
	c := harnessChoice{Name: name}
	var batch *harness.BatchFileError
	switch _, err := harness.Find(name, b.o.Harness); {
	case errors.As(err, &batch):
		c.Missing = name + " " + batchReason
	case err != nil:
		c.Missing = name + " not found on the board's PATH; restart the board after installing it"
	}
	models, err := harness.Detected(name, b.o.Harness)
	if err == nil && len(models) == 0 {
		return c
	}
	now := b.now()
	c.Note = modelNote(harness.StatusOf(name, b.o.Harness, now), now)
	for _, src := range modelSources {
		g := modelGroup{Label: string(src)}
		unverified := false
		for _, m := range models {
			if m.Source != src {
				continue
			}
			unverified = unverified || m.Unverified
			g.Models = append(g.Models, modelView{Name: m.Name, Text: modelText(m), Efforts: strings.Join(m.Efforts, " "), Unverified: m.Unverified})
			for _, e := range m.Efforts {
				if !slices.Contains(c.Efforts, e) {
					c.Efforts = append(c.Efforts, e)
				}
			}
		}
		if unverified {
			g.Label += ", efforts unverified"
		}
		if len(g.Models) > 0 {
			c.Groups = append(c.Groups, g)
		}
	}
	return c
}

func modelText(m harness.Model) string {
	if m.Label == "" || m.Label == m.Name {
		return m.Name
	}
	return m.Label + " · " + m.Name
}

func modelNote(st harness.Status, now time.Time) string {
	var parts []string
	if st.Old {
		parts = append(parts, "listed "+listedAge(now.Sub(st.Listing.At))+" ago")
	}
	if f := st.Listing.Failed; f != nil {
		parts = append(parts, "refresh failed: "+f.Reason)
	}
	return strings.Join(parts, "; ")
}

func listedAge(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min", max(1, int(d/time.Minute)))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d/time.Hour))
	}
	return fmt.Sprintf("%d d", int(d/(24*time.Hour)))
}

const batchReason = "found only as a batch file"

func prefill(choices []harnessChoice, last state.Supervisor) {
	for i := range choices {
		c := &choices[i]
		if c.Name != last.Harness {
			continue
		}
		c.Model, c.Effort = last.Model, last.Effort
		for g := range c.Groups {
			for m := range c.Groups[g].Models {
				c.Groups[g].Models[m].Selected = c.Groups[g].Models[m].Name == last.Model
			}
		}
	}
}

var launched = regexp.MustCompile(`^supervisor s[0-9]+ started$`)

const deliveredLookback = 50

const unreadGrace = 2 * time.Minute

func (d *chatItem) track(in state.SupervisorInput) {
	d.Input, d.Delivered, d.Status, d.Answered, d.Reason, d.Detail, d.Keys = in.ID, in.DeliveredAt, in.Status(), in.AnsweredAt, in.Reason, Scrub(in.ReasonDetail), in.Keys()
	if in.Reason == state.ReasonTurn {
		d.Detail = in.ReasonDetail
	}
	switch {
	case in.DeliveredAt == "":
		d.Delivery = "queued"
	case in.Typed:
		d.Delivery = "typed anyway"
	default:
		d.Delivery = "delivered"
	}
}

var lifecycleKinds = []string{"supervisor.keys", "supervisor.started", "supervisor.stopped", "supervisor.exited", "supervisor.interrupted", "supervisor.failed", "supervisor.fresh", "supervisor.resumed", "supervisor.note_unknown", "supervisor.resume_held", "supervisor.rolled_over", "supervisor.switch", "supervisor.blocked", "supervisor.refused", "luvus.switched", "luvus.failed"}

func (b *Board) lifecycle(ctx context.Context) ([]chatItem, error) {
	events, err := b.st.RecentEventsOf(ctx, lifecycleKinds, historyLimit*4)
	if err != nil {
		return nil, err
	}
	sups, err := b.st.Supervisors(ctx)
	if err != nil {
		return nil, err
	}
	byRef := make(map[string]state.Supervisor, len(sups))
	for _, s := range sups {
		byRef[state.SupervisorRef(s.ID)] = s
	}
	out := make([]chatItem, 0, len(events))
	for _, e := range events {
		ref, detail, _ := strings.Cut(e.Detail, ": ")
		text := ""
		switch kind := strings.TrimPrefix(e.Kind, "supervisor."); kind {
		case "luvus.switched":
			ref, text = "", "Luvus "+strings.Replace(e.Detail, " -> ", " → ", 1)+" (switched while quiet)"
		case "luvus.failed":
			ref, text = "", "Luvus switch to "+ref+" failed: "+detail
		case "keys":
			text = "You pressed " + detail + " on " + ref + "'s screen"
		case "started":
			sup := byRef[ref]
			text = strings.Join(strings.Fields(ref+" started · "+sup.Harness+" "+sup.Model+" "+sup.Effort), " ")
		case "switch":
			if detail == "canceled" {
				text = ref + "'s switch was canceled"
			} else {
				text = ref + " will switch " + detail + " after this turn"
			}
		case "note_unknown":
			text = ref + ": " + detail
		default:
			text = once(ref, kind, detail)
		}
		out = append(out, chatItem{Entry: transcript.Entry{Role: "hand", Text: text, At: e.At}, Ref: ref, Kind: e.Kind})
	}
	return out, nil
}

type chatItem struct {
	transcript.Entry
	No                  int
	Ref, Model, Day     string
	Kind                string
	Delivered, Delivery string
	Status, Answered    string
	Reason, Detail      string
	Keys                []string
	Input               int64
	Wakes               []chatItem
	Shots               []attachment
}

func once(ref, kind, detail string) string {
	if detail == "" {
		return ref + " " + kind
	}
	if strings.HasPrefix(detail, kind+" ") {
		return ref + " " + detail
	}
	return ref + " " + kind + ": " + detail
}

func groupWakes(z *time.Location, all []chatItem) []chatItem {
	wake := func(d chatItem) bool { return d.Role == "hand" && strings.HasPrefix(d.Text, "wake:") }
	out := make([]chatItem, 0, len(all))
	for i := 0; i < len(all); {
		j := i
		for j < len(all) && wake(all[j]) && (j == i || parse(all[j].At).In(z).Format(time.DateOnly) == parse(all[i].At).In(z).Format(time.DateOnly)) {
			j++
		}
		if j-i < 2 {
			out = append(out, all[i])
			i++
			continue
		}
		out = append(out, chatItem{Entry: transcript.Entry{Role: "wakes", At: all[j-1].At}, No: all[j-1].No, Wakes: slices.Clone(all[i:j])})
		i = j
	}
	return out
}

func refAt(sups []state.Supervisor, at string) string {
	if len(sups) == 0 {
		return ""
	}
	ref, when := sups[0].ID, parse(at)
	for _, s := range sups[1:] {
		if !when.IsZero() && !parse(s.CreatedAt).After(when) {
			ref = s.ID
		}
	}
	return state.SupervisorRef(ref)
}

func Warm(ctx context.Context, st *state.Store, o Options) {
	_, _, _, _ = (&Board{st: st, o: o}).sessions(ctx, true)
}

func (b *Board) sessions(ctx context.Context, ahead bool) ([]transcript.Entry, string, []state.Supervisor, error) {
	sups, err := b.st.Supervisors(ctx)
	if err != nil || len(sups) == 0 {
		return nil, "No supervisor", nil, err
	}
	started := slices.DeleteFunc(slices.Clone(sups), func(s state.Supervisor) bool {
		return s.Status == state.AttemptFailed && s.TerminalID == ""
	})
	if len(started) == 0 {
		return nil, "No supervisor", sups, nil
	}
	latest := started[len(started)-1]
	isLatest := func(s state.Supervisor) bool { return s.Session == latest.Session && s.Harness == latest.Harness }
	var reads []state.Supervisor
	seen := map[string]bool{}
	for _, s := range started {
		key := s.Harness + ":" + s.Session
		if s.Session == "" || seen[key] {
			continue
		}
		seen[key] = true
		if ahead && s.Harness == "opencode" && !isLatest(s) {
			continue
		}
		reads = append(reads, s)
	}
	conversations := make([][]transcript.Entry, len(reads))
	notes := make([]string, len(reads))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i, s := range reads {
		slots <- struct{}{}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			conversations[i], notes[i] = b.conversation(ctx, s, true, !isLatest(s))
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, "", nil, err
	}
	var all []transcript.Entry
	note := ""
	for i, s := range reads {
		if isLatest(s) {
			note = notes[i]
		}
		all = append(all, conversations[i]...)
	}
	if latest.Session == "" {
		_, note = b.conversation(ctx, latest, true, false)
	}
	return all, note, sups, nil
}

func (b *Board) conversation(ctx context.Context, sup state.Supervisor, ok, ended bool) ([]transcript.Entry, string) {
	switch {
	case !ok:
		return nil, "No supervisor"
	case b.o.Transcript == nil:
		return nil, transcript.ErrUnreadable.Error()
	}
	dir := b.o.Home
	if sup.Harness == "omp" {
		getenv := b.o.Harness.Getenv
		if getenv == nil {
			getenv = func(string) string { return "" }
		}
		dir = harness.OmpAgent(getenv, b.o.Home)
	}
	if getenv := b.o.Harness.Getenv; getenv != nil {
		b.o.Transcript.Prefer(sup.Session, harness.AccountFolder(getenv, sup.Harness, sup.Account))
	}
	read := b.o.Transcript.Read
	if ended {
		read = b.o.Transcript.ReadEnded
	}
	entries, err := read(ctx, sup.Harness, sup.Session, dir)
	if err != nil {
		return nil, Scrub(err.Error())
	}
	return entries, ""
}

func (b *Board) supRef(ctx context.Context) (string, bool) {
	sup, ok, err := b.st.LatestSupervisor(ctx)
	if err != nil || !ok {
		return "the supervisor", false
	}
	return state.SupervisorRef(sup.ID), sup.Status == state.AttemptRunning
}
