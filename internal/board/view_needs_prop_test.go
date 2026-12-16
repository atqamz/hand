package board

import (
	"context"
	"fmt"
	"math/rand"
	"path/filepath"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

func TestNeedsItemIDsAreUniqueAcrossKinds(t *testing.T) {
	ctx := context.Background()
	rng := rand.New(rand.NewSource(1))
	now := time.Date(2026, 11, 1, 5, 0, 0, 0, time.UTC)
	for range 50 {
		st, err := state.Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		if _, err := st.CreateFleet(ctx, "test"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AddProject(ctx, "hand", t.TempDir(), ""); err != nil {
			t.Fatal(err)
		}
		task, err := st.AddTask(ctx, "hand", "task", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Transition(ctx, task.ID, state.StatusActive); err != nil {
			t.Fatal(err)
		}
		var decisions []state.Decision
		for range rng.Intn(3) {
			d, err := st.Ask(ctx, task.ID, "Which way?")
			if err != nil {
				t.Fatal(err)
			}
			decisions = append(decisions, d)
		}
		var reports []state.Report
		for range rng.Intn(3) {
			r, err := st.AddTaskReport(ctx, task.ID, state.ReportProgress, "body")
			if err != nil {
				t.Fatal(err)
			}
			reports = append(reports, r)
		}
		blocked, resume := rng.Intn(2) == 0, rng.Intn(2) == 0
		sup := &state.Supervisor{ID: 1, Harness: "claude", Model: "sonnet", Effort: "low", Status: state.AttemptRunning, Session: "session"}
		sv := supervisorView{Sup: sup}
		if blocked {
			sv.Blocked, sv.Hint, sv.Screen = true, "Trust this folder?", "Trust this folder?\n❯ 1. Yes"
		}
		if resume {
			sup.Status = state.AttemptInterrupted
		}
		b := New(st, "token", Options{Home: t.TempDir(), Now: func() time.Time { return now }}).(*Board)
		f, err := b.facts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		v, err := b.buildNeeds(ctx, f, sv)
		if err != nil {
			t.Fatal(err)
		}
		items := apiNeeds(v, now).Items
		want := map[string]bool{}
		if blocked {
			want["blocked-s1"] = true
		}
		if resume {
			want["resume-s1"] = true
		}
		for _, d := range decisions {
			want[fmt.Sprintf("decision-%s", state.DecisionRef(d.ID))] = true
		}
		for _, r := range reports {
			want[fmt.Sprintf("report-%s", state.ReportRef(r.ID))] = true
		}
		got := map[string]bool{}
		for _, item := range items {
			id := item.Kind + "-" + item.Ref
			if got[id] {
				t.Fatalf("duplicate Needs id %q in %+v", id, items)
			}
			if !want[id] {
				t.Fatalf("unexpected Needs item %+v; want ids %v", item, want)
			}
			got[id] = true
		}
		if len(got) != len(want) {
			t.Fatalf("Needs ids = %v, want %v (items %+v)", got, want, items)
		}
	}
}
