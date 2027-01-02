package state

import (
	"context"
	"math/rand"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
)

const (
	conformanceSeed      = 1
	conformanceRuns      = 250
	conformanceMinClosed = 20
)

var conformanceOps = []string{"start", "park", "finish", "abandon", "launch", "launch", "run", "run", "quit", "stop", "interrupt", "wdone", "wdone", "wprog", "wstuck", "sdone", "sprog", "sstuck", "ack", "ack", "ackn"}

var conformancePrefixes = [][]string{
	nil,
	{"start", "launch", "run"},
	{"start", "launch", "run", "wdone", "quit", "ack"},
	{"start", "launch", "run", "wprog", "wdone", "ackn", "quit"},
	{"start", "sdone", "launch", "run", "wdone", "ackn", "quit"},
}

type modelState struct {
	task, attempt, report             string
	worker, newestUnread, olderUnread bool
}

const modelEnded = "ended"

var modelStart = modelState{task: StatusInbox}

var modelReports = map[string]string{"wdone": ReportDone, "wprog": ReportProgress, "wstuck": ReportStuck, "sdone": ReportDone, "sprog": ReportProgress, "sstuck": ReportStuck}

func (s modelState) live() bool {
	return s.attempt == AttemptLaunching || s.attempt == AttemptRunning
}

func (s modelState) closable() bool {
	return s.task == StatusActive && s.report == ReportDone && s.worker && !s.live() && !s.newestUnread && !s.olderUnread
}

func (s modelState) String() string {
	b := map[bool]string{false: "0", true: "1"}
	return s.task + " live=" + b[s.live()] + " closable=" + b[s.closable()]
}

func (s modelState) step(t *testing.T, op string) modelState {
	t.Helper()
	switch op {
	case "start":
		if s.task == StatusInbox {
			s.task = StatusActive
		}
	case "park":
		if s.task == StatusActive && !s.live() {
			s.task = StatusInbox
		}
	case "finish":
		if s.task == StatusActive && !s.live() && !s.newestUnread && !s.olderUnread {
			s.task = StatusDone
		}
	case "abandon":
		if (s.task == StatusInbox || s.task == StatusActive) && !s.live() {
			s.task = StatusAbandoned
		}
	case "launch":
		if s.task == StatusActive && !s.live() {
			s.attempt = AttemptLaunching
		}
	case "run":
		if s.attempt == AttemptLaunching {
			s.attempt = AttemptRunning
		}
	case "quit", "stop", "interrupt":
		if s.live() {
			s.attempt = modelEnded
		}
	case "wdone", "wprog", "wstuck":
		if s.attempt == AttemptRunning {
			s.report, s.worker = modelReports[op], true
			s.newestUnread, s.olderUnread = true, s.newestUnread || s.olderUnread
		}
	case "sdone", "sprog", "sstuck":
		if s.attempt == "" {
			s.report, s.worker = modelReports[op], false
			s.newestUnread, s.olderUnread = true, s.newestUnread || s.olderUnread
		}
	case "ack":
		s.newestUnread, s.olderUnread = false, false
	case "ackn":
		s.newestUnread = false
	default:
		t.Fatalf("unknown op %q", op)
	}
	return s
}

func TestClosableModelKeepsTheLaws(t *testing.T) {
	t.Parallel()
	seen := map[modelState]bool{modelStart: true}
	type node struct {
		state modelState
		path  []string
	}
	queue := []node{{state: modelStart}}
	closable := false
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		s := n.state
		if s.live() && s.task != StatusActive {
			t.Fatalf("ops %v: a live attempt on a task that is not active: %+v", n.path, s)
		}
		if s.closable() && s.attempt == "" {
			t.Fatalf("ops %v: closable without an attempt: %+v", n.path, s)
		}
		closable = closable || s.closable()
		for _, op := range conformanceOps {
			next := s.step(t, op)
			if !seen[next] {
				seen[next] = true
				queue = append(queue, node{next, append(slices.Clone(n.path), op)})
			}
		}
	}
	t.Logf("%d reachable states", len(seen))
	if !closable {
		t.Error("no reachable state is closable, so the other laws say nothing")
	}
}

func TestClosableModelMatchesTheStore(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(conformanceSeed))
	var mu sync.Mutex
	fails, closable := 0, 0
	t.Run("sequences", func(t *testing.T) {
		for i := 0; i < conformanceRuns; i++ {
			seq := make([]string, 1+rng.Intn(14))
			for j := range seq {
				seq[j] = conformanceOps[rng.Intn(len(conformanceOps))]
			}
			seq = append(slices.Clone(conformancePrefixes[i%len(conformancePrefixes)]), seq...)
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				t.Parallel()
				model := modelStart
				for _, op := range seq {
					model = model.step(t, op)
				}
				got, want := runGo(t, seq), model.String()
				mu.Lock()
				if model.closable() {
					closable++
				}
				if got != want {
					fails++
				}
				mu.Unlock()
				if got != want {
					t.Errorf("ops %v: go %q, model %q", seq, got, want)
				}
			})
		}
	})
	t.Logf("%d of %d sequences ended closable", closable, conformanceRuns)
	if fails == 0 && closable < conformanceMinClosed {
		t.Errorf("only %d sequences ended closable=1, want at least %d: the generator no longer reaches the rule", closable, conformanceMinClosed)
	}
}

func runGo(t *testing.T, seq []string) string {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "hand.db")
	copyTemplate(path)
	s, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	s.db.SetMaxOpenConns(1)
	if _, err := s.db.ExecContext(ctx, `PRAGMA synchronous = OFF`); err != nil {
		t.Fatal(err)
	}
	seedProject(t, s)
	if _, err := s.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	task, err := s.AddTask(ctx, "hand", "Model", "")
	if err != nil {
		t.Fatal(err)
	}
	var att int64
	var reports []int64
	term := Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}
	for _, op := range seq {
		switch op {
		case "start":
			_, _ = s.Transition(ctx, task.ID, StatusActive)
		case "park":
			_, _ = s.Transition(ctx, task.ID, StatusInbox)
		case "finish":
			_, _ = s.Transition(ctx, task.ID, StatusDone)
		case "abandon":
			_, _ = s.Transition(ctx, task.ID, StatusAbandoned)
		case "launch":
			if att != 0 {
				_, _ = s.CleanAttempt(ctx, att)
			}
			spec := claudeSpec
			spec.TaskID = task.ID
			if a, err := s.AddAttempt(ctx, spec, "/w"); err == nil {
				att = a.ID
			}
		case "run":
			_, _ = s.AttemptRunning(ctx, att, term)
		case "quit", "stop", "interrupt":
			to := map[string]string{"quit": AttemptExited, "stop": AttemptStopped, "interrupt": AttemptInterrupted}[op]
			if _, err := s.EndAttempt(ctx, att, to, "x"); err != nil {
				_, _ = s.EndAttempt(ctx, att, AttemptFailed, "x")
			}
		case "wdone", "wprog", "wstuck":
			st := map[string]string{"wdone": ReportDone, "wprog": ReportProgress, "wstuck": ReportStuck}[op]
			if r, err := s.AddReport(ctx, att, st, "x"); err == nil {
				reports = append(reports, r.ID)
			}
		case "sdone", "sprog", "sstuck":
			st := map[string]string{"sdone": ReportDone, "sprog": ReportProgress, "sstuck": ReportStuck}[op]
			if r, err := s.AddTaskReport(ctx, task.ID, st, "x"); err == nil {
				reports = append(reports, r.ID)
			}
		case "ack":
			for _, id := range reports {
				_, _ = s.AckReport(ctx, id, "supervisor")
			}
		case "ackn":
			if len(reports) > 0 {
				_, _ = s.AckReport(ctx, reports[len(reports)-1], "supervisor")
			}
		default:
			t.Fatalf("unknown op %q", op)
		}
	}
	cur, err := s.Task(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	live, err := s.LiveAttempts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cl, _, err := s.ClosableTasks(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	b := func(v bool) string {
		if v {
			return "1"
		}
		return "0"
	}
	isLive := slices.ContainsFunc(live, func(a Attempt) bool { return a.TaskID == task.ID })
	isClosable := slices.ContainsFunc(cl, func(c Closable) bool { return c.ID == task.ID })
	return cur.Status + " live=" + b(isLive) + " closable=" + b(isClosable)
}
