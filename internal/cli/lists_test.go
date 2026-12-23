package cli_test

import (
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
}
