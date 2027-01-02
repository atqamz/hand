package orient

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/inbox"
	"github.com/atqamz/hand/internal/memory"
	"github.com/atqamz/hand/internal/retention"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

type Budget struct {
	Active      int
	Inbox       int
	Decisions   int
	Reports     int
	Closable    int
	Events      int
	Changes     int
	ShortBytes  int
	MemoryBytes int
	TitleBytes  int
	Bytes       int
	FullBytes   int
}

const (
	folderBytes = 100 << 20
	folderFiles = 500
)

var DefaultBudget = Budget{Active: 15, Inbox: 10, Decisions: 15, Reports: 10, Closable: 5, Events: 10, Changes: 20, ShortBytes: 3000, MemoryBytes: 4000, TitleBytes: 50, Bytes: 6000, FullBytes: 10000}

const maxTopics = 24

type operatorMemory struct {
	core       memory.Core
	path       string
	budget     int
	topics     [][]string
	topicTotal int
}

type section struct {
	name   string
	fields []string
	rows   [][]string
	total  int
	cmd    string
}

type Turn struct {
	Ref, From, Warn string
	Build, Asks     string
	Share           string
	Age, Bound      time.Duration
}

func (t Turn) hint() string {
	if t.Ref == "" || t.Age <= t.Bound {
		return ""
	}
	from := t.From
	if from == "" {
		from = "its last message or wake"
	}
	return t.Ref + " is still working " + t.Age.Truncate(time.Second).String() + " after " + from + "; an operator message waits until the turn ends. If you wait on something outside Hand, arm `hand wake` and end the turn; otherwise finish the work"
}

func (t Turn) waits() string {
	if t.Asks == "" {
		return ""
	}
	return t.Asks + " waits for a key, so no wake reaches it: answer its screen in Hand Desktop or with `hand attach supervisor`"
}

func Build(ctx context.Context, st *state.Store, home, pane string, watch, managed bool, turn Turn, b Budget) (*toon.Doc, error) {
	f, err := st.Fleet(ctx)
	if err != nil {
		return nil, err
	}
	move := moveWarning(ctx, st, f, home)
	counts, err := st.CountTasks(ctx)
	if err != nil {
		return nil, err
	}
	cursor, err := st.LastEventSeq(ctx)
	if err != nil {
		return nil, err
	}
	sup, hasSup, err := st.LatestSupervisor(ctx)
	if err != nil {
		return nil, err
	}
	supervisor, you, resumable := "none", "", false
	if hasSup {
		origin, err := st.SupervisorOrigin(ctx, sup)
		if err != nil {
			return nil, err
		}
		supervisor = strings.Join(strings.Fields(state.SupervisorRef(sup.ID)+" "+sup.Harness+" "+Clip(sup.Model, 200)+" "+Clip(sup.Effort, 32)+" "+sup.Status), " ")
		if origin != sup.ID {
			supervisor += " (resumes " + state.SupervisorRef(origin) + ")"
		}
		if _, held, err := st.SupervisorHold(ctx, sup); err != nil {
			return nil, err
		} else if held && sup.Status == state.AttemptRunning {
			supervisor += " (holds messages; " + state.NoteLost + ")"
		}
		if pane != "" && sup.Status == state.AttemptRunning {
			you = "not the supervisor"
			if pane == sup.PaneID {
				you = state.SupervisorRef(sup.ID)
			}
		}
		resumable = sup.Status == state.AttemptInterrupted || sup.Status == state.AttemptExited
	}
	active, err := st.Tasks(ctx, []string{state.StatusActive}, b.Active)
	if err != nil {
		return nil, err
	}
	signals, err := st.AttemptSignals(ctx)
	if err != nil {
		return nil, err
	}
	waits, err := st.Waits(ctx)
	if err != nil {
		return nil, err
	}
	activeNested := state.Nested(active)
	if activeNested {
		active = state.Tree(active)
	}
	activeRows := make([][]string, 0, len(active))
	for _, t := range active {
		c, err := taskCells(ctx, st, t, signals, waits)
		if err != nil {
			return nil, err
		}
		row := []string{state.TaskRef(t.ID), t.Project, Clip(t.Title, b.TitleBytes), c.attempt, c.report, strconv.Itoa(c.open) + c.answers}
		if activeNested {
			row = append(row, parentCell(t))
		}
		activeRows = append(activeRows, row)
	}

	decisionRows, openTotal, reportRows, unacked, err := queues(ctx, st, b)
	if err != nil {
		return nil, err
	}

	closable, err := closableSection(ctx, st, b)
	if err != nil {
		return nil, err
	}

	parked, err := st.ParkedTasks(ctx)
	if err != nil {
		return nil, err
	}
	inbox, err := st.Tasks(ctx, []string{state.StatusInbox}, b.Inbox+offerCount(parked))
	if err != nil {
		return nil, err
	}
	work, offers := offersLast(inbox, parked, b.Inbox)
	inboxNested := state.Nested(work) || state.Nested(offers)
	if inboxNested {
		work, offers = state.Tree(work), state.Tree(offers)
	}
	inbox = append(work, offers...)
	inboxParked := false
	for _, t := range inbox {
		_, ok := parked[t.ID]
		inboxParked = inboxParked || ok
	}
	inboxRows := make([][]string, 0, len(inbox))
	for _, t := range inbox {
		row := []string{state.TaskRef(t.ID), t.Project, Clip(t.Title, b.TitleBytes)}
		if inboxNested {
			row = append(row, parentCell(t))
		}
		if inboxParked {
			note, ok := parked[t.ID]
			row = append(row, parkedCell(note, ok, b.TitleBytes))
		}
		inboxRows = append(inboxRows, row)
	}

	events, err := st.RecentEvents(ctx, b.Events)
	if err != nil {
		return nil, err
	}
	eventFields, eventRows := eventTable(events)

	unwatched, err := st.Unwatched(ctx, managed)
	if err != nil {
		return nil, err
	}
	unwatchedTotal := len(unwatched.Tasks)
	unwatched.Tasks = unwatched.Tasks[:min(unwatchedTotal, b.Active)]

	timers, err := st.TimersAt(ctx, unwatched.At)
	if err != nil {
		return nil, err
	}
	timerRows := make([][]string, 0, len(timers))
	for _, t := range timers {
		note := Clip(t.Note, b.TitleBytes)
		if t.Waits {
			note = strings.TrimSpace("(waits " + state.TaskRef(t.TaskID) + ") " + note)
		}
		switch {
		case !managed:
			note = strings.TrimSpace("(no managed supervisor: not fired) " + note)
		case t.Beyond && !t.Waits:
			note = strings.TrimSpace("(beyond the horizon) " + note)
		}
		timerRows = append(timerRows, []string{state.TimerRef(t.ID), t.Due.Format(time.RFC3339), note})
	}

	limits, err := limitRows(ctx, st)
	if err != nil {
		return nil, err
	}

	folder := inboxFolder(home)
	artifacts, gcCommand := artifactWarning(home)
	kept, err := keptWarning(ctx, st)
	if err != nil {
		return nil, err
	}
	silent, err := silentWarning(ctx, st, turn.Build)
	if err != nil {
		return nil, err
	}

	core, err := memory.Read(home, memory.OperatorFile, b.MemoryBytes)
	if err != nil {
		return nil, err
	}
	topics, topicTotal := memory.Topics(home, maxTopics)
	om := &operatorMemory{core: core, path: filepath.Join(home, "memory", memory.OperatorFile), budget: b.MemoryBytes, topicTotal: topicTotal}
	for _, t := range topics {
		om.topics = append(om.topics, []string{t.File, strconv.FormatInt(t.Bytes, 10), Clip(t.Title, b.TitleBytes)})
	}

	activeFields := []string{"id", "project", "title", "attempt", "report", "open_decisions"}
	if activeNested {
		activeFields = append(activeFields, "parent")
	}
	inboxFields := []string{"id", "project", "title"}
	if inboxNested {
		inboxFields = append(inboxFields, "parent")
	}
	if inboxParked {
		inboxFields = append(inboxFields, "parked")
	}
	var rules toon.Doc
	om.rules(&rules)
	limit := min(b.Bytes+len(rules.String()), b.FullBytes)
	activeSection := &section{"active", activeFields, activeRows, counts[state.StatusActive], "hand task list --status active --limit 500"}
	decisionSection := &section{"open_decisions", []string{"id", "task", "question"}, decisionRows, openTotal, "hand decision list --limit 500"}
	reportSection := &section{"unacked_reports", []string{"id", "attempt", "status", "summary"}, reportRows, unacked, "hand report list --unacked --limit 500"}
	inboxSection := &section{"inbox", inboxFields, inboxRows, counts[state.StatusInbox], "hand task list --status inbox --limit 500"}
	recentSection := &section{"recent", eventFields, eventRows, len(eventRows), ""}
	timerSection := &section{"timers", []string{"id", "due", "note"}, timerRows, len(timerRows), "hand wake list"}
	sections := []*section{activeSection, decisionSection, reportSection, closable, inboxSection, recentSection}
	giveWay := []*section{activeSection, reportSection, closable, inboxSection, timerSection, recentSection}
	for {
		d := render(home, f, move, supervisor, you, turn, watch, managed, resumable, counts, offerCount(parked), cursor, unwatched, unwatchedTotal, timerSection, limits, folder, artifacts, kept, silent, gcCommand, sections, om)
		if len(d.String()) < limit || !dropOffer(inboxSection, len(work)) && !dropLast(giveWay) {
			return d, nil
		}
	}
}

func closableSection(ctx context.Context, st *state.Store, b Budget) (*section, error) {
	tasks, total, err := st.ClosableTasks(ctx, b.Closable)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	events, err := st.DeliveredEvents(ctx, ids...)
	if err != nil {
		return nil, err
	}
	delivered := map[int64]int{}
	for _, e := range events {
		delivered[e.TaskID]++
	}
	rows := make([][]string, 0, len(tasks))
	for _, t := range tasks {
		cell := "none"
		if n := delivered[t.ID]; n > 0 {
			cell = strconv.Itoa(n)
		}
		rows = append(rows, []string{state.TaskRef(t.ID), Clip(t.Title, b.TitleBytes), cell})
	}
	return &section{"closable", []string{"id", "title", "delivered"}, rows, total, "hand task list --status active --limit 500"}, nil
}

func queues(ctx context.Context, st *state.Store, b Budget) (decisionRows [][]string, openTotal int, reportRows [][]string, unacked int, err error) {
	decisions, err := st.OpenDecisions(ctx, 0, b.Decisions)
	if err != nil {
		return nil, 0, nil, 0, err
	}
	if openTotal, err = st.OpenDecisionCount(ctx, 0); err != nil {
		return nil, 0, nil, 0, err
	}
	decisionRows = make([][]string, 0, len(decisions))
	for _, dec := range decisions {
		decisionRows = append(decisionRows, []string{state.DecisionRef(dec.ID), state.TaskRef(dec.TaskID), Clip(dec.Question, b.TitleBytes)})
	}
	var reports []state.Report
	if b.Reports > 0 {
		if reports, err = st.Reports(ctx, state.ReportFilter{Unacked: true}, b.Reports); err != nil {
			return nil, 0, nil, 0, err
		}
	}
	if unacked, err = st.UnackedReportCount(ctx); err != nil {
		return nil, 0, nil, 0, err
	}
	reportRows = make([][]string, 0, len(reports))
	for _, rep := range reports {
		reportRows = append(reportRows, []string{state.ReportRef(rep.ID), state.ReportAttemptRef(rep.AttemptID), rep.Status, Clip(rep.Summary(), b.TitleBytes)})
	}
	return decisionRows, openTotal, reportRows, unacked, nil
}

type cells struct {
	attempt, report, answers string
	open                     int
}

func taskCells(ctx context.Context, st *state.Store, t state.Task, signals map[int64]state.Event, waits map[int64]state.Timer) (cells, error) {
	c := cells{attempt: "none", report: "none"}
	var err error
	if c.open, err = st.OpenDecisionCount(ctx, t.ID); err != nil {
		return c, err
	}
	if c.answers, err = st.AnswerNotes(ctx, t.ID); err != nil {
		return c, err
	}
	a, ok, err := st.LatestAttempt(ctx, t.ID)
	if err != nil {
		return c, err
	}
	if ok {
		c.attempt = state.AttemptRef(a.ID) + " " + a.Status
		if a.Live() && a.Account != "" {
			defaults, err := st.AccountDefaults(ctx)
			if err != nil {
				return c, err
			}
			if a.Account != cmp.Or(defaults.Named("", a.Harness), state.DefaultAccount) {
				c.attempt += " on " + a.Harness + " (" + a.Account + ")"
			}
		}
		e := signals[a.ID]
		cause, refused := state.Refusal(e)
		switch {
		case !a.Live():
		case refused:
			c.attempt += " refused: " + Clip(cause, 40)
		case e.Kind == "attempt.quiet", e.Kind == "attempt.idle":
			c.attempt += " quiet"
		case e.Kind == "attempt.limited":
			c.attempt += " limited"
			if hint := strings.TrimPrefix(e.Detail, state.AttemptRef(a.ID)+": "); hint != "" {
				c.attempt += ": " + Clip(hint, 40)
			}
		case e.Kind == "attempt.blocked":
			c.attempt += " blocked"
			if hint := strings.TrimPrefix(e.Detail, state.AttemptRef(a.ID)+": "); hint != "" {
				c.attempt += ": " + Clip(hint, 40)
			}
		}
	}
	if w, waiting := waits[t.ID]; waiting {
		c.attempt += " (waits until " + w.Due.Format(time.DateOnly) + ")"
	}
	f := state.ReportFilter{TaskID: t.ID}
	if ok {
		f = state.ReportFilter{AttemptID: a.ID}
	}
	rep, found, err := st.LatestReport(ctx, f)
	if err != nil {
		return c, err
	}
	if found {
		c.report = state.ReportRef(rep.ID) + " " + rep.Status
		note, err := st.HandNote(ctx, rep.ID)
		if err != nil {
			return c, err
		}
		c.report += note
	}
	return c, nil
}

func eventTable(events []state.Event) ([]string, [][]string) {
	fields := []string{"seq", "kind", "task"}
	ruled := slices.ContainsFunc(events, func(e state.Event) bool { return e.Rule != "" })
	if ruled {
		fields = append(fields, "rule")
	}
	rows := make([][]string, 0, len(events))
	for _, e := range events {
		task := ""
		if e.TaskID != 0 {
			task = state.TaskRef(e.TaskID)
		}
		row := []string{strconv.FormatInt(e.Seq, 10), e.Kind, task}
		if ruled {
			row = append(row, e.Rule)
		}
		rows = append(rows, row)
	}
	return fields, rows
}

func Short(ctx context.Context, st *state.Store, since int64, pane string, watch, managed bool, turn Turn, b Budget) (*toon.Doc, error) {
	cursor, err := st.LastEventSeq(ctx)
	if err != nil {
		return nil, err
	}
	if since < 0 || since > cursor {
		return nil, fmt.Errorf("%w: --since %d is not a cursor of this fleet (last %d); run `hand orient`", state.ErrInvalid, since, cursor)
	}
	parked, err := st.ParkedTasks(ctx)
	if err != nil {
		return nil, err
	}
	touched, touchedTotal, err := st.TouchedAfter(ctx, since, b.Active+offerCount(parked))
	if err != nil {
		return nil, err
	}
	events, eventsTotal, wakeTotal, err := st.NewestEventsAfter(ctx, since, state.WakeKinds, b.Changes)
	if err != nil {
		return nil, err
	}
	eventFields, eventRows := eventTable(events)
	wakes := 0
	for _, e := range events {
		if state.WakeEvent(e.Kind, e.Rule) {
			wakes++
		}
	}
	counts, err := st.CountTasks(ctx)
	if err != nil {
		return nil, err
	}
	signals, err := st.AttemptSignals(ctx)
	if err != nil {
		return nil, err
	}
	waits, err := st.Waits(ctx)
	if err != nil {
		return nil, err
	}
	changed := make([]state.Task, len(touched))
	for i, id := range touched {
		if changed[i], err = st.Task(ctx, id); err != nil {
			return nil, err
		}
	}
	work, offers := offersLast(changed, parked, b.Active)
	taskRows := make([][]string, 0, len(work)+len(offers))
	for _, t := range append(work, offers...) {
		c, err := taskCells(ctx, st, t, signals, waits)
		if err != nil {
			return nil, err
		}
		taskRows = append(taskRows, []string{state.TaskRef(t.ID), t.Project, Clip(t.Title, b.TitleBytes), t.Status, c.attempt, c.report, strconv.Itoa(c.open) + c.answers})
	}
	decisionRows, openTotal, reportRows, unacked, err := queues(ctx, st, b)
	if err != nil {
		return nil, err
	}
	closable, err := closableSection(ctx, st, b)
	if err != nil {
		return nil, err
	}
	unwatched, err := st.Unwatched(ctx, managed)
	if err != nil {
		return nil, err
	}
	unwatchedTotal := len(unwatched.Tasks)
	unwatched.Tasks = unwatched.Tasks[:min(unwatchedTotal, b.Active)]
	sup, hasSup, err := st.LatestSupervisor(ctx)
	if err != nil {
		return nil, err
	}
	you := ""
	if hasSup && pane != "" && sup.Status == state.AttemptRunning {
		you = "not the supervisor"
		if pane == sup.PaneID {
			you = state.SupervisorRef(sup.ID)
		}
	}
	limits, err := limitRows(ctx, st)
	if err != nil {
		return nil, err
	}
	kept, err := keptWarning(ctx, st)
	if err != nil {
		return nil, err
	}
	silent, err := silentWarning(ctx, st, turn.Build)
	if err != nil {
		return nil, err
	}
	sections := []*section{
		{"open_decisions", []string{"id", "task", "question"}, decisionRows, openTotal, "hand decision list --limit 500"},
		{"unacked_reports", []string{"id", "attempt", "status", "summary"}, reportRows, unacked, "hand report list --unacked --limit 500"},
		closable,
		{"changed", []string{"id", "project", "title", "status", "attempt", "report", "open_decisions"}, taskRows, touchedTotal, "hand orient"},
		{"events", eventFields, eventRows, eventsTotal, "hand orient"},
	}
	for {
		d := renderShort(since, cursor, you, turn, watch, counts, offerCount(parked), unwatched, unwatchedTotal, limits, kept, silent, sections, wakeTotal)
		if len(d.String()) < b.ShortBytes {
			return d, nil
		}
		if dropOffer(sections[3], len(work)) {
			continue
		}
		if events := sections[4]; len(events.rows) > wakes {
			events.rows = events.rows[:len(events.rows)-1]
		} else if !dropLast(sections[:4]) && !dropLast(sections[4:]) {
			return d, nil
		}
	}
}

func renderShort(since, cursor int64, you string, turn Turn, watch bool, counts map[string]int, offers int, unwatched state.Unwatched, unwatchedTotal int, limits [][]string, keptText, silent string, sections []*section, wakeTotal int) *toon.Doc {
	var d toon.Doc
	d.Field("since", strconv.FormatInt(since, 10))
	d.Field("cursor", strconv.FormatInt(cursor, 10))
	if you != "" {
		d.Field("you", you)
	}
	if h := turn.waits(); h != "" {
		d.Field("supervisor_waits", h)
	}
	if h := turn.hint(); h != "" {
		d.Field("turn_long", h)
	}
	if turn.Warn != "" {
		d.Field("turn_warn", turn.Warn)
	}
	if !watch {
		d.Field("watch", "missing")
	}
	d.Field("tasks", fmt.Sprintf("inbox=%d active=%d done=%d abandoned=%d",
		counts[state.StatusInbox], counts[state.StatusActive], counts[state.StatusDone], counts[state.StatusAbandoned]))
	offersField(&d, offers)
	if len(unwatched.Tasks) > 0 {
		refs := make([]string, len(unwatched.Tasks))
		for i, id := range unwatched.Tasks {
			refs[i] = state.TaskRef(id)
		}
		d.List("unwatched", refs)
		if len(refs) < unwatchedTotal {
			d.Field("unwatched_more", fmt.Sprintf("%d of %d shown; run `hand task list --status active --limit 500`", len(refs), unwatchedTotal))
		}
		d.Field("unwatched_idle", unwatched.IdleFor())
	}
	if len(limits) > 0 {
		d.Rows("limits", limitFields(limits), limits)
	}
	if turn.Share != "" {
		d.Field("share", turn.Share)
	}
	if keptText != "" {
		d.Field("kept", keptText)
	}
	if silent != "" {
		d.Field("unreachable", silent)
	}
	cut := false
	for _, s := range sections {
		if len(s.rows) > 0 {
			d.Rows(s.name, s.fields, s.rows)
		}
		if len(s.rows) < s.total {
			d.Field(s.name+"_more", fmt.Sprintf("%d of %d shown; run `%s`", len(s.rows), s.total, s.cmd))
			cut = cut || s.name != "events"
		}
	}
	kept := 0
	for _, r := range sections[len(sections)-1].rows {
		rule := ""
		if len(r) > 3 {
			rule = r[3]
		}
		if state.WakeEvent(r[1], rule) {
			kept++
		}
	}
	cut = cut || kept < wakeTotal
	if cut {
		d.Field("more", "rows were cut; run `hand orient`")
	}
	return &d
}

func moveWarning(ctx context.Context, st *state.Store, f state.Fleet, home string) string {
	from, to, pending, err := st.PendingMove(ctx)
	if err != nil {
		return "the pending move is unreadable: " + Clip(err.Error(), 200) + "; `hand fleet move` refuses until the `fleet.moving` event is fixed"
	}
	if pending {
		return "interrupted: the database names " + to + "; run `hand fleet move --yes " + toon.ShellQuote(to) + "` in " + toon.ShellQuote(from) + " or in " + toon.ShellQuote(to)
	}
	if f.Home == "" {
		return ""
	}
	same := filepath.Clean(f.Home) == filepath.Clean(home)
	if runtime.GOOS == "windows" {
		same = strings.EqualFold(filepath.Clean(f.Home), filepath.Clean(home))
	}
	if same {
		return ""
	}
	return "the database names " + f.Home + "; run `hand fleet adopt` here"
}

func inboxFolder(home string) string {
	u, err := inbox.Size(home)
	if err != nil || (u.Bytes <= folderBytes && u.Files <= folderFiles) {
		return ""
	}
	return inbox.Count(u.Files, u.Bytes)
}

func artifactWarning(home string) (string, string) {
	p, err := harness.LoadPolicy(home)
	if err != nil || (p.Retention.WarnSize == 0 && p.Retention.WarnDays == 0) {
		return "", ""
	}
	files, err := retention.Scan(home)
	if err != nil {
		return "could not check reports/ and shots/: " + Clip(err.Error(), 160), retention.GcCommand(p.Retention.WarnDays)
	}
	text := retention.Warning(files, time.Now(), p.Retention.WarnSize, p.Retention.WarnDays)
	return text, retention.GcCommand(p.Retention.WarnDays)
}

func keptWarning(ctx context.Context, st *state.Store) (string, error) {
	attempts, err := st.KeptAttempts(ctx)
	if err != nil || len(attempts) == 0 {
		return "", err
	}
	shown := attempts[:min(3, len(attempts))]
	parts := make([]string, len(shown))
	for i, a := range shown {
		parts[i] = state.AttemptRef(a.ID) + ": " + strings.ReplaceAll(Clip(a.Kept, 80), ";", ",")
	}
	if rest := len(attempts) - len(shown); rest > 0 {
		parts = append(parts, fmt.Sprintf("and %d more, see `hand attempt list --status stopped --limit 500`", rest))
	}
	noun := "worktrees"
	if len(attempts) == 1 {
		noun = "worktree"
	}
	return fmt.Sprintf("%d %s kept (%s)", len(attempts), noun, strings.Join(parts, "; ")), nil
}

func silentWarning(ctx context.Context, st *state.Store, build string) (string, error) {
	silent, err := st.SilentRunners(ctx)
	if err != nil || len(silent) == 0 {
		return "", err
	}
	shown := silent[:min(3, len(silent))]
	parts := make([]string, len(shown))
	for i, r := range shown {
		parts[i] = "runner " + r.Runner.Name
		if build != "" && r.Runner.OtherBuild(build) {
			parts[i] += " needs update,"
		}
		parts[i] += " since " + r.Runner.LastSeen
		if n := len(r.Live); n > 0 {
			parts[i] += ", " + strconv.Itoa(n) + " not ended"
		}
		if n := len(r.Orders); n > 0 {
			parts[i] += ", " + strconv.Itoa(n) + " held"
		}
	}
	text := strings.Join(parts, "; ")
	if rest := len(silent) - len(shown); rest > 0 {
		text += fmt.Sprintf("; and %d more", rest)
	}
	return text + " (see `hand runner list`)", nil
}

func parentCell(t state.Task) string {
	if t.ParentID == 0 {
		return ""
	}
	return state.TaskRef(t.ParentID)
}

func parkedCell(note string, parked bool, n int) string {
	switch {
	case !parked:
		return ""
	case note == "":
		return "yes"
	}
	return Clip(note, n)
}

func offersField(d *toon.Doc, n int) {
	if n > 0 {
		d.Field("offers", fmt.Sprintf("%d open; run `hand task list --status inbox --limit 500`", n))
	}
}

func offerCount(parked map[int64]string) int {
	n := 0
	for _, note := range parked {
		if note == state.OfferNote {
			n++
		}
	}
	return n
}

func offersLast(tasks []state.Task, parked map[int64]string, limit int) (work, offers []state.Task) {
	for _, t := range tasks {
		if parked[t.ID] == state.OfferNote {
			offers = append(offers, t)
		} else {
			work = append(work, t)
		}
	}
	work = work[:min(len(work), limit)]
	return work, offers[:min(len(offers), limit-len(work))]
}

func dropOffer(s *section, work int) bool {
	if len(s.rows) <= work {
		return false
	}
	s.rows = s.rows[:len(s.rows)-1]
	return true
}

func dropLast(sections []*section) bool {
	for i := len(sections) - 1; i >= 0; i-- {
		if s := sections[i]; len(s.rows) > 0 {
			s.rows = s.rows[:len(s.rows)-1]
			return true
		}
	}
	return false
}

func render(home string, f state.Fleet, move, supervisor, you string, turn Turn, watch, managed, resumable bool, counts map[string]int, offers int, cursor int64, unwatched state.Unwatched, unwatchedTotal int, timers *section, limits [][]string, folder, artifacts, kept, silent, gcCommand string, sections []*section, om *operatorMemory) *toon.Doc {
	var d toon.Doc
	d.Field("home", home)
	d.Field("fleet", f.Name+" ("+f.ID+")")
	if move != "" {
		d.Field("move", move)
	}
	d.Field("supervisor", supervisor)
	if you != "" {
		d.Field("you", you)
	}
	if h := turn.waits(); h != "" {
		d.Field("supervisor_waits", h)
	}
	if h := turn.hint(); h != "" {
		d.Field("turn_long", h)
	}
	if turn.Warn != "" {
		d.Field("turn_warn", turn.Warn)
	}
	watchState := "missing"
	if watch {
		watchState = "running"
	}
	d.Field("watch", watchState)
	d.Field("tasks", fmt.Sprintf("inbox=%d active=%d done=%d abandoned=%d",
		counts[state.StatusInbox], counts[state.StatusActive], counts[state.StatusDone], counts[state.StatusAbandoned]))
	offersField(&d, offers)
	d.Field("cursor", strconv.FormatInt(cursor, 10))
	if len(unwatched.Tasks) > 0 {
		refs := make([]string, len(unwatched.Tasks))
		for i, id := range unwatched.Tasks {
			refs[i] = state.TaskRef(id)
		}
		d.List("unwatched", refs)
		if len(refs) < unwatchedTotal {
			d.Field("unwatched_more", fmt.Sprintf("%d of %d shown; run `hand task list --status active --limit 500`", len(refs), unwatchedTotal))
		}
		d.Field("unwatched_idle", unwatched.IdleFor())
	}
	om.rules(&d)
	om.index(&d)
	if timers.total > 0 {
		timers.write(&d)
	}
	if len(limits) > 0 {
		d.Rows("limits", limitFields(limits), limits)
	}
	if turn.Share != "" {
		d.Field("share", turn.Share)
	}
	if folder != "" {
		d.Field("inbox_folder", folder)
	}
	if artifacts != "" {
		d.Field("artifacts", artifacts)
	}
	if kept != "" {
		d.Field("kept", kept)
	}
	if silent != "" {
		d.Field("unreachable", silent)
	}
	for _, s := range sections {
		s.write(&d)
	}
	help := []string{"Capture every new request first: `hand task add --goal TEXT PROJECT TITLE`",
		"Ask the operator only through `hand decision ask TASK QUESTION`"}
	if !managed {
		help = append(help, "Wait for workers without polling: `hand wait --after CURSOR` (needs `hand watch` running)")
	}
	if om.over() {
		help = append(help, "Operator memory is over budget: before dispatching, split it as the secondhand skill says; the operator approves the new core through `hand decision ask TASK QUESTION`")
	}
	if resumable {
		help = append(help, "Resume the supervisor: `hand supervisor resume`")
	}
	if !watch {
		help = append(help, "Start the watcher: `hand watch`")
	}
	if artifacts != "" {
		help = append(help, "Old reports and shots: ask the operator through the `secondhand-cleanup` skill, or list them with `"+gcCommand+"`")
	}
	if kept != "" {
		help = append(help, "`hand attempt show aN` for the reason; `hand attempt clean aN` when the work is saved elsewhere (it also deletes ignored files such as `.env`); ask with `hand decision ask` first when the reason names ignored files, and before `--discard`")
	}
	if folder != "" {
		help = append(help, "See what fills the inbox folder: `hand inbox size`")
	}
	d.Help(help...)
	return &d
}

func (s *section) write(d *toon.Doc) {
	if len(s.rows) > 0 || s.name != "closable" {
		d.Rows(s.name, s.fields, s.rows)
	}
	if len(s.rows) >= s.total {
		return
	}
	more := fmt.Sprintf("%d of %d shown", len(s.rows), s.total)
	if s.cmd != "" {
		more += "; run `" + s.cmd + "`"
	}
	d.Field(s.name+"_more", more)
}

func (om *operatorMemory) over() bool { return len(om.core.Lines) < om.core.Total }

func (om *operatorMemory) rules(d *toon.Doc) {
	if om.over() {
		largest := make([]string, len(om.core.Largest))
		for i, l := range om.core.Largest {
			largest[i] = fmt.Sprintf("%d=%d", l.N, l.Bytes)
		}
		d.Field("operator_memory_over", fmt.Sprintf("RULES ARE MISSING: %d of %d lines shown; before you act read all of %s, in ranges if your tool cuts it; %d bytes, budget %d; largest: %s; split it, see the secondhand skill", len(om.core.Lines), om.core.Total, om.path, om.core.Bytes, om.budget, strings.Join(largest, ", ")))
	}
	d.List("operator_memory", om.core.Lines)
}

func (om *operatorMemory) index(d *toon.Doc) {
	if om.topicTotal == 0 {
		return
	}
	if len(om.topics) > 0 {
		d.Rows("operator_topics", []string{"file", "bytes", "title"}, om.topics)
	}
	if len(om.topics) < om.topicTotal {
		d.Field("operator_topics_more", fmt.Sprintf("%d of %d shown; list memory/operator/", len(om.topics), om.topicTotal))
	}
}

func Clip(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(toon.Value(string(r))) <= n {
		return string(r)
	}
	for k := min(len(r), n); k > 0; k-- {
		cut := string(r[:k])
		if len(toon.Value(cut+"…")) > n {
			continue
		}
		if k < len(r) && r[k] != ' ' {
			if i := strings.LastIndexByte(cut, ' '); i > 0 {
				cut = cut[:i]
			}
		}
		return cut + "…"
	}
	return "…"
}

func limitFields(rows [][]string) []string {
	fields := []string{"harness", "provider", "since", "until", "stopped"}
	if len(rows) > 0 && len(rows[0]) > len(fields) {
		return slices.Insert(fields, 1, "account")
	}
	return fields
}

func limitRows(ctx context.Context, st *state.Store) ([][]string, error) {
	limits, err := st.Limits(ctx)
	if err != nil {
		return nil, err
	}
	named := slices.ContainsFunc(limits, func(l state.Limit) bool { return l.Account != "" })
	rows := make([][]string, 0, len(limits))
	for _, l := range limits {
		until := "reset unknown"
		if l.Known() {
			until = l.Until.UTC().Format(time.RFC3339)
		}
		row := []string{l.Harness, l.Provider, l.Since.UTC().Format(time.RFC3339), until, strings.Join(l.Stopped, " ")}
		if named {
			row = slices.Insert(row, 1, cmp.Or(l.Account, state.DefaultAccount))
		}
		rows = append(rows, row)
	}
	return rows, nil
}
