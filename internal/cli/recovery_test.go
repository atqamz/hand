package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

const recoverySentence = "Before repeating a step that changes something outside the worktree (push, comment, deploy, upload), check whether it already happened."

func countOf(list []string, sub string) int {
	n := 0
	for _, s := range list {
		if strings.Contains(s, sub) {
			n++
		}
	}
	return n
}

func TestAttemptContinueCarriesTheRecoveryNoteOnlyAfterACrash(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		end  func(fx *attemptFixture)
		note bool
	}{
		{"interrupted", func(fx *attemptFixture) { fx.rt.srv.SetGeneration("gen-2"); fx.h.ok("attempt", "show", "a1") }, true},
		{"failed", func(fx *attemptFixture) {
			db := openMoveDB(fx.h.t, fx.h.home)
			moveExec(fx.h.t, db, `UPDATE attempt SET status = 'failed', ended_at = ? WHERE id = 1`, "2026-09-27T00:00:00Z")
			moveExec(fx.h.t, db, `INSERT INTO event(at, kind, task_id, detail) VALUES (?, 'attempt.failed', 1, 'a1: launch failed')`, "2026-09-27T00:00:00Z")
		}, true},
		{"stopped", func(fx *attemptFixture) { fx.h.ok("attempt", "stop", "a1") }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			fx.start()
			c.end(fx)
			fx.h.ok("attempt", "clean", "a1")
			fx.h.ok("attempt", "start", "--continue", "a1", "--prompt-file", fx.brief, "t1")
			call := fx.rt.lastCreate().Command
			sent := call[len(call)-1]
			if !c.note {
				lacks(t, "prompt after a normal stop", sent, "Recovery note", recoverySentence)
				return
			}
			has(t, "prompt after an interruption", sent, "Recovery note: the last attempt a1 ended during a turn at ", "its last event was ", recoverySentence)
			if note, brief := strings.Index(sent, "Recovery note"), strings.Index(sent, "Fix the login bug"); note < 0 || note > brief {
				t.Fatalf("the note must come before the brief: %q", sent)
			}
		})
	}
}

func TestSupervisorResumeCarriesTheRecoveryNoteOnlyAfterACrash(t *testing.T) {
	for _, end := range []string{"interrupted", "exited", "stopped"} {
		crash := end != "stopped"
		h, rt := newSupervisorFixture(t)
		startClaudeSupervisor(h)
		switch end {
		case "interrupted":
			rt.srv.SetGeneration("gen-2")
			has(t, "show", h.ok("supervisor", "show"), "status: interrupted")
		case "exited":
			if _, err := openStore(t, h).EndSupervisor(context.Background(), 1, state.AttemptExited, ""); err != nil {
				t.Fatal(err)
			}
		default:
			h.ok("supervisor", "stop")
		}
		h.ok("supervisor", "resume")
		var note string
		eventually(t, func() bool {
			for _, p := range rt.prompts() {
				if strings.Contains(p, "[hand v1 resume]") {
					note = p
				}
			}
			return note != ""
		})
		if crash {
			has(t, "resume note after a crash", note, "Recovery note: the supervisor s1 ended during a turn at ", recoverySentence)
		} else {
			lacks(t, "resume note after a stop", note, "Recovery note", recoverySentence)
		}
	}
}

func holdFleet(t *testing.T) (*harness, *fakeRuntime) {
	t.Helper()
	h, rt := newSupervisorFixture(t)
	if err := os.WriteFile(filepath.Join(h.home, "routing.json"), []byte(`{"supervisor":{"autoresume":true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	startClaudeSupervisor(h)
	return h, rt
}

func watchOnce(t *testing.T, h *harness, rt *fakeRuntime, gen string, ready func(sup state.Supervisor) bool) {
	t.Helper()
	rt.srv.SetGeneration(gen)
	stop := startWatch(t, &attemptFixture{h: h, rt: rt}, "--every", "1h")
	st := openStore(t, h)
	eventually(t, func() bool {
		sup, _, err := st.LatestSupervisor(context.Background())
		return err == nil && ready(sup)
	})
	stop()
}

func TestTwoCrashesInARowHoldTheSupervisorUntilResume(t *testing.T) {
	h, rt := holdFleet(t)
	st := openStore(t, h)
	ctx := context.Background()

	watchOnce(t, h, rt, "gen-2", func(s state.Supervisor) bool { return s.ID == 2 && s.Status == "running" })
	if sup, _, _ := st.LatestSupervisor(ctx); sup.ResumeHold != "" {
		t.Fatalf("one crash held the supervisor: %q", sup.ResumeHold)
	}
	if rows, _ := st.Alerts(ctx); len(rows) != 0 {
		t.Fatalf("one crash raised alerts: %+v", rows)
	}

	watchOnce(t, h, rt, "gen-3", func(s state.Supervisor) bool {
		rows, _ := st.Alerts(ctx)
		return s.ID == 2 && s.ResumeHold != "" && countOf(alertTexts(rows), "held") == 1
	})
	if n := len(rt.srv.Calls("terminal.backend.create")); n != 2 {
		t.Fatalf("a held supervisor was started again: %d create calls", n)
	}
	rows, err := st.Alerts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var held []state.Alert
	for _, a := range rows {
		if strings.Contains(a.Text, "held") {
			held = append(held, a)
		}
	}
	if len(held) != 1 || !strings.Contains(held[0].Text, "ended twice within 30 minutes without a finished turn") {
		t.Fatalf("alerts = %+v, want one hold alert", rows)
	}
	show := h.ok("supervisor", "show")
	has(t, "show", show, "supervisor: s2", "status: interrupted")

	watchOnce(t, h, rt, "gen-3", func(s state.Supervisor) bool { return s.ID == 2 && s.ResumeHold != "" })
	if rows, _ := st.Alerts(ctx); countOf(alertTexts(rows), "held") != 1 {
		t.Fatalf("a second watcher repeated the hold alert: %+v", rows)
	}

	out := h.ok("supervisor", "resume")
	has(t, "resume", out, "supervisor: s3", "status: running")
	sup, _, _ := st.LatestSupervisor(ctx)
	if sup.ID != 3 || sup.ResumeHold != "" {
		t.Fatalf("after Resume = %+v", sup)
	}
	if !slices.ContainsFunc(rt.prompts(), func(p string) bool {
		return strings.Contains(p, "[hand v1 resume]") && strings.Contains(p, recoverySentence)
	}) {
		t.Fatalf("resume prompts = %q", rt.prompts())
	}
}

func alertTexts(rows []state.Alert) []string {
	out := make([]string, len(rows))
	for i, a := range rows {
		out[i] = a.Text
	}
	return out
}

func TestACleanResumeAfterARebootIsNotHeld(t *testing.T) {
	h, rt := holdFleet(t)
	st := openStore(t, h)
	watchOnce(t, h, rt, "gen-2", func(s state.Supervisor) bool {
		evs, err := st.EventsAfter(context.Background(), 0, []string{"supervisor.resumed"}, 5)
		return s.ID == 2 && s.Status == "running" && err == nil && len(evs) == 1
	})
	s2, _, _ := st.LatestSupervisor(context.Background())
	if err := st.NoteSupervisorTurn(context.Background(), s2); err != nil {
		t.Fatal(err)
	}
	watchOnce(t, h, rt, "gen-3", func(s state.Supervisor) bool { return s.ID == 3 && s.Status == "running" })
	if sup, _, _ := st.LatestSupervisor(context.Background()); sup.ResumeHold != "" {
		t.Fatalf("a crash after a finished turn held the supervisor: %q", sup.ResumeHold)
	}
}

func TestARefusedResumePromptRecordsNoFinishedTurnEvidence(t *testing.T) {
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	rt.srv.SetGeneration("gen-2")
	has(t, "show", h.ok("supervisor", "show"), "status: interrupted")
	rt.mu.Lock()
	rt.promptFail, rt.promptFails = "agent_not_ready", 100
	rt.mu.Unlock()
	h.ok("supervisor", "resume")
	st := openStore(t, h)
	if got, _ := st.EventsAfter(context.Background(), 0, []string{"supervisor.resumed"}, 10); len(got) != 0 {
		t.Fatalf("a refused resume prompt recorded %d resumed events", len(got))
	}
}
