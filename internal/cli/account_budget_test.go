package cli_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/fsx"
	"github.com/atqamz/hand/internal/state"
)

func writeBudget(t *testing.T, h *harness, text string) {
	t.Helper()
	err := fsx.WriteFile(filepath.Join(h.vars["SECONDHAND_HOME"], "budget.json"), 0o600, func(w io.Writer) error {
		_, err := io.WriteString(w, text)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func ownSettings(t *testing.T, h *harness, text string) {
	t.Helper()
	h.vars["HOME"] = t.TempDir()
	path := filepath.Join(h.vars["HOME"], ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func usageReading(t *testing.T, h *harness, account string, used float64, reset time.Time) (string, int) {
	t.Helper()
	root, err := filepath.EvalSymlinks(h.vars["SECONDHAND_HOME"])
	if err != nil {
		t.Fatal(err)
	}
	h.in = strings.NewReader(`{"session_id":"s-` + account + `","rate_limits":{"seven_day":{"used_percentage":` + strconv.FormatFloat(used, 'f', -1, 64) + `,"resets_at":` + strconv.FormatInt(reset.Unix(), 10) + `}}}`)
	defer func() { h.in = nil }()
	out, errOut, code := h.run("account", "_statusline", "--root", root, "--account", account)
	if errOut != "" {
		t.Fatalf("status line: %s", errOut)
	}
	return out, code
}

type statusLineSettings struct {
	Skip       bool           `json:"skipDangerousModePermissionPrompt"`
	StatusLine map[string]any `json:"statusLine"`
}

func settingsOf(t *testing.T, argv []string) statusLineSettings {
	t.Helper()
	var s statusLineSettings
	i := slices.Index(argv, "--settings")
	if i < 0 || i+1 >= len(argv) || slices.Index(argv[i+1:], "--settings") >= 0 {
		t.Fatalf("argv = %q, want one --settings", argv)
	}
	if err := json.Unmarshal([]byte(argv[i+1]), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAShareGivesClaudeStartsTheStatusLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows gets no status line")
	}
	fx := newAttemptFixture(t)
	h := fx.h
	t.Setenv("HAND_TEST_AS_HAND", "1")
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "env")
	fakebin.Install(t, dir, "claude", "env", map[string]string{"out": out, "version": "2.1.354 (Claude Code)"})
	h.vars["PATH"] = dir
	ownSettings(t, h, `{"statusLine":{"type":"command","command":"mine","padding":1}}`)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(h.vars["HOME"], ".claude"))

	h.ok(accountStart(fx, "t1")...)
	eventually(t, func() bool { return envWritten(out) })
	_, argv := readScratchEnv(t, out)
	if s := settingsOf(t, argv); !s.Skip || s.StatusLine != nil {
		t.Errorf("without budget.json: %+v", s)
	}
	if sent := fx.rt.lastSent().Command; slices.Contains(sent, "--usage-account") {
		t.Errorf("without budget.json: %q", sent)
	}
	for name, got := range map[string]string{"orient": h.ok("orient"), "account": h.ok("account")} {
		if strings.Contains(got, "share") {
			t.Errorf("without budget.json %s says %s", name, got)
		}
	}
	h.run("attempt", "stop", "a1")
	h.ok("attempt", "clean", "a1")

	writeBudget(t, h, `{"claude":{"default":20}}`)
	out = filepath.Join(t.TempDir(), "env")
	fakebin.Install(t, dir, "claude", "env", map[string]string{"out": out, "version": "2.1.354 (Claude Code)"})
	h.ok(accountStart(fx, "t1")...)
	eventually(t, func() bool { return envWritten(out) })
	_, argv = readScratchEnv(t, out)
	s := settingsOf(t, argv)
	command, _ := s.StatusLine["command"].(string)
	if !s.Skip || s.StatusLine["type"] != "command" || s.StatusLine["padding"] != 1.0 || !strings.Contains(command, " account _statusline --root ") || !strings.HasSuffix(command, " --account 'default'") {
		t.Errorf("with a share: %+v", s)
	}
}

func TestASupervisorOfASharedAccountReportsItsUsage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows gets no status line")
	}
	h, rt := newSupervisorFixture(t)
	work := t.TempDir()
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work}})
	h.ok("account", "default", "claude", "work")
	if err := os.WriteFile(filepath.Join(work, "settings.json"), []byte(`{"statusLine":{"type":"command","command":"mine","refreshInterval":9}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	writeBudget(t, h, `{"claude":{"work":20}}`)
	startClaudeSupervisor(h)
	s := settingsOf(t, onAccount(t, rt, "claude", work))
	command, _ := s.StatusLine["command"].(string)
	if s.StatusLine["refreshInterval"] != 9.0 || !strings.HasSuffix(command, " --account 'work'") {
		t.Errorf("supervisor: %+v", s)
	}
}

func TestTheStatusLineRecordsTheWeekAndRunsTheOperatorsOwn(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows gets no status line")
	}
	h := newHarness(t)
	h.ok("init", h.home)
	ownSettings(t, h, `{"statusLine":{"type":"command","command":"read -r in; printf 'mine %s' \"$in\"; exit 3"}}`)
	writeBudget(t, h, `{"claude":{"default":20}}`)
	has(t, "orient", h.ok("orient"), "share: \"claude (default) no reading yet, not held\"\n")
	has(t, "account", h.ok("account"), "claude,default,20%,\"no reading yet, not held\"", "a reading arrives")

	reset := h.clock().Add(110 * time.Hour)
	out, code := usageReading(t, h, "default", 52, reset)
	if code != 3 || !strings.HasPrefix(out, `mine {"session_id":"s-default"`) {
		t.Errorf("the operator's own status line: exit %d, %q", code, out)
	}
	line := "52% used, 48% open: held until Mon 00:00 (68% opens)"
	has(t, "orient", h.ok("orient"), `share: "claude (default) `+line+`"`)
	has(t, "orient since", h.ok("orient", "--since", "0"), `share: "claude (default) `+line+`"`)
	has(t, "account", h.ok("account"), `claude,default,20%,"`+line+`"`)

	ownSettings(t, h, `{}`)
	if out, code := usageReading(t, h, "default", 30, reset); code != 0 || out != "" {
		t.Errorf("with no status line of the operator: exit %d, %q", code, out)
	}
	has(t, "a late lower number", h.ok("orient"), line)

	usage := filepath.Join(h.vars["SECONDHAND_HOME"], "usage")
	if err := os.RemoveAll(usage); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usage, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	has(t, "an unreadable usage folder", h.ok("orient"), "the usage folder cannot be read")

	writeBudget(t, h, `{"claude":{"default":150}}`)
	has(t, "faulty", h.ok("orient"), "budget.json has a fault")
	stdout, errOut, code := h.run("account")
	if code != 2 || !strings.Contains(errOut, "at most 100") {
		t.Errorf("account with a faulty budget.json: exit %d: %s%s", code, stdout, errOut)
	}
}

func TestTheWatcherWarnsOnceEachTimeMoreOpens(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows gets no status line")
	}
	fx := newAttemptFixture(t)
	h := fx.h
	fakeNotify(t, fx)
	work := t.TempDir()
	writeAccounts(t, h, map[string]map[string]string{"claude": {"work": work}})
	writeBudget(t, h, `{"claude":{"gone":20,"default":20,"work":20}}`)
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	warnings := func() []string {
		alerts, err := st.Alerts(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var texts []string
		for _, a := range alerts {
			if a.Kind == "account.share" {
				texts = append(texts, a.Ref+" "+a.Text)
			}
		}
		slices.Sort(texts)
		return texts
	}
	reset := h.clock().Add(110 * time.Hour)
	usageReading(t, h, "default", 40, reset)

	stop := startWatch(t, fx, "--every", "20ms")
	usageReading(t, h, "default", 44, reset)
	eventually(t, func() bool { return len(warnings()) == 1 })
	stop()

	usageReading(t, h, "default", 46, reset)
	usageReading(t, h, "work", 44, reset)
	usageReading(t, h, "gone", 44, reset)
	stop = startWatch(t, fx, "--every", "20ms")
	eventually(t, func() bool { return len(warnings()) >= 2 })
	first := "share:claude:default claude (default) is near your share: 44% used, 48% open until Mon 00:00."
	other := "share:claude:work claude (work) is near your share: 44% used, 48% open until Mon 00:00."
	if got := warnings(); !slices.Equal(got, []string{first, other}) {
		t.Fatalf("after a restart: %q", got)
	}

	h.advance(48 * time.Hour)
	usageReading(t, h, "default", 66, reset)
	eventually(t, func() bool { return len(warnings()) == 3 })
	stop()
	has(t, "monday", strings.Join(warnings(), "\n"), "66% used, 68% open until Tue 00:00.")
	if got := h.ok("orient"); !strings.Contains(got, "claude (work)") || strings.Contains(got, "gone") {
		t.Errorf("orient with a removed account: %s", got)
	}
	has(t, "account", h.ok("account"), "claude (gone): accounts.json has no such account, so this share does nothing")
}

func TestTheShareLineStaysShort(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows gets no status line")
	}
	h := newHarness(t)
	h.ok("init", h.home)
	accounts, shares := map[string]string{}, map[string]int{}
	for i := range 20 {
		name := "work" + strconv.Itoa(10+i)
		accounts[name], shares[name] = t.TempDir(), 20
	}
	writeAccounts(t, h, map[string]map[string]string{"claude": accounts})
	b, err := json.Marshal(map[string]any{"claude": shares})
	if err != nil {
		t.Fatal(err)
	}
	writeBudget(t, h, string(b))
	usageReading(t, h, "work29", 61, h.clock().Add(110*time.Hour))
	for line := range strings.Lines(h.ok("orient")) {
		if strings.HasPrefix(line, "share: ") {
			has(t, "orient", line, `share: "claude (work29) 61% used, 48% open: held until Mon 00:00`, " more in `hand account`")
			if len(line) > 450 {
				t.Fatalf("the share line has %d bytes: %s", len(line), line)
			}
			return
		}
	}
	t.Fatal("orient has no share line")
}

func TestARunnersWorkerReportsWhereItsMachineReads(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows gets no status line")
	}
	p := joinRunner(t)
	h, m := p.host.h, p.machine.h
	m.ok("runner", "project", "add", "app", p.checkout)
	writeBudget(t, m, `{"claude":{"default":20}}`)
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "env")
	fakebin.Install(t, dir, "claude", "env", map[string]string{"out": out, "version": "2.1.354 (Claude Code)"})
	m.vars["PATH"] = dir
	startRunner(t, m)
	eventually(t, func() bool { return strings.Contains(h.ok("runner", "list"), "laptop,connected") })
	h.ok(p.start...)
	eventually(t, func() bool { return envWritten(out) })
	_, argv := readScratchEnv(t, out)
	command, _ := settingsOf(t, argv).StatusLine["command"].(string)

	c := exec.Command("sh", "-c", command)
	c.Env = environment(os.Environ(), "HAND_TEST_AS_HAND=1", "HOME="+t.TempDir(), "CLAUDE_CONFIG_DIR=")
	c.Stdin = strings.NewReader(`{"session_id":"s1","rate_limits":{"seven_day":{"used_percentage":52,"resets_at":` + strconv.FormatInt(m.clock().Add(110*time.Hour).Unix(), 10) + `}}}`)
	if got, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", command, err, got)
	}
	has(t, "account on the runner", m.ok("account"), "claude,default,20%,\"52% used")
}
