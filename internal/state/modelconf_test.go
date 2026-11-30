package state

import (
	"context"
	"math/rand"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	conformanceSeed      = 1
	conformanceRuns      = 400
	conformanceMinClosed = 20
	oracleTimeout        = 60 * time.Second
)

var conformanceOps = []string{"start", "park", "finish", "abandon", "launch", "launch", "run", "run", "quit", "stop", "interrupt", "wdone", "wdone", "wprog", "wstuck", "sdone", "sprog", "sstuck", "ack", "ack", "ackn"}

var conformancePrefixes = [][]string{
	nil,
	{"start", "launch", "run"},
	{"start", "launch", "run", "wdone", "quit", "ack"},
	{"start", "launch", "run", "wprog", "wdone", "ackn", "quit"},
	{"start", "sdone", "launch", "run", "wdone", "ackn", "quit"},
}

func TestBendModelConformance(t *testing.T) {
	oracle := os.Getenv("BEND_ORACLE")
	if oracle == "" {
		t.Skip("BEND_ORACLE not set")
	}
	rng := rand.New(rand.NewSource(conformanceSeed))
	var mu sync.Mutex
	fails := 0
	seen := map[string]int{}
	t.Run("sequences", func(t *testing.T) {
		for i := 0; i < conformanceRuns; i++ {
			seq := make([]string, 1+rng.Intn(14))
			for j := range seq {
				seq[j] = conformanceOps[rng.Intn(len(conformanceOps))]
			}
			seq = append(slices.Clone(conformancePrefixes[i%len(conformancePrefixes)]), seq...)
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				t.Parallel()
				got := runGo(t, seq)
				ctx, cancel := context.WithTimeout(context.Background(), oracleTimeout)
				defer cancel()
				out, err := exec.CommandContext(ctx, oracle, seq...).Output()
				if err != nil {
					t.Fatalf("oracle %v: %v", seq, err)
				}
				want := strings.TrimSpace(string(out))
				mu.Lock()
				seen[want]++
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
	closable := 0
	for k, n := range seen {
		if strings.HasSuffix(k, "closable=1") {
			closable += n
		}
	}
	t.Logf("outcomes: %v", seen)
	if fails == 0 && closable < conformanceMinClosed {
		t.Errorf("only %d sequences ended closable=1, want at least %d: the generator no longer reaches the rule", closable, conformanceMinClosed)
	}
}

func runGo(t *testing.T, seq []string) string {
	t.Helper()
	ctx := context.Background()
	s, _ := openTest(t)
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
