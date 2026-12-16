package state

import (
	"context"
	"fmt"
	"hash/fnv"
	"math/rand"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

type trackPropAttempt struct {
	harness, model, effort string
	created                time.Time
	ended                  bool
	stuck                  bool
	sent, wakes            int
	done                   bool
	doneAt                 time.Time
}

type trackPropTask struct {
	status   string
	attempts []trackPropAttempt
}

func openTrackStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time { return fixed })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func trackPropFleet(t *testing.T, s *Store, rng *rand.Rand) {
	t.Helper()
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	for _, table := range []string{"report", "event", "attempt", "task", "project"} {
		exec(`DELETE FROM ` + table)
	}
	exec(`INSERT INTO project(name, repo, created_at) VALUES ('hand', '/r', ?)`, fixed.Format(time.RFC3339Nano))
	now := fixed
	stamp := func(d int) {
		if d > 0 {
			now = now.Add(time.Duration(d) * time.Minute)
		}
	}
	harnesses := []string{"claude", "codex"}
	models := []string{"opus", "sonnet"}
	efforts := []string{"low", "high"}
	pick := func(list []string) string { return list[rng.Intn(len(list))] }
	var taskID, attemptID int64
	var tasks []trackPropTask
	for range 1 + rng.Intn(4) {
		taskID++
		status := StatusActive
		if rng.Intn(2) == 0 {
			status = StatusDone
		}
		stamp(1 + rng.Intn(30))
		exec(`INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (?, 'hand', ?, '', ?, ?, ?)`,
			taskID, fmt.Sprintf("t%d", taskID), status, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
		nAttempts := 1 + rng.Intn(3)
		model := trackPropTask{status: status}
		for j := range nAttempts {
			last := j == nAttempts-1
			attemptID++
			stamp(1 + rng.Intn(30))
			a := trackPropAttempt{
				harness: pick(harnesses), model: pick(models), effort: pick(efforts),
				created: now,
				sent:    rng.Intn(3),
				wakes:   rng.Intn(3),
			}
			live := status == StatusActive && last && rng.Intn(2) == 0
			attemptStatus, endedAt := "exited", now.Format(time.RFC3339Nano)
			if live {
				attemptStatus, endedAt = "running", ""
			} else {
				a.ended = true
			}
			exec(`INSERT INTO attempt(id, task_id, harness, model, effort, argv, worktree, branch, status, created_at, ended_at) VALUES (?, ?, ?, ?, ?, '[]', '/w', 'b', ?, ?, ?)`,
				attemptID, taskID, a.harness, a.model, a.effort, attemptStatus, a.created.Format(time.RFC3339Nano), endedAt)
			if !live {
				if last && status == StatusDone || (!last && rng.Intn(2) == 0) {
					a.stuck = true
					stamp(1 + rng.Intn(10))
					exec(`INSERT INTO report(attempt_id, task_id, status, body, created_at) VALUES (?, ?, 'stuck', 'body', ?)`,
						attemptID, taskID, now.Format(time.RFC3339Nano))
				}
				if last && status == StatusDone {
					stamp(5 + rng.Intn(60))
					a.done, a.doneAt = true, now
					exec(`INSERT INTO report(attempt_id, task_id, status, body, created_at) VALUES (?, ?, 'done', 'body', ?)`,
						attemptID, taskID, now.Format(time.RFC3339Nano))
				}
			}
			for range a.sent {
				exec(`INSERT INTO event(at, kind, task_id, detail) VALUES (?, 'attempt.sent', ?, ?)`,
					now.Format(time.RFC3339Nano), taskID, fmt.Sprintf("a%d: x", attemptID))
			}
			for range a.wakes {
				kind := "quiet"
				if rng.Intn(2) == 0 {
					kind = "blocked"
				}
				exec(`INSERT INTO event(at, kind, task_id, detail) VALUES (?, ?, ?, ?)`,
					now.Format(time.RFC3339Nano), "attempt."+kind, taskID, fmt.Sprintf("a%d: x", attemptID))
			}
			model.attempts = append(model.attempts, a)
		}
		tasks = append(tasks, model)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	got, err := s.TrackRecord(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := trackPropReference(tasks)
	if len(got) != len(want) {
		t.Fatalf("track = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("track[%d] = %+v, want %+v (all %+v)", i, got[i], want[i], got)
		}
	}
}

type trackPropKey struct {
	harness, model, effort string
}

func trackPropReference(tasks []trackPropTask) []Track {
	groups := map[trackPropKey]*Track{}
	times := map[trackPropKey][]float64{}
	for _, task := range tasks {
		for j, a := range task.attempts {
			if !a.ended {
				continue
			}
			k := trackPropKey{a.harness, a.model, a.effort}
			g := groups[k]
			if g == nil {
				g = &Track{Harness: a.harness, Model: a.model, Effort: a.effort}
				groups[k] = g
			}
			g.N++
			g.Sent += a.sent
			g.Wakes += a.wakes
			if task.status == StatusDone && len(task.attempts) == 1 {
				g.FirstTry++
			}
			if j < len(task.attempts)-1 {
				g.Reattempt++
			}
			if a.stuck {
				g.Stuck++
			}
			if a.done {
				times[k] = append(times[k], a.doneAt.Sub(a.created).Minutes())
			}
		}
	}
	keys := make([]trackPropKey, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b trackPropKey) int {
		if a.harness != b.harness {
			if a.harness < b.harness {
				return -1
			}
			return 1
		}
		if a.model != b.model {
			if a.model < b.model {
				return -1
			}
			return 1
		}
		if a.effort < b.effort {
			return -1
		}
		if a.effort > b.effort {
			return 1
		}
		return 0
	})
	var out []Track
	for _, k := range keys {
		g := *groups[k]
		if d := times[k]; len(d) > 0 {
			slices.Sort(d)
			g.Timed = true
			g.Median = d[len(d)/2]
			if len(d)%2 == 0 {
				g.Median = (d[len(d)/2-1] + d[len(d)/2]) / 2
			}
		}
		out = append(out, g)
	}
	return out
}

func TestTrackRecordMatchesReferenceModel(t *testing.T) {
	s := openTrackStore(t)
	rng := rand.New(rand.NewSource(1))
	for range 100 {
		trackPropFleet(t, s, rng)
	}
}

func FuzzTrackRecordMatchesReferenceModel(f *testing.F) {
	for _, seed := range []string{"", "1"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		s := openTrackStore(t)
		h := fnv.New64a()
		_, _ = h.Write([]byte(input))
		trackPropFleet(t, s, rand.New(rand.NewSource(int64(h.Sum64()))))
	})
}
