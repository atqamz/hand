package board_test

import (
	"context"
	"fmt"
	"hash/fnv"
	"math/rand"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

type finishedPropTask struct {
	title  string
	status string
	at     time.Time
	id     int64
}

func finishPropTask(t *testing.T, a *archive, title, status string, at time.Time) finishedPropTask {
	t.Helper()
	ctx := context.Background()
	task, err := a.st.AddTask(ctx, "hand", title, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	a.now = at
	if _, err := a.st.Transition(ctx, task.ID, status); err != nil {
		t.Fatal(err)
	}
	return finishedPropTask{title: title, status: status, at: at, id: task.ID}
}

func finishedPropReference(tasks []finishedPropTask, status string, n int) []string {
	var rows []finishedPropTask
	for _, task := range tasks {
		if task.status == status {
			rows = append(rows, task)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].at.Equal(rows[j].at) {
			return rows[i].at.After(rows[j].at)
		}
		return rows[i].id > rows[j].id
	})
	if len(rows) > n {
		rows = rows[:n]
	}
	var out []string
	for _, row := range rows {
		out = append(out, row.title)
	}
	return out
}

func finishedPropCheck(t *testing.T, taskList []finishedPropTask, got board.APITasks, doneN, abandonedN int) {
	t.Helper()
	byTitle := map[string]finishedPropTask{}
	for _, task := range taskList {
		byTitle[task.title] = task
	}
	for _, c := range []struct {
		group string
		n     int
	}{{"Done", doneN}, {"Abandoned", abandonedN}} {
		want := finishedPropReference(taskList, strings.ToLower(c.group), c.n)
		have := finishedTitles(t, got, c.group)
		if strings.Join(have, "|") != strings.Join(want, "|") {
			t.Fatalf("%s = %v, want %v", c.group, have, want)
		}
		status := state.StatusDone
		if c.group == "Abandoned" {
			status = state.StatusAbandoned
		}
		for _, title := range have {
			if task := byTitle[title]; task.status != status {
				t.Fatalf("%s lists %q with status %q", c.group, title, task.status)
			}
		}
	}
}

func finishedPropCase(t *testing.T, rng *rand.Rand) {
	t.Helper()
	a := newArchive(t)
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	var taskList []finishedPropTask
	for i := 0; i < 1+rng.Intn(8); i++ {
		status := state.StatusDone
		if rng.Intn(2) == 0 {
			status = state.StatusAbandoned
		}
		at := base.Add(time.Duration(rng.Intn(24)) * time.Hour)
		taskList = append(taskList, finishPropTask(t, a, fmt.Sprintf("T%d", i), status, at))
	}
	a.now = base.Add(48 * time.Hour)
	_, got := apiInto[board.APITasks](t, a.handler(), "/api/v1/tasks?all=1")
	finishedPropCheck(t, taskList, got, len(taskList), len(taskList))
}

func TestFinishedTasksMatchReferenceModel(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for range 50 {
		finishedPropCase(t, rng)
	}
}

func FuzzFinishedTasksMatchReferenceModel(f *testing.F) {
	for _, seed := range []string{"", "17"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		h := fnv.New64a()
		_, _ = h.Write([]byte(input))
		finishedPropCase(t, rand.New(rand.NewSource(int64(h.Sum64()))))
	})
}

func TestFinishedTasksCapKeepsNewestRows(t *testing.T) {
	a := newArchive(t)
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	var taskList []finishedPropTask
	for i := range 502 {
		status := state.StatusDone
		if i%2 == 1 {
			status = state.StatusAbandoned
		}
		at := base.Add(time.Duration(i) * time.Minute)
		taskList = append(taskList, finishPropTask(t, a, fmt.Sprintf("T%d", i), status, at))
	}
	a.now = base.Add(24 * time.Hour)
	_, got := apiInto[board.APITasks](t, a.handler(), "/api/v1/tasks?all=1")
	done := finishedPropReference(taskList, state.StatusDone, 500)
	finishedPropCheck(t, taskList, got, 500, 500-len(done))
	if got.Hidden != 2 || got.FinishedCount != 502 {
		t.Fatalf("hidden = %d, finished_count = %d, want 2 and 502", got.Hidden, got.FinishedCount)
	}
	if len(done) != 251 || len(finishedTitles(t, got, "Abandoned")) != 249 {
		t.Fatalf("Done has %d rows, Abandoned %d; want 251 and 249", len(done), len(finishedTitles(t, got, "Abandoned")))
	}
}
