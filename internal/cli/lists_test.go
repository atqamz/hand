package cli_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fakebin"
)

func TestListsStartNoLuvusServerAndSayTheLiveStateIsNotKnown(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.h.ok("supervisor", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low")
	fx.start()
	calls := filepath.Join(t.TempDir(), "luvus")
	fakebin.Install(t, fx.h.vars["PATH"], "luvus", "args", map[string]string{"out": calls})
	up := fx.h.vars["HAND_LUVUS_SOCKET"]
	for _, tc := range []struct {
		args []string
		row  string
		live []string
		gone []string
	}{
		{[]string{"attempt", "list"}, "a1,t1,claude,sonnet,running", nil, nil},
		{[]string{"attempt", "show", "a1"}, "status: running", []string{"pane:", "agent:"}, []string{"pane:", "agent:"}},
		{[]string{"supervisor", "show"}, "status: running", []string{"pane:", "agent:"}, []string{"pane:", "agent:", "revision:"}},
		{[]string{"attempt", "read", "a1"}, "attempt: a1", []string{"revision:"}, []string{"revision:"}},
	} {
		fx.h.vars["HAND_LUVUS_SOCKET"] = filepath.Join(t.TempDir(), "absent.sock")
		out := fx.h.ok(tc.args...)
		has(t, strings.Join(tc.args, " "), out, tc.row, "not known: no Luvus server answers")
		for _, field := range tc.gone {
			if strings.Contains(out, field) {
				t.Fatalf("%v without a server prints %q: %s", tc.args, field, out)
			}
		}
		if ran, err := os.ReadFile(calls); err == nil {
			t.Fatalf("%v ran luvus: %s", tc.args, ran)
		}
		fx.h.vars["HAND_LUVUS_SOCKET"] = up
		out = fx.h.ok(tc.args...)
		has(t, strings.Join(tc.args, " "), out, append(tc.live, tc.row)...)
		if strings.Contains(out, "not known") {
			t.Fatalf("%v with a server = %s", tc.args, out)
		}
	}

	fx.h.vars["HAND_LUVUS_SOCKET"] = filepath.Join(t.TempDir(), "absent.sock")
	db, err := sql.Open("sqlite", filepath.Join(fx.h.home, "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	set := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	quiet := func(rows map[string]string) {
		t.Helper()
		for command, row := range rows {
			out := fx.h.ok(strings.Fields(command)...)
			has(t, command, out, row)
			if strings.Contains(out, "not known") {
				t.Fatalf("%s with nothing unknown = %s", command, out)
			}
		}
	}
	set(`UPDATE attempt SET runner_id = 9`)
	quiet(map[string]string{"attempt list": "a1,t1,claude,sonnet,running", "attempt show a1": "runner: removed"})
	set(`UPDATE attempt SET runner_id = 0, status = 'exited', screen = 'last words'`)
	set(`UPDATE supervisor SET status = 'stopped'`)
	quiet(map[string]string{
		"attempt list":    "a1,t1,claude,sonnet,exited",
		"attempt show a1": "status: exited",
		"attempt read a1": "last words",
		"supervisor show": "status: stopped",
	})
}
