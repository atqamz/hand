//go:build linux

package cli_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/luvus"
)

func zombieGeneration(t *testing.T, comm string) string {
	t.Helper()
	truePath, err := exec.LookPath("true")
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(truePath)
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), comm)
	if err := fakebin.WriteExecutable(exe, src); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() { _ = cmd.Wait() })
	waitLive(t, "the zombie", func() bool { return processState(t, pid) == "Z" })
	marker, err := luvus.ProcStartMarker(pid)
	if err != nil {
		t.Fatalf("start marker of %d: %v", pid, err)
	}
	return fmt.Sprintf("%d %s", pid, marker)
}

func processState(t *testing.T, pid int) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return ""
	}
	i := strings.LastIndex(string(b), ") ")
	if i < 0 {
		return ""
	}
	fields := strings.Fields(string(b)[i+2:])
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func TestAZombieGenerationIsNotAdopted(t *testing.T) {
	for _, tc := range []struct{ name, comm string }{
		{"plain-comm", "true"},
		{"paren-in-comm", "x) S"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, rt := newSupervisorFixture(t)
			startClaudeSupervisor(h)
			term := rt.terms[0]
			held := "2147483646 stale-marker"
			zombie := zombieGeneration(t, tc.comm)
			h.vars["HAND_GENERATION"] = held
			writeGeneration(t, h, zombie)
			out, errOut, code := h.run("supervisor", "stop")
			if code == 0 || !strings.Contains(errOut, "generation") {
				t.Fatalf("zombie generation stop = %d %q %q", code, out, errOut)
			}
			if rt.isClosed(term.id) {
				t.Fatal("the zombie generation closed the supervisor pane")
			}
			events, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.refused"}, 10)
			if err != nil || len(events) != 1 {
				t.Fatalf("refusals = %+v, %v", events, err)
			}
			for _, want := range []string{"held generation " + held, "current " + zombie} {
				if !strings.Contains(events[0].Detail, want) {
					t.Fatalf("refusal detail = %q, missing %q", events[0].Detail, want)
				}
			}
		})
	}
}
