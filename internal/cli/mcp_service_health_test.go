package cli_test

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	hmcp "github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

func (fx *mcpFixture) realClock() {
	fx.h.advance(time.Since(fx.h.clock()))
}

func (fx *mcpFixture) crash(t *testing.T, stop string, n int) {
	t.Helper()
	for range n {
		before := len(fx.starts())
		if err := os.WriteFile(stop, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		mcpEventually(t, "the crashed server to start again", func() bool { return len(fx.starts()) > before })
	}
}

func (fx *mcpFixture) mcpAlerts(t *testing.T) []state.Alert {
	t.Helper()
	var out []state.Alert
	for _, a := range alertRows(t, fx.attemptFixture) {
		if a.Kind == "mcp.down" {
			out = append(out, a)
		}
	}
	return out
}

func (fx *mcpFixture) failedEvents(t *testing.T) int {
	t.Helper()
	n := 0
	for _, e := range fx.events(t) {
		if strings.HasPrefix(e, "mcp.service_failed ") {
			n++
		}
	}
	return n
}

func TestMCPSharedServiceFlappingWithAWorkerRaisesOneAlert(t *testing.T) {
	stop := filepath.Join(t.TempDir(), "stop")
	fx := newMCPFixture(t, map[string]string{"stopfile": stop}, `{`+mcpHandArgs+`,"idle":"0"}`)
	fx.h.vars["HAND_TEST_MCP_BACKOFF"] = "10ms"
	fx.realClock()
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	fx.crash(t, stop, hmcp.MCPFailRestarts-1)
	if alerts := fx.mcpAlerts(t); len(alerts) != 0 || fx.failedEvents(t) != 0 {
		t.Fatalf("an alert after %d restarts: %+v", hmcp.MCPFailRestarts-1, alerts)
	}
	fx.crash(t, stop, 1)
	mcpEventually(t, "the alert", func() bool { return len(fx.mcpAlerts(t)) == 1 })
	fx.crash(t, stop, 2)
	alerts := fx.mcpAlerts(t)
	if len(alerts) != 1 || fx.failedEvents(t) != 1 {
		t.Fatalf("alerts = %+v, failed events %d: want exactly one of each however long it keeps failing", alerts, fx.failedEvents(t))
	}
	a := alerts[0]
	if a.Ref != "mcp" || a.Link != "" || !strings.Contains(a.Text, "browser keeps failing") || !strings.Contains(a.Text, "1 worker(s)") {
		t.Fatalf("alert = %+v", a)
	}
	mcpEventually(t, "the failed state", func() bool { return strings.Contains(fx.h.ok("mcp", "status"), "browser,failed,") })
}

func TestMCPSharedServiceFlappingWithNoWorkerRaisesNoAlert(t *testing.T) {
	stop := filepath.Join(t.TempDir(), "stop")
	fx := newMCPFixture(t, map[string]string{"stopfile": stop}, `{`+mcpHandArgs+`,"idle":"0"}`)
	fx.h.vars["HAND_TEST_MCP_BACKOFF"] = "10ms"
	fx.realClock()
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	fx.h.ok("attempt", "stop", "a1")
	fx.crash(t, stop, hmcp.MCPFailRestarts+1)
	if alerts := fx.mcpAlerts(t); len(alerts) != 0 || fx.failedEvents(t) != 0 {
		t.Fatalf("alerts = %+v: a failing server nobody uses is not an alert", alerts)
	}
	if status := fx.h.ok("mcp", "status"); !strings.Contains(status, "browser,failed,") && !strings.Contains(status, "browser,idle,") {
		t.Fatalf("status = %s", status)
	}
}

func TestMCPSharedServiceFlappingTokenNamedNeverPrintsTheName(t *testing.T) {
	stop := filepath.Join(t.TempDir(), "stop")
	fx := newMCPFixture(t, map[string]string{"stopfile": stop}, `{`+mcpHandArgs+`,"idle":"0"}`)
	fx.rename(t, mcpToken)
	fx.h.vars["HAND_TEST_MCP_BACKOFF"] = "10ms"
	fx.realClock()
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	fx.crash(t, stop, hmcp.MCPFailRestarts)
	mcpEventually(t, "the alert", func() bool { return len(fx.mcpAlerts(t)) == 1 })
	texts := []string{fx.h.ok("mcp", "status"), fx.mcpAlerts(t)[0].Text}
	rows := checkRows(t, fx.doctor(t))
	for check, row := range rows {
		texts = append(texts, check, row[0], row[1])
	}
	texts = append(texts, fx.events(t)...)
	noToken(t, texts...)
	if !strings.Contains(texts[1], "server service keeps failing") {
		t.Fatalf("alert = %s", texts[1])
	}
	if row, ok := rows["mcp service service #1"]; !ok || row[0] != "warn" {
		t.Fatalf("rows = %v", rows)
	}
}

func (fx *mcpFixture) doctor(t *testing.T) string {
	t.Helper()
	out, _, _ := fx.h.run("doctor")
	return out
}

func TestMCPStatusStatesFollowTheServiceAndItsWorkers(t *testing.T) {
	fx := newMCPFixture(t, map[string]string{"reap": "1"}, `{`+mcpHandArgs+`,"idle":"0"}`)
	fx.realClock()
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	if status := fx.h.ok("mcp", "status"); !strings.Contains(status, "browser,up,") || !strings.Contains(status, ",0,1\n") {
		t.Fatalf("status = %s", status)
	}
	fx.h.ok("attempt", "stop", "a1")
	if status := fx.h.ok("mcp", "status"); !strings.Contains(status, "browser,idle,") || !strings.Contains(status, ",0,0\n") {
		t.Fatalf("status with no worker = %s", status)
	}
	if out, errOut, code := fx.start(fx.task()); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	proc, err := os.FindProcess(fx.servePID(t))
	if err != nil || proc.Kill() != nil {
		t.Fatalf("kill: %v", err)
	}
	mcpEventually(t, "down", func() bool {
		return proc.Signal(syscall.Signal(0)) != nil && strings.Contains(fx.h.ok("mcp", "status"), "browser,down,")
	})
	fx.h.ok("attempt", "stop", "a2")
	if status := fx.h.ok("mcp", "status"); !strings.Contains(status, "browser,stopped,") {
		t.Fatalf("status with no service and no worker = %s", status)
	}
}

func TestMCPSharedServiceTamperedPathFileKeepsTheLoopbackHost(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	port := strconv.Itoa(portOf(t, filepath.Join(fx.h.home, "mcp-run", "browser.port")))
	for i, tampered := range []string{"@evil.example/x", "//evil.example/x", "http://evil.example/x", "mcp", "/a b", "/x?y=1"} {
		if err := os.WriteFile(filepath.Join(fx.h.home, "mcp-run", "browser.path"), []byte(tampered+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, errOut, code := fx.start(fx.task()); code != 0 {
			t.Fatalf("%q: start = %d %s %s", tampered, code, out, errOut)
		}
		gen := fx.generated(t, "a"+strconv.Itoa(i+2))
		if strings.Contains(gen, "evil.example") || !strings.Contains(gen, `"url":"http://127.0.0.1:`+port+`/mcp"`) {
			t.Fatalf("%q: config = %s: the set path must be used when the recorded path is not a clean path", tampered, gen)
		}
	}
}

func TestMCPDoctorRowsFollowTheServiceState(t *testing.T) {
	fx := newMCPFixture(t, map[string]string{"reap": "1"}, `{`+mcpHandArgs+`,"idle":"0"}`)
	fx.realClock()
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	row := func() [2]string {
		t.Helper()
		got, ok := checkRows(t, fx.doctor(t))["mcp service browser"]
		if !ok {
			t.Fatal("no mcp service row")
		}
		return got
	}
	if got := row(); got[0] != "ok" {
		t.Fatalf("row = %v", got)
	}
	run := filepath.Join(fx.h.home, "mcp-run")
	now := fx.h.clock()
	body := now.Add(-time.Minute).Format(time.RFC3339) + "\n"
	if err := os.WriteFile(filepath.Join(run, "browser.restarts"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := row(); got[0] != "warn" || !strings.Contains(got[1], "restarted 1 time(s) in the last hour") || !strings.Contains(got[1], "mcp-run/browser.log") {
		t.Fatalf("row = %v", got)
	}
	body = strings.Repeat(now.Add(-time.Minute).Format(time.RFC3339)+"\n", hmcp.MCPFailRestarts)
	if err := os.WriteFile(filepath.Join(run, "browser.restarts"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := row(); got[0] != "warn" || !strings.Contains(got[1], "keeps failing") || !strings.Contains(got[1], "1 worker(s)") {
		t.Fatalf("row = %v", got)
	}
	if err := os.Remove(filepath.Join(run, "browser.restarts")); err != nil {
		t.Fatal(err)
	}
	proc, err := os.FindProcess(fx.servePID(t))
	if err != nil || proc.Kill() != nil {
		t.Fatalf("kill: %v", err)
	}
	mcpEventually(t, "the down row", func() bool {
		return proc.Signal(syscall.Signal(0)) != nil && row()[0] == "warn" && strings.Contains(row()[1], "does not answer")
	})
	if got := row(); !strings.Contains(got[1], "1 worker(s)") || !strings.Contains(got[1], "hand attempt start") {
		t.Fatalf("row = %v", got)
	}
	fx.h.ok("attempt", "stop", "a1")
	if got := row(); got[0] != "info" || !strings.Contains(got[1], "not running") {
		t.Fatalf("row = %v", got)
	}
}

func TestMCPDoctorHasNoServiceRowWithoutAService(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	for check := range checkRows(t, fx.doctor(t)) {
		if strings.HasPrefix(check, "mcp service") {
			t.Fatalf("row %q with no service", check)
		}
	}
}

func TestMCPGcRemovesOnlyOldGeneratedConfigsNoAttemptNamesAndLeavesScopedRunsAlone(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	gen := filepath.Join(fx.h.home, "mcp-run", "gen")
	entries, err := os.ReadDir(gen)
	if err != nil || len(entries) != 1 {
		t.Fatalf("gen = %v, %v", entries, err)
	}
	used := entries[0].Name()
	old := filepath.Join(gen, strings.Repeat("a", 16)+".json")
	fresh := filepath.Join(gen, strings.Repeat("b", 16)+".json")
	for _, p := range []string{old, fresh} {
		if err := os.WriteFile(p, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-90 * 24 * time.Hour)
	for _, p := range []string{old, filepath.Join(gen, used)} {
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
	}
	fx.realClock()
	dry := fx.h.ok("gc", "--older-than", "30d")
	if !strings.Contains(dry, "mcp-run/gen,1,") || !strings.Contains(dry, "total_files: 1") {
		t.Fatalf("dry run = %s: want only the old config nobody names", dry)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("a dry run removed a file")
	}
	scoped := fx.h.ok("gc", "--older-than", "30d", "--yes", "reports")
	if _, err := os.Stat(old); err != nil || strings.Contains(scoped, "mcp-run/gen") {
		t.Fatalf("a scoped gc touched the generated configs: %s, %v", scoped, err)
	}
	fx.h.ok("gc", "--older-than", "30d", "--yes")
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the old unreferenced config stayed: %v", err)
	}
	for _, keep := range []string{filepath.Join(gen, used), fresh} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("gc removed %s: %v", keep, err)
		}
	}
}

func (fx *mcpFixture) assertNoRestart(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(fx.h.home, "mcp-run", fx.name+".restarts")); err == nil {
		t.Fatal("an end on purpose noted a restart time")
	}
	for _, e := range fx.events(t) {
		if strings.HasPrefix(e, "mcp.service_restarted ") || strings.HasPrefix(e, "mcp.service_failed ") {
			t.Fatalf("event %q after an end on purpose", e)
		}
	}
	if alerts := fx.mcpAlerts(t); len(alerts) != 0 {
		t.Fatalf("alerts = %+v after an end on purpose", alerts)
	}
}

func TestMCPSharedServiceStopWithAWorkerAddsNoRestartAndNoAlert(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	fx.realClock()
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	fx.h.ok("mcp", "stop", "browser")
	mcpEventually(t, "the stop event", func() bool { return slices.Contains(fx.events(t), "mcp.service_stopped browser signal") })
	fx.assertNoRestart(t)
}

func TestMCPSharedServiceIdleExitAddsNoRestartAndNoAlert(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"600ms"}`)
	fx.realClock()
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	fx.h.ok("attempt", "stop", "a1")
	mcpEventually(t, "the idle exit", func() bool { return slices.Contains(fx.events(t), "mcp.service_stopped browser idle") })
	fx.assertNoRestart(t)
}

func TestMCPSharedServiceStartedInsideAFlappingRunRaisesNoSecondAlert(t *testing.T) {
	stop := filepath.Join(t.TempDir(), "stop")
	fx := newMCPFixture(t, map[string]string{"stopfile": stop}, `{`+mcpHandArgs+`,"idle":"0"}`)
	fx.h.vars["HAND_TEST_MCP_BACKOFF"] = "10ms"
	fx.realClock()
	if err := os.MkdirAll(filepath.Join(fx.h.home, "mcp-run"), 0o700); err != nil {
		t.Fatal(err)
	}
	var five string
	for i := 1; i <= hmcp.MCPFailRestarts; i++ {
		five += time.Now().Add(-time.Duration(i)*time.Minute).UTC().Format(time.RFC3339) + "\n"
	}
	if err := os.WriteFile(filepath.Join(fx.h.home, "mcp-run", "browser.restarts"), []byte(five), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	fx.crash(t, stop, 2)
	if alerts := fx.mcpAlerts(t); len(alerts) != 0 || fx.failedEvents(t) != 0 {
		t.Fatalf("alerts = %+v: the run was alerted before this service process began", alerts)
	}
}

func TestMCPGcIgnoresACodexRowsUrlsForGeneratedConfigs(t *testing.T) {
	fx := newMCPFixture(t, nil, `{`+mcpHandArgs+`,"idle":"0"}`)
	if out, errOut, code := fx.start("t1"); code != 0 {
		t.Fatalf("start = %d %s %s", code, out, errOut)
	}
	argv, err := json.Marshal([]string{"codex", "-c", `mcp_servers.browser.url="http://127.0.0.1:4100/mcp"`, "prompt"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(fx.h.home, "hand.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE attempt SET argv = ? WHERE id = 1`, string(argv)); err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(fx.h.home, "mcp-run", "gen")
	unused := filepath.Join(gen, strings.Repeat("c", 16)+".json")
	if err := os.WriteFile(unused, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-90 * 24 * time.Hour)
	if err := os.Chtimes(unused, past, past); err != nil {
		t.Fatal(err)
	}
	fx.realClock()
	dry := fx.h.ok("gc", "--older-than", "30d")
	if !strings.Contains(dry, "mcp-run/gen,1,") {
		t.Fatalf("dry run = %s: want the unused config removable beside a codex row", dry)
	}
}
