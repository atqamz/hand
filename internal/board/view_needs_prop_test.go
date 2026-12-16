package board

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
	_ "modernc.org/sqlite"
)

func TestNeedsItemIDsAreUniqueAcrossKinds(t *testing.T) {
	ctx := context.Background()
	rng := rand.New(rand.NewSource(1))
	now := time.Date(2026, 11, 1, 5, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "hand.db")
	st, err := state.Open(path, func() time.Time { return now })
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
	uri := strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(path)
	db, err := sql.Open("sqlite", "file:"+uri+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=synchronous(OFF)&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	stamp := now.Format(time.RFC3339Nano)
	for range 50 {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{"report", "event", "decision", "attempt", "task"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (1, 'hand', 'task', '', 'active', ?, ?)`, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		var decisionIDs, reportIDs []int64
		for range rng.Intn(3) {
			res, err := tx.ExecContext(ctx, `INSERT INTO decision(task_id, question, status, created_at) VALUES (1, 'Which way?', 'open', ?)`, stamp)
			if err != nil {
				t.Fatal(err)
			}
			id, err := res.LastInsertId()
			if err != nil {
				t.Fatal(err)
			}
			decisionIDs = append(decisionIDs, id)
		}
		for range rng.Intn(3) {
			res, err := tx.ExecContext(ctx, `INSERT INTO report(task_id, status, body, created_at) VALUES (1, 'progress', 'body', ?)`, stamp)
			if err != nil {
				t.Fatal(err)
			}
			id, err := res.LastInsertId()
			if err != nil {
				t.Fatal(err)
			}
			reportIDs = append(reportIDs, id)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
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
		for _, id := range decisionIDs {
			want[fmt.Sprintf("decision-%s", state.DecisionRef(id))] = true
		}
		for _, id := range reportIDs {
			want[fmt.Sprintf("report-%s", state.ReportRef(id))] = true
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
