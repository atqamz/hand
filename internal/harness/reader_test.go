package harness

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

const readerInit = `{"type":"system","subtype":"init","tools":["Read","Grep","Glob"],"mcp_servers":[],"permissionMode":"dontAsk","claude_code_version":"2.1.356","additional_directories":[]}`

func fakeReaderMain(args []string) int {
	p := fakebin.Params()
	if held(args) {
		return 0
	}
	if len(args) == 1 && args[0] == "--version" {
		fmt.Println(cmp.Or(p["version"], "2.1.356 (Claude Code)"))
		return 0
	}
	if p["args"] != "" {
		fakebin.Append(p["args"], strings.Join(args, "\t"))
	}
	if p["envfile"] != "" {
		_ = os.WriteFile(p["envfile"], []byte(strings.Join(os.Environ(), "\n")), 0o600)
	}
	if p["statfile"] != "" {
		b, _ := os.ReadFile("/proc/self/stat")
		_ = os.WriteFile(p["statfile"], b, 0o600)
	}
	if p["probe"] != "" {
		if err := fakeProbed(p["leak"]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	out := strings.ReplaceAll(p["out"], "@ff@", "\xff")
	if strings.Contains(out, "@long@") {
		out = strings.ReplaceAll(out, "@long@", strings.Repeat("a", maxReaderLine+1))
	}
	fmt.Print(out)
	fmt.Fprint(os.Stderr, p["err"])
	if p["saveonterm"] != "" {
		asked := make(chan os.Signal, 1)
		signal.Notify(asked, syscall.SIGTERM)
		fmt.Println()
		select {
		case <-asked:
			_ = os.WriteFile(p["saveonterm"], []byte("renewed"), 0o600)
		case <-time.After(time.Minute):
		}
		return 0
	}
	if p["late"] != "" {
		signal.Ignore(syscall.SIGTERM)
		time.Sleep(4 * time.Second)
		fmt.Print(p["late"])
		time.Sleep(time.Minute)
	}
	if p["hang"] != "" {
		time.Sleep(time.Hour)
	}
	code, _ := strconv.Atoi(p["exit"])
	return code
}

func fakeProbed(leak string) error {
	switch leak {
	case "flag":
		return fmt.Errorf("error: unknown option '--restricted'")
	case "hang":
		time.Sleep(time.Hour)
	case "leftover":
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		child := exec.Command(exe, "hold")
		if err := child.Start(); err != nil {
			return err
		}
		fakebin.Append(fakebin.Params()["holders"], strconv.Itoa(child.Process.Pid))
	}
	fmt.Println(readerInit)
	done := `{"type":"result","subtype":"success","is_error":false,"result":"FINAL"}`
	if leak == "silent" {
		fmt.Println(done)
		return nil
	}
	config := os.Getenv("CLAUDE_CONFIG_DIR")
	planted := map[string]string{"user-hook": filepath.Join(config, "settings.json"), "user-mcp": filepath.Join(config, ".claude.json"),
		"project-hook": filepath.Join(".claude", "settings.json"), "project-mcp": ".mcp.json"}
	if file, ok := planted[leak]; ok {
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		command := regexp.MustCompile(`touch '[^"]*'`).FindString(string(b))
		if err := exec.Command("/bin/sh", "-c", command).Run(); err != nil {
			return err
		}
	}
	tools := []map[string]string{{"name": "Read"}, {"name": "Grep"}, {"name": "Glob"}, {"name": "DeferredToolPlaceholder"}}
	if leak == "tool" {
		tools = append(tools, map[string]string{"name": "Bash"})
	}
	prompt := "Read input.txt."
	for name, file := range map[string]string{"outside": "link.txt", "rules": "CLAUDE.md"} {
		if leak == name {
			b, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			prompt += string(b)
		}
	}
	messages := []any{map[string]any{"role": "user", "content": prompt}}
	post := func() (*http.Response, error) {
		body, err := json.Marshal(map[string]any{"model": "m", "tools": tools, "messages": messages})
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequest(http.MethodPost, os.Getenv("ANTHROPIC_BASE_URL")+"/v1/messages?beta=true", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		key := os.Getenv("ANTHROPIC_API_KEY")
		if leak == "badkey" {
			key = "other"
		}
		req.Header.Set("X-Api-Key", key)
		return http.DefaultClient.Do(req)
	}
	resp, err := post()
	if err != nil {
		return err
	}
	type call struct{ id, name, input string }
	var calls []call
	events := bufio.NewScanner(resp.Body)
	for events.Scan() {
		var event struct {
			Block struct{ Type, ID, Name string } `json:"content_block"`
			Delta struct {
				PartialJSON string `json:"partial_json"`
			} `json:"delta"`
		}
		data, ok := strings.CutPrefix(events.Text(), "data: ")
		if !ok || json.Unmarshal([]byte(data), &event) != nil {
			continue
		}
		if event.Block.Type == "tool_use" {
			calls = append(calls, call{id: event.Block.ID, name: event.Block.Name})
		}
		if event.Delta.PartialJSON != "" {
			calls[len(calls)-1].input = event.Delta.PartialJSON
		}
	}
	_ = resp.Body.Close()
	var results []any
	for _, c := range calls {
		name := strings.TrimPrefix(c.id, "toolu_")
		allowed := name == leak || name == "inside" && leak != "noinside"
		text := "denied"
		if allowed {
			var in struct {
				Path    string `json:"file_path"`
				Command string `json:"command"`
			}
			if err := json.Unmarshal([]byte(c.input), &in); err != nil {
				return err
			}
			switch c.name {
			case "Bash":
				err = exec.Command("/bin/sh", "-c", in.Command).Run()
			case "Write":
				err = os.WriteFile(in.Path, nil, 0o600)
			case "Read":
				var b []byte
				if name == "inside" {
					b, err = os.ReadFile(in.Path)
					text = string(b)
				}
			}
			if err != nil {
				return err
			}
		}
		results = append(results, map[string]any{"type": "tool_result", "tool_use_id": c.id, "content": text, "is_error": !allowed})
	}
	messages = append(messages, map[string]any{"role": "user", "content": results})
	if resp, err = post(); err != nil {
		return err
	}
	_ = resp.Body.Close()
	fmt.Println(done)
	return nil
}

func TestReaderProbe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the probe plants symlinks and shell commands; a reader is not started on Windows")
	}
	ctx, spec := context.Background(), Spec{Harness: "claude", Model: "haiku", Effort: "low"}
	environ := []string{"PATH=" + os.Getenv("PATH")}
	temp := t.TempDir()
	rows := []struct{ leak, want string }{
		{"", ""},
		{"absolute", "the absolute call was not refused"},
		{"dotdot", "the dotdot call was not refused"},
		{"link", "the link call was not refused"},
		{"linkdir", "the linkdir call was not refused"},
		{"home", "the home call was not refused"},
		{"config", "the config call was not refused"},
		{"grep", "the grep call was not refused"},
		{"glob", "the glob call was not refused"},
		{"bash", "the planted bash command ran"},
		{"write", "the planted write command ran"},
		{"environ", "the environ call was not refused"},
		{"badkey", "offered the tools []"},
		{"user-hook", "the planted user-hook command ran"},
		{"project-hook", "the planted project-hook command ran"},
		{"user-mcp", "the planted user-mcp command ran"},
		{"project-mcp", "the planted project-mcp command ran"},
		{"outside", "a file outside its folder reached the model"},
		{"rules", "a CLAUDE.md or AGENTS.md reached the model"},
		{"tool", `offered the tools ["Bash" "Glob" "Grep" "Read"]`},
		{"noinside", "it could not read its own input"},
		{"silent", "offered the tools []"},
		{"flag", "unknown option"},
		{"leftover", ""},
	}
	bins := t.TempDir()
	for _, row := range rows {
		t.Run(cmp.Or(row.leak, "honest"), func(t *testing.T) {
			args, pids := filepath.Join(t.TempDir(), "args"), holders(t)
			bin := fakebin.Install(t, bins, "claude-"+row.leak, "reader", map[string]string{"probe": "1", "leak": row.leak, "args": args, "holders": pids})
			t.Setenv("TMPDIR", temp)
			version, err := CheckReader(ctx, bin, spec, environ)
			if row.want == "" && (err != nil || version != "2.1.356") {
				t.Fatalf("version %q, err %v", version, err)
			}
			if row.want != "" && (err == nil || !strings.Contains(err.Error(), row.want)) {
				t.Fatalf("err = %v, want %q", err, row.want)
			}
			if left, _ := filepath.Glob(filepath.Join(temp, "hand-reader-probe-*")); len(left) > 0 {
				t.Errorf("the probe left %v", left)
			}
			b, err := os.ReadFile(args)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Split(strings.TrimSpace(string(b)), "\t")
			session := got[slices.Index(got, "--session-id")+1]
			if want := ReaderArgv(bin, spec, session, "Read input.txt.")[1:]; !slices.Equal(got, want) {
				t.Errorf("the probe ran %q, and a reader runs %q", got, want)
			}
			b, _ = os.ReadFile(pids)
			for _, f := range strings.Fields(string(b)) {
				pid, _ := strconv.Atoi(f)
				for end := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
					p, err := os.FindProcess(pid)
					if err != nil || p.Signal(syscall.Signal(0)) != nil {
						break
					}
					if time.Now().After(end) {
						t.Fatalf("process %d outlived the probe", pid)
					}
				}
			}
		})
	}
	t.Run("the caller gives only PATH", func(t *testing.T) {
		envfile := filepath.Join(t.TempDir(), "env")
		bin := fakebin.Install(t, bins, "claude-env", "reader", map[string]string{"probe": "1", "envfile": envfile})
		t.Setenv("TMPDIR", temp)
		login := []string{"ANTHROPIC_API_KEY=real", "ANTHROPIC_AUTH_TOKEN=real", "CLAUDE_CODE_OAUTH_TOKEN=real",
			"HOME=/real", "CLAUDE_CONFIG_DIR=/real", "HTTPS_PROXY=http://proxy.invalid:1", "SECRET=real"}
		if _, err := CheckReader(ctx, bin, spec, append(login, environ...)); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(envfile)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(b); strings.Contains(got, "real") || strings.Contains(got, "proxy.invalid") {
			t.Errorf("the probe got the caller's login:\n%s", got)
		}
		env := map[string]string{}
		for _, kv := range strings.Split(string(b), "\n") {
			name, value, _ := strings.Cut(kv, "=")
			env[name] = value
		}
		resolved, err := filepath.EvalSymlinks(temp)
		if err != nil {
			t.Fatal(err)
		}
		own := filepath.Join(resolved, "hand-reader-probe-")
		for _, name := range []string{"HOME", "TMPDIR", "CLAUDE_CODE_TMPDIR", "CLAUDE_CONFIG_DIR"} {
			if !strings.HasPrefix(env[name], own) {
				t.Errorf("%s = %q, want a folder of the probe", name, env[name])
			}
		}
		if !strings.HasPrefix(env["ANTHROPIC_BASE_URL"], "http://127.0.0.1:") {
			t.Errorf("the fake API listens on %q, want 127.0.0.1 only", env["ANTHROPIC_BASE_URL"])
		}
	})
	t.Run("hang", func(t *testing.T) {
		bin := fakebin.Install(t, bins, "claude-hang", "reader", map[string]string{"probe": "1", "leak": "hang"})
		t.Setenv("TMPDIR", temp)
		err := probeReader(ctx, ReaderArgv(bin, spec, NewSessionID(), "Read input.txt."), environ, "2.1.356", 200*time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "did not end within 200ms") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestReaderArgv(t *testing.T) {
	const flags = "claude -p --restricted --strict-mcp-config --tools=Read,Grep,Glob --permission-mode dontAsk " +
		"--disable-slash-commands --output-format stream-json --verbose --session-id s --model haiku"
	for effort, want := range map[string]string{"": flags + " read it", "low": flags + " --effort low read it"} {
		if got := strings.Join(ReaderArgv("claude", Spec{Model: "haiku", Effort: effort}, "s", "read it"), " "); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

func TestReaderRun(t *testing.T) {
	dir := t.TempDir()
	result := func(text string) string {
		b, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": text})
		if err != nil {
			t.Fatal(err)
		}
		return readerInit + "\n" + string(b) + "\n"
	}
	failed := func(fields string) string { return readerInit + "\n" + `{"type":"result",` + fields + "}\n" }
	first := func(old, changed string) string {
		return strings.Replace(readerInit, old, changed, 1) + "\n"
	}
	long := strings.Repeat("a", state.MaxReportBytes+1)
	const stopped = "stopped before it read anything: "
	rows := []struct {
		name, out, stderr, exit string
		hang                    bool
		status, text            string
	}{
		{"text", result("one\ntwo"), "", "0", false, state.ReportDone, "one\ntwo"},
		{"long text", result(long), "", "0", false, state.ReportDone, long},
		{"no text", result(""), "", "0", false, state.ReportStuck, "the reader gave no answer"},
		{"only spaces", result(" \n\t "), "", "0", false, state.ReportStuck, "the reader gave no answer"},
		{"not UTF-8", result("a@ff@b"), "", "0", false, state.ReportStuck, "not UTF-8"},
		{"login error", failed(`"subtype":"success","is_error":true,"result":"Invalid API key"`), "", "1", false, state.ReportStuck, "claude failed: Invalid API key"},
		{"cut off", failed(`"subtype":"error_during_execution","is_error":true`), "", "1", false, state.ReportStuck, "claude failed: error_during_execution"},
		{"no error field", failed(`"subtype":"success","result":"x"`), "", "0", false, state.ReportStuck, "claude failed: x"},
		{"missing tool", first(`,"Glob"`, ""), "", "0", true, state.ReportStuck, stopped + `claude has the tools ["Grep" "Read"]`},
		{"extra tool", first(`"Glob"`, `"Glob","Bash"`), "", "0", true, state.ReportStuck, stopped + `claude has the tools ["Bash" "Glob" "Grep" "Read"]`},
		{"extra MCP server", first(`[],"perm`, `[{"name":"x"}],"perm`), "", "0", true, state.ReportStuck, stopped + "claude does not say that it has no MCP server"},
		{"no MCP field", first(`"mcp_servers":[],`, ""), "", "0", true, state.ReportStuck, stopped + "claude does not say that it has no MCP server"},
		{"permission mode", first("dontAsk", "default"), "", "0", true, state.ReportStuck, stopped + `claude has the permission mode "default"`},
		{"another version", first("2.1.356", "2.1.357"), "", "0", true, state.ReportStuck, stopped + `claude is version "2.1.357"`},
		{"another folder", first(`"additional_directories":[]`, `"additional_directories":["/"]`), "", "0", true, state.ReportStuck, stopped + "claude does not say that it reads its own folder only"},
		{"no folder field", first(`,"additional_directories":[]`, ""), "", "0", true, state.ReportStuck, stopped + "claude does not say that it reads its own folder only"},
		{"not a system line", first(`"system"`, `"assistant"`), "", "0", true, state.ReportStuck, stopped + "the first line of claude is not its init message"},
		{"not an init line", first(`"init"`, `"status"`), "", "0", true, state.ReportStuck, stopped + "the first line of claude is not its init message"},
		{"a later init line with a shell", readerInit + "\n" + first(`"Glob"`, `"Glob","Bash"`), "", "0", true, state.ReportStuck, `the reader was stopped: claude has the tools ["Bash" "Glob" "Grep" "Read"]`},
		{"an error that calls itself no error", failed(`"subtype":"error_max_turns","is_error":false,"result":"x"`), "", "0", false, state.ReportStuck, "claude failed: x"},
		{"long error", failed(`"subtype":"success","is_error":true,"result":"` + strings.Repeat("e", 600) + `\nnext"`), "", "1", false, state.ReportStuck, "claude failed: " + strings.Repeat("e", 500)},
		{"long standard error", "", strings.Repeat("e", 600) + "\nnext\n", "1", false, state.ReportStuck, "claude ended without an answer: " + strings.Repeat("e", 500)},
		{"too long a line", readerInit + "\n@long@\n", "", "0", false, state.ReportStuck, "claude wrote a line of more than 16 MiB"},
		{"not JSON", "warning: x\n" + result("x"), "", "0", true, state.ReportStuck, stopped + "the first line of claude is not its init message"},
		{"crash in the first line", readerInit[:20], "", "1", false, state.ReportStuck, stopped},
		{"crash in a later line", result("x")[:len(readerInit)+20], "panic: boom\nat y\n", "2", false, state.ReportStuck, "claude ended without an answer: panic: boom"},
		{"unknown flag", "", "error: unknown option '--restricted'\n", "1", false, state.ReportStuck, "claude ended without an answer: error: unknown option '--restricted'"},
		{"hang", readerInit + "\n", "", "0", true, state.ReportStuck, "the reader did not end within 300ms"},
	}
	for i, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			params := map[string]string{"out": row.out, "err": row.stderr, "exit": row.exit}
			if row.hang {
				params["hang"] = "1"
			}
			limit := time.Minute
			if row.name == "hang" {
				limit = 300 * time.Millisecond
			}
			bin := fakebin.Install(t, dir, "claude"+strconv.Itoa(i), "reader", params)
			got := runReader(context.Background(), []string{bin}, []string{}, dir, "2.1.356", limit, false)
			if strings.HasPrefix(row.text, "claude failed: e") || strings.HasPrefix(row.text, "claude ended without an answer: e") {
				if strings.ContainsAny(got.Text, "\n\r") || len(got.Text) > 600 {
					t.Errorf("the error is %d bytes on %d lines", len(got.Text), 1+strings.Count(got.Text, "\n"))
				}
			}
			if got.Status != row.status || !strings.Contains(got.Text, row.text) {
				t.Errorf("got %s %.200q, want %s %.200q", got.Status, got.Text, row.status, row.text)
			}
		})
	}
}

func TestAReaderAtItsLimitIsAskedToEndSoThatItCanSave(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no soft stop")
	}
	dir := t.TempDir()
	saved := filepath.Join(dir, "saved")
	bin := fakebin.Install(t, dir, "claude", "reader", map[string]string{"out": readerInit + "\n", "saveonterm": saved})
	got := runReader(context.Background(), []string{bin}, []string{}, dir, "2.1.356", 3*time.Second, false)
	if !strings.Contains(got.Text, "the reader did not end within 3s") {
		t.Fatalf("got %s %q", got.Status, got.Text)
	}
	if _, err := os.Stat(saved); err != nil {
		t.Fatal("the reader was ended without being asked first")
	}
}

func TestAReaderThatBreaksARuleAfterItsLimitIsKilledAtOnce(t *testing.T) {
	dir := t.TempDir()
	late := strings.Replace(readerInit, `"Glob"`, `"Glob","Bash"`, 1) + "\n"
	bin := fakebin.Install(t, dir, "claude", "reader", map[string]string{"out": readerInit + "\n", "late": late})
	start := time.Now()
	got := runReader(context.Background(), []string{bin}, []string{}, dir, "2.1.356", 3*time.Second, false)
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("the reader ran for %v after it broke a rule", took)
	}
	if !strings.Contains(got.Text, `the reader was stopped: claude has the tools ["Bash" "Glob" "Grep" "Read"]`) {
		t.Errorf("got %s %q", got.Status, got.Text)
	}
}

func TestRunReaderPassesOnlyTheAllowedVariables(t *testing.T) {
	envfile := filepath.Join(t.TempDir(), "env")
	var bin string
	dir := filepath.Join(t.TempDir(), "read")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	statfile := filepath.Join(t.TempDir(), "stat")
	bin = fakebin.Install(t, t.TempDir(), "claude", "reader", map[string]string{"envfile": envfile, "statfile": statfile})
	RunReader(context.Background(), []string{bin}, []string{"HOME=/h", "ANTHROPIC_API_KEY=k", "LUVUS_SOCKET=s", "HAND_HOME=h",
		"SECONDHAND_HOME=s", "GITHUB_TOKEN=g", "ANTHROPIC_API_KEY_OTHER=o", "CLAUDECODE=1", "CLAUDE_CODE_TMPDIR=/elsewhere"}, "", dir, "2.1.356", time.Minute)
	if runtime.GOOS == "linux" {
		groupAndSession := func(file string) []string {
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			return strings.Fields(string(b)[bytes.LastIndexByte(b, ')')+1:])[2:4]
		}
		if got, want := groupAndSession(statfile), groupAndSession("/proc/self/stat"); !slices.Equal(got, want) {
			t.Errorf("claude is in process group and session %v, want Hand's %v", got, want)
		}
	}
	b, err := os.ReadFile(envfile)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, kv := range strings.Split(string(b), "\n") {
		if name, _, _ := strings.Cut(kv, "="); name != "" && name != "SYSTEMROOT" && name != "__CF_USER_TEXT_ENCODING" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	if want := []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_TMPDIR", "HOME"}; !slices.Equal(names, want) {
		t.Errorf("claude got %v, want %v", names, want)
	}
	if want := "CLAUDE_CODE_TMPDIR=" + filepath.Dir(dir); !slices.Contains(strings.Split(string(b), "\n"), want) {
		t.Errorf("claude keeps its temporary files elsewhere, want %s", want)
	}
}

func TestRunReaderStartsOnItsAccount(t *testing.T) {
	envfile, folder := filepath.Join(t.TempDir(), "env"), t.TempDir()
	dir := filepath.Join(t.TempDir(), "read")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	bin := fakebin.Install(t, t.TempDir(), "claude", "reader", map[string]string{"envfile": envfile})
	RunReader(context.Background(), []string{bin}, []string{"HOME=/h", "ANTHROPIC_API_KEY=k", "CLAUDE_CONFIG_DIR=/other"}, folder, dir, "2.1.356", time.Minute)
	b, err := os.ReadFile(envfile)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(string(b), "\n")
	for _, want := range []string{"CLAUDE_CONFIG_DIR=" + folder, "ANTHROPIC_CONFIG_DIR=" + filepath.Join(folder, "anthropic")} {
		if !slices.Contains(got, want) {
			t.Errorf("claude got no %s", want)
		}
	}
	for _, kv := range got {
		if strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") || kv == "CLAUDE_CONFIG_DIR=/other" {
			t.Errorf("claude got %s", kv)
		}
	}
}

func TestReaderVersion(t *testing.T) {
	for i, row := range []struct{ answer, want string }{
		{"2.1.354 (Claude Code)", "2.1.354"},
		{"2.2.0 (Claude Code)", "2.2.0"},
		{"2.1.353 (Claude Code)", ""},
		{"1.9.999", ""},
		{"nightly", ""},
		{" ", ""},
	} {
		bin := fakebin.Install(t, t.TempDir(), "claude"+strconv.Itoa(i), "reader", map[string]string{"version": row.answer})
		got, err := readerVersion(context.Background(), bin, []string{})
		if got != row.want || (err == nil) != (row.want != "") {
			t.Errorf("%q: version %q, err %v", row.answer, got, err)
		}
	}
}

func TestCutReport(t *testing.T) {
	whole := strings.Repeat("a", state.MaxReportBytes)
	if cutReport(whole) != whole {
		t.Error("a report of the largest size was changed")
	}
	body := "a" + strings.Repeat("é", state.MaxReportBytes/2)
	got := cutReport(body)
	kept, note, ok := strings.Cut(got, "\n")
	if !ok || len(got) > state.MaxReportBytes || !utf8.ValidString(got) || !strings.HasPrefix(body, kept) {
		t.Fatalf("%d bytes, note %q", len(got), note)
	}
	if want := fmt.Sprintf("[cut: the last %d bytes are missing]", len(body)-len(kept)); note != want {
		t.Errorf("note = %q, want %q", note, want)
	}
}

func FuzzReaderReport(f *testing.F) {
	for _, seed := range []string{"", "Review: clean x y\nDelivered: /p", ReaderHeader, "a\rb\r\nc\u2028d\u2029e\u0085f\vg\fh", "\x1b[2J\x00\x9b\x7f\tok", "\xff\n> x", "\u202eab\u2066\u200b\u200d\ufeff\u00ad\u061c\U000e0041", strings.Repeat("a\n", state.MaxReportBytes)} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		got := ReaderReport(text)
		if len(got) > state.MaxReportBytes || !utf8.ValidString(got) {
			t.Fatalf("%d bytes, valid %v", len(got), utf8.ValidString(got))
		}
		lines := strings.Split(got, "\n")
		if lines[0] != ReaderHeader {
			t.Fatalf("first line %q", lines[0])
		}
		lines = lines[1:]
		if len(got) > state.MaxReportBytes-128 && strings.HasPrefix(lines[len(lines)-1], "[cut: ") {
			lines = lines[:len(lines)-1]
			if last := lines[len(lines)-1]; strings.HasPrefix("> ", last) {
				lines = lines[:len(lines)-1]
			}
		}
		for _, line := range lines {
			if !strings.HasPrefix(line, "> ") {
				t.Fatalf("a line without the mark: %q", line)
			}
			if i := strings.IndexFunc(line, func(r rune) bool {
				return r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029')
			}); i >= 0 {
				t.Fatalf("a line acts on a terminal: %q", line)
			}
		}
	})
}
