package desktop_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop"
)

const gcTitle = "reports/ and shots/ hold 2.1 GB, over the 1 GB limit"

func (f *fixture) GC(ctx context.Context, id, age string) (desktop.GC, error) {
	f.note("gc")
	if f.gcGate != nil {
		f.gcEntered <- struct{}{}
		<-f.gcGate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gc, f.gcErr
}

func (f *fixture) GCRemove(ctx context.Context, id string, req desktop.GCRequest) (desktop.GCRemoved, error) {
	f.note("gc:remove")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gcLog = append(f.gcLog, req)
	if f.gcConflict {
		f.gcConflict = false
		f.gc.Digest = "after"
		return desktop.GCRemoved{}, &desktop.APIError{Status: 409, Code: "conflict", Message: "the files changed since the list was made; nothing was deleted, list them again"}
	}
	if f.gcUnread {
		f.gcUnread = false
		f.gc.Groups, f.gc.TotalFiles, f.gc.TotalBytes = nil, 0, 0
		return desktop.GCRemoved{}, &desktop.AppliedUnread{Err: errors.New("unexpected end of JSON input")}
	}
	out := desktop.GCRemoved{OlderThan: req.OlderThan, Receipt: "Deleted files"}
	var kept []desktop.GCGroup
	for _, g := range f.gc.Groups {
		if slices.Contains(req.Groups, g.Path) {
			out.Groups = append(out.Groups, desktop.GCDone{Path: g.Path, Files: g.Files, Bytes: g.Bytes})
			out.RemovedFiles += g.Files
			out.RemovedBytes += g.Bytes
			continue
		}
		kept = append(kept, g)
	}
	f.gc.Groups = kept
	f.gc.TotalFiles -= out.RemovedFiles
	f.gc.TotalBytes -= out.RemovedBytes
	st := f.status[fleetID]
	var items []desktop.Need
	for _, n := range st.Needs.Items {
		if n.Kind != "artifacts" {
			items = append(items, n)
		}
	}
	st.Needs.Items, st.Needs.Waiting = items, len(items)
	f.status[fleetID] = st
	return out, nil
}

func gcFixture(t *testing.T) *fixture {
	t.Helper()
	f := withItems(t, desktop.Need{Kind: "artifacts", Title: gcTitle, Word: "OLD FILES", Tone: "neutral"})
	f.features = []string{"gc"}
	f.gc = desktop.GC{
		OlderThan:  "30d",
		TotalFiles: 14,
		TotalBytes: 1500 << 20,
		Digest:     "before",
		Groups: []desktop.GCGroup{
			{Path: "reports/t12", Files: 6, Bytes: 900 << 20, Oldest: "2026-08-02T09:00:00Z", Task: "t12", TaskStatus: "done"},
			{Path: "shots/t12", Files: 5, Bytes: 400 << 20, Oldest: "2026-08-02T09:05:00Z", Task: "t12", TaskStatus: "done"},
			{Path: "reports/t31", Files: 3, Bytes: 200 << 20, Oldest: "2026-09-01T10:00:00Z", Task: "t31", TaskStatus: "active", InUse: true, Reason: "active task"},
		},
	}
	return f
}

func TestOldFilesTicketDeletesOnlyWhatIsTickedAfterAConfirmation(t *testing.T) {
	for _, dark := range []bool{false, true} {
		f := gcFixture(t)
		app := newApp(t, f)
		tt := darkTester(app, dark)
		mustText(t, tt, "Delete 11 files (1300.0 MiB)", "in use: active task", "Ask the supervisor", "14 files (1500.0 MiB) in 3 groups")
		mustNotText(t, tt, "hand gc --older-than 30d")
		click(t, tt, "Delete 11 files (1300.0 MiB)")
		tt.Frame()
		mustText(t, tt, "Delete 11 files (1300.0 MiB) from 2 groups older than 30d? This cannot be undone.")
		if len(f.gcLog) != 0 {
			t.Fatalf("the confirm step sent a delete: %+v", f.gcLog)
		}
		click(t, tt, "Delete now")
		tt.Frame()
		want := []desktop.GCRequest{{OlderThan: "30d", Groups: []string{"reports/t12", "shots/t12"}, ExpectFiles: 11, ExpectBytes: 1300 << 20, Digest: "before"}}
		if !slices.EqualFunc(f.gcLog, want, func(a, b desktop.GCRequest) bool {
			return a.OlderThan == b.OlderThan && slices.Equal(a.Groups, b.Groups) && a.ExpectFiles == b.ExpectFiles && a.ExpectBytes == b.ExpectBytes && a.Digest == b.Digest
		}) {
			t.Fatalf("request = %+v, want %+v", f.gcLog, want)
		}
		app.Refresh()
		tt.Frame()
		mustText(t, tt, "All clear")
		mustNotText(t, tt, "Delete now")
	}
}

func TestScenesTheOldFilesTicket(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := map[bool]string{false: "light", true: "dark"}[dark]
		tt := darkTester(newApp(t, gcFixture(t)), dark)
		mustText(t, tt, "Delete 11 files (1300.0 MiB)")
		shot(t, tt, "gc-dry-run-"+name)
		click(t, tt, "Delete 11 files (1300.0 MiB)")
		tt.Frame()
		mustText(t, tt, "Delete now")
		shot(t, tt, "gc-confirm-"+name)
	}
}

func TestOldFilesTicketReadsTheListAgainWhenTheBoardRefusesIt(t *testing.T) {
	f := gcFixture(t)
	f.gcConflict = true
	app, now := newApp(t, f), time.Now()
	app.Now = func() time.Time { return now }
	tt := darkTester(app, false)
	click(t, tt, "Delete 11 files (1300.0 MiB)")
	tt.Frame()
	click(t, tt, "Delete now")
	tt.Frame()
	mustText(t, tt, "The files changed since the list was made. Nothing was deleted; the list is read again.", "Delete 11 files (1300.0 MiB)")
	if f.calls["gc"] != 2 || len(f.gcLog) != 1 {
		t.Fatalf("lists = %d, deletes = %d; want 2 and 1", f.calls["gc"], len(f.gcLog))
	}
	now = now.Add(time.Second)
	tt.Frame()
	click(t, tt, "Delete 11 files (1300.0 MiB)")
	tt.Frame()
	click(t, tt, "Delete now")
	tt.Frame()
	if got := f.gcLog[len(f.gcLog)-1].Digest; got != "after" {
		t.Fatalf("the retry sent digest %q, want the one of the new list", got)
	}
}

func TestOldFilesTicketOnAnOldBoardKeepsTheCommand(t *testing.T) {
	f := gcFixture(t)
	f.features = nil
	tt := darkTester(newApp(t, f), false)
	mustText(t, tt, "hand gc --older-than 30d")
	mustNotText(t, tt, "Ask the supervisor")
}
