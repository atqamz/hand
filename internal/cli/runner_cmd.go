package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/buildstamp"
	"github.com/atqamz/hand/internal/fleet"
	runnerpkg "github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/sidecar"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
	"github.com/atqamz/hand/internal/transfer"
)

const (
	runnerLinkUsage = "usage: hand runner link; the link is a one-time credential, so it goes to stdout only: keep it out of logs, reports and chat"
	runnerJoinUsage = "usage: hand runner join [--name NAME] LINK|-; a - reads the link from the first line of stdin, and the confirmation from the next"
	runnerListUsage = "usage: hand runner list"

	runnerRemoveUsage = "usage: hand runner remove NAME [--yes]; without --yes it only says what would be lost"
)

const runnerWarning = "The host can make this machine do almost anything your user can do. The project list chooses where a worker starts; it does not confine it. Join only a host you trust as you would trust a shell on this machine."

var runnerCommands = map[string]handler{
	"link":    cmdRunnerLink,
	"list":    cmdRunnerList,
	"join":    cmdRunnerJoin,
	"run":     cmdRunnerRun,
	"project": cmdRunnerProject,
	"status":  cmdRunnerStatus,
	"remove":  cmdRunnerRemove,
}

var (
	runnerDial   runnerpkg.Dialer
	runnerReport time.Duration
)

var notRunnerName = regexp.MustCompile(`[^a-z0-9_-]+`)

func init() {
	commands["runner"] = func(r *runner, args []string) error {
		return sub(r, args, "runner", runnerCommands)
	}
	homeless["runner"] = true
}

func buildID() string {
	if c := commit(); buildstamp.Known(c) {
		return Version + "+" + c
	}
	return Version
}

func cmdRunnerLink(r *runner, args []string) error {
	set := flags("runner link")
	if err := set.Parse(args); err != nil {
		return helpOr(set, err, usageError{fmt.Sprintf("runner link: %v; %s", err, runnerLinkUsage)})
	}
	if set.NArg() > 0 {
		return usageError{runnerLinkUsage}
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	_ = st.Close()
	token, err := boardToken(r.home)
	if err != nil {
		return err
	}
	ctx := r.ctx()
	addr, err := boardAddr(ctx, r.root, r.fleet.ID, token)
	if err != nil {
		return err
	}
	api, cookie := "http://"+addr+"/"+r.fleet.ID+"/api/v1", "hand_board_"+r.fleet.ID
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var sess board.APISession
	if err := boardCall(ctx, http.MethodGet, api+"/session", cookie, token, "", nil, &sess); err != nil {
		return err
	}
	var link board.APIRunnerLink
	if err := boardCall(ctx, http.MethodPost, api+"/runners/link", cookie, token, sess.CSRF, nil, &link); err != nil {
		return err
	}
	var d toon.Doc
	d.Field("link", link.Link)
	d.Field("expires", link.ExpiresAt)
	return r.print(&d)
}

func cmdRunnerList(r *runner, args []string) error {
	set := flags("runner list")
	if err := set.Parse(args); err != nil {
		return helpOr(set, err, usageError{fmt.Sprintf("runner list: %v; %s", err, runnerListUsage)})
	}
	if set.NArg() > 0 {
		return usageError{runnerListUsage}
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	data, err := board.RunnersData(r.ctx(), st, buildID(), "")
	if err != nil {
		return err
	}
	var d toon.Doc
	d.Field("fleet", r.fleet.ID)
	rows := make([][]string, 0, len(data.Runners))
	for _, rn := range data.Runners {
		var note string
		switch {
		case rn.NeedsUpdate:
			note = "needs update: " + state.RunnerUpdate
			if rn.State == state.RunnerUnreachable {
				note += "; not heard since " + r.since(rn.LastSeen)
			}
		case rn.State == state.RunnerUnreachable:
			note = "unreachable since " + r.since(rn.LastSeen) + "; its attempts are not ended; `hand runner remove " + rn.Name + "` if it is not coming back"
		}
		rows = append(rows, []string{rn.Name, rn.State, rn.Version, rn.LastSeen, strconv.FormatInt(rn.Through, 10), strconv.Itoa(rn.OpenOrders), note})
	}
	d.Rows("runners", []string{"name", "state", "version", "last_seen", "through", "orders", "note"}, rows)
	if len(rows) == 0 {
		d.Help("pair a second machine: `hand runner link` here, then `hand runner join LINK` there")
	}
	return r.print(&d)
}

func cmdRunnerRemove(r *runner, args []string) error {
	set := flags("runner remove")
	yes := set.Bool("yes", false, "remove the runner; without it nothing changes")
	pos, err := parse(set, args, 1)
	if err != nil {
		return helpOr(set, err, usageError{fmt.Sprintf("runner remove: %v; %s", err, runnerRemoveUsage)})
	}
	if len(pos) != 1 {
		return usageError{runnerRemoveUsage}
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := r.ctx()
	rn, err := st.RunnerNamed(ctx, pos[0])
	if err != nil {
		return err
	}
	held, err := st.RunnerHoldings(ctx, rn.ID)
	if err != nil {
		return err
	}
	var d toon.Doc
	d.Field("runner", rn.Name)
	d.Field("state", rn.State)
	if rn.LastSeen != "" {
		d.Field("last_seen", rn.LastSeen)
	}
	rows := make([][]string, 0, len(held.Live)+len(held.Uncleaned))
	for _, a := range slices.Concat(held.Live, held.Uncleaned) {
		ends := "already " + a.Status
		switch a.Status {
		case state.AttemptRunning:
			ends = state.AttemptInterrupted
		case state.AttemptLaunching:
			ends = state.AttemptFailed
		}
		rows = append(rows, []string{state.AttemptRef(a.ID), state.TaskRef(a.TaskID), ends, a.Branch})
	}
	orders := make([][]string, 0, len(held.Orders))
	for _, o := range held.Orders {
		orders = append(orders, []string{state.OrderRef(o.ID), o.Kind, o.CreatedAt})
	}
	const lost = "the host cannot see that machine: a worktree, branch or unpushed commit there is not copied here and stays there, and a worker that is still running there keeps running"
	if !*yes {
		d.Rows("attempts", []string{"attempt", "task", "becomes", "branch_on_runner"}, rows)
		d.Rows("held_orders_dropped", []string{"order", "kind", "given"}, orders)
		waitingRows(&d, "files_not_arrived", held.Files)
		d.Field("work_on_that_machine", lost)
		d.Field("removed", "no")
		d.Help("remove it with `hand runner remove " + rn.Name + " --yes`; it cannot be undone, and the machine has to pair again")
		return r.print(&d)
	}
	_, ended, dropped, err := st.RemoveRunner(ctx, rn.ID)
	if err != nil {
		return err
	}
	for _, f := range held.Files {
		if err := transfer.Drop(r.home, path.Dir(f.Place), f.SHA256); err != nil {
			r.warn(fmt.Sprintf("the part of %s that had arrived is still there: %v", f.Place, err))
		}
	}
	refs := make([]string, 0, len(ended))
	for _, a := range ended {
		refs = append(refs, state.AttemptRef(a.ID)+" "+a.Status)
	}
	d.Field("removed", "yes")
	d.Field("attempts_ended", strconv.Itoa(len(ended)))
	if len(refs) > 0 {
		d.Field("ended", strings.Join(refs, ", "))
	}
	d.Field("orders_dropped", strconv.Itoa(dropped))
	waitingRows(&d, "files_lost", held.Files)
	d.Field("work_on_that_machine", lost)
	d.Help("a task with an ended attempt can start again here or on another runner; on that machine, `hand runner status` says why it was refused")
	return r.print(&d)
}

func defaultRunnerName() string {
	name := strings.Trim(notRunnerName.ReplaceAllString(strings.ToLower(hostName()), "-"), "-_")
	if len(name) > 40 {
		name = strings.Trim(name[:40], "-_")
	}
	if !state.ValidRunnerName(name) {
		return "runner"
	}
	return name
}

func cmdRunnerJoin(r *runner, args []string) error {
	set := flags("runner join")
	name := set.String("name", "", "the name this runner has on the host (default: this machine's host name)")
	pos, err := parse(set, args, 1)
	if err != nil {
		return helpOr(set, err, usageError{fmt.Sprintf("runner join: %v; %s", err, runnerJoinUsage)})
	}
	if len(pos) != 1 {
		return usageError{runnerJoinUsage}
	}
	in := bufio.NewReader(r.env.Stdin)
	text := pos[0]
	if text == "-" {
		line, err := in.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		text = line
	}
	link, err := runnerpkg.ParseLink(text)
	if err != nil {
		return usageError{err.Error() + "; " + runnerJoinUsage}
	}
	if *name == "" {
		*name = defaultRunnerName()
	}
	if !state.ValidRunnerName(*name) {
		return usageError{"runner join: a name is 1 to 40 lowercase letters, digits, dashes or underscores"}
	}
	root, err := fleet.Root(r.env.Getenv)
	if err != nil {
		return err
	}
	dir := runnerpkg.Dir(root, link.Fleet)
	if err := runnerpkg.CheckHost(dir, link.Host); err != nil {
		return err
	}
	fmt.Fprintf(r.env.Stderr, "%s\nPair this machine as runner %q with the host %s (fleet %s)?\nType yes to continue: ", runnerWarning, *name, link.Host, link.Fleet)
	answer, _ := in.ReadString('\n')
	if strings.TrimSpace(answer) != "yes" {
		return errors.New("not confirmed: nothing was paired")
	}
	dial := runnerDial
	if dial == nil {
		dial = runnerpkg.SidecarDialer(sidecar.Resolve(selfPath(), r.env.Getenv("PATH")))
	}
	g, err := runnerpkg.Join(r.ctx(), runnerpkg.JoinOptions{Link: link, Name: *name, Version: buildID(), Dir: dir, Dial: dial, Now: r.env.Now})
	if err != nil {
		return err
	}
	if err := runnerpkg.ClearLinkState(dir); err != nil {
		return err
	}
	var d toon.Doc
	d.Field("joined", g.Name)
	d.Field("host", g.Host)
	d.Field("fleet", g.Fleet)
	d.Field("fleet_name", g.FleetName)
	d.Field("grant", filepath.Join(dir, "grant.json"))
	return r.print(&d)
}
