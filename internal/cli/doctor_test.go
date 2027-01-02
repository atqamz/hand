package cli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/update"
)

type doctorFixture struct {
	h     *harness
	id    string
	tools string
	self  string
	srv   *fakeuhp.Server
}

func newDoctorFixture(t *testing.T) *doctorFixture {
	t.Helper()
	channel := cli.Channel
	t.Cleanup(func() { cli.Channel = channel })
	cli.Channel = "stable"
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fx := &doctorFixture{h: newHarness(t), tools: fakeBin(t), self: filepath.Dir(self)}
	h := fx.h
	fakebin.Install(t, fx.tools, "git", "fake", map[string]string{"on --version": "git version 2.51.0\n", "on config": "true\n"})
	h.vars["PATH"] = fx.tools + string(os.PathListSeparator) + fx.self
	h.vars["HOME"] = t.TempDir()
	h.vars["CODEX_HOME"] = t.TempDir()
	if err := os.WriteFile(filepath.Join(h.vars["CODEX_HOME"], "models_cache.json"), []byte(`{"models":[{"slug":"gpt-6-luna","supported_reasoning_levels":[{"effort":"low"}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	pinnable(t, h, "0.14.3")
	h.vars["HAND_LUVUS_SOCKET"] = fakeuhp.ShortSocket(t)
	fx.id = field(h.ok("init"), "id")
	fx.srv = fakeuhp.Start(t, h.vars["HAND_LUVUS_SOCKET"])
	fx.serve("0.14.3")
	fx.board(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+fx.id+"/proof" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, strings.Repeat("ab", 32))
	})
	if runtime.GOOS == "linux" {
		run := t.TempDir()
		if err := os.MkdirAll(filepath.Join(run, "systemd"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(run, "systemd", "private"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		fakebin.Install(t, fx.tools, "systemd-run", "fake", nil)
		fakebin.Install(t, fx.tools, "loginctl", "fake", map[string]string{"on show-user": "yes\n"})
		fakebin.Install(t, fx.tools, "systemctl", "fake", map[string]string{"on --user": "LoadState=loaded\nUnitFileState=enabled\nWantedBy=default.target\n"})
		h.vars["XDG_RUNTIME_DIR"] = run
	}
	return fx
}

func (fx *doctorFixture) serve(version string) {
	fx.srv.Handle("ping", func(json.RawMessage) (any, error) { return map[string]any{"type": "pong", "version": version}, nil })
}

func (fx *doctorFixture) board(handler http.HandlerFunc) {
	srv := httptest.NewServer(handler)
	fx.h.t.Cleanup(srv.Close)
	if err := os.WriteFile(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "board.addr"), []byte(strings.TrimPrefix(srv.URL, "http://")+"\n"), 0o644); err != nil {
		fx.h.t.Fatal(err)
	}
}

func (fx *doctorFixture) remove(path string) {
	if err := os.Remove(path); err != nil {
		fx.h.t.Fatal(err)
	}
}

func (fx *doctorFixture) removeAll(path string) {
	if err := os.RemoveAll(path); err != nil {
		fx.h.t.Fatal(err)
	}
}

func (fx *doctorFixture) removeHarnesses() {
	for _, name := range state.Harnesses {
		if name == "commandcode" {
			name = "command-code"
		}
		fx.remove(exe(fx.tools, name))
	}
}

func (fx *doctorFixture) write(path, body string) {
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		fx.h.t.Fatal(err)
	}
}

func checkRows(t *testing.T, out string) map[string][2]string {
	t.Helper()
	rows := map[string][2]string{}
	_, table, ok := strings.Cut(out, "{check,state,fix}:\n")
	if !ok {
		t.Fatalf("no checks in %q", out)
	}
	for _, l := range strings.Split(table, "\n") {
		cells, ok := strings.CutPrefix(l, "  ")
		if !ok || strings.HasPrefix(cells, "- ") {
			break
		}
		check, rest, _ := strings.Cut(cells, ",")
		level, fix, _ := strings.Cut(rest, ",")
		rows[check] = [2]string{level, fix}
	}
	return rows
}

func TestDoctorPassesOnAHealthyFleet(t *testing.T) {
	fx := newDoctorFixture(t)
	holdWatchLock(t, fx.h.home)
	out := fx.h.ok("doctor")
	has(t, "doctor", out, "version: "+cli.Version+"\n", "channel: stable\n", "git: 2.51.0\n", "server: 0.14.3\n")
	if !strings.HasPrefix(field(out, "luvus"), "0.14.3 ") {
		t.Fatalf("luvus = %q", field(out, "luvus"))
	}
	rows := checkRows(t, out)
	want := []string{"hand", "git", "harness claude", "harness codex", "harness opencode", "harness agy", "harness copilot", "harness omp", "signed in claude", "signed in codex", "luvus pin", "hand.version", "schema", "database", "fleet", "routing.json", "skills", "memory", "luvus server", "board", "watcher"}
	if runtime.GOOS == "linux" {
		want = append(want, "systemd", "linger", "board at boot")
	}
	if runtime.GOOS != "windows" {
		want = append(want, "modes", "harness commandcode")
	}
	for _, check := range want {
		if rows[check] != [2]string{"ok", `""`} {
			t.Fatalf("%s = %q in %q", check, rows[check], out)
		}
	}
	if row := rows["harness commandcode"]; runtime.GOOS == "windows" && (row[0] != "info" || !strings.Contains(row[1], "unsupported on Windows") || !strings.Contains(row[1], "node script")) {
		t.Fatalf("harness commandcode = %q in %q", row, out)
	}
	if row, ok := rows["phone"]; ok {
		t.Fatalf("phone row = %q in %q", row, out)
	}
	for _, name := range state.Harnesses {
		if _, listed := rows["models "+name]; name == "commandcode" && runtime.GOOS == "windows" && !listed {
			continue
		}
		if row := rows["models "+name]; row[0] != "info" || !strings.Contains(row[1], "no list yet; run `hand models --refresh "+name+"`") {
			t.Fatalf("models %s = %q in %q", name, row, out)
		}
	}
	if row := rows["iroh"]; row[0] != "info" || !strings.Contains(row[1], "not installed") {
		t.Fatalf("iroh = %q with no hand-iroh in %q", row, out)
	}
	if row := rows["desktop"]; row[0] != "info" || !(strings.Contains(row[1], "not installed") || strings.Contains(row[1], "unsupported on ")) {
		t.Fatalf("desktop = %q in %q", row, out)
	}
	unknown := []string{"signed in opencode", "signed in agy", "signed in copilot", "signed in omp"}
	if runtime.GOOS != "windows" {
		unknown = append(unknown, "signed in commandcode")
	}
	for _, check := range unknown {
		if row := rows[check]; row[0] != "unknown" || !strings.Contains(row[1], "has no status command Hand can run") {
			t.Fatalf("%s = %q in %q", check, row, out)
		}
	}
	if len(rows) != len(want)+len(unknown)+13 {
		t.Fatalf("rows = %d, want %d: %q", len(rows), len(want)+len(unknown)+13, out)
	}
}

const claudeAnswer = `{"type":"control_response","response":{"subtype":"success","request_id":"hand-models","response":{"models":[{"value":"opus","displayName":"Opus","supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"]},{"value":"acme-opus","displayName":"Acme","supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"]}],"account":{"email":"INVENTED-SECRET-DO-NOT-LEAK"}}}}` + "\n"

func TestDoctorReportsWhatEachHarnessListed(t *testing.T) {
	fx := newDoctorFixture(t)
	fakebin.Install(t, fx.tools, "claude", "fake", map[string]string{"on --version": "claude 9.9\n", "on -p": claudeAnswer})
	fx.h.ok("models", "--refresh")
	out := fx.h.ok("doctor")
	rows := checkRows(t, out)
	for check, want := range map[string]string{
		"models claude":   "2 detected (built-in 1, custom 1), cache <1m old",
		"models codex":    "1 detected (discovered 1), cache <1m old",
		"models agy":      "1 detected (discovered 1), cache <1m old",
		"models copilot":  "3 detected (discovered 3), cache <1m old",
		"models omp":      "2 detected (discovered 2), cache <1m old",
		"models opencode": "no list: opencode models --standalone printed no model names",
	} {
		if row := rows[check]; row[0] != "info" || !strings.Contains(row[1], want) {
			t.Fatalf("%s = %q, want %q in %q", check, row, want, out)
		}
	}
	if strings.Contains(out, "INVENTED-SECRET-DO-NOT-LEAK") {
		t.Fatalf("doctor printed the secret: %q", out)
	}
	fx.h.advance(2 * time.Hour)
	if row := checkRows(t, fx.h.ok("doctor"))["models claude"]; !strings.Contains(row[1], "cache 2h old; stale") {
		t.Fatalf("models claude after 2 hours = %q", row)
	}
}

func noHarnessFix() string {
	if runtime.GOOS == "windows" {
		return "install one of claude, codex, opencode, agy, copilot or omp, or add its folder to PATH"
	}
	return "install one of claude, codex, opencode, agy, copilot, omp or commandcode, or add its folder to PATH"
}

func headlessOnly(fx *doctorFixture) {
	if runtime.GOOS != "linux" {
		fx.h.t.Skip("linger and the boot unit are checked on Linux only")
	}
}

func TestDoctorNamesTheFixForEachProblem(t *testing.T) {
	for _, c := range []struct {
		name, check, level, fix string
		exit                    int
		break_                  func(fx *doctorFixture)
	}{
		{"hand not on PATH", "hand", "warn", "PATH does not lead to this binary; put ", 0, func(fx *doctorFixture) { fx.h.vars["PATH"] = fx.tools }},
		{"source build", "hand", "info", "--channel edge or --channel stable", 0, func(*doctorFixture) { cli.Channel = "source" }},
		{"no git", "git", "fail", "install git", 1, func(fx *doctorFixture) { fx.remove(exe(fx.tools, "git")) }},
		{"no codex list", "models codex", "info", "no list yet; run `hand models --refresh codex`", 0, func(fx *doctorFixture) {}},
		{"agy signed out", "models agy", "info", "no list: agy is not signed in; run agy and sign in", 0, func(fx *doctorFixture) {
			fakebin.Install(fx.h.t, fx.tools, "agy", "fake", map[string]string{"on --version": "agy 1\n", "exit": "1", "stderr": "Error: Please sign in to view available models."})
			fx.h.ok("models", "--refresh", "agy")
		}},
		{"no systemd user session", "systemd", "info", "detached processes", 0, func(fx *doctorFixture) {
			if runtime.GOOS != "linux" {
				fx.h.t.Skip("systemd is checked on Linux only")
			}
			delete(fx.h.vars, "XDG_RUNTIME_DIR")
		}},
		{"claude signed out", "signed in claude", "fail", "not signed in; run `claude auth login`", 1, func(fx *doctorFixture) {
			fakebin.Install(fx.h.t, fx.tools, "claude", "fake", map[string]string{"on --version": "claude 9.9\n", "exit": "1", "stderr": "INVENTED-SECRET-DO-NOT-LEAK\n"})
		}},
		{"codex signed out", "signed in codex", "fail", "not signed in; run `codex login`", 1, func(fx *doctorFixture) {
			fakebin.Install(fx.h.t, fx.tools, "codex", "fake", map[string]string{"on --version": "codex 9.9\n", "exit": "1", "stderr": "INVENTED-SECRET-DO-NOT-LEAK\n"})
		}},
		{"claude signed in", "signed in claude", "ok", "", 0, func(fx *doctorFixture) {
			fakebin.Install(fx.h.t, fx.tools, "claude", "fake", map[string]string{"on --version": "claude 9.9\n", "on auth": "{\"loggedIn\":true,\"token\":\"INVENTED-SECRET-DO-NOT-LEAK\"}\n"})
		}},
		{"claude status cannot run", "signed in claude", "unknown", "could not be run", 0, func(fx *doctorFixture) {
			fakebin.Install(fx.h.t, fx.tools, "claude", "fake", map[string]string{"on --version": "claude 9.9\n", "exit": "2", "stderr": "INVENTED-SECRET-DO-NOT-LEAK\n"})
		}},
		{"gh signed out", "signed in gh", "warn", "not signed in; run `gh auth login`", 0, func(fx *doctorFixture) {
			fakebin.Install(fx.h.t, fx.tools, "gh", "fake", map[string]string{"exit": "1", "stderr": "INVENTED-SECRET-DO-NOT-LEAK\n"})
		}},
		{"gh signed in", "signed in gh", "ok", "", 0, func(fx *doctorFixture) {
			fakebin.Install(fx.h.t, fx.tools, "gh", "fake", map[string]string{"on auth": "Token: INVENTED-SECRET-DO-NOT-LEAK\n"})
		}},
		{"no gh", "signed in gh", "", "", 0, func(*doctorFixture) {}},
		{"no linger", "linger", "fail", "run `loginctl enable-linger`", 1, func(fx *doctorFixture) {
			headlessOnly(fx)
			fakebin.Install(fx.h.t, fx.tools, "loginctl", "fake", map[string]string{"on show-user": "no\n"})
		}},
		{"loginctl fails", "linger", "unknown", "could not be run", 0, func(fx *doctorFixture) {
			headlessOnly(fx)
			fakebin.Install(fx.h.t, fx.tools, "loginctl", "fake", map[string]string{"exit": "1"})
		}},
		{"no board unit", "board at boot", "fail", "hand unit board --headless", 1, func(fx *doctorFixture) {
			headlessOnly(fx)
			fakebin.Install(fx.h.t, fx.tools, "systemctl", "fake", map[string]string{"on --user": "LoadState=not-found\nUnitFileState=\nWantedBy=\n"})
		}},
		{"board unit disabled", "board at boot", "fail", "systemctl --user enable --now secondhand-board", 1, func(fx *doctorFixture) {
			headlessOnly(fx)
			fakebin.Install(fx.h.t, fx.tools, "systemctl", "fake", map[string]string{"on --user": "LoadState=loaded\nUnitFileState=disabled\nWantedBy=\n"})
		}},
		{"board unit waits for a graphical session", "board at boot", "fail", "reenable secondhand-board", 1, func(fx *doctorFixture) {
			headlessOnly(fx)
			fakebin.Install(fx.h.t, fx.tools, "systemctl", "fake", map[string]string{"on --user": "LoadState=loaded\nUnitFileState=enabled\nWantedBy=graphical-session.target\n"})
		}},
		{"no user session", "linger", "unknown", "no systemd user session", 0, func(fx *doctorFixture) {
			headlessOnly(fx)
			delete(fx.h.vars, "XDG_RUNTIME_DIR")
		}},
		{"desktop session", "linger", "", "", 0, func(fx *doctorFixture) {
			headlessOnly(fx)
			fx.h.vars["WAYLAND_DISPLAY"] = "wayland-1"
		}},
		{"pin changed", "luvus pin", "fail", "changed on disk", 1, func(fx *doctorFixture) {
			pinned := strings.TrimPrefix(field(fx.h.ok("luvus", "show"), "pin"), "0.14.3 ")
			if err := os.Chmod(pinned, 0o755); err != nil {
				fx.h.t.Fatal(err)
			}
			fx.remove(pinned)
			fx.write(pinned, "tampered\n")
		}},
		{"no pin", "luvus pin", "warn", "pin it with `hand luvus pin`", 0, func(fx *doctorFixture) {
			fx.remove(filepath.Join(fleet.LuvusStore(fx.h.home), "pin.json"))
		}},
		{"no luvus at all", "luvus pin", "fail", "no Luvus is pinned or on PATH", 1, func(fx *doctorFixture) {
			fx.remove(filepath.Join(fleet.LuvusStore(fx.h.home), "pin.json"))
			fx.remove(exe(fx.tools, "luvus"))
		}},
		{"broken database", "schema", "fail", "", 1, func(fx *doctorFixture) { fx.write(filepath.Join(fx.h.home, "hand.db"), "not a database") }},
		{"not registered", "fleet", "fail", "run `hand init` here", 1, func(fx *doctorFixture) {
			fx.remove(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "index", fx.id))
		}},
		{"bad routing.json", "routing.json", "fail", "routing.json", 1, func(fx *doctorFixture) { fx.write(filepath.Join(fx.h.home, "routing.json"), "{") }},
		{"no harness installed", "harness", "warn", noHarnessFix(), 0, (*doctorFixture).removeHarnesses},
		{"routing.json with profiles", "routing.json", "fail", `was removed; delete the key and start workers with --harness, --model and --effort`, 1, func(fx *doctorFixture) {
			fx.write(filepath.Join(fx.h.home, "routing.json"), `{"profiles":{}}`)
		}},
		{"memory over budget", "memory", "warn", "memory/operator.md is 5508 bytes, budget 4000; largest lines: 2=3000, 3=2500, 1=5; split it, see the secondhand skill", 0, func(fx *doctorFixture) {
			fx.write(filepath.Join(fx.h.home, "memory", "operator.md"), "short\n"+strings.Repeat("x", 3000)+"\n"+strings.Repeat("y", 2500)+"\n")
		}},
		{"stray operator file", "memory", "warn", "memory/operator.abc.md, memory/operator.def.md never shown by `hand orient`; move each into memory/operator/", 0, func(fx *doctorFixture) {
			fx.write(filepath.Join(fx.h.home, "memory", "operator.def.md"), "x\n")
			fx.write(filepath.Join(fx.h.home, "memory", "operator.abc.md"), "x\n")
			fx.write(filepath.Join(fx.h.home, "memory", "operator.md.bak"), "x\n")
		}},
		{"over budget and stray", "memory", "warn", "split it, see the secondhand skill; memory/operator.abc.md never shown", 0, func(fx *doctorFixture) {
			fx.write(filepath.Join(fx.h.home, "memory", "operator.md"), strings.Repeat("x", 4001)+"\n")
			fx.write(filepath.Join(fx.h.home, "memory", "operator.abc.md"), "x\n")
		}},
		{"core at the budget", "memory", "ok", "", 0, func(fx *doctorFixture) {
			fx.write(filepath.Join(fx.h.home, "memory", "operator.md"), strings.Repeat("x", 3999)+"\n")
		}},
		{"no memory folder", "memory", "ok", "", 0, func(fx *doctorFixture) { fx.removeAll(filepath.Join(fx.h.home, "memory")) }},
		{"memory faults by line", "memory", "warn", "memory/operator.md:1 ended on 2020-01-01; memory/operator.md:2 names `memory/gone.md`, which does not exist; repair as references/operator-memory.md", 0, func(fx *doctorFixture) {
			fx.write(filepath.Join(fx.h.home, "memory", "operator.md"), "- Old (until 2020-01-01).\n- See `memory/gone.md`.\n")
		}},
		{"more faults than are named", "memory", "warn", "memory/operator.md:30 ended on 2020-01-01; and 5 more, shown once these are repaired", 0, func(fx *doctorFixture) {
			fx.write(filepath.Join(fx.h.home, "memory", "operator.md"), strings.Repeat("- x (until 2020-01-01)\n", 35))
		}},
		{"pictures and old handoffs", "memory", "info", "memory/ holds 1 picture(s), 0.0 KB; pictures belong under reports/ or shots/; 2 old handoff note(s) memory/handoff-*.md; move them into memory/archive/handoffs/", 0, func(fx *doctorFixture) {
			for _, name := range []string{"a.png", "handoff-s1.md", "handoff-s2.md", "handoff.md"} {
				fx.write(filepath.Join(fx.h.home, "memory", name), "x")
			}
		}},
		{"server stale", "luvus server", "warn", "run `hand update`", 0, func(fx *doctorFixture) { fx.serve("0.14.2") }},
		{"server not running", "luvus server", "info", "not running", 0, func(fx *doctorFixture) {
			fx.h.vars["HAND_LUVUS_SOCKET"] = filepath.Join(fx.h.t.TempDir(), "none.sock")
		}},
		{"no board", "board", "warn", "no board is running", 0, func(fx *doctorFixture) {
			fx.remove(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "board.addr"))
		}},
		{"another board", "board", "warn", "no board for this fleet answers", 0, func(fx *doctorFixture) { fx.board(http.NotFound) }},
		{"no supervisor", "watcher", "info", "none is needed until a supervisor starts", 0, func(*doctorFixture) {}},
		{"no watcher", "watcher", "warn", "a supervisor runs but no watcher does", 0, func(fx *doctorFixture) {
			st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), time.Now)
			if err != nil {
				fx.h.t.Fatal(err)
			}
			defer st.Close()
			if _, err := st.AddSupervisor(context.Background(), state.SupervisorSpec{Harness: "claude", Argv: []string{"claude"}}); err != nil {
				fx.h.t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := newDoctorFixture(t)
			c.break_(fx)
			out, errOut, code := fx.h.run("doctor")
			if row := checkRows(t, out)[c.check]; code != c.exit || row[0] != c.level || !strings.Contains(row[1], c.fix) {
				t.Fatalf("code=%d %s=%q stderr=%q out=%q", code, c.check, row, errOut, out)
			}
			if strings.Contains(out+errOut, "INVENTED-SECRET-DO-NOT-LEAK") {
				t.Fatalf("doctor printed the secret: %q %q", out, errOut)
			}
			if c.exit != 0 && !strings.Contains(errOut, "check(s) failed; follow their fix lines") {
				t.Fatalf("stderr = %q", errOut)
			}
		})
	}
}

func TestDoctorChecksLongPathsOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("core.longpaths matters on Windows only")
	}
	fx := newDoctorFixture(t)
	fakebin.Install(t, fx.tools, "git", "fake", map[string]string{"on --version": "git version 2.51.0.windows.1\n", "on config": "false\n"})
	if row := checkRows(t, fx.h.ok("doctor"))["git"]; row[0] != "warn" || !strings.Contains(row[1], "git config --global core.longpaths true") {
		t.Fatalf("git = %q", row)
	}
}

func TestDoctorReadsTheOmpCacheFromTheFleetHomeWhateverTheWorkingDirectory(t *testing.T) {
	fx := newDoctorFixture(t)
	fx.h.vars["PI_CODING_AGENT_DIR"] = ".omp-agent"
	fx.h.ok("models", "--refresh", "omp")
	t.Chdir(t.TempDir())
	row := checkRows(t, fx.h.ok("doctor"))["models omp"]
	if row[0] != "info" || strings.Contains(row[1], "stale") {
		t.Fatalf("models omp = %q", row)
	}
}

func TestDoctorTestsTheModesOfHandsFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no file modes")
	}
	fx := newDoctorFixture(t)
	root, err := filepath.EvalSymlinks(fx.h.vars["SECONDHAND_HOME"])
	if err != nil {
		t.Fatal(err)
	}
	logins := filepath.Join(root, "accounts")
	if err := os.Mkdir(logins, 0o700); err != nil {
		t.Fatal(err)
	}
	probe := *cli.ModesEnforced
	t.Cleanup(func() { *cli.ModesEnforced = probe })
	noModes := func(dir string) (bool, error) { return dir != root, nil }
	noTest := func(dir string) (bool, error) {
		if dir == root {
			return false, os.ErrPermission
		}
		return true, nil
	}
	for _, c := range []struct {
		mode  os.FileMode
		probe func(string) (bool, error)
		state string
		fix   []string
	}{
		{0o700, probe, "ok", nil},
		{0o750, probe, "warn", []string{logins, "0750", "chmod 700"}},
		{0o700, noModes, "warn", []string{root, "encrypt the volume"}},
		{0o700, noTest, "warn", []string{root, "could not test"}},
	} {
		if err := os.Chmod(logins, c.mode); err != nil {
			t.Fatal(err)
		}
		*cli.ModesEnforced = c.probe
		out := fx.h.ok("doctor")
		row := checkRows(t, out)["modes"]
		if row[0] != c.state {
			t.Errorf("modes = %q, want %s", row, c.state)
		}
		has(t, "modes", row[1], c.fix...)
	}
}

func TestDoctorRepairsNothing(t *testing.T) {
	fx := newDoctorFixture(t)
	link := filepath.Join(fx.h.vars["SECONDHAND_HOME"], "index", fx.id)
	fx.remove(link)
	fx.remove(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "board.addr"))
	if _, _, code := fx.h.run("doctor"); code != 1 {
		t.Fatalf("code = %d", code)
	}
	for _, path := range []string{link, filepath.Join(fx.h.vars["SECONDHAND_HOME"], "board.addr"), filepath.Join(fx.h.home, "board.token")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s exists after doctor: %v", path, err)
		}
	}
}

func TestDoctorOutsideAFleet(t *testing.T) {
	fx := newDoctorFixture(t)
	fx.h.vars["HAND_HOME"], fx.h.cwd = "", t.TempDir()
	out := fx.h.ok("doctor")
	rows := checkRows(t, out)
	if rows["fleet"][0] != "info" || !strings.Contains(rows["fleet"][1], "not inside a fleet home") || !strings.Contains(rows["fleet"][1], "the fleet checks were skipped") {
		t.Fatalf("fleet = %q", rows["fleet"])
	}
	for _, check := range []string{"schema", "routing.json", "luvus server", "board", "watcher"} {
		if _, ok := rows[check]; ok {
			t.Fatalf("%s checked outside a fleet: %q", check, out)
		}
	}
	if rows["luvus pin"][0] != "info" || !strings.Contains(rows["luvus pin"][1], "belongs to a fleet") || rows["git"][0] != "ok" {
		t.Fatalf("rows = %q", rows)
	}
	fx.h.vars["HAND_HOME"] = t.TempDir()
	if out, _, code := fx.h.run("doctor"); code != 1 || !strings.Contains(checkRows(t, out)["fleet"][1], "no hand home at") {
		t.Fatalf("a HAND_HOME without a fleet: code=%d out=%q", code, out)
	}
	fx.h.vars["HAND_HOME"], fx.h.vars["SECONDHAND_HOME"], fx.h.vars["HOME"] = "", "", ""
	if out, _, code := fx.h.run("doctor"); code != 1 || checkRows(t, out)["luvus pin"][0] != "fail" || !strings.Contains(checkRows(t, out)["fleet"][1], "the fleet checks were skipped") {
		t.Fatalf("no secondhand folder: code=%d out=%q", code, out)
	}
	if _, errOut, code := fx.h.run("doctor", "extra"); code != 2 || !strings.Contains(errOut, "doctor: want 0 argument(s)") {
		t.Fatalf("usage: code=%d stderr=%q", code, errOut)
	}
}

func TestDoctorReportsAStaleWatchUnit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd user units are linux-only")
	}
	fx := newDoctorFixture(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	target, err := update.Target(exe)
	if err != nil {
		t.Fatal(err)
	}
	unit := "secondhand-watch-gone.service"
	row := func(t *testing.T, home, path, description, files, units string) [2]string {
		t.Helper()
		dir := t.TempDir()
		fragment := filepath.Join(dir, unit)
		if err := os.WriteFile(fragment, []byte("[Unit]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		shown := filepath.Join(dir, "show")
		body := fmt.Sprintf("Id=%s\nLoadState=loaded\nTransient=no\nFragmentPath=%s\nExecStart={ path=%s ; argv[]=%s watch ; ignore_errors=no }\nEnvironment=HAND_HOME=%s\nDescription=%s\n\n", unit, fragment, path, path, home, description)
		if err := os.WriteFile(shown, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n*secondhand-board.service*) printf 'LoadState=loaded\\nUnitFileState=enabled\\nWantedBy=default.target\\n';;\n*list-unit-files*) printf '%%s\\n' '%s';;\n*list-units*) printf '%%s\\n' '%s';;\n*show*) /bin/cat %s;;\nesac\n", files, units, shown)
		_ = os.Remove(filepath.Join(fx.tools, "systemctl"))
		if err := fakebin.WriteExecutable(filepath.Join(fx.tools, "systemctl"), []byte(script)); err != nil {
			t.Fatal(err)
		}
		out := fx.h.ok("doctor")
		got, ok := checkRows(t, out)["watch unit"]
		if !ok || got[0] != "warn" || !strings.Contains(got[1], unit) {
			t.Fatalf("watch unit = %q in %q", got, out)
		}
		return got
	}
	foreign := "Hand did not write it; run `systemctl --user disable --now " + unit + "`"
	for _, tc := range []struct {
		name, home, path, desc, files, units, why, fix string
	}{
		{"missing", filepath.Join(t.TempDir(), "gone"), "/bin/sh", "my watcher", unit + " enabled", "", "(missing)", foreign},
		{"relative", "relative/home", "/bin/sh", "my watcher", unit + " enabled", "", "(relative HAND_HOME)", foreign},
		{"unregistered", t.TempDir(), "/bin/sh", "my watcher", unit + " enabled", "", "(no registered fleet)", foreign},
		{"replaced", fx.h.home, "/bin/sh", "my watcher", unit + " enabled", fleet.WatchUnit(fx.id) + ".service loaded active running", "(the watcher runs as the transient unit)", foreign},
		{"hand-written", filepath.Join(t.TempDir(), "gone"), target, "Hand watcher for gone", unit + " enabled", "", "(missing)", "run `hand update` to remove it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := row(t, tc.home, tc.path, tc.desc, tc.files, tc.units)
			if !strings.Contains(got[1], tc.why) || !strings.Contains(got[1], tc.fix) {
				t.Fatalf("watch unit = %q, want %q and %q", got[1], tc.why, tc.fix)
			}
		})
	}
}

func TestDoctorFailsACopyWhoseRecordNamesALiveHome(t *testing.T) {
	fx := newDoctorFixture(t)
	cp := t.TempDir()
	for _, name := range []string{"hand.db", "board.token"} {
		if b, err := os.ReadFile(filepath.Join(fx.h.home, name)); err == nil {
			if err := os.WriteFile(filepath.Join(cp, name), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	record, err := json.Marshal(fleet.HomesRecord{Homes: []string{fx.h.home}, Current: fx.h.home})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cp, fleet.HomeFile), append(record, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(fx.h.vars["SECONDHAND_HOME"])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index", fx.id), []byte(cp+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.h.home, fx.h.cwd = cp, cp
	out, errOut, code := fx.h.run("doctor")
	if code != 1 {
		t.Fatalf("doctor = %d: %q %q", code, out, errOut)
	}
	if row := checkRows(t, out)["fleet"]; row[0] != "fail" || !strings.Contains(row[1], "copy") {
		t.Fatalf("fleet = %q in %q", row, out)
	}
}

func TestDoctorWarnsOfACodexWhosePromptLuvusCannotSeeOnWindowsOnly(t *testing.T) {
	fx := newDoctorFixture(t)
	fakebin.Install(t, fx.tools, "codex", "fake", map[string]string{"on --version": "codex-cli 0.174.0\n"})
	old := *cli.DoctorOS
	t.Cleanup(func() { *cli.DoctorOS = old })
	live, stopped := fx.h.vars["HAND_LUVUS_SOCKET"], fakeuhp.ShortSocket(t)
	for _, c := range []struct{ goos, pin, server, warns string }{
		{"linux", "0.14.3", "0.14.3", ""},
		{"windows", "0.14.3", "0.14.3", "0.14.3"},
		{"windows", "0.14.3", "", "0.14.3"},
		{"windows", "0.14.3", "0.15.0", ""},
		{"windows", "0.15.0", "0.14.3", "0.14.3"},
		{"windows", "0.15.0", "", ""},
	} {
		pinnable(t, fx.h, c.pin)
		fx.h.ok("luvus", "pin")
		fx.h.vars["HAND_LUVUS_SOCKET"] = stopped
		if c.server != "" {
			fx.h.vars["HAND_LUVUS_SOCKET"] = live
			fx.serve(c.server)
		}
		*cli.DoctorOS = c.goos
		row := checkRows(t, fx.h.ok("doctor"))["harness codex"]
		if (row[0] == "warn") != (c.warns != "") || c.warns != "" && !strings.Contains(row[1], "Luvus "+c.warns+" cannot see") {
			t.Fatalf("harness codex %+v = %q", c, row)
		}
	}
}
