package state

import (
	"context"
	"fmt"
	"math/rand"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

var wakePropOps = []string{
	"start", "launch", "run", "stop", "interrupt", "quit", "fail",
	"blocked", "working", "limited", "long", "context", "context_unknown", "quiet", "report", "ack",
}

type wakePropOp struct {
	task    int
	kind    string
	variant int
}

func wakePropTaskCount(data []byte) int {
	if len(data) == 0 {
		return 1
	}
	return 1 + int(data[0]%3)
}

func decodeWakePropOps(data []byte) []wakePropOp {
	if len(data) == 0 {
		return nil
	}
	n := wakePropTaskCount(data)
	ops := make([]wakePropOp, 0, len(data)-1)
	for _, b := range data[1:] {
		ops = append(ops, wakePropOp{task: int(b>>6) % n, variant: int(b>>4) & 3, kind: wakePropOps[int(b&15)]})
	}
	return ops
}

func attemptOfEventDetail(detail string) (int64, bool) {
	if len(detail) < 2 || detail[0] != 'a' {
		return 0, false
	}
	i := 1
	for i < len(detail) && detail[i] >= '0' && detail[i] <= '9' {
		i++
	}
	if i == 1 {
		return 0, false
	}
	if i < len(detail) && detail[i] != ':' && detail[i] != ' ' {
		return 0, false
	}
	id, err := strconv.ParseInt(detail[1:i], 10, 64)
	return id, err == nil
}

func isAttemptEndKind(kind string) bool {
	switch kind {
	case "attempt.exited", "attempt.stopped", "attempt.interrupted", "attempt.failed":
		return true
	}
	return false
}

func isTurnSignalKind(kind string) bool {
	switch kind {
	case "attempt.blocked", "attempt.working", "attempt.limited", "attempt.long",
		"attempt.quiet", "attempt.idle", "attempt.context", "attempt.context_unknown":
		return true
	}
	return false
}

func openTurnStore(path string) (*Store, error) {
	now := fixed
	s, err := Open(path, func() time.Time {
		now = now.Add(time.Millisecond)
		return now
	})
	if err != nil {
		return nil, err
	}
	s.db.SetMaxOpenConns(1)
	if _, err := s.db.Exec(`PRAGMA synchronous = OFF`); err != nil {
		s.Close()
		return nil, err
	}
	ctx := context.Background()
	if _, err := s.AddProject(ctx, "hand", handRepo, ""); err != nil {
		s.Close()
		return nil, err
	}
	if _, err := s.CreateFleet(ctx, "test"); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func resetTurnStore(s *Store) error {
	_, err := s.db.Exec(`DELETE FROM report; DELETE FROM attempt; DELETE FROM task; DELETE FROM event;`)
	return err
}

func runTurnSignals(s *Store, data []byte) error {
	ctx := context.Background()
	var tasks []Task
	for i := range wakePropTaskCount(data) {
		task, err := s.AddTask(ctx, "hand", "task "+strconv.Itoa(i+1), "")
		if err != nil {
			return err
		}
		tasks = append(tasks, task)
	}
	var latest [3]int64
	var reports [3][]int64
	term := Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}
	startAttempt := func(tidx int) error {
		task := tasks[tidx]
		_, _ = s.Transition(ctx, task.ID, StatusActive)
		spec := claudeSpec
		spec.TaskID = task.ID
		a, err := s.AddAttempt(ctx, spec, "/w")
		if err == nil {
			latest[tidx] = a.ID
			_, _ = s.AttemptRunning(ctx, a.ID, term)
			return nil
		}
		if id := latest[tidx]; id != 0 {
			_, _ = s.AttemptRunning(ctx, id, term)
		}
		return nil
	}
	endTo := map[string]string{
		"stop": AttemptStopped, "interrupt": AttemptInterrupted,
		"quit": AttemptExited, "fail": AttemptFailed,
	}
	noteKinds := map[string]string{
		"blocked": "blocked", "working": "working", "limited": "limited",
		"long": "long", "context": "context", "context_unknown": "context_unknown",
	}
	reportStatuses := []string{ReportProgress, ReportDone, ReportStuck}
	for _, op := range decodeWakePropOps(data) {
		tidx := op.task
		id := latest[tidx]
		switch op.kind {
		case "start":
			if err := startAttempt(tidx); err != nil {
				return err
			}
		case "launch":
			_, _ = s.Transition(ctx, tasks[tidx].ID, StatusActive)
			spec := claudeSpec
			spec.TaskID = tasks[tidx].ID
			if a, err := s.AddAttempt(ctx, spec, "/w"); err == nil {
				latest[tidx] = a.ID
			}
		case "run":
			if id != 0 {
				_, _ = s.AttemptRunning(ctx, id, term)
			}
		case "stop", "interrupt", "quit", "fail":
			if id != 0 {
				_, _ = s.EndAttempt(ctx, id, endTo[op.kind], "ended")
			}
		case "working":
			if id == 0 {
				continue
			}
			before, err := s.LastEventSeq(ctx)
			if err != nil {
				return err
			}
			last, err := s.LastAttemptEvent(ctx, id)
			if err != nil {
				return err
			}
			moving := last == "attempt.quiet" || last == "attempt.idle" || last == "attempt.limited"
			if err := s.NoteAttempt(ctx, id, "working", "x"); err == nil && moving {
				events, err := s.EventsAfter(ctx, before, []string{"attempt.working"}, 64)
				if err != nil {
					return err
				}
				n := 0
				for _, e := range events {
					if aid, ok := attemptOfEventDetail(e.Detail); ok && aid == id {
						n++
					}
				}
				if n != 1 {
					return fmt.Errorf("move from %s to work of %s appended %d attempt.working events, want 1", strings.TrimPrefix(last, "attempt."), AttemptRef(id), n)
				}
			}
		case "blocked", "limited", "long", "context", "context_unknown":
			if id != 0 {
				_ = s.NoteAttempt(ctx, id, noteKinds[op.kind], "x")
			}
		case "quiet":
			if id != 0 {
				apiError := ""
				if op.variant%2 == 1 {
					apiError = "API Error: boom"
				}
				_, _, _ = s.RecordQuiet(ctx, id, apiError)
			}
		case "report":
			if id != 0 {
				r, err := s.AddReport(ctx, id, reportStatuses[op.variant%len(reportStatuses)], "body")
				if err == nil {
					reports[tidx] = append(reports[tidx], r.ID)
				}
			}
		case "ack":
			for j := len(reports[tidx]) - 1; j >= 0; j-- {
				if _, err := s.AckReport(ctx, reports[tidx][j], "supervisor"); err == nil {
					reports[tidx] = append(reports[tidx][:j], reports[tidx][j+1:]...)
					break
				}
			}
		default:
			return fmt.Errorf("unknown op %q", op.kind)
		}
	}

	events, err := s.EventsAfter(ctx, 0, nil, 4096)
	if err != nil {
		return err
	}
	endSeq := map[int64]int64{}
	for _, e := range events {
		if !isAttemptEndKind(e.Kind) {
			continue
		}
		if id, ok := attemptOfEventDetail(e.Detail); ok && endSeq[id] == 0 {
			endSeq[id] = e.Seq
		}
	}
	for _, e := range events {
		if !isTurnSignalKind(e.Kind) {
			continue
		}
		id, ok := attemptOfEventDetail(e.Detail)
		if !ok {
			return fmt.Errorf("%s detail %q names no attempt", e.Kind, e.Detail)
		}
		if end := endSeq[id]; end != 0 && e.Seq > end {
			return fmt.Errorf("%s recorded for %s after it ended (seq %d)", e.Kind, AttemptRef(id), e.Seq)
		}
	}

	for _, k := range WakeKinds {
		if k == "attempt.idle" {
			return fmt.Errorf("attempt.idle is a wake kind")
		}
	}
	wakes, err := s.WakeEventsAfter(ctx, 0, WakeKinds, 4096)
	if err != nil {
		return err
	}
	finalAttempts, err := s.AllAttempts(ctx)
	if err != nil {
		return err
	}
	byID := map[int64]Attempt{}
	for _, a := range finalAttempts {
		byID[a.ID] = a
	}
	for _, e := range wakes {
		if e.Kind == "attempt.idle" {
			return fmt.Errorf("wake %s detail %q", e.Kind, e.Detail)
		}
		if e.Kind != "attempt.blocked" && e.Kind != "attempt.long" {
			continue
		}
		id, ok := attemptOfEventDetail(e.Detail)
		if !ok {
			return fmt.Errorf("%s detail %q names no attempt", e.Kind, e.Detail)
		}
		a, ok := byID[id]
		if !ok || !a.Live() {
			return fmt.Errorf("wake %s of %s, which is no longer live", e.Kind, AttemptRef(id))
		}
	}

	perAttempt := map[int64][]Event{}
	for _, e := range events {
		if !strings.HasPrefix(e.Kind, "attempt.") || e.Kind == "attempt.context" || e.Kind == "attempt.context_unknown" {
			continue
		}
		if id, ok := attemptOfEventDetail(e.Detail); ok {
			perAttempt[id] = append(perAttempt[id], e)
		}
	}
	for id, list := range perAttempt {
		for i, e := range list {
			if e.Kind != "attempt.quiet" && e.Kind != "attempt.idle" {
				continue
			}
			p := i - 1
			if p >= 0 && list[p].Kind == "attempt.working" {
				p--
			}
			var prev Event
			if p >= 0 {
				prev = list[p]
			}
			want := "attempt.quiet"
			if prev.Kind == "attempt.quiet" || prev.Kind == "attempt.idle" || prev.Kind == "attempt.reported" && !strings.HasSuffix(prev.Detail, " "+ReportProgress) {
				want = "attempt.idle"
			}
			if e.Kind != want {
				return fmt.Errorf("%s recorded for %s where %s was due: %s %q", e.Kind, AttemptRef(id), want, e.Kind, e.Detail)
			}
		}
	}
	return nil
}

func TestTurnSignalsFollowTheAttempt(t *testing.T) {
	s, err := openTurnStore(filepath.Join(t.TempDir(), "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rng := rand.New(rand.NewSource(1))
	for i := range 300 {
		seq := make([]byte, 1+rng.Intn(30))
		for j := range seq {
			seq[j] = byte(rng.Intn(256))
		}
		if err := resetTurnStore(s); err != nil {
			t.Fatal(err)
		}
		if err := runTurnSignals(s, seq); err != nil {
			t.Fatalf("sequence %d %v: %v", i, decodeWakePropOps(seq), err)
		}
	}
}

func FuzzTurnSignalsFollowTheAttempt(f *testing.F) {
	f.Add([]byte{0, 0, 3, 10})
	f.Add([]byte{0, 0, 10, 3})
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := openTurnStore(filepath.Join(t.TempDir(), "hand.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if err := runTurnSignals(s, data); err != nil {
			t.Fatalf("ops %v: %v", decodeWakePropOps(data), err)
		}
	})
}
