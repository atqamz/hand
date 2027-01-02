package desktop_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

func withAttemptTranscript(f *fixture) *fixture {
	ad := f.attempt[fleetID]
	ad.ModelNote = "the transcript is the worker's own record"
	ad.Attempt.EndedAt = "2026-11-01T05:00:00Z"
	ad.Attempt.Continues = "a0"
	ad.Transcript = desktop.Transcript{Shown: true, Model: "worker transcript", Answered: "operator (desktop)",
		Turns: []desktop.Turn{
			{Role: "supervisor", Text: "Please fix the cookie.", At: "2026-11-01T04:41:00Z"},
			{Role: "worker", Text: "Working on it.", At: "2026-11-01T04:42:00Z", Queued: true},
			{Role: "tool", Text: "Read __init__.py", At: "2026-11-01T04:43:00Z"},
		}}
	f.attempt[fleetID] = ad
	return f
}

func withAnsweredDecision(f *fixture) *fixture {
	d := f.decision[fleetID]
	d.Body = "CI broke when luvus 0.15 changed the output of luvus session list.\n\n" + d.Body
	d.Decision.Status, d.Decision.Pill = "answered", "passing"
	d.Decision.Answer = "2. No, rename it\n\nthe old name is in the docs"
	d.Decision.AnsweredBy = "operator (desktop)"
	d.Decision.ClosedAt = "2026-11-01T05:00:00Z"
	f.decision[fleetID] = d
	return f
}

func attemptPageFixture(t *testing.T) *fixture {
	t.Helper()
	return withAttemptTranscript(viewFixture(t))
}

func answeredDecisionFixture(t *testing.T) *fixture {
	t.Helper()
	return withAnsweredDecision(choiceFixture(t))
}

func TestTheAttemptPageShowsItsFactsAndTranscript(t *testing.T) {
	f := attemptPageFixture(t)
	app := newApp(t, f)
	tt := newTesterAt(app, 1440, 900)
	started := time.Date(2026, 11, 1, 4, 40, 0, 0, time.UTC).Local().Format("Jan 2, 15:04")
	stopped := time.Date(2026, 11, 1, 5, 0, 0, 0, time.UTC).Local().Format("Jan 2, 15:04")
	app.OpenRef("a1")
	tt.Frame()
	mustText(t, tt, "Fleets / golden / t1 / a1", "claude sonnet low", "running",
		"the transcript is the worker's own record", "Reports", "Brief", "Transcript", "Timeline",
		"Details", "Harness", "Model", "sonnet", "Effort", "low", "Started", started,
		"Stopped", stopped, "Duration", "20m", "Answered by", "operator (desktop)",
		"Continues", "a0", "Branch", "hand/f00000000e0aa/t1-a1",
		"Please fix the cookie.", "Working on it.", "Read __init__.py", "worker transcript", "queued", "Delivered")
	branch, ok := tt.Find("hand/f00000000e0aa/t1-a1")
	if !ok {
		t.Fatal("no branch in the facts")
	}
	details, ok := tt.Find("Details")
	if !ok {
		t.Fatal("no Details aside")
	}
	if branch.X <= details.X {
		t.Errorf("the branch is at %v, not in the aside at %v", branch, details)
	}
	role, ok := tt.Find("worker")
	if !ok {
		t.Fatal("no turn role")
	}
	queued, ok := tt.Find("queued")
	if !ok || queued.Y-role.Y > 24 {
		t.Fatalf("the queued badge is at %v, not on the worker's turn at %v", queued, role)
	}
}

func TestTheAttemptPageKeepsTheTasksTwoColumns(t *testing.T) {
	f := attemptPageFixture(t)
	app := newApp(t, f)
	tt := newTesterAt(app, 1100, 900)
	app.OpenRef("a1")
	tt.Frame()
	reports, _ := tt.Find("Reports")
	details, _ := tt.Find("Details")
	if details.X != reports.X || details.Y >= reports.Y {
		t.Fatalf("reports at %v and details at %v, want one column with the aside after", reports, details)
	}
}

func TestTheAttemptBriefScrollsInsideItsFocusedBox(t *testing.T) {
	f := goldenFixture(t)
	short := f.attempt[fleetID]
	short.Brief = "a short brief"
	f.attempt[fleetID] = short
	shortApp := newApp(t, f)
	shortTT := newTesterAt(shortApp, 1100, 1600)
	shortApp.OpenRef("a1")
	shortTT.Frame()
	_, shortMax := desktop.ViewerScroll(shortApp)

	long := goldenFixture(t)
	ad := long.attempt[fleetID]
	ad.Brief = strings.Repeat("0123456789abcdef0123456789abcde\n", 512)
	long.attempt[fleetID] = ad
	app := newApp(t, long)
	tt := newTesterAt(app, 1100, 1600)
	app.OpenRef("a1")
	tt.Frame()
	if _, max := desktop.ViewerScroll(app); max-shortMax > 400 {
		t.Fatalf("a 16 KiB brief scrolled the page to %v, up from %v for a short one", max, shortMax)
	}
	brief, ok := tt.Find("The brief")
	if !ok {
		t.Fatal("the brief box is not a focus stop")
	}
	for range 12 {
		if tt.Focused("The brief") && !tt.Focused("The page") {
			break
		}
		tt.Key(0, ui.KeyTab)
	}
	if tt.Focused("The page") || !tt.Focused("The brief") {
		t.Fatal("Tab never reached the brief box itself")
	}
	tt.Scroll(brief.X+8, brief.Y+8, 0, 240)
	tt.Frame()
	if y, _ := desktop.ViewerScroll(app); y != 0 {
		t.Fatalf("a wheel over the brief moved the page to %v", y)
	}
}

func TestTheDecisionPageShowsItsOptionsAndNote(t *testing.T) {
	f := choiceFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenRef("d1")
	tt.Frame()
	mustText(t, tt, "Fleets / golden / t1 / d1", "Keep the old cookie name?", "open", "d1",
		"Yes, keep it", "No, rename it", "Recommended",
		"reproducible builds; we bump it by hand", "patch fixes arrive by themselves",
		"Note", "Send answer", "for Fix login")
	mustNotText(t, tt, "Your answer")
}

func TestTheDecisionPageAnswersWithItsNumberKeys(t *testing.T) {
	f := choiceFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenRef("d1")
	tt.Frame()
	tt.Key(0, ui.Key2)
	tt.Frame()
	if app.AnswerChoice != "2. No, rename it" {
		t.Fatalf("2 picked %q", app.AnswerChoice)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if f.count("answer:d1") != 1 || f.choice != "2. No, rename it" {
		t.Fatalf("Enter sent %d answers, choice %q", f.count("answer:d1"), f.choice)
	}
	mustText(t, tt, "answered", "Your answer", "No, rename it", "Answered by operator (desktop)")
	mustNotText(t, tt, "Send answer")
}

func TestTheDecisionPagePicksItsLetterKeys(t *testing.T) {
	f := choiceFixture(t)
	d := f.decision[fleetID]
	d.Options[0].Key, d.Options[0].Value = "A", "A. Yes, keep it"
	d.Options[1].Key, d.Options[1].Value = "B", "B. No, rename it"
	f.decision[fleetID] = d
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenRef("d1")
	tt.Frame()
	tt.Key(0, ui.KeyA)
	tt.Frame()
	if app.AnswerChoice != "A. Yes, keep it" {
		t.Fatalf("A picked %q", app.AnswerChoice)
	}
	tt.Key(ui.Shift, ui.KeyB)
	tt.Frame()
	if app.AnswerChoice != "B. No, rename it" {
		t.Fatalf("Shift+B picked %q", app.AnswerChoice)
	}
}

func TestAnAnsweredDecisionOffersNoActions(t *testing.T) {
	f := answeredDecisionFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenRef("d1")
	tt.Frame()
	mustText(t, tt, "answered", "Your answer", "No, rename it", "the old name is in the docs",
		"note by operator (desktop)", "CI broke when luvus 0.15 changed the output")
	mustNotText(t, tt, "Send answer")
	mustNotText(t, tt, "Add a note (optional)")
	tt.Key(0, ui.Key1)
	tt.Frame()
	if app.AnswerChoice != "" {
		t.Fatalf("a number key picked %q on an answered decision", app.AnswerChoice)
	}
	click(t, tt, "Yes, keep it")
	tt.Frame()
	if app.AnswerChoice != "" || f.count("answer:d1") != 0 {
		t.Fatalf("clicking an answered option picked %q and sent %d answers",
			app.AnswerChoice, f.count("answer:d1"))
	}
}

func TestAnAnsweredDecisionWithNoNoteSaysWhoAndWhen(t *testing.T) {
	f := choiceFixture(t)
	d := f.decision[fleetID]
	d.Decision.Status, d.Decision.Pill = "answered", "passing"
	d.Decision.Answer = "1. Yes, keep it"
	d.Decision.AnsweredBy = "operator (desktop)"
	d.Decision.ClosedAt = "2026-11-01T05:00:00Z"
	f.decision[fleetID] = d
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenRef("d1")
	tt.Frame()
	mustText(t, tt, "Your answer", "Yes, keep it", "Answered by operator (desktop)")
	mustNotText(t, tt, "Send answer")
}

func TestAnAnsweredMergeApprovalMarksOnlyTheOptionsOwnLine(t *testing.T) {
	for answer, picked := range map[string]bool{
		"1. Yes, keep it":            true,
		"1. not yet":                 false,
		"1) not yet":                 false,
		"1.\nnot yet":                false,
		"1. Yes, keep it\r\n":        true,
		"1. Yes, keep it\n\nnot yet": false,
	} {
		f := choiceFixture(t)
		d := f.decision[fleetID]
		d.Decision.Status, d.Decision.Pill = "answered", "passing"
		d.Decision.PR = &desktop.PR{URL: "https://github.com/acme/app/pull/7", Commit: "1a2b3c4", Checks: "green", Approve: "1", NoteBelow: strings.Contains(answer, "\n\nnot yet")}
		d.Decision.Answer = answer
		f.decision[fleetID] = d
		app := newApp(t, f)
		tt := newTester(app)
		app.OpenRef("d1")
		tt.Frame()
		if picked {
			mustText(t, tt, "Your answer")
			continue
		}
		mustNotText(t, tt, "Your answer")
		mustText(t, tt, strings.TrimSpace(answer))
	}
}

func TestATappedOptionSendsItsValueUnchanged(t *testing.T) {
	const value = "1. **Merge** #7\u00a0– land\u202fit \"now\""
	f := choiceFixture(t)
	d := f.decision[fleetID]
	d.Options[0].Label, d.Options[0].Value = strings.TrimPrefix(value, "1. "), value
	f.decision[fleetID] = d
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenRef("d1")
	tt.Frame()
	tt.Key(0, ui.Key1)
	tt.Key(0, ui.KeyEnter)
	if f.choice != value {
		t.Fatalf("sent %q, want %q", f.choice, value)
	}
}

func TestARefusedDecisionAnswerShowsTheToastAndKeepsTheForm(t *testing.T) {
	f := choiceFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenRef("d1")
	tt.Frame()
	click(t, tt, "Yes, keep it")
	f.action = &desktop.APIError{Status: 409, Code: "conflict", Message: "decision d1 is answered"}
	click(t, tt, "Send answer")
	tt.Frame()
	mustText(t, tt, "The action did not go through", "decision d1 is answered", "Yes, keep it", "Send answer")
	if app.Screen != desktop.DecisionScreen || app.Ref != "d1" {
		t.Fatalf("the refusal left %v %q", app.Screen, app.Ref)
	}
	if app.AnswerChoice != "1. Yes, keep it" {
		t.Fatalf("the refusal dropped the pick %q", app.AnswerChoice)
	}
	if n := f.count("answer:d1"); n != 1 {
		t.Fatalf("the answer was posted %d times", n)
	}
	mustNotText(t, tt, "One answer")
}

func TestAnUnreadDecisionAnswerSaysSoAndThePageCatchesUp(t *testing.T) {
	f := choiceFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	app.OpenRef("d1")
	tt.Frame()
	click(t, tt, "Yes, keep it")
	f.action = &desktop.AppliedUnread{Err: errors.New("the board's /decision/d1/answer data: unexpected end of JSON input")}
	d := f.decision[fleetID]
	d.Decision.Status, d.Decision.Pill = "answered", "passing"
	d.Decision.Answer = "1. Yes, keep it"
	d.Decision.AnsweredBy = "operator (desktop)"
	d.Decision.ClosedAt = "2026-11-01T05:00:00Z"
	f.decision[fleetID] = d
	click(t, tt, "Send answer")
	tt.Frame()
	mustText(t, tt, "The answer could not be read", "the card refreshes itself", "Your answer", "Yes, keep it")
	mustNotText(t, tt, "The action did not go through")
	mustNotText(t, tt, "unexpected end of JSON input")
	mustNotText(t, tt, "Send answer")
}

func TestAReportOpensItsTaskAtItsCard(t *testing.T) {
	f := viewFixture(t)
	app := newApp(t, f)
	tt := newTesterAt(app, 2248, 900)
	app.OpenRef("t1")
	tt.Frame()
	if y, _ := desktop.ViewerScroll(app); y != 0 {
		t.Fatalf("the task page starts at %v", y)
	}
	tt.Scroll(400, 400, 0, 320)
	tt.Frame()
	click(t, tt, "open report r3")
	tt.Frame()
	if app.Screen != desktop.TaskScreen || app.Ref != "t1" || desktop.PageReport(app) != "r3" {
		t.Fatalf("the report opened %v %q at %q, want the task t1 at r3",
			app.Screen, app.Ref, desktop.PageReport(app))
	}
	if got := f.count("report:r3"); got != 0 {
		t.Fatalf("the window read the report %d times, want the card the task holds", got)
	}
	if target := desktop.ScrollTarget(app); target != "" {
		t.Fatalf("the scroll target %q was not consumed by the card", target)
	}
	card, ok := tt.Find("report r3")
	if !ok {
		t.Fatal("no r3 card")
	}
	if card.Y < 70 || card.Y+card.H > 900 {
		t.Fatalf("the r3 card is at %v, outside the viewer's body", card)
	}
	if y, _ := desktop.ViewerScroll(app); y <= 0 {
		t.Fatalf("the page did not scroll to the card: y=%v", y)
	}
	mustText(t, tt, "Halfway there")
}

func TestAReportInNeedsOpensItsTaskAtItsCard(t *testing.T) {
	f := viewFixture(t)
	delete(f.report, fleetID)
	app := newApp(t, f)
	app.Task, app.Attempt = desktop.TaskDetail{}, desktop.AttemptDetail{}
	tt := newTesterAt(app, 2248, 900)
	click(t, tt, "Chat")
	click(t, tt, "Cookie fixed")
	click(t, tt, "Open r1")
	if app.Screen != desktop.TaskScreen || app.Ref != "t1" || desktop.PageReport(app) != "r1" {
		t.Fatalf("the report opened %v %q at %q, want the task t1 at r1",
			app.Screen, app.Ref, desktop.PageReport(app))
	}
	if got := f.count("report:r1"); got != 0 {
		t.Fatalf("the window read the report %d times, want the Needs item", got)
	}
	card, ok := tt.Find("report r1")
	if !ok {
		t.Fatal("no r1 card")
	}
	if card.Y < 70 || card.Y+card.H > 900 {
		t.Fatalf("the r1 card is at %v, outside the viewer's body", card)
	}
}

func manyReportFixture(t *testing.T) *fixture {
	t.Helper()
	f := viewFixture(t)
	td := f.task[fleetID]
	reports := make([]desktop.Report, 0, 55)
	for i := 1; i <= 55; i++ {
		reports = append(reports, desktop.Report{
			Ref: fmt.Sprintf("r%d", i), Task: "t1", Attempt: "a1", Status: "done",
			Summary:   fmt.Sprintf("Report %d", i),
			Body:      fmt.Sprintf("Report %d\n\nbody %d", i, i),
			CreatedAt: "2026-11-01T04:40:00Z",
		})
	}
	td.Reports = reports
	td.Unread = nil
	td.MoreReports = true
	f.task[fleetID] = td
	return f
}

func TestAReportInUnreadOutsideTheWindowLandsOnItsCard(t *testing.T) {
	f := manyReportFixture(t)
	td := f.task[fleetID]
	td.Unread = []desktop.Report{{
		Ref: "r99", Task: "t1", Attempt: "a1", Status: "progress",
		Summary:   "Older than the window",
		Body:      "Older than the window\n\nstill unread",
		CreatedAt: "2026-10-01T04:40:00Z",
	}}
	f.task[fleetID] = td
	app := newApp(t, f)
	tt := newTesterAt(app, 1100, 900)
	app.OpenRef("t1")
	tt.Frame()
	app.OpenRef("r99")
	tt.Frame()
	if app.Screen != desktop.TaskScreen || app.Ref != "t1" || desktop.PageReport(app) != "r99" {
		t.Fatalf("the report opened %v %q at %q, want the task t1 at r99",
			app.Screen, app.Ref, desktop.PageReport(app))
	}
	if got := f.count("report:r99"); got != 0 {
		t.Fatalf("the window read the report %d times, want the unread card", got)
	}
	card, ok := tt.Find("report r99")
	if !ok {
		t.Fatal("no r99 card")
	}
	if card.Y < 70 || card.Y+card.H > 900 {
		t.Fatalf("the r99 card is at %v, outside the viewer's body", card)
	}
	if y, _ := desktop.ViewerScroll(app); y <= 0 {
		t.Fatalf("the page did not scroll to the card: y=%v", y)
	}
}

func TestAReportThatArrivesInAPollScrollsToItsCard(t *testing.T) {
	f := manyReportFixture(t)
	st := f.status[fleetID]
	st.Needs.Items = append(st.Needs.Items, desktop.Need{
		Kind: "report", Ref: "r99", Word: "REPORT", Tone: "neutral", Task: "t1",
		Report: "r99", Title: "Late report", Status: "done", CreatedAt: "2026-10-01T04:40:00Z",
	})
	st.Needs.Waiting = len(st.Needs.Items)
	f.status[fleetID] = st
	app := newApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	app.StartRefresh()
	tt := newTesterAt(app, 1100, 900)
	app.OpenRef("r99")
	tt.Frame()
	if app.Screen != desktop.TaskScreen || app.Ref != "t1" || desktop.PageReport(app) != "r99" {
		t.Fatalf("the report opened %v %q at %q, want the task t1 at r99",
			app.Screen, app.Ref, desktop.PageReport(app))
	}
	if _, ok := tt.Find("report r99"); ok {
		t.Fatal("the card is drawn before the report arrived")
	}
	if target := desktop.ScrollTarget(app); target != "r99" {
		t.Fatalf("the scroll target is %q, want r99 held for the card", target)
	}
	td := f.task[fleetID]
	td.Unread = append(td.Unread, desktop.Report{
		Ref: "r99", Task: "t1", Attempt: "a1", Status: "done",
		Summary:   "Late report",
		Body:      "Late report\n\narrived in the poll",
		CreatedAt: "2026-10-01T04:40:00Z",
	})
	f.task[fleetID] = td
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	card, ok := tt.Find("report r99")
	if !ok {
		t.Fatal("no r99 card after the poll")
	}
	if card.Y < 70 || card.Y+card.H > 900 {
		t.Fatalf("the r99 card is at %v, outside the viewer's body", card)
	}
	if y, _ := desktop.ViewerScroll(app); y <= 0 {
		t.Fatalf("the poll did not scroll to the card: y=%v", y)
	}
	if target := desktop.ScrollTarget(app); target != "" {
		t.Fatalf("the scroll target %q was not consumed by the card", target)
	}
}

func ackedElsewhere(f *fixture) {
	td := f.task[fleetID]
	td.Unread = nil
	f.task[fleetID] = td
	f.report[fleetID] = desktop.ReportDetail{
		Task: td.Task,
		Report: desktop.Report{
			Ref: "r99", Task: "t1", Attempt: "a1", Status: "done",
			Summary:   "Older than the window",
			Body:      "Older than the window\n\nstill unread",
			CreatedAt: "2026-10-01T04:40:00Z",
			AckedAt:   "2026-11-01T05:00:00Z", AckedBy: "operator (desktop)",
		},
	}
}

func TestAPollRefreshesAPageReportAckedElsewhere(t *testing.T) {
	f := manyReportFixture(t)
	td := f.task[fleetID]
	td.Unread = []desktop.Report{{
		Ref: "r99", Task: "t1", Attempt: "a1", Status: "progress",
		Summary:   "Older than the window",
		Body:      "Older than the window\n\nstill unread",
		CreatedAt: "2026-10-01T04:40:00Z",
	}}
	f.task[fleetID] = td
	app := newApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	app.StartRefresh()
	tt := newTesterAt(app, 1100, 900)
	app.OpenRef("t1")
	tt.Frame()
	app.OpenRef("r99")
	tt.Frame()
	mustText(t, tt, "Mark read r99")
	ackedElsewhere(f)
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	mustText(t, tt, "read by operator (desktop)")
	mustNotText(t, tt, "Mark read r99")
	if got := f.count("report:r99"); got != 1 {
		t.Fatalf("the window read the acknowledged report %d times, want 1", got)
	}
}

func TestBackRefreshesAPageReportAckedElsewhere(t *testing.T) {
	f := manyReportFixture(t)
	td := f.task[fleetID]
	td.Unread = []desktop.Report{{
		Ref: "r99", Task: "t1", Attempt: "a1", Status: "progress",
		Summary:   "Older than the window",
		Body:      "Older than the window\n\nstill unread",
		CreatedAt: "2026-10-01T04:40:00Z",
	}}
	f.task[fleetID] = td
	app := newApp(t, f)
	tt := newTesterAt(app, 1100, 900)
	app.OpenRef("t1")
	tt.Frame()
	app.OpenRef("r99")
	tt.Frame()
	app.OpenRef("a1")
	ackedElsewhere(f)
	app.Back()
	tt.Frame()
	mustText(t, tt, "read by operator (desktop)")
	mustNotText(t, tt, "Mark read r99")
	if got := f.count("report:r99"); got != 1 {
		t.Fatalf("the window read the acknowledged report %d times, want 1", got)
	}
}

func TestAReportFromTheAttemptSnapshotReadsItsAckOnFirstLoad(t *testing.T) {
	f := manyReportFixture(t)
	ad := f.attempt[fleetID]
	ad.Reports = []desktop.Report{{
		Ref: "r99", Task: "t1", Attempt: "a1", Status: "progress",
		Summary:   "Older than the window",
		Body:      "Older than the window\n\nstill unread",
		CreatedAt: "2026-10-01T04:40:00Z",
	}}
	f.attempt[fleetID] = ad
	ackedElsewhere(f)
	app := newApp(t, f)
	tt := newTesterAt(app, 1100, 900)
	app.OpenRef("a1")
	tt.Frame()
	app.OpenRef("r99")
	tt.Frame()
	if app.Screen != desktop.TaskScreen || app.Ref != "t1" || desktop.PageReport(app) != "r99" {
		t.Fatalf("the report opened %v %q at %q, want the task t1 at r99",
			app.Screen, app.Ref, desktop.PageReport(app))
	}
	mustText(t, tt, "read by operator (desktop)")
	mustNotText(t, tt, "Mark read r99")
	if got := f.count("report:r99"); got != 1 {
		t.Fatalf("the window read the acknowledged report %d times, want 1", got)
	}
}

type ackDuringReportRead struct {
	desktop.ReadModel
	app  *desktop.App
	read bool
}

func (m *ackDuringReportRead) Report(ctx context.Context, fleet, ref string) (desktop.ReportDetail, error) {
	d, err := m.ReadModel.Report(ctx, fleet, ref)
	if err != nil || m.read {
		return d, err
	}
	m.read = true
	m.app.Ack(ref)
	return d, nil
}

type failingReportRead struct {
	desktop.ReadModel
	fails int
	reads int
}

func (m *failingReportRead) Report(ctx context.Context, fleet, ref string) (desktop.ReportDetail, error) {
	m.reads++
	if m.fails > 0 {
		m.fails--
		return desktop.ReportDetail{}, errors.New("the board did not answer")
	}
	return m.ReadModel.Report(ctx, fleet, ref)
}

type notModifiedPoll struct {
	desktop.ReadModel
}

func (m *notModifiedPoll) Poll(ctx context.Context, fleet string, screen desktop.Screen, ref string, since desktop.PollCursors) (desktop.Poll, error) {
	p, err := m.ReadModel.Poll(ctx, fleet, screen, ref, since)
	p.ScreenFresh, p.ScreenRead = false, true
	return p, err
}

type notModifiedOncePoll struct {
	desktop.ReadModel
	quiet int
}

func (m *notModifiedOncePoll) Poll(ctx context.Context, fleet string, screen desktop.Screen, ref string, since desktop.PollCursors) (desktop.Poll, error) {
	p, err := m.ReadModel.Poll(ctx, fleet, screen, ref, since)
	if m.quiet > 0 {
		m.quiet--
		p.ScreenFresh, p.ScreenRead = false, true
	}
	return p, err
}

type screenErrorPoll struct {
	desktop.ReadModel
	fails int
	skips int
}

func (m *screenErrorPoll) Poll(ctx context.Context, fleet string, screen desktop.Screen, ref string, since desktop.PollCursors) (desktop.Poll, error) {
	p, err := m.ReadModel.Poll(ctx, fleet, screen, ref, since)
	if since.Screen.Skip {
		m.skips++
		p.ScreenFresh, p.ScreenRead, p.ScreenCursor, p.ScreenErr = false, false, "", nil
		return p, err
	}
	if m.fails > 0 {
		m.fails--
		p.ScreenFresh, p.ScreenRead, p.ScreenCursor, p.ScreenErr = false, false, "", errors.New("the board did not answer")
		return p, nil
	}
	p.ScreenFresh, p.ScreenRead = false, true
	return p, err
}

func reportPageApp(t *testing.T, model desktop.ReadModel) *desktop.App {
	t.Helper()
	app := newDesktop(func() (desktop.ReadModel, error) { return model, nil })
	draftDir(t, app)
	app.Boot()
	if app.Err != "" {
		t.Fatalf("boot: %s", app.Err)
	}
	return app
}

func TestAnAckDuringThePageReadKeepsTheAckedCard(t *testing.T) {
	f := manyReportFixture(t)
	td := f.task[fleetID]
	ad := f.attempt[fleetID]
	ad.Reports = []desktop.Report{{
		Ref: "r99", Task: "t1", Attempt: "a1", Status: "progress",
		Summary:   "Older than the window",
		Body:      "Older than the window\n\nstill unread",
		CreatedAt: "2026-10-01T04:40:00Z",
	}}
	f.attempt[fleetID] = ad
	f.report[fleetID] = desktop.ReportDetail{Task: td.Task, Report: ad.Reports[0]}
	model := &ackDuringReportRead{ReadModel: f}
	app := reportPageApp(t, model)
	model.app = app
	tt := newTesterAt(app, 1100, 900)
	app.OpenRef("a1")
	tt.Frame()
	app.OpenRef("r99")
	tt.Frame()
	if got := f.count("report:r99"); got != 1 {
		t.Fatalf("the window read the report %d times, want 1", got)
	}
	if got := f.count("ack:r99"); got != 1 {
		t.Fatalf("the ack landed %d times during the read, want 1", got)
	}
	mustText(t, tt, "read by operator (desktop)")
	mustNotText(t, tt, "Mark read r99")
}

func TestAFailedPageReadKeepsTheCardAndRetries(t *testing.T) {
	f := manyReportFixture(t)
	td := f.task[fleetID]
	ad := f.attempt[fleetID]
	ad.Reports = []desktop.Report{{
		Ref: "r99", Task: "t1", Attempt: "a1", Status: "progress",
		Summary:   "Still unread",
		Body:      "Still unread\n\nfrom the attempt",
		CreatedAt: "2026-10-01T04:40:00Z",
	}}
	f.attempt[fleetID] = ad
	f.report[fleetID] = desktop.ReportDetail{
		Task: td.Task,
		Report: desktop.Report{
			Ref: "r99", Task: "t1", Attempt: "a1", Status: "done",
			Summary:   "Read after the retry",
			Body:      "Read after the retry\n\nfrom the board",
			CreatedAt: "2026-11-02T04:40:00Z",
		},
	}
	model := &failingReportRead{ReadModel: f, fails: 1}
	app := reportPageApp(t, model)
	tt := newTesterAt(app, 1100, 900)
	app.OpenRef("a1")
	tt.Frame()
	app.OpenRef("r99")
	tt.Frame()
	if model.reads != 1 {
		t.Fatalf("the window read the report %d times, want 1", model.reads)
	}
	if _, ok := tt.Find("report r99"); !ok {
		t.Fatal("no r99 card after the failed read")
	}
	if !tt.HasText("from the attempt") {
		t.Fatalf("the card dropped the target: %q", tt.Texts())
	}
	app.Retry()
	tt.Frame()
	if model.reads != 2 {
		t.Fatalf("Retry read the report %d times in all, want 2", model.reads)
	}
	if !tt.HasText("from the board") || tt.HasText("from the attempt") {
		t.Fatalf("the card did not take the read's report: %q", tt.Texts())
	}
	app.Retry()
	tt.Frame()
	if model.reads != 2 {
		t.Fatalf("the window read the report %d times after it had its answer", model.reads)
	}
}

func retriedPageReportFixture(t *testing.T) *fixture {
	t.Helper()
	f := manyReportFixture(t)
	td := f.task[fleetID]
	ad := f.attempt[fleetID]
	ad.Reports = []desktop.Report{{
		Ref: "r99", Task: "t1", Attempt: "a1", Status: "progress",
		Summary:   "Still unread",
		Body:      "Still unread\n\nfrom the attempt",
		CreatedAt: "2026-10-01T04:40:00Z",
	}}
	f.attempt[fleetID] = ad
	f.report[fleetID] = desktop.ReportDetail{
		Task: td.Task,
		Report: desktop.Report{
			Ref: "r99", Task: "t1", Attempt: "a1", Status: "done",
			Summary:   "Read after the retry",
			Body:      "Read after the retry\n\nfrom the board",
			CreatedAt: "2026-11-02T04:40:00Z",
			AckedAt:   "2026-11-01T05:00:00Z", AckedBy: "operator (desktop)",
		},
	}
	return f
}

func TestA304PollRetriesAFailedPageRead(t *testing.T) {
	f := retriedPageReportFixture(t)
	model := &failingReportRead{ReadModel: &notModifiedPoll{ReadModel: f}, fails: 1}
	app := reportPageApp(t, model)
	clock := newFakeClock()
	app.Clock = clock
	tt := newTesterAt(app, 1100, 900)
	app.OpenRef("a1")
	tt.Frame()
	app.OpenRef("r99")
	tt.Frame()
	if model.reads != 1 {
		t.Fatalf("the window read the report %d times before the poll, want 1", model.reads)
	}
	mustText(t, tt, "from the attempt", "Mark read r99")
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	if model.reads != 2 {
		t.Fatalf("the 304 poll read the report %d times in all, want 2", model.reads)
	}
	mustText(t, tt, "from the board", "read by operator (desktop)")
	mustNotText(t, tt, "Mark read r99")
	for range 3 {
		clock.Advance(desktop.FocusedRefresh)
		tt.Frame()
	}
	if model.reads != 2 {
		t.Fatalf("a quiet board read the report %d times after the retry, want 2", model.reads)
	}
}

func TestAFailingPageReadBacksOffOn304PollsUntilItSucceeds(t *testing.T) {
	f := retriedPageReportFixture(t)
	model := &failingReportRead{ReadModel: &notModifiedPoll{ReadModel: f}, fails: 100}
	app := reportPageApp(t, model)
	clock := newFakeClock()
	app.Clock, app.Now = clock, clock.Now
	tt := newTesterAt(app, 1100, 900)
	readAt := func(polls int) []int {
		var at []int
		for poll := 1; poll <= polls; poll++ {
			before := model.reads
			clock.Advance(desktop.FocusedRefresh)
			tt.Frame()
			if model.reads != before {
				at = append(at, poll)
			}
		}
		return at
	}
	app.OpenRef("a1")
	tt.Frame()
	app.OpenRef("r99")
	tt.Frame()
	app.StartRefresh()
	if got, want := readAt(16), []int{1, 3, 7, 15}; !slices.Equal(got, want) {
		t.Fatalf("a failing report was read on the 304 polls %v, want %v", got, want)
	}
	mustText(t, tt, "from the attempt", "Mark read r99")
	app.CloseViewer()
	app.OpenRef("a1")
	tt.Frame()
	app.OpenRef("r99")
	tt.Frame()
	if got, want := readAt(2), []int{1}; !slices.Equal(got, want) {
		t.Fatalf("a page opened since was read on the 304 polls %v, want %v", got, want)
	}
	model.fails = 0
	if got, want := readAt(8), []int{1}; !slices.Equal(got, want) {
		t.Fatalf("after the fault ended the report was read on the 304 polls %v, want %v", got, want)
	}
	mustText(t, tt, "from the board", "read by operator (desktop)")
	mustNotText(t, tt, "Mark read r99")
}

func TestRetryAfterAFailed304RetryReadsTheReportAgain(t *testing.T) {
	f := retriedPageReportFixture(t)
	model := &failingReportRead{ReadModel: &notModifiedPoll{ReadModel: f}, fails: 2}
	app := reportPageApp(t, model)
	clock := newFakeClock()
	app.Clock = clock
	tt := newTesterAt(app, 1100, 900)
	app.OpenRef("a1")
	tt.Frame()
	app.OpenRef("r99")
	tt.Frame()
	if model.reads != 1 {
		t.Fatalf("the window read the report %d times before the poll, want 1", model.reads)
	}
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	if model.reads != 2 {
		t.Fatalf("the 304 poll read the report %d times in all, want 2", model.reads)
	}
	mustText(t, tt, "from the attempt", "Mark read r99")
	app.Retry()
	tt.Frame()
	if model.reads != 3 {
		t.Fatalf("Retry after the failed 304 read the report %d times in all, want 3", model.reads)
	}
	mustText(t, tt, "from the board", "read by operator (desktop)")
	mustNotText(t, tt, "Mark read r99")
}

func TestAFreshPollAfterAFailed304RetryReadsTheReportAgain(t *testing.T) {
	f := retriedPageReportFixture(t)
	model := &failingReportRead{ReadModel: &notModifiedOncePoll{ReadModel: f, quiet: 1}, fails: 2}
	app := reportPageApp(t, model)
	clock := newFakeClock()
	app.Clock = clock
	tt := newTesterAt(app, 1100, 900)
	app.OpenRef("a1")
	tt.Frame()
	app.OpenRef("r99")
	tt.Frame()
	if model.reads != 1 {
		t.Fatalf("the window read the report %d times before the poll, want 1", model.reads)
	}
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	if model.reads != 2 {
		t.Fatalf("the 304 poll read the report %d times in all, want 2", model.reads)
	}
	mustText(t, tt, "from the attempt", "Mark read r99")
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	if model.reads != 3 {
		t.Fatalf("a fresh poll after the failed 304 retry read the report %d times in all, want 3", model.reads)
	}
	mustText(t, tt, "from the board", "read by operator (desktop)")
	mustNotText(t, tt, "Mark read r99")
}

func TestAPollErrorOrASkippedPollDoesNotSpendThe304Retry(t *testing.T) {
	f := retriedPageReportFixture(t)
	poll := &screenErrorPoll{ReadModel: f, fails: 1}
	model := &failingReportRead{ReadModel: poll, fails: 1}
	app := reportPageApp(t, model)
	clock := newFakeClock()
	app.Clock, app.Now = clock, clock.Now
	tt := newTesterAt(app, 1100, 900)
	app.OpenRef("a1")
	tt.Frame()
	app.OpenRef("r99")
	tt.Frame()
	if model.reads != 1 {
		t.Fatalf("the window read the report %d times before the poll, want 1", model.reads)
	}
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	if model.reads != 1 {
		t.Fatalf("a failed poll read the report %d times in all, want 1", model.reads)
	}
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	if model.reads != 1 {
		t.Fatalf("a skipped poll read the report %d times in all, want 1", model.reads)
	}
	if poll.skips != 1 {
		t.Fatalf("the poll skipped the screen read %d times, want 1", poll.skips)
	}
	mustText(t, tt, "from the attempt", "Mark read r99")
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	if model.reads != 2 {
		t.Fatalf("the 304 poll after a failed and a skipped one read the report %d times in all, want 2", model.reads)
	}
	mustText(t, tt, "from the board", "read by operator (desktop)")
	mustNotText(t, tt, "Mark read r99")
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	if model.reads != 2 {
		t.Fatalf("a fresh poll read the report %d times after it had its answer, want 2", model.reads)
	}
}

func TestAReportLinkReadsItsTaskWhenNoPageHoldsIt(t *testing.T) {
	f := goldenFixture(t)
	st := f.status[fleetID]
	kept := st.Needs.Items[:0:0]
	for _, n := range st.Needs.Items {
		if n.Report == "" {
			kept = append(kept, n)
		}
	}
	st.Needs.Items = kept
	st.Needs.Waiting = len(kept)
	f.status[fleetID] = st
	app := newApp(t, f)
	if err := app.OpenLink("handboard://open/" + fleetID + "/task/t1#r1"); err != nil {
		t.Fatal(err)
	}
	if got := f.count("report:r1"); got != 1 {
		t.Fatalf("the window read the report %d times, want 1", got)
	}
	if app.Screen != desktop.TaskScreen || app.Ref != "t1" {
		t.Fatalf("the link opened %v %q, want the task at r1's card", app.Screen, app.Ref)
	}
}

func TestThePollStaysAtItsIntervalWhileAPageIsOpen(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	app.StartRefresh()
	app.OpenRef("a1")
	if got := clock.delay(); got != desktop.FocusedRefresh {
		t.Fatalf("the open attempt polls every %v, want %v", got, desktop.FocusedRefresh)
	}
	clock.Advance(desktop.FocusedRefresh)
	if f.pollScreen != desktop.AttemptScreen || f.pollRef != "a1" {
		t.Fatalf("the poll asked for %v %q, want the attempt", f.pollScreen, f.pollRef)
	}
	app.OpenRef("d1")
	if got := clock.delay(); got != desktop.FocusedRefresh {
		t.Fatalf("the open decision polls every %v, want %v", got, desktop.FocusedRefresh)
	}
	clock.Advance(desktop.FocusedRefresh)
	if f.pollScreen != desktop.DecisionScreen || f.pollRef != "d1" {
		t.Fatalf("the poll asked for %v %q, want the decision", f.pollScreen, f.pollRef)
	}
}

func TestAnOpenAttemptPageFollowsItsTranscript(t *testing.T) {
	f := attemptPageFixture(t)
	app := newApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	app.StartRefresh()
	tt := newTesterAt(app, 2248, 700)
	app.OpenRef("a1")
	tt.Frame()
	mustText(t, tt, "Please fix the cookie.")
	button, ok := tt.Find("open report r1")
	if !ok {
		t.Fatal("no report link")
	}
	tt.Press(button.X+button.W/2, button.Y+button.H/2)
	tt.Release(button.X+button.W/2+60, button.Y+button.H/2)
	tt.Frame()
	if !tt.Focused("open report r1") {
		t.Fatal("the report link did not take the focus")
	}
	tt.Scroll(400, 300, 0, 240)
	tt.Frame()
	before, max := desktop.ViewerScroll(app)
	if max == 0 || before == 0 {
		t.Fatalf("the attempt page does not scroll: y=%v max=%v", before, max)
	}
	ad := f.attempt[fleetID]
	ad.Transcript.Turns = append(append([]desktop.Turn(nil), ad.Transcript.Turns...),
		desktop.Turn{Role: "worker", Text: "A new line from the worker.", At: "2026-11-01T04:43:00Z"})
	f.attempt[fleetID] = ad
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	mustText(t, tt, "A new line from the worker.")
	if after, _ := desktop.ViewerScroll(app); after != before {
		t.Errorf("the live repaint moved the page from %v to %v", before, after)
	}
	if !tt.Focused("open report r1") {
		t.Fatal("the live repaint dropped the focus")
	}
}

func TestAnOpenDecisionPageFollowsItsAnswer(t *testing.T) {
	f := choiceFixture(t)
	app := newApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	app.StartRefresh()
	tt := newTesterAt(app, 1100, 420)
	app.OpenRef("d1")
	tt.Frame()
	tt.Key(0, ui.Key1)
	tt.Frame()
	click(t, tt, "Note")
	tt.Type("half a note")
	if app.AnswerNote != "half a note" || app.AnswerChoice != "1. Yes, keep it" {
		t.Fatalf("note %q pick %q", app.AnswerNote, app.AnswerChoice)
	}
	tt.Scroll(400, 250, 0, 120)
	tt.Frame()
	before, max := desktop.ViewerScroll(app)
	if max == 0 || before == 0 {
		t.Fatalf("the decision page does not scroll: y=%v max=%v", before, max)
	}
	d := f.decision[fleetID]
	d.Options[1].Note = "a newer consequence"
	d.Body = "The docs keep the old cookie name.\n\n1. Yes, keep it\n2. No, rename it"
	f.decision[fleetID] = d
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	mustText(t, tt, "a newer consequence", "The docs keep the old cookie name.")
	if app.AnswerNote != "half a note" {
		t.Fatalf("the live repaint changed the typed note to %q", app.AnswerNote)
	}
	if !tt.Focused("Note") {
		t.Fatal("the live repaint dropped the focus")
	}
	if after, _ := desktop.ViewerScroll(app); after != before {
		t.Errorf("the live repaint moved the page from %v to %v", before, after)
	}
}

func TestAnOpenDecisionPageTurnsAnsweredOnAPoll(t *testing.T) {
	f := choiceFixture(t)
	app := newApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	app.StartRefresh()
	tt := newTesterAt(app, 2248, 900)
	app.OpenRef("d1")
	tt.Frame()
	mustText(t, tt, "Send answer")
	d := f.decision[fleetID]
	d.Decision.Status, d.Decision.Pill = "answered", "passing"
	d.Decision.Answer = "2. No, rename it\n\nthe old name is in the docs"
	d.Decision.AnsweredBy = "operator (desktop)"
	d.Decision.ClosedAt = "2026-11-01T05:00:00Z"
	f.decision[fleetID] = d
	clock.Advance(desktop.FocusedRefresh)
	tt.Frame()
	mustText(t, tt, "Your answer", "No, rename it", "the old name is in the docs",
		"note by operator (desktop)")
	mustNotText(t, tt, "Send answer")
}

func TestTheAttemptAndDecisionPagesShowControlCharacters(t *testing.T) {
	f := attemptPageFixture(t)
	ad := f.attempt[fleetID]
	ad.ModelNote = "note\u202Ehere"
	ad.Attempt.Reason = "reason\u202Ehere"
	ad.Attempt.EndedAt = "not\u202Ea time"
	ad.Transcript.Answered = "operator\u202Eanswered"
	ad.Transcript.Turns[0].Text = "turn\u202Etext"
	ad.Events[0].Detail = "event\u202Etext"
	f.attempt[fleetID] = ad
	d := f.decision[fleetID]
	d.Decision.Headline = "decide\u202Enow"
	d.Options[0].Label = "label\u202Eone"
	d.Options[0].Note = "note\u202Eone"
	d.Decision.Status, d.Decision.Pill = "answered", "passing"
	d.Decision.Answer = "2. No, rename it\n\nreply\u202Ehere"
	d.Decision.AnsweredBy = "operator\u202Eby"
	d.Decision.ClosedAt = "2026-11-01T05:00:00Z"
	f.decision[fleetID] = d
	app := newApp(t, f)
	tt := newTesterAt(app, 1440, 900)
	app.OpenRef("a1")
	tt.Frame()
	mustText(t, tt, "noteU+202Ehere", "reasonU+202Ehere", "notU+202Ea time",
		"operatorU+202Eanswered", "turnU+202Etext", "eventU+202Etext")
	mustNotText(t, tt, "turn\u202Etext")
	app.OpenRef("d1")
	tt.Frame()
	mustText(t, tt, "decideU+202Enow", "labelU+202Eone", "noteU+202Eone",
		"replyU+202Ehere", "note by operatorU+202Eby")
	mustNotText(t, tt, "label\u202Eone")
	mustNotText(t, tt, "reply\u202Ehere")
}
