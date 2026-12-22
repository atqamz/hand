package state

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func queued(t *testing.T, s *Store) string {
	t.Helper()
	items, err := s.Outbox(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = strconv.FormatInt(it.Seq, 10) + " " + it.Kind
	}
	return strings.Join(out, ", ")
}

func TestTheRunnerCacheQueuesEachChangeOnceAndFollowsTheHostsWatermark(t *testing.T) {
	ctx := context.Background()
	cache, err := Open(filepath.Join(t.TempDir(), "hand.db"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	for range 2 {
		if err := cache.InitCache(ctx, "f0000000000aa", "hand"); err != nil {
			t.Fatal(err)
		}
		if err := cache.PutProject(ctx, "app", t.TempDir(), "x"); err != nil {
			t.Fatal(err)
		}
		if err := cache.PutTask(ctx, Task{ID: 3, Project: "app", Title: "Fix it"}); err != nil {
			t.Fatal(err)
		}
	}
	spec := claudeSpec
	spec.ID, spec.TaskID = 7, 3
	if _, err := cache.AddAttempt(ctx, spec, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	added, err := cache.LastEventSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	if noted, err := cache.LastEventSeq(ctx); err != nil || noted == added {
		t.Fatalf("a launching attempt was noted with no event: %v", err)
	}
	for _, step := range []func() error{
		func() error { _, err := cache.AttemptRunning(ctx, 7, Terminal{PID: 1}); return err },
		func() error { _, err := cache.AddReport(ctx, 7, ReportDone, "fixed"); return err },
		func() error { _, err := cache.EndAttempt(ctx, 7, AttemptStopped, "stopped"); return err },
		func() error { _, err := cache.CleanAttempt(ctx, 7); return err },
		func() error { return cache.Collect(ctx) },
		func() error { return cache.Collect(ctx) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	items, err := cache.Outbox(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		do   func() error
		want string
	}{
		{func() error { return nil }, "1 running, 2 report, 3 ended, 4 cleaned"},
		{func() error { return cache.Rebase(ctx, 2) }, "3 ended, 4 cleaned"},
		{func() error { return cache.Rebase(ctx, 10) }, "11 ended, 12 cleaned"},
		{func() error { return cache.Rebase(ctx, 0) }, "1 ended, 2 cleaned"},
		{func() error { return cache.Trim(ctx, 2) }, ""},
		{func() error { return cache.Rebase(ctx, 2) }, ""},
		{func() error {
			return cache.FinishOrder(ctx, 1, "{}", RunnerItem{Kind: "ended", Attempt: 8, Status: AttemptFailed, Detail: "no project"})
		}, "3 ended"},
		{func() error { return cache.Rebase(ctx, 3) }, ""},
	} {
		was := queued(t, cache)
		before, err := cache.LastEventSeq(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.do(); err != nil {
			t.Fatal(err)
		}
		got := queued(t, cache)
		if got != c.want {
			t.Fatalf("outbox = %q, want %q", got, c.want)
		}
		if after, err := cache.LastEventSeq(ctx); err != nil || got != was && after == before {
			t.Fatalf("outbox went from %q to %q with no event: %v", was, got, err)
		}
	}

	host, _ := openTest(t)
	task := activeTask(t, host)
	r, err := host.AddRunner(ctx, "laptop", runnerLogin, hashA)
	if err != nil {
		t.Fatal(err)
	}
	spec.TaskID, spec.RunnerID = task.ID, r.ID
	if _, err := host.AddAttempt(ctx, spec, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	res, err := host.ApplyRunnerBatch(ctx, r.ID, items)
	if err != nil || res.Applied != 4 || len(res.Rejected) != 0 {
		t.Fatalf("the host took the cache's items as %+v, %v", res, err)
	}
	if a, err := host.Attempt(ctx, 7); err != nil || a.Status != AttemptStopped || a.CleanedAt == "" {
		t.Fatalf("attempt on the host = %+v, %v", a, err)
	}
}
