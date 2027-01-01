package board

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transfer"
)

func sumOf(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func (rig *runnerRig) runs(t *testing.T, startBody string) state.Attempt {
	t.Helper()
	ctx := context.Background()
	if _, err := rig.st.AddProject(ctx, "demo", t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	task, err := rig.st.AddTask(ctx, "demo", "Draw", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rig.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	rs, err := rig.st.Runners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spec := state.AttemptSpec{TaskID: task.ID, Harness: "claude", Argv: []string{"claude", "x"}, RunnerID: rs[0].ID}
	if startBody != "" {
		spec.Started = &state.Order{}
		spec.StartBody = func(state.Attempt) (string, error) { return startBody, nil }
	}
	a, err := rig.st.AddAttempt(ctx, spec, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAFileOfARunnersReportIsWholeOrNotThere(t *testing.T) {
	t.Parallel()
	rig := newRunnerRig(t)
	cookie, other := rig.paired(t, "laptop"), rig.paired(t, "desk")
	a := rig.runs(t, "")
	const content = "a whole note"
	sums := map[string]string{"good.md": sumOf(content), "bad.md": sumOf("another note"), "taken.md": sumOf("taken " + content)}
	var body string
	var files []state.ItemFile
	for _, name := range []string{"good.md", "bad.md", "taken.md"} {
		size := len(content)
		if name == "taken.md" {
			size += len("taken ")
		}
		body += "\nDelivered: /r/reports/t1/" + name
		files = append(files, state.ItemFile{Path: "/r/reports/t1/" + name, Size: int64(size), SHA256: sums[name]})
	}
	rs, _ := rig.st.Runners(context.Background())
	if res, err := rig.st.ApplyRunnerBatch(context.Background(), rs[0].ID, []state.RunnerItem{{Seq: 1, Kind: "report", Attempt: a.ID, Status: state.ReportProgress, Body: body, Files: files}}); err != nil || res.Applied != 1 {
		t.Fatalf("batch = %+v, %v", res, err)
	}
	dir := filepath.Join(rig.home, "reports", "t1", "a1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "taken.md"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := func(name string, offset int, more string) string {
		return fmt.Sprintf("/api/v1/runner/file?attempt=a1&sha256=%s&offset=%d%s", sums[name], offset, more)
	}
	for _, c := range []struct {
		what, name, more, body string
		offset                 int
		want                   APIRunnerFile
		there                  string
	}{
		{what: "a first part", name: "good.md", body: content[:5], want: APIRunnerFile{State: "waiting", Have: 5}},
		{what: "a part after a gap", name: "good.md", offset: 7, body: content[7:], want: APIRunnerFile{State: "waiting", Have: 5}},
		{what: "a part sent twice", name: "good.md", body: content[:5], want: APIRunnerFile{State: "waiting", Have: 5}},
		{what: "the rest", name: "good.md", offset: 5, body: content[5:], want: APIRunnerFile{State: "arrived", Have: 12}, there: content},
		{what: "a file that arrived", name: "good.md", body: "other bytes!", want: APIRunnerFile{State: "arrived"}, there: content},
		{what: "other bytes than described", name: "bad.md", body: content, want: APIRunnerFile{State: "waiting", Damaged: true}},
		{what: "a file given up", name: "bad.md", more: "&gone=damaged", want: APIRunnerFile{State: "left_out", Why: goneFiles["damaged"]}},
		{what: "a file in a place that is taken", name: "taken.md", body: "taken " + content, want: APIRunnerFile{State: "left_out", Have: 18, Why: "another file already lies in its place on the host"}, there: "mine"},
	} {
		rec := rig.call("POST", path(c.name, c.offset, c.more), c.body, cookie)
		var env struct{ Data APIRunnerFile }
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || rec.Code != http.StatusOK || env.Data != c.want {
			t.Errorf("%s = %d %s, want %+v", c.what, rec.Code, rec.Body, c.want)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, c.name)); string(got) != c.there {
			t.Errorf("after %s, %s holds %q, want %q", c.what, c.name, got, c.there)
		}
	}
	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 2 {
		t.Errorf("the folder holds %v, %v; want the two whole files", left, err)
	}
	for _, c := range []struct {
		what, path, body string
		cookie           *http.Cookie
		status           int
	}{
		{"another runner", path("good.md", 0, ""), "", other, http.StatusNotFound},
		{"a file no report names", strings.Replace(path("good.md", 0, ""), sums["good.md"], sumOf("x"), 1), "x", cookie, http.StatusNotFound},
		{"a hash that is a path", strings.Replace(path("good.md", 0, ""), sums["good.md"], "..%2f..%2fx", 1), "x", cookie, http.StatusNotFound},
		{"an unknown reason", path("good.md", 0, "&gone=hello"), "", cookie, http.StatusBadRequest},
		{"a piece that is too large", path("bad.md", 0, ""), strings.Repeat("x", transfer.Piece+1), cookie, http.StatusRequestEntityTooLarge},
	} {
		if rec := rig.call("POST", c.path, c.body, c.cookie); rec.Code != c.status {
			t.Errorf("%s = %d %s, want %d", c.what, rec.Code, rec.Body, c.status)
		}
	}
}

func TestAnAttachedFileIsGivenOnlyToTheRunnerOfItsOpenStart(t *testing.T) {
	t.Parallel()
	rig := newRunnerRig(t)
	cookie, other := rig.paired(t, "laptop"), rig.paired(t, "desk")
	const name, content = "20261201-090000-1-note.md", "an attached note"
	inbox := filepath.Join(rig.home, "inbox")
	if err := os.Mkdir(inbox, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inbox, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	named := fmt.Sprintf(`{"name":%q,"size":%d,"sha256":%q}`, name, len(content), sumOf(content))
	hostile := fmt.Sprintf(`{"name":"../hand.db","size":%d,"sha256":%q}`, len(content), sumOf(content))
	rig.runs(t, `{"attempt":1,"files":[`+named+`,`+hostile+`]}`)
	get := func(what, n string, offset int, c *http.Cookie, status int, want string) {
		t.Helper()
		rec := rig.call("GET", fmt.Sprintf("/api/v1/runner/orders/o1/files/%s?offset=%d", n, offset), "", c)
		if rec.Code != status || want != "" && rec.Body.String() != want {
			t.Errorf("%s = %d %q, want %d %q", what, rec.Code, rec.Body, status, want)
		}
	}
	get("the file", "1", 0, cookie, http.StatusOK, content)
	get("the rest of it", "1", 3, cookie, http.StatusOK, content[3:])
	get("an offset past its end", "1", len(content), cookie, http.StatusBadRequest, "")
	get("a file outside the inbox", "2", 0, cookie, http.StatusBadRequest, "")
	get("a file the order does not name", "3", 0, cookie, http.StatusNotFound, "")
	get("another runner", "1", 0, other, http.StatusNotFound, "")
	for _, changed := range []string{content + ", changed", "AN ATTACHED NOTE"} {
		if err := os.WriteFile(filepath.Join(inbox, name), []byte(changed), 0o600); err != nil {
			t.Fatal(err)
		}
		get("a file that changed", "1", 0, cookie, http.StatusGone, "")
	}
	if err := os.WriteFile(filepath.Join(inbox, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	rs, _ := rig.st.Runners(context.Background())
	if _, err := rig.st.EnqueueOrder(context.Background(), rs[0].ID, "attempt.send", `{"attempt":1,"files":[`+named+`]}`); err != nil {
		t.Fatal(err)
	}
	if rec := rig.call("GET", "/api/v1/runner/orders/o2/files/1?offset=0", "", cookie); rec.Code != http.StatusNotFound {
		t.Errorf("an order that is no start = %d %q, want 404", rec.Code, rec.Body)
	}
	o, err := rig.st.Order(context.Background(), rs[0].ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if rec := rig.call("POST", "/api/v1/runner/orders/o1/result", `{"created_at":"`+o.CreatedAt+`","result":{}}`, cookie); rec.Code != http.StatusOK {
		t.Fatalf("result = %d %s", rec.Code, rec.Body)
	}
	get("a start that is answered", "1", 0, cookie, http.StatusNotFound, "")
}
