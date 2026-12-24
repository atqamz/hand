package forge

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
)

func heldGH(args []string) int {
	conn, err := net.Dial("tcp", fakebin.Params()["at"])
	if err != nil {
		return 9
	}
	defer conn.Close()
	fmt.Fprintln(conn, args[len(args)-1])
	answer, err := io.ReadAll(conn)
	if err != nil || len(answer) == 0 {
		return 9
	}
	if why, failed := strings.CutPrefix(string(answer), "!"); failed {
		fmt.Fprintln(os.Stderr, why)
		return 1
	}
	_, _ = os.Stdout.Write(answer)
	return 0
}

type ghCall struct {
	endpoint string
	conn     net.Conn
}

func (c ghCall) answer(body string) {
	_, _ = io.WriteString(c.conn, body)
	_ = c.conn.Close()
}

type prRead struct {
	pr  PR
	err error
}

const (
	heldPull = `{"state":"open","changed_files":1,"user":{"login":"ann"},"head":{"sha":"abc","ref":"topic"},"base":{"ref":"main","repo":{"default_branch":"main"}}}`
	heldRead = "files suites runs workflows statuses user events"
)

var heldAnswers = map[string]string{
	"files":     `[{"filename":"b.go","previous_filename":"a.go"}]`,
	"suites":    `{"total_count":1,"check_suites":[{"app":{"slug":"ci"},"status":"completed","conclusion":"success"}]}`,
	"runs":      `{"total_count":1,"check_runs":[{"name":"test","app":{"slug":"ci"},"status":"completed","conclusion":"success"}]}`,
	"workflows": `{"total_count":0,"workflow_runs":[]}`,
	"statuses":  `{"total_count":1,"statuses":[{"context":"lint","state":"success"}]}`,
	"user":      `{"login":"bob"}`,
	"events":    `[{"event":"base_ref_changed","created_at":"2026-12-01T00:00:00Z"}]`,
}

func callName(endpoint string) string {
	path, _, _ := strings.Cut(endpoint, "?")
	if strings.HasSuffix(path, "/actions/runs") {
		return "workflows"
	}
	last := path[strings.LastIndex(path, "/")+1:]
	switch last {
	case "check-suites":
		return "suites"
	case "check-runs":
		return "runs"
	case "status":
		return "statuses"
	case "7":
		return "pull"
	}
	return last
}

func startHeldRead(t *testing.T, ctx context.Context) (chan prRead, func() (string, ghCall)) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var held []net.Conn
	t.Cleanup(func() {
		_ = ln.Close()
		for _, c := range held {
			_ = c.Close()
		}
	})
	dir := t.TempDir()
	fakebin.Install(t, dir, "gh", "heldgh", map[string]string{"at": ln.Addr().String()})
	ref, err := Parse("https://github.com/acme/app/pull/7")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan prRead, 1)
	go func() {
		pr, err := ReadPR(ctx, ref, dir)
		done <- prRead{pr, err}
	}()
	return done, func() (string, ghCall) {
		t.Helper()
		_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(time.Minute))
		conn, err := ln.Accept()
		if err != nil {
			t.Fatalf("no further gh call arrived: %v", err)
		}
		held = append(held, conn)
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		endpoint := strings.TrimSpace(line)
		return callName(endpoint), ghCall{endpoint, conn}
	}
}

func TestPRReadsAfterTheFirstRunAtOnceAndKeepTheirOrder(t *testing.T) {
	for _, tc := range []struct {
		name    string
		answers map[string]string
		release string
		cancel  bool
		want    string
	}{
		{name: "all answer, last first", release: "events user statuses workflows runs suites files"},
		{name: "a later failure answers first", answers: map[string]string{"files": "!no files", "runs": "!no runs"}, release: "runs files", want: "gh api: no files"},
		{name: "a failure does not wait for a later call", answers: map[string]string{"suites": "!no suites"}, release: "files suites", want: "gh api: no suites"},
		{name: "the first call fails while later ones hang", answers: map[string]string{"files": "!no files"}, release: "files", want: "gh api: no files"},
		{name: "files", answers: map[string]string{"files": "[]"}, release: heldRead, want: "gh api: read 0 of 1 changed files"},
		{name: "suites", answers: map[string]string{"suites": "!no suites"}, release: heldRead, want: "gh api: no suites"},
		{name: "runs", answers: map[string]string{"runs": "!no runs"}, release: heldRead, want: "gh api: no runs"},
		{name: "workflow runs", answers: map[string]string{"workflows": "!no workflow runs"}, release: heldRead, want: "gh api: no workflow runs"},
		{name: "statuses", answers: map[string]string{"statuses": "!no statuses"}, release: heldRead, want: "gh api: no statuses"},
		{name: "user", answers: map[string]string{"user": "{}"}, release: heldRead, want: "gh api user: no login in the answer"},
		{name: "events", answers: map[string]string{"events": `[{"event":"base_ref_changed","created_at":"x"}]`}, release: heldRead, want: "gh api: a base change with no readable time in the answer"},
		{name: "the time runs out", release: "suites runs", cancel: true, want: "gh api: context canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done, next := startHeldRead(t, ctx)
			name, first := next()
			if name != "pull" {
				t.Fatalf("first call = %s", first.endpoint)
			}
			first.answer(heldPull)
			calls := map[string]ghCall{}
			for range strings.Fields(heldRead) {
				name, call := next()
				calls[name] = call
			}
			for _, name := range strings.Fields(heldRead) {
				if _, ok := calls[name]; !ok {
					t.Fatalf("calls at once = %v, none for %s", calls, name)
				}
			}
			for _, name := range strings.Fields(tc.release) {
				body := heldAnswers[name]
				if other, ok := tc.answers[name]; ok {
					body = other
				}
				calls[name].answer(body)
			}
			if tc.cancel {
				cancel()
			}
			if tc.want == "" {
				if name, last := next(); name != "pull" {
					t.Fatalf("last call = %s", last.endpoint)
				} else {
					last.answer(heldPull)
				}
			}
			var got prRead
			select {
			case got = <-done:
			case <-time.After(time.Minute):
				t.Fatal("ReadPR did not return")
			}
			if tc.want != "" {
				if got.err == nil || got.err.Error() != tc.want || got.pr.Head != "" {
					t.Fatalf("ReadPR = %+v, %v, want %q and no pull request", got.pr, got.err, tc.want)
				}
				return
			}
			pr := got.pr
			if got.err != nil || pr.Me != "bob" || !slices.Equal(pr.Files, []string{"b.go", "a.go"}) || len(pr.Suites) != 1 || len(pr.Runs) != 1 || len(pr.Statuses) != 1 || pr.BaseChanged.IsZero() {
				t.Fatalf("ReadPR = %+v, %v", pr, got.err)
			}
		})
	}
}
