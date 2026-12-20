package board_test

import (
	"context"
	"database/sql"
	"fmt"
	"hash/fnv"
	"math/rand"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
	_ "modernc.org/sqlite"
)

type finishedPropTask struct {
	title  string
	status string
	at     time.Time
	id     int64
}

func openFinishedPropArchive(t *testing.T) (*archive, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hand.db")
	a := &archive{now: time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC)}
	st, err := state.Open(path, func() time.Time { return a.now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.CreateFleet(context.Background(), "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddProject(context.Background(), "hand", handRepo, ""); err != nil {
		t.Fatal(err)
	}
	a.st = st
	uri := strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(path)
	db, err := sql.Open("sqlite", "file:"+uri+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=synchronous(OFF)&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return a, db
}

func seedFinishedTasks(t *testing.T, db *sql.DB, taskList []finishedPropTask) {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, table := range []string{"event", "report", "attempt", "decision", "plan", "task"} {
		if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
			t.Fatal(err)
		}
	}
	created := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	for _, task := range taskList {
		if _, err := tx.Exec(`INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (?, 'hand', ?, '', ?, ?, ?)`,
			task.id, task.title, task.status, created, task.at.UTC().Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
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

func finishedPropCase(t *testing.T, a *archive, db *sql.DB, rng *rand.Rand) {
	t.Helper()
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	var taskList []finishedPropTask
	for i := 0; i < 1+rng.Intn(8); i++ {
		status := state.StatusDone
		if rng.Intn(2) == 0 {
			status = state.StatusAbandoned
		}
		at := base.Add(time.Duration(rng.Intn(24)) * time.Hour)
		taskList = append(taskList, finishedPropTask{title: fmt.Sprintf("T%d", i), status: status, at: at, id: int64(i + 1)})
	}
	seedFinishedTasks(t, db, taskList)
	a.now = base.Add(48 * time.Hour)
	_, got := apiInto[board.APITasks](t, a.handler(), "/api/v1/tasks?all=1")
	finishedPropCheck(t, taskList, got, len(taskList), len(taskList))
}

func TestFinishedTasksMatchReferenceModel(t *testing.T) {
	a, db := openFinishedPropArchive(t)
	rng := rand.New(rand.NewSource(1))
	for range 50 {
		finishedPropCase(t, a, db, rng)
	}
}

func FuzzFinishedTasksMatchReferenceModel(f *testing.F) {
	for _, seed := range []string{"", "17"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		a, db := openFinishedPropArchive(t)
		h := fnv.New64a()
		_, _ = h.Write([]byte(input))
		finishedPropCase(t, a, db, rand.New(rand.NewSource(int64(h.Sum64()))))
	})
}

func TestFinishedTasksCapKeepsNewestRows(t *testing.T) {
	a, db := openFinishedPropArchive(t)
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	taskList := make([]finishedPropTask, 0, 502)
	for i := range 502 {
		status := state.StatusDone
		if i%2 == 1 {
			status = state.StatusAbandoned
		}
		at := base.Add(time.Duration(i) * time.Minute)
		taskList = append(taskList, finishedPropTask{title: fmt.Sprintf("T%d", i), status: status, at: at, id: int64(i + 1)})
	}
	seedFinishedTasks(t, db, taskList)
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
