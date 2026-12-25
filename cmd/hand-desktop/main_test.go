package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktopasset"
	"github.com/atqamz/hand/internal/viewlink"
)

const fleetID = "f00000000e0aa"

type stub struct{ desktop.ReadModel }

func (stub) Fleets() []desktop.Fleet { return []desktop.Fleet{{ID: fleetID, Name: "alpha"}} }
func (stub) Name(context.Context, string) (string, error) {
	return "alpha", nil
}
func (stub) Status(context.Context, string) (desktop.Status, error) {
	return desktop.Status{}, nil
}
func (stub) Timeline(context.Context, string, int) (desktop.Timeline, error) {
	return desktop.Timeline{}, nil
}
func (stub) Tasks(context.Context, string, bool) (desktop.Tasks, error) {
	return desktop.Tasks{}, nil
}
func (stub) Decision(context.Context, string, string) (desktop.DecisionDetail, error) {
	return desktop.DecisionDetail{}, nil
}
func (stub) Models(context.Context, string) (desktop.Models, error) {
	return desktop.Models{}, nil
}

func booted() *desktop.App {
	app := desktop.New(func() (desktop.ReadModel, error) { return stub{}, nil })
	app.Boot()
	return app
}

func TestParseArgs(t *testing.T) {
	link := "handboard://open/" + fleetID + "/decision/d3"
	got, err := parseArgs([]string{"--open", link, "--fleet", "alpha"})
	if err != nil || got.open != link || got.fleet != "alpha" || got.version {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got, err := parseArgs(nil); err != nil || got != (options{}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got, err := parseArgs([]string{"--version"}); err != nil || !got.version {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestParseArgsRefusesWhatIsNotAnOpenLink(t *testing.T) {
	for name, args := range map[string][]string{
		"http":         {"--open", "http://127.0.0.1:7777/" + fleetID + "/task/t1"},
		"fleet name":   {"--open", "handboard://open/alpha/"},
		"pairing link": {"--open", "handboard://c#v=1&f=" + fleetID},
		"traversal":    {"--open", "handboard://open/" + fleetID + "/../../etc/passwd"},
		"view dotdot":  {"--open", "handboard://view/" + fleetID + "/doc/../../etc/passwd"},
		"view screen":  {"--open", "handboard://view/" + fleetID + "/screen"},
		"newline":      {"--open", "handboard://open/" + fleetID + "/task/t1\n--fleet=x"},
		"no value":     {"--open"},
		"positional":   {"handboard://open/" + fleetID + "/"},
		"unknown flag": {"--exec", "sh"},
		"escape flag":  {"--x\x1b]0;pwn\x07"},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := parseArgs(args); err == nil {
				t.Fatalf("parsed as %+v", got)
			}
		})
	}
}

func TestParseArgsClipsAHugeLinkInItsMessage(t *testing.T) {
	_, err := parseArgs([]string{"--open", "handboard://open/" + strings.Repeat("x", 100000)})
	if err == nil || len(err.Error()) > 400 {
		t.Fatalf("err %v", err)
	}
}

func TestSecondInstanceHandsItsLinkToTheRunningWindow(t *testing.T) {
	app := booted()
	handoff(app, []string{"--open", "handboard://open/" + fleetID + "/decision/d3"})
	if app.Fleet.ID != fleetID || app.Screen != desktop.DecisionScreen || app.Ref != "d3" || app.Err != "" {
		t.Fatalf("fleet %s, screen %d, ref %q, err %q", app.Fleet.ID, app.Screen, app.Ref, app.Err)
	}
}

func TestSecondInstanceWithoutALinkChangesNothing(t *testing.T) {
	app := booted()
	app.Show(desktop.BoardScreen)
	handoff(app, nil)
	if app.Screen != desktop.BoardScreen || app.Err != "" {
		t.Fatalf("screen %d, err %q", app.Screen, app.Err)
	}
}

func TestSecondInstanceWithAHostileLinkIsRefusedOnScreen(t *testing.T) {
	for _, args := range [][]string{
		{"--open", "file:///etc/passwd"},
		{"--open", "handboard://open/f00000000dead/task/t1"},
		{"--bogus"},
		{"--bogus\x1b]0;pwn\x07"},
		{"--bogus" + strings.Repeat("x", 100000)},
	} {
		app := booted()
		app.Show(desktop.BoardScreen)
		handoff(app, args)
		if app.Err == "" || app.Screen != desktop.BoardScreen || len(app.Err) > 400 || strings.ContainsAny(app.Err, "\x1b\x07") {
			t.Fatalf("%.100q: screen %d, err %.200q", args, app.Screen, app.Err)
		}
	}
}

func TestSecondStartWhileTheFirstWindowClosesOpensAWindow(t *testing.T) {
	var clock time.Duration
	now := func() time.Time { return time.Unix(0, 0).Add(clock) }
	sleep := func(d time.Duration) { clock += d }
	acquires := 0
	own, code := startInstance(
		func() bool {
			acquires++
			return acquires == 4
		},
		func() bool { return false },
		time.Second, 50*time.Millisecond, sleep, now,
		func(msg string) { t.Fatalf("reported %q instead of opening a window", msg) },
	)
	if !own || code != 0 {
		t.Fatalf("own = %v, code = %d, want the second start to take the lock and become the window", own, code)
	}
	if acquires != 4 {
		t.Fatalf("lock attempts = %d, want 4", acquires)
	}
}

func TestSecondStartWhenTheFirstAnswersHandsOver(t *testing.T) {
	acked := false
	own, code := startInstance(
		func() bool {
			acked = true
			return false
		},
		func() bool { return acked },
		time.Second, 50*time.Millisecond,
		func(time.Duration) { t.Fatal("slept after the first instance answered") },
		func() time.Time { return time.Unix(0, 0) },
		func(msg string) { t.Fatalf("reported %q after a hand-over", msg) },
	)
	if own || code != 0 {
		t.Fatalf("own = %v, code = %d, want a hand-over with no message", own, code)
	}
}

func TestSecondStartWhenTheFirstDoesNotAnswerReportsWhy(t *testing.T) {
	var clock time.Duration
	var reported string
	own, code := startInstance(
		func() bool { return false },
		func() bool { return false },
		300*time.Millisecond, 100*time.Millisecond,
		func(d time.Duration) { clock += d },
		func() time.Time { return time.Unix(0, 0).Add(clock) },
		func(msg string) { reported = msg },
	)
	if own {
		t.Fatal("the second start became the window although the first still held the lock")
	}
	if code == 0 {
		t.Fatal("the second start exited 0 without a window or a message")
	}
	if clock > 400*time.Millisecond {
		t.Fatalf("waited %v, want a bounded wait near 300ms", clock)
	}
	if !strings.Contains(reported, "already running") || !strings.Contains(reported, "did not answer") {
		t.Fatalf("reported %q, want the reason no window opened", reported)
	}
}

func TestHandoffAckTokenIsStrippedAndRoundTrips(t *testing.T) {
	token := newHandoffToken()
	if !validHandoffToken(token) {
		t.Fatalf("token %q is not 32 lower-case hex digits", token)
	}
	link := "handboard://open/" + fleetID + "/decision/d3"
	clean, got := splitHandoffAck([]string{"--open", link, "--handoff-ack=" + token})
	if got != token || len(clean) != 2 || clean[0] != "--open" || clean[1] != link {
		t.Fatalf("clean = %q, token = %q", clean, got)
	}
	clean, got = splitHandoffAck([]string{"--open", link, "--handoff-ack=not-a-token"})
	if got != "" || len(clean) != 3 {
		t.Fatalf("an invalid ack token was taken: clean = %q, token = %q", clean, got)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "ack")
	if consumeHandoffAck(path, token) {
		t.Fatal("a missing ack file read as an acknowledgement")
	}
	writeHandoffAck(path, token)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("ack file not written: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("ack write left temp files behind: %v, %v", entries, err)
	}
	if consumeHandoffAck(path, strings.Repeat("0", 32)) {
		t.Fatal("an ack file accepted another token")
	}
	if !consumeHandoffAck(path, token) {
		t.Fatal("the ack file did not accept its token")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the consumed ack file stayed: %v", err)
	}
	if consumeHandoffAck(path, token) {
		t.Fatal("a consumed ack file acknowledged again")
	}
}

func TestTwoOverlappingSecondStartsReadTheirOwnAck(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	a, b := newHandoffToken(), newHandoffToken()
	if a == b {
		t.Fatal("two generated tokens are equal")
	}
	pathA, pathB := handoffAckPath(a), handoffAckPath(b)
	if pathA == pathB {
		t.Fatal("two tokens share one ack path")
	}
	writeHandoffAck(pathA, a)
	writeHandoffAck(pathB, b)
	for _, tc := range []struct {
		name  string
		token string
		path  string
	}{{"a", a, pathA}, {"b", b, pathB}} {
		var clock time.Duration
		own, code := startInstance(
			func() bool { return false },
			func() bool { return consumeHandoffAck(tc.path, tc.token) },
			time.Second, 50*time.Millisecond,
			func(d time.Duration) { clock += d },
			func() time.Time { return time.Unix(0, 0).Add(clock) },
			func(msg string) { t.Fatalf("%s reported %q although its hand-over was acknowledged", tc.name, msg) },
		)
		if own || code != 0 {
			t.Fatalf("%s: own = %v, code = %d, want a hand-over with no message", tc.name, own, code)
		}
		if _, err := os.Stat(tc.path); !os.IsNotExist(err) {
			t.Fatalf("%s: ack file was not removed: %v", tc.name, err)
		}
	}
}

func TestAutomationPluginOnlyInTheE2EBuild(t *testing.T) {
	const plugin = "github.com/egoist/mygo/plugins/automation"
	deps := func(tags string) string {
		out, err := exec.Command("go", "list", "-deps", "-tags", tags, ".").CombinedOutput()
		if err != nil {
			t.Fatalf("go list -tags %q: %v\n%s", tags, err, out)
		}
		return string(out)
	}
	if strings.Contains(deps(""), plugin) {
		t.Fatal("the default hand-desktop build links the automation plugin")
	}
	if strings.Contains(deps("mygo_noinspector"), plugin) {
		t.Fatal("the release hand-desktop build links the automation plugin")
	}
	if !strings.Contains(deps("e2e"), plugin) {
		t.Fatal("the e2e hand-desktop build lacks the automation plugin")
	}
}

func TestRefusalFollowsTheStampedChannel(t *testing.T) {
	channel, was := desktopasset.Channel, gated
	t.Cleanup(func() { desktopasset.Channel, gated = channel, was })
	gated = true
	desktopasset.Channel = "source"
	if refusal("windows", "amd64") == "" {
		t.Fatal("an unstamped build did not refuse on Windows")
	}
	desktopasset.Channel = "stable"
	if msg := refusal("windows", "amd64"); msg != "" {
		t.Fatalf("a stable build refused on Windows: %q", msg)
	}
	if refusal("windows", "arm64") == "" {
		t.Fatal("a stable build did not refuse on Windows arm64")
	}
	desktopasset.Channel = "edge"
	if msg := refusal("windows", "amd64"); msg != "" {
		t.Fatalf("an edge build refused on Windows: %q", msg)
	}
	for _, c := range []string{"source", "stable", "edge"} {
		desktopasset.Channel = c
		if msg := refusal("darwin", "arm64"); msg != "" {
			t.Fatalf("a %s build refused on macOS: %q", c, msg)
		}
		if msg := refusal("darwin", "amd64"); msg != "" {
			t.Fatalf("a %s build refused on Intel macOS: %q", c, msg)
		}
		if msg := refusal("freebsd", "amd64"); msg == "" {
			t.Fatalf("a %s build did not refuse on FreeBSD", c)
		}
		if msg := refusal("linux", "amd64"); msg != "" {
			t.Fatalf("a %s build refused on Linux: %q", c, msg)
		}
	}
	gated = false
	desktopasset.Channel = "stable"
	if msg := refusal("freebsd", "arm64"); msg != "" {
		t.Fatalf("the automation build refused: %q", msg)
	}
}

func TestRemoteHostsNeedAStateFolder(t *testing.T) {
	none := func(string) string { return "" }
	rd, closer := remotes(none, "linux", func() {})
	if rd.RemoteStore != nil || rd.RemoteClients != nil || rd.desk != nil || rd.off == "" {
		t.Fatalf("no HOME and no state folder gave %+v", rd)
	}
	closer()
	state := t.TempDir()
	rd, closer = remotes(func(k string) string {
		if k == "XDG_STATE_HOME" {
			return state
		}
		return ""
	}, "linux", func() {})
	defer closer()
	if rd.RemoteStore == nil || rd.RemoteClients == nil || rd.desk == nil || rd.off != "" {
		t.Fatal("a state folder gave no remote store")
	}
	if hosts, err := rd.Hosts(); err != nil || len(hosts) != 0 {
		t.Fatalf("hosts = %v, %v", hosts, err)
	}
}

func TestRemoteHostsAreOffOnWindowsWithTheReason(t *testing.T) {
	state := t.TempDir()
	rd, closer := remotes(func(k string) string {
		if k == "XDG_STATE_HOME" || k == "LOCALAPPDATA" {
			return state
		}
		return ""
	}, "windows", func() {})
	defer closer()
	if rd.desk != nil || rd.RemoteStore != nil || !strings.Contains(rd.off, "Windows") {
		t.Fatalf("windows gave %+v", rd)
	}
}

func TestParseArgsTakesAViewLink(t *testing.T) {
	link := "handboard://view/" + fleetID + "/doc/my%20notes/a.md"
	got, err := parseArgs([]string{"--open", link})
	if err != nil || got.open != link {
		t.Fatalf("got %+v, %v", got, err)
	}
}

type pdfStub struct {
	stub
	frames int
}

func (*pdfStub) Doc(_ context.Context, _, path string, _ int) (desktop.Doc, error) {
	return desktop.Doc{Path: path, Name: "plan.pdf", Kind: "pdf", Size: 1024}, nil
}

func (m *pdfStub) DocFrame(context.Context, string, string) (desktop.DocFrame, error) {
	m.frames++
	return desktop.DocFrame{Host: "local", URL: "http://127.0.0.1:4100/x?raw"}, nil
}

func TestAStartupLinkToAPDFOpensTheWebViewBecauseTheHookIsSetFirst(t *testing.T) {
	link, err := viewlink.Format(viewlink.Link{Fleet: fleetID, Page: viewlink.Doc, Path: "reports/plan.pdf"})
	if err != nil {
		t.Fatal(err)
	}
	m := &pdfStub{}
	app := desktop.New(func() (desktop.ReadModel, error) { return m, nil })
	app.DraftDir = t.TempDir()
	app.Boot()
	opened := 0
	hook := func(desktop.DocFrame) (desktop.WebHandle, error) {
		opened++
		return desktop.WebHandle{Close: func() {}}, nil
	}
	if err := startLink(app, hook, link); err != nil {
		t.Fatalf("startLink: %v", err)
	}
	if opened != 1 || m.frames != 1 {
		t.Fatalf("web views opened = %d, frames asked = %d, want 1 and 1: the startup link ran before the web view hook was set", opened, m.frames)
	}
	app.Close()
}

func TestAStartupWithoutALinkStillSetsTheHook(t *testing.T) {
	app := booted()
	if err := startLink(app, func(desktop.DocFrame) (desktop.WebHandle, error) { return desktop.WebHandle{}, nil }, ""); err != nil || app.OpenWeb == nil {
		t.Fatalf("err = %v, hook set = %v", err, app.OpenWeb != nil)
	}
}
