package cli

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/inbox"
	"github.com/atqamz/hand/internal/memory"
	"github.com/atqamz/hand/internal/retention"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

const gcUsage = "usage: hand gc --older-than DURATION [--yes] [SCOPE...]; DURATION is a number of days from 1d to 9999d, like 30d; a SCOPE is reports, shots or a path inside one, like reports/t12, and a SCOPE can also be memory/archive/handoffs, whose copies are listed once they are 30 days old or older than DURATION, whichever is longer; with no SCOPE the generated MCP configs in mcp-run/gen are also listed; flags come before scopes"

var gcFields = []string{"path", "files", "bytes", "oldest"}

func init() {
	commands["gc"] = cmdGC
}

func gcScope(arg string) (string, error) {
	if clean := path.Clean(filepath.ToSlash(arg)); clean == memory.HandoffArchive || strings.HasPrefix(clean, memory.HandoffArchive+"/") {
		return clean, nil
	}
	return retention.Scope(arg)
}

func cmdGC(r *runner, args []string) error {
	set := flags("gc")
	older := set.String("older-than", "", "list the files in reports/, shots/ and, with no scope, mcp-run/gen not modified for this many days, like 30d")
	yes := set.Bool("yes", false, "scan again and delete the files found; without it nothing is deleted")
	if err := set.Parse(args); err != nil {
		return helpOr(set, err, usageError{fmt.Sprintf("gc: %v", err)})
	}
	if *older == "" {
		return usageError{gcUsage}
	}
	age, ok := inbox.ParseAge(*older)
	if !ok {
		return usageError{fmt.Sprintf("gc: --older-than %q is not a number of days from 1d to 9999d, like 30d", *older)}
	}
	var scopes []string
	for _, arg := range set.Args() {
		if strings.HasPrefix(arg, "-") {
			return usageError{gcUsage}
		}
		s, err := gcScope(arg)
		if err != nil {
			return usageError{"gc: scope " + err.Error()}
		}
		scopes = append(scopes, s)
	}
	if err := r.needHome(); err != nil {
		return err
	}
	if *yes {
		unlock, ok, err := r.lock("gc", false)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: another hand gc is running for %s", state.ErrConflict, r.home)
		}
		defer unlock()
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	all, err := retention.Scan(r.home)
	if err != nil {
		return err
	}
	gen, err := mcpUnusedGenerated(r.ctx(), st, r.home)
	if err != nil {
		return err
	}
	all = append(all, gen...)
	now := r.env.Now()
	handoffs, err := retention.Handoffs(r.home)
	if err != nil {
		return err
	}
	found := retention.Within(append(retention.Older(all, now, age), retention.Older(handoffs, now, max(age, retention.HandoffAge))...), scopes)
	marks, err := retention.Marks(r.ctx(), st, r.home, found)
	if err != nil {
		return err
	}
	var inUse, delivered [][]string
	for _, f := range found {
		switch m, ok := marks[f.Path]; {
		case m.Keep:
			inUse = append(inUse, []string{f.Path, m.Reason})
		case ok:
			delivered = append(delivered, []string{f.Path, m.Reason})
		}
	}
	found = slices.DeleteFunc(found, func(f retention.File) bool { return marks[f.Path].Keep })
	var failed []retention.Failure
	var audit error
	if *yes {
		var removed []retention.File
		removed, failed = retention.Remove(r.home, found)
		if len(removed) > 0 {
			audit = st.GcRemoved(r.ctx(), inbox.Count(len(removed), retention.Bytes(removed))+" older than "+*older)
		}
		found = removed
	}
	var d toon.Doc
	d.Field("older_than", *older)
	d.Field("applied", strconv.FormatBool(*yes))
	rows := make([][]string, 0, len(found))
	for _, g := range retention.Groups(found) {
		rows = append(rows, []string{g.Path, strconv.Itoa(g.Files), strconv.FormatInt(g.Bytes, 10), g.Oldest.UTC().Format(time.DateOnly)})
	}
	if *yes {
		d.Rows("deleted", gcFields, rows)
	} else {
		d.Rows("candidates", gcFields, rows)
		if len(delivered) > 0 {
			d.Rows("delivered", []string{"path", "reason"}, delivered)
		}
	}
	d.Field("total_files", strconv.Itoa(len(found)))
	d.Field("total_bytes", strconv.FormatInt(retention.Bytes(found), 10))
	switch {
	case len(inUse) == 0:
	case *yes:
		d.Field("kept_in_use", strconv.Itoa(len(inUse)))
	default:
		d.Rows("in_use", []string{"path", "reason"}, inUse)
	}
	if len(failed) > 0 {
		frows := make([][]string, len(failed))
		for i, f := range failed {
			frows[i] = []string{f.Path, f.Err.Error()}
		}
		d.Rows("failed", []string{"path", "error"}, frows)
	}
	if !*yes && len(found) > 0 {
		again := "hand gc --older-than " + *older + " --yes"
		for _, s := range scopes {
			again += " " + toon.ShellWord(s)
		}
		d.Help("Delete with `" + again + "`, which scans again, or name a scope after the flags to delete part of them; briefs/ is never touched, and of memory/ only old handoff copies in " + memory.HandoffArchive + "/")
	}
	if err := r.print(&d); err != nil {
		return err
	}
	if audit != nil {
		return audit
	}
	if len(failed) > 0 {
		return fmt.Errorf("gc: %d file(s) could not be deleted; see failed", len(failed))
	}
	return nil
}
