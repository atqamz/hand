package board_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
	_ "modernc.org/sqlite"
)

func under(t *testing.T, st *state.Store, parent int64, title string) state.Task {
	t.Helper()
	ctx := context.Background()
	if _, err := st.Project(ctx, "hand"); err != nil {
		if _, err := st.AddProject(ctx, "hand", handRepo, ""); err != nil {
			t.Fatal(err)
		}
	}
	task, err := st.AddTaskUnder(ctx, parent, "hand", title, "")
	if err != nil {
		t.Fatal(err)
	}
	if task, err = st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	return task
}

func finish(t *testing.T, st *state.Store, id int64) {
	t.Helper()
	if _, err := st.Transition(context.Background(), id, state.StatusDone); err != nil {
		t.Fatal(err)
	}
}

func TestNestedAPICarriesParentAndChildren(t *testing.T) {
	st := open(t)
	parent := active(t, st, "Parent")
	kid := under(t, st, parent.ID, "Child")
	under(t, st, kid.ID, "Grandchild")
	finish(t, st, active(t, st, "Plain").ID)
	h := board.New(st, token, board.Options{Controls: true})

	_, tasks := apiInto[board.APITasks](t, h, "/api/v1/tasks")
	rows := map[string]board.APITaskRow{}
	for _, g := range tasks.Groups {
		for _, r := range g.Tasks {
			rows[r.Ref] = r
		}
	}
	if r := rows["t1"]; r.Parent != "" || r.Children != 1 {
		t.Fatalf("t1 = %+v", r)
	}
	if r := rows["t2"]; r.Parent != "t1" || r.Children != 1 {
		t.Fatalf("t2 = %+v", r)
	}
	if r := rows["t3"]; r.Parent != "t2" || r.Children != 0 {
		t.Fatalf("t3 = %+v", r)
	}

	_, detail := apiInto[board.APITaskDetail](t, h, "/api/v1/task/t1")
	if detail.Task.Parent != "" || len(detail.Children) != 1 || detail.Children[0].Ref != "t2" || detail.Children[0].Parent != "t1" {
		t.Fatalf("t1 detail = %+v", detail)
	}
	_, detail = apiInto[board.APITaskDetail](t, h, "/api/v1/task/t3")
	if detail.Task.Parent != "t2" || len(detail.Children) != 0 {
		t.Fatalf("t3 detail = %+v", detail)
	}
}

func TestAPIWithoutNestingHasNoParentOrChildren(t *testing.T) {
	st := open(t)
	active(t, st, "One")
	finish(t, st, active(t, st, "Two").ID)
	h := board.New(st, token, board.Options{Controls: true})
	for _, path := range []string{"/api/v1/tasks", "/api/v1/task/t1"} {
		rec := request(h, "GET", path, nil, true)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, rec.Code)
		}
		lacks(t, path, rec.Body.String(), `"parent"`, `"children"`)
	}
}
