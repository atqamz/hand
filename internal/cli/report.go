package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/gate"
	"github.com/atqamz/hand/internal/gitcfg"
	"github.com/atqamz/hand/internal/orient"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

var reportCommands = map[string]handler{
	"add":  cmdReportAdd,
	"show": cmdReportShow,
	"list": cmdReportList,
	"ack":  cmdReportAck,
}

func init() {
	commands["report"] = func(r *runner, args []string) error { return sub(r, args, "report", reportCommands) }
}

const reportMarker = "When you finish, report to Hand"

var worktreeName = regexp.MustCompile(`^t[0-9]+-a([0-9]+)$`)

const nextNote = "Add `--next supervisor|operator|task:tN|outside|none` to `report add` when you stop; Hand wakes the supervisor only when needed.\n" +
	"`--next outside --until TIME` (RFC 3339) wakes it then. When you keep working and a later step is the operator's, name it with `--status progress --next operator`; if you cannot go on without it, that is `stuck`.\n"

const bigOutputNote = "Read narrowly; send long command output to a file and search it. Report changed lines and evidence, not whole files or logs.\n"
const deliveryNote = "Before the first edit, name what you need to deliver and to prove the work, and test each with a call that changes nothing, such as `git push --dry-run`. If something only the operator can give is missing, report `stuck` now.\n"
const runNote = "Wrap full test suites, builds and browsers in `hand run`.\n"
const secretNote = "For secrets use `hand secret run`; if `waiting`, report `progress` or work on.\n"
const scriptNote = "Before driving a browser or command sequence step by step, run the script your brief names or one in the repo's `scripts/`, and fix it when it fails. Save steps that a later run will repeat as one script that checks the expected page or output, fails loudly and prints only a short status, never cookies or tokens: Playwright code as `async (page) => {...}`, which a browser tool's run-code runs in its logged-in browser, or shell for commands. Take hosts and accounts from arguments or the environment, never write them into it; a secret comes only from the environment or the tool's own login, never from an argument, and the script never saves or prints it. Commit it only if the brief allows commits; otherwise keep it beside your deliverable. Name each reusable script on its own `Reusable: <absolute path> — <one-line usage>` line in your report, or `Reusable: none`.\n"

func ReportFooter(exe string) string { return reportFooterFor(runtime.GOOS, exe) }

func reportFooterFor(goos, exe string) string {
	if goos == "windows" {
		return windowsFooterHead(exe) +
			deliveryNote +
			"Wait for CI, a review or any slow check inside one blocking foreground command, for example `gh pr checks URL --watch`. " +
			"Keep each call under the longest tool timeout of your harness (about 9 minutes) and issue it again until the wait is done. " +
			"Never end your turn to wait and never wait in a background shell, because ending a turn wakes the supervisor. " +
			"Apart from a milestone, write a report only when the work is done or you are stuck."
	}
	return unixFooterHead(exe) +
		deliveryNote +
		"Wait for CI, a review or any slow check inside one blocking foreground command, for example `gh pr checks URL --watch` or an `until ...; do sleep 30; done` loop in a single shell call. " +
		"Keep each call under the longest tool timeout of your harness (about 9 minutes) and issue it again until the wait is done. " +
		"Never end your turn to wait and never wait in a background shell, because ending a turn wakes the supervisor. " +
		"Apart from a milestone, write a report only when the work is done or you are stuck."
}

func windowsFooterHead(exe string) string {
	name := strings.TrimSuffix(filepath.Base(exe), ".exe")
	full := "If `" + name + "` is not on PATH, call it by its full path: `\"" + exe + "\" report add ...`, with `& ` in front in PowerShell.\n"
	return "\n\n---\n" + reportMarker + ". Write the report to a file outside the worktree, then run this in PowerShell or Git Bash:\n" +
		name + " report add --status done --file PATH\n" + full +
		"Use --status stuck instead if you cannot continue, or --status progress for a milestone. " +
		"Say what changed and list any commits. End with one line `Delivered: <link or absolute path>` for each thing you delivered: a PR, a merge request, a document, a file. Keep large machine files (`.obb`, `.pack`, `.apk`, `.aab`, bundles) out of the fleet's `reports/` and `shots/`: write their path and hash in the report instead, and keep that file outside your worktree: Hand removes a finished worktree, ignored files included. Hand reads your report, not your terminal.\n" +
		nextNote +
		bigOutputNote +
		scriptNote +
		runNote +
		secretNote +
		"Every temporary file, build output, log and download belongs in this attempt's scratch folder, which is `%TEMP%` (and `%TMP%`), not directly under `%USERPROFILE%`.\n"
}

func unixFooterHead(exe string) string {
	end := "HAND_REPORT_" + rand.Text()[:8]
	return "\n\n---\n" + reportMarker + " from inside this worktree, passing the report on stdin so no file is left in it:\n" +
		toon.ShellQuote(exe) + " report add --status done --file - <<'" + end + "'\n" +
		"YOUR REPORT\n" +
		end + "\n" +
		"Use --status stuck instead if you cannot continue, or --status progress for a milestone. " +
		"Say what changed and list any commits. End with one line `Delivered: <link or absolute path>` for each thing you delivered: a PR, a merge request, a document, a file. Keep large machine files (`.obb`, `.pack`, `.apk`, `.aab`, bundles) out of the fleet's `reports/` and `shots/`: write their path and hash in the report instead, and keep that file outside your worktree: Hand removes a finished worktree, ignored files included. Hand reads your report, not your terminal.\n" +
		nextNote +
		bigOutputNote +
		scriptNote +
		runNote +
		secretNote +
		"Every temporary file, build output, log and download belongs in this attempt's scratch folder, which is `$TMPDIR` (and `$GOTMPDIR`), not directly under `$HOME`.\n"
}

func (r *runner) inWorktree(ctx context.Context) bool {
	wd, err := r.getwd()
	if err != nil {
		return false
	}
	out, err := gitcfg.Toplevel(ctx, wd)
	if err != nil {
		return false
	}
	top := filepath.FromSlash(strings.TrimSpace(out))
	return worktreeName.MatchString(filepath.Base(top)) && filepath.Base(filepath.Dir(filepath.Dir(top))) == "worktrees"
}

func (r *runner) attemptHere(ctx context.Context) (int64, string, error) {
	wd, err := r.getwd()
	if err != nil {
		return 0, "", err
	}
	out, err := gitcfg.Toplevel(ctx, wd)
	if err != nil {
		return 0, "", fmt.Errorf("%w: %s is not inside a Hand worktree; pass --attempt", state.ErrInvalid, wd)
	}
	top := filepath.FromSlash(strings.TrimSpace(out))
	m := worktreeName.FindStringSubmatch(filepath.Base(top))
	id := filepath.Base(filepath.Dir(top))
	worktrees := filepath.Dir(filepath.Dir(top))
	if m == nil || !state.FleetID.MatchString(id) || filepath.Base(worktrees) != "worktrees" {
		return 0, "", fmt.Errorf("%w: %s is not a Hand worktree; pass --attempt", state.ErrInvalid, top)
	}
	root := filepath.Dir(worktrees)
	home, err := fleet.Home(root, id)
	if err != nil {
		return 0, "", fmt.Errorf("%w; pass --attempt", err)
	}
	if err := r.databaseAt(home); err != nil {
		var lost lostError
		if errors.As(err, &lost) {
			return 0, "", fmt.Errorf("%w: %s", state.ErrInvalid, lost.text)
		}
		return 0, "", fmt.Errorf("%w: no hand home at %s; pass --attempt", state.ErrInvalid, home)
	}
	if r.home != "" && r.home != home {
		return 0, "", fmt.Errorf("%w: this worktree belongs to the fleet at %s, not %s", state.ErrConflict, home, r.home)
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, "", err
	}
	r.home, r.root = home, root
	return n, top, nil
}

func cmdReportAdd(r *runner, args []string) error {
	fs := flags("report add")
	attempt := fs.String("attempt", "", "attempt id; default: the Hand worktree you are in")
	task := fs.String("task", "", "task id: the supervisor's own report on a task with no attempt; not with --attempt, never from a worker's worktree")
	status := fs.String("status", "", "progress, done or stuck")
	text := fs.String("text", "", "report text")
	file := fs.String("file", "", "file holding the report; - reads it from stdin")
	next := fs.String("next", "", "who acts after this turn: supervisor, operator, task:tN, outside or none; default: Hand wakes the supervisor as before")
	until := fs.String("until", "", "with --next outside: RFC 3339 time to wake the supervisor, 1m to 30d ahead")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if (*text == "") == (*file == "") {
		return usageError{"report add: give exactly one of --text or --file"}
	}
	body := *text
	if *file != "" {
		var err error
		if body, err = r.readText(*file, state.MaxReportBytes+1); err != nil {
			return err
		}
	}
	if err := gate.CheckReport(body); err != nil {
		return fmt.Errorf("%w: %s", state.ErrInvalid, err)
	}
	var untilAt time.Time
	if *until != "" {
		var err error
		if untilAt, err = time.Parse(time.RFC3339, *until); err != nil {
			return usageError{fmt.Sprintf("report add: --until %q is not an RFC 3339 time like YYYY-MM-DDTHH:MM:SSZ", *until)}
		}
	}
	ctx := context.Background()
	if *task != "" {
		if *next != "" || *until != "" {
			return usageError{"report add: --next and --until are for a worker's report, not --task"}
		}
		return r.addTaskReport(ctx, *task, *attempt, *status, body)
	}
	id, top, hereErr := r.attemptHere(ctx)
	if errors.Is(hereErr, state.ErrConflict) {
		return hereErr
	}
	switch {
	case *attempt != "":
		n, err := parseID("a", *attempt)
		if err != nil {
			return err
		}
		if hereErr == nil && n != id {
			return fmt.Errorf("%w: this worktree belongs to attempt %s, not %s", state.ErrConflict, state.AttemptRef(id), state.AttemptRef(n))
		}
		id = n
	case hereErr != nil:
		return hereErr
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	a, err := st.Attempt(ctx, id)
	if err != nil {
		return err
	}
	if top != "" {
		if real, err := filepath.EvalSymlinks(a.Worktree); err != nil || real != top {
			return fmt.Errorf("%w: %s is not the worktree of attempt %s", state.ErrConflict, top, state.AttemptRef(id))
		}
	}
	var to state.Attempt
	var why, note string
	target := state.NextTaskID(*next)
	if *status != state.ReportDone {
		target = 0
	}
	if target != 0 {
		if to, why, note, err = r.handCheck(ctx, st, state.Report{AttemptID: id, Status: *status, Body: body}, target); err != nil {
			return err
		}
	}
	files, err := r.keepNamedFiles(ctx, st, a, body)
	if err != nil {
		return err
	}
	var rep state.Report
	switch {
	case target != 0 && why == "" && untilAt.IsZero():
		rep, err = st.AddReportHanded(ctx, id, *status, body, *next, files...)
	case note != "":
		rep, err = st.AddReportNoted(ctx, id, *status, body, *next, note, files...)
	default:
		rep, err = st.AddReportNext(ctx, id, *status, body, *next, untilAt, files...)
	}
	if err != nil {
		return err
	}
	var d toon.Doc
	d.Field("report", state.ReportRef(rep.ID))
	d.Field("attempt", state.ReportAttemptRef(rep.AttemptID))
	d.Field("status", rep.Status)
	nextFields(&d, rep)
	switch {
	case *status == state.ReportProgress && state.NextTaskID(*next) != 0 && gate.HasFindings(body):
		d.Field("direct", "no: only a done report is sent")
	case target == 0:
	case why == "":
		d.Field("direct", "yes: Hand sends this report to "+state.AttemptRef(to.ID)+" and does not wake the supervisor for it")
	default:
		d.Field("direct", "no: "+why+"; the supervisor is woken")
	}
	namedFileRows(&d, files)
	r.fieldWarn(&d)
	return r.print(&d)
}

func nextFields(d *toon.Doc, rep state.Report) {
	if rep.Next != "" {
		d.Field("next", rep.Next)
	}
	if rep.UntilAt != "" {
		d.Field("until", rep.UntilAt)
	}
}

func (r *runner) addTaskReport(ctx context.Context, task, attempt, status, body string) error {
	if attempt != "" {
		return usageError{"report add: --task and --attempt are exclusive"}
	}
	id, err := parseID("t", task)
	if err != nil {
		return err
	}
	if r.inWorktree(ctx) {
		return fmt.Errorf("%w: a worker reports on its own attempt; --task is for the supervisor", state.ErrConflict)
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	rep, err := st.AddTaskReport(ctx, id, status, body)
	if err != nil {
		return err
	}
	var d toon.Doc
	d.Field("report", state.ReportRef(rep.ID))
	d.Field("task", state.TaskRef(rep.TaskID))
	d.Field("attempt", state.ReportAttemptRef(rep.AttemptID))
	d.Field("status", rep.Status)
	return r.print(&d)
}

func cmdReportShow(r *runner, args []string) error {
	fs := flags("report show")
	full := fs.Bool("full", false, "print the whole body, not its first 8 KB")
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	id, err := parseID("r", pos[0])
	if err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	rep, err := st.Report(context.Background(), id)
	if err != nil {
		return err
	}
	var d toon.Doc
	d.Field("report", state.ReportRef(rep.ID))
	d.Field("attempt", state.ReportAttemptRef(rep.AttemptID))
	d.Field("task", state.TaskRef(rep.TaskID))
	d.Field("status", rep.Status)
	nextFields(&d, rep)
	d.Field("created_at", rep.CreatedAt)
	if rep.AckedAt == "" {
		d.Field("acked", "no")
	} else {
		d.Field("acked", rep.AckedAt+" by "+rep.AckedBy)
	}
	body := rep.Body
	if !*full {
		body = elide(body, reportShowBytes, r.env.command()+" report show --full "+state.ReportRef(rep.ID))
	}
	d.Field("body", body)
	files, err := st.ReportFiles(context.Background(), id)
	if err != nil {
		return err
	}
	waitingRows(&d, "files_on_their_way", slices.DeleteFunc(files, func(f state.ReportFile) bool { return f.State != state.FileWaiting }))
	if rep.AckedAt == "" {
		d.Help("Acknowledge it once read: `hand report ack " + state.ReportRef(rep.ID) + "`")
	}
	return r.print(&d)
}

func cmdReportList(r *runner, args []string) error {
	fs := flags("report list")
	task := fs.String("task", "", "only this task's reports")
	attempt := fs.String("attempt", "", "only this attempt's reports")
	unacked := fs.Bool("unacked", false, "only reports not yet acknowledged")
	limit := fs.Int("limit", 20, "maximum rows")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	f := state.ReportFilter{Unacked: *unacked}
	if *task != "" {
		id, err := parseID("t", *task)
		if err != nil {
			return err
		}
		f.TaskID = id
	}
	if *attempt != "" {
		id, err := parseID("a", *attempt)
		if err != nil {
			return err
		}
		f.AttemptID = id
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	if f.TaskID != 0 {
		if err := st.NamedTask(context.Background(), f.TaskID); err != nil {
			return err
		}
	}
	reps, err := st.Reports(context.Background(), f, *limit)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(reps))
	for _, rep := range reps {
		acked := "no"
		if rep.AckedAt != "" {
			acked = "yes"
		}
		rows = append(rows, []string{state.ReportRef(rep.ID), state.ReportAttemptRef(rep.AttemptID), state.TaskRef(rep.TaskID), rep.Status, acked, orient.Clip(rep.Summary(), orient.DefaultBudget.TitleBytes)})
	}
	var d toon.Doc
	d.Rows("reports", []string{"id", "attempt", "task", "status", "acked", "summary"}, rows)
	d.Help(moreHint(len(rows), *limit)...)
	return r.print(&d)
}

func cmdReportAck(r *runner, args []string) error {
	fs := flags("report ack")
	by := fs.String("by", "supervisor", "who read the report")
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	id, err := parseID("r", pos[0])
	if err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	rep, err := st.AckReport(context.Background(), id, *by)
	if err != nil {
		return err
	}
	var d toon.Doc
	d.Field("report", state.ReportRef(rep.ID))
	d.Field("acked_by", rep.AckedBy)
	return r.print(&d)
}

func (r *runner) readText(file string, limit int64) (string, error) {
	src := r.env.Stdin
	if file != "-" {
		f, err := os.Open(file)
		if err != nil {
			return "", fmt.Errorf("%w: %v", state.ErrInvalid, err)
		}
		defer f.Close()
		src = f
	}
	b, err := io.ReadAll(io.LimitReader(src, limit))
	if err != nil {
		return "", fmt.Errorf("%w: %v", state.ErrInvalid, err)
	}
	return string(b), nil
}
