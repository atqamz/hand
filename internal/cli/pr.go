package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/forge"
	"github.com/atqamz/hand/internal/gate"
	"github.com/atqamz/hand/internal/gitcfg"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

var prCommands = map[string]handler{
	"check": cmdPRCheck,
}

func init() {
	commands["pr"] = func(r *runner, args []string) error { return sub(r, args, "pr", prCommands) }
}

type prCheck struct {
	head   string
	listed string
	task   int64
	gate.Result
}

func cmdPRCheck(r *runner, args []string) error {
	pos, err := parse(flags("pr check"), args, 1)
	if err != nil {
		return err
	}
	ref, err := forge.Parse(pos[0])
	if err != nil {
		return fmt.Errorf("%w: %s", state.ErrInvalid, err)
	}
	if ref.Tool != "gh" {
		return fmt.Errorf("%w: pr check reads GitHub pull requests only", state.ErrInvalid)
	}
	ctx := context.Background()
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	c, err := r.checkPR(ctx, st, ref)
	if err != nil {
		return err
	}
	failed, fail := c.Failed()
	result, rule, report := "pass", "none", "none"
	if fail {
		result, rule = "fail", failed.Rule
	}
	if c.Review != 0 {
		report = state.ReportRef(c.Review)
	}
	detail := fmt.Sprintf("%s %s %s rule=%s report=%s list=%s", ref.URL, c.head, result, rule, report, c.listed)
	if err := st.NotePRCheck(ctx, c.task, detail); err != nil {
		return err
	}
	var doc toon.Doc
	doc.Field("pr", ref.URL)
	doc.Field("head", c.head)
	rows := make([][]string, len(c.Rows))
	for i, row := range c.Rows {
		word := "ok"
		if !row.OK {
			word = "fail"
		}
		rows[i] = []string{row.Rule, word, row.Detail}
	}
	doc.Rows("rules", []string{"rule", "result", "detail"}, rows)
	doc.Field("result", result)
	if !fail {
		doc.Field("merge", ref.MergeCommand(c.head))
		doc.Help("Hand does not merge; run the merge line above")
	}
	if err := r.print(&doc); err != nil {
		return err
	}
	if fail {
		return holdError{failed.Rule + ": " + failed.Detail}
	}
	return nil
}

func (r *runner) checkPR(ctx context.Context, st *state.Store, ref forge.Ref) (prCheck, error) {
	c := prCheck{head: "unknown", listed: "none"}
	stop := func(rule string, err error) (prCheck, error) {
		c.Rows = []gate.Row{{Rule: rule, Detail: err.Error()}}
		return c, nil
	}
	reports, err := st.PRReports(ctx, ref.Number)
	if err != nil {
		return c, err
	}
	c.task = newestTask(gate.AuthorTasks(ref, reports, nil))
	list, err := r.gateList(ctx, st, ref)
	if list.Hash != "" {
		c.listed = list.Hash
	}
	if err != nil {
		return stop(gate.RuleList, err)
	}
	pr, err := forge.ReadPR(ctx, ref, r.env.Getenv("PATH"))
	if err != nil {
		return stop(gate.RuleRead, fmt.Errorf("cannot read %s: %w", ref.URL, err))
	}
	c.head = pr.Head
	if reports, err = st.PRReports(ctx, ref.Number); err != nil {
		return c, err
	}
	onBranch, err := st.TasksOnBranch(ctx, pr.Branch)
	if err != nil {
		return c, err
	}
	facts := gate.Facts{PR: pr, Reports: reports, AuthorTasks: gate.AuthorTasks(ref, reports, onBranch), Title: func(id int64) string {
		t, _ := st.Task(ctx, id)
		return t.Title
	}}
	c.task = newestTask(facts.AuthorTasks)
	d, found, err := st.NewestPRDecision(ctx, ref.URL)
	if err != nil {
		return c, err
	}
	switch {
	case !found:
		facts.Approval = fmt.Errorf("%s is by %q and no decision asks about it; ask with `hand decision ask --pr %s --approve-option N tN`", ref.URL, pr.Author, ref.URL)
	default:
		if facts.Approval = approves(d); facts.Approval == nil && d.PR.Head != pr.Head {
			facts.Approval = fmt.Errorf("%s approved %s, head is now %s", state.DecisionRef(d.ID), d.PR.Short(), state.ShortHead(pr.Head))
		}
		if c.task == 0 {
			c.task = d.TaskID
		}
	}
	c.Result = gate.Evaluate(ref, list, facts)
	return c, nil
}

func newestTask(tasks map[int64]bool) int64 {
	if len(tasks) == 0 {
		return 0
	}
	return slices.Max(slices.Collect(maps.Keys(tasks)))
}

func (r *runner) gateList(ctx context.Context, st *state.Store, ref forge.Ref) (gate.List, error) {
	projects, err := st.Projects(ctx)
	if err != nil {
		return gate.List{}, err
	}
	var names []string
	for _, p := range projects {
		out, err := gitcfg.Run(ctx, p.Repo, "remote", "-v")
		if err != nil {
			continue
		}
		if slices.ContainsFunc(strings.Split(out, "\n"), func(line string) bool {
			f := strings.Fields(line)
			return len(f) > 1 && remoteIs(f[1], ref)
		}) {
			names = append(names, p.Name)
		}
	}
	switch len(names) {
	case 1:
	case 0:
		return gate.List{}, fmt.Errorf("no project of this fleet has a git remote for %s/%s", ref.Host, ref.Repo)
	default:
		return gate.List{}, fmt.Errorf("the projects %s all have a git remote for %s/%s, so the list is not known", strings.Join(names, ", "), ref.Host, ref.Repo)
	}
	name := filepath.Join(r.home, "gates", names[0]+".txt")
	data, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return gate.List{}, fmt.Errorf("no gate list at %s; write it with a line such as `check [CI] Gate`", name)
	}
	if err != nil {
		return gate.List{}, fmt.Errorf("cannot read %s: %w", name, err)
	}
	list, err := gate.ParseList(data)
	if err != nil {
		return list, fmt.Errorf("%s %w", name, err)
	}
	return list, nil
}

func remoteIs(remote string, ref forge.Ref) bool {
	host, path, ok := "", "", false
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil {
			return false
		}
		host, path, ok = u.Hostname(), u.Path, true
	} else if host, path, ok = strings.Cut(remote, ":"); ok {
		_, after, at := strings.Cut(host, "@")
		if at {
			host = after
		}
	}
	want, _, _ := strings.Cut(ref.Host, ":")
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	return ok && strings.EqualFold(host, want) && strings.EqualFold(path, ref.Repo)
}
