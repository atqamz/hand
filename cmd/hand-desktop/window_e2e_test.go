//go:build e2e

package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

const fleetName = "Window Check"

var denied = regexp.MustCompile(`(?i)^(HAND_|SECONDHAND_|MYGO_|LUVUS_|CLAUDE|ANTHROPIC|OPENAI|CODEX|GH_|GITHUB_|ACTIONS_|RUNNER_|NODE_OPTIONS=|XDG_RUNTIME_DIR=|DBUS_SESSION_BUS_ADDRESS=)`)

type node struct {
	ID      string `json:"id"`
	Role    string `json:"role"`
	Key     string `json:"key"`
	Label   string `json:"label"`
	Value   string `json:"value"`
	Parent  string `json:"parent"`
	WebView bool   `json:"webView"`
	Bounds  struct{ X, Y, Width, Height float64 }
}

type rpc struct {
	conn net.Conn
	r    *bufio.Reader
	next int
	wait time.Duration
}

func (c *rpc) call(method string, params any, into any) error {
	c.next++
	line, _ := json.Marshal(map[string]any{"id": c.next, "method": method, "params": params})
	if _, err := c.conn.Write(append(line, '\n')); err != nil {
		return err
	}
	wait := c.wait
	if wait <= 0 {
		wait = 60 * time.Second
	}
	_ = c.conn.SetReadDeadline(time.Now().Add(wait))
	answer, err := c.r.ReadBytes('\n')
	if err != nil {
		return err
	}
	var res struct {
		Result json.RawMessage
		Error  *struct{ Code, Message string }
	}
	if err := json.Unmarshal(answer, &res); err != nil {
		return err
	}
	if res.Error != nil {
		return fmt.Errorf("%s: %s: %s", method, res.Error.Code, res.Error.Message)
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(res.Result, into)
}

func goBuild(t *testing.T, dir, out, tags string, args ...string) {
	t.Helper()
	cmd := exec.Command("go", append([]string{"build", "-trimpath", "-tags", tags, "-o", out}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", out, err, b)
	}
}

func TestRealWindow(t *testing.T) { realWindow(t, false, false, false, false) }

func TestRealWindowPDF(t *testing.T) { realWindow(t, false, false, false, true) }

func TestRealWindowAttention(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the attention check reads an X11 window and a D-Bus session")
	}
	realWindow(t, false, false, true, false)
}

func TestRealWindowNewFleet(t *testing.T) { realWindow(t, false, true, false, false) }

func TestRealWindowFromBundle(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Hand.app is built on macOS only")
	}
	realWindow(t, true, false, false, false)
}

func startFleetBoard(t *testing.T, run func(*exec.Cmd) *exec.Cmd, handBin, sh, outDir string) {
	t.Helper()
	if b, err := run(exec.Command(handBin, "init", "--name", fleetName)).CombinedOutput(); err != nil {
		t.Fatalf("hand init: %v\n%s", err, b)
	}

	boardLog, err := os.Create(filepath.Join(outDir, "board.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = boardLog.Close() })
	board := run(exec.Command(handBin, "board", "--addr", "127.0.0.1:0"))
	board.Stdout, board.Stderr = boardLog, boardLog
	if err := board.Start(); err != nil {
		t.Fatalf("hand board: %v", err)
	}
	boardDone := make(chan struct{})
	go func() { _ = board.Wait(); close(boardDone) }()
	t.Cleanup(func() {
		_ = run(exec.Command(handBin, "board", "stop")).Run()
		select {
		case <-boardDone:
		case <-time.After(15 * time.Second):
			_ = board.Process.Kill()
			<-boardDone
		}
	})
	for i := 0; ; i++ {
		if _, err := os.Stat(filepath.Join(sh, "board.addr")); err == nil {
			break
		}
		if i >= 200 {
			t.Fatal("the board wrote no board.addr in 20 s")
		}
		time.Sleep(100 * time.Millisecond)
	}

	addr, err := os.ReadFile(filepath.Join(sh, "board.addr"))
	if err != nil {
		t.Fatal(err)
	}
	fleetDir := run(exec.Command(handBin)).Dir
	entries, err := os.ReadDir(filepath.Join(sh, "index"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if resp, err := (&http.Client{Timeout: 10 * time.Second}).Get("http://" + strings.TrimSpace(string(addr)) + "/" + e.Name() + "/api/v1/status"); err == nil {
			_ = resp.Body.Close()
		}
	}
	for i := 0; ; i++ {
		if _, err := os.Stat(filepath.Join(fleetDir, "board.token")); err == nil {
			break
		}
		if i >= 200 {
			t.Fatal("the board wrote no board.token in 20 s")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func realWindow(t *testing.T, fromBundle, zeroFleet, attention, pdf bool) {
	outDir := os.Getenv("HAND_WINDOW_OUT")
	if outDir == "" {
		t.Skip("set HAND_WINDOW_OUT to a folder to run a real window and keep its picture there")
	}
	if fromBundle {
		outDir = filepath.Join(outDir, "bundle")
	}
	if attention {
		outDir = filepath.Join(outDir, "attention")
	}
	if pdf {
		outDir = filepath.Join(outDir, "pdf")
	}
	if zeroFleet {
		outDir = filepath.Join(outDir, "newfleet")
		ln, err := net.Listen("tcp", "127.0.0.1:7777")
		if err != nil {
			t.Skipf("the form's Board listens on 127.0.0.1:7777 and it is taken: %v", err)
		}
		_ = ln.Close()
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp("", "hw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		err := os.RemoveAll(root)
		if _, statErr := os.Stat(root); zeroFleet && (err != nil || statErr == nil) {
			t.Errorf("the test left %s behind: %v", root, err)
		}
	})
	dir := func(name string) string {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	bin, home, sh, fleet, tmp, state := dir("bin"), dir("home"), dir("sh"), dir("fleet"), dir("tmp"), dir("state")
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	handBin, deskBin := filepath.Join(bin, "hand"+exe), filepath.Join(bin, "hand-desktop"+exe)
	handArgs, deskArgs := []string{"."}, []string{"."}
	if fromBundle {
		const mod = "github.com/atqamz/hand/internal/"
		handArgs = []string{"-ldflags=-X " + mod + "cli.Channel=edge -X " + mod + "cli.Commit=0123456789ab", "."}
		deskArgs = []string{"-ldflags=-X " + mod + "desktopasset.Channel=edge -X " + mod + "desktopasset.Commit=0123456789ab", "."}
	}
	goBuild(t, "../..", handBin, "", handArgs...)
	if runtime.GOOS == "windows" {
		goBuild(t, ".", deskBin, "e2e", "-ldflags=-H=windowsgui", ".")
	} else {
		goBuild(t, ".", deskBin, "e2e", deskArgs...)
	}

	sock := filepath.Join(dir("s"), "w.sock")
	env := []string{}
	for _, kv := range os.Environ() {
		if !denied.MatchString(kv) {
			env = append(env, kv)
		}
	}
	env = append(env,
		"HOME="+home, "SECONDHAND_HOME="+sh, "XDG_STATE_HOME="+state,
		"TMPDIR="+tmp, "TMP="+tmp, "TEMP="+tmp,
		"HAND_LUVUS_BASE=http://127.0.0.1:1", "GIT_TERMINAL_PROMPT=0",
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	if runtime.GOOS == "windows" {
		env = append(env, "USERPROFILE="+home, "LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"), "APPDATA="+filepath.Join(home, "AppData", "Roaming"))
	}
	run := func(cmd *exec.Cmd) *exec.Cmd {
		cmd.Env = env
		cmd.Dir = fleet
		return cmd
	}
	if zeroFleet {
		t.Cleanup(func() {
			quiet := 0
			for i := 0; i < 50 && quiet < 3; i++ {
				b, err := run(exec.Command(handBin, "board", "stop")).CombinedOutput()
				if err != nil {
					t.Logf("hand board stop: %v\n%s", err, b)
				}
				if err == nil && strings.Contains(string(b), "board: not running") {
					quiet++
				} else {
					quiet = 0
				}
				time.Sleep(200 * time.Millisecond)
			}
		})
	}
	if fromBundle {
		deskBin = bundleFromUpdate(t, run, handBin, deskBin, home, outDir)
	}
	if !zeroFleet {
		startFleetBoard(t, run, handBin, sh, outDir)
	}

	winLog, err := os.Create(filepath.Join(outDir, "window.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer winLog.Close()
	win := run(exec.Command(deskBin))
	win.Env = append(win.Env, "MYGO_AUTOMATION="+sock)
	if fromBundle {
		win.Env = append(win.Env, "PATH=/usr/bin:/bin:/usr/sbin:/sbin")
	}
	win.Stdout, win.Stderr = winLog, winLog
	var bus *launcherBus
	if attention {
		bus = startLauncherBus(t, outDir, env)
		win.Env = append(win.Env, "DBUS_SESSION_BUS_ADDRESS="+bus.addr)
	}
	stdin, err := win.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := win.Start(); err != nil {
		t.Fatalf("hand-desktop: %v", err)
	}
	var winErr error
	winDone := make(chan struct{})
	go func() { winErr = win.Wait(); close(winDone) }()
	t.Cleanup(func() {
		_ = win.Process.Kill()
		<-winDone
	})

	var conn net.Conn
	for i := 0; conn == nil; i++ {
		select {
		case <-winDone:
			t.Fatalf("the window ended before it listened: %v", winErr)
		default:
		}
		if conn, err = net.Dial("unix", sock); err != nil {
			conn = nil
			if i >= 300 {
				t.Fatalf("no automation socket in 30 s: %v", err)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	defer conn.Close()
	c := &rpc{conn: conn, r: bufio.NewReader(conn)}

	var windows struct{ Windows []struct{ ID int } }
	opened := time.Now().Add(30 * time.Second)
	for len(windows.Windows) == 0 {
		c.wait = time.Until(opened)
		if c.wait <= 0 {
			t.Fatal("no window opened in 30 s")
		}
		if err := c.call("windows", nil, &windows); err != nil {
			t.Fatalf("no window opened in 30 s: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	c.wait = 0
	id := windows.Windows[0].ID

	var nodes []node
	var tree json.RawMessage
	find := func(role, key, label string) *node {
		for i, n := range nodes {
			if (role == "" || n.Role == role) && (key == "" || n.Key == key) && (label == "" || n.Label == label) {
				return &nodes[i]
			}
		}
		return nil
	}
	has := func(role, want string) bool { return find(role, "", want) != nil }
	until := func(what string, limit time.Duration, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(limit)
		for {
			if err := c.call("idle", map[string]any{"window": id, "timeout": 5000}, nil); err != nil && !strings.Contains(err.Error(), "timeout") {
				t.Fatal(err)
			}
			var res struct{ Nodes []node }
			var raw json.RawMessage
			if err := c.call("tree", map[string]any{"window": id}, &raw); err != nil {
				t.Fatal(err)
			}
			tree = raw
			_ = json.Unmarshal(raw, &res)
			nodes = res.Nodes
			if cond() {
				return
			}
			if time.Now().After(deadline) {
				_ = os.WriteFile(filepath.Join(outDir, "tree.json"), tree, 0o644)
				t.Fatalf("no %s after %s (%d elements); see tree.json", what, limit, len(nodes))
			}
			time.Sleep(time.Second)
		}
	}
	hasText := func(sub string) bool {
		for _, n := range nodes {
			if n.Role == "text" && strings.Contains(n.Label, sub) {
				return true
			}
		}
		return false
	}
	set := func(label, text string) {
		t.Helper()
		n := find("textField", "", label)
		if n == nil {
			t.Fatalf("no %q field", label)
		}
		if err := c.call("act", map[string]any{"window": id, "id": n.ID, "action": "setValue", "text": text}, nil); err != nil {
			t.Fatal(err)
		}
		until("the "+label+" field to hold "+text, 30*time.Second, func() bool {
			n := find("textField", "", label)
			return n != nil && n.Value == text
		})
	}
	good, refused := filepath.Join(root, "made"), filepath.Join(sh, "inside")
	if zeroFleet {
		until("the New fleet form", 60*time.Second, func() bool {
			return find("textField", "", "Fleet name") != nil && find("button", "nf:create", "") != nil
		})
		set("Fleet name", fleetName)
		set("Fleet folder", refused)
		if err := c.call("act", map[string]any{"window": id, "key": "nf:create", "action": "press"}, nil); err != nil {
			t.Fatal(err)
		}
		until("the line `hand init` printed for a folder inside Hand's shared folder", 60*time.Second, func() bool {
			return hasText("is inside Hand's shared folder")
		})
		if _, err := os.Stat(refused); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the refused folder exists: %v", err)
		}
		if n := find("textField", "", "Fleet name"); n == nil || n.Value != fleetName {
			t.Fatalf("the form did not keep the name after the failure: %+v", n)
		}
		set("Fleet folder", good)
		if err := c.call("act", map[string]any{"window": id, "key": "nf:create", "action": "press"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	until("fleet "+fleetName+" and the needs rail", 90*time.Second, func() bool {
		return has("text", fleetName) && (has("text", "All clear") || has("text", "Waiting on you") || has("text", "Needs") || has("button", "Needs"))
	})
	if err := os.WriteFile(filepath.Join(outDir, "tree.json"), tree, 0o644); err != nil {
		t.Fatal(err)
	}
	if attention {
		project := dir("project")
		for _, args := range [][]string{
			{"init", "-q"},
			{"-c", "user.name=Hand", "-c", "user.email=hand@example.com", "commit", "-q", "--allow-empty", "-m", "initial"},
		} {
			cmd := run(exec.Command("git", args...))
			cmd.Dir = project
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, b)
			}
		}
		checkAttention(t, run, handBin, project, win.Process.Pid, bus)
	}
	if pdf {
		if err := os.MkdirAll(filepath.Join(fleet, "reports"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fleet, "reports", "plan.pdf"), []byte(tinyPDF), 0o644); err != nil {
			t.Fatal(err)
		}
		marks, err := os.ReadDir(filepath.Join(sh, "index"))
		if err != nil || len(marks) != 1 {
			t.Fatalf("want one bookmark in index: %d, %v", len(marks), err)
		}
		link := "handboard://view/" + marks[0].Name() + "/doc/reports/plan.pdf"
		if b, err := run(exec.Command(deskBin, "--open", link)).CombinedOutput(); err != nil {
			t.Fatalf("hand-desktop --open: %v\n%s", err, b)
		}
		until("the PDF page with a web view", 60*time.Second, func() bool {
			if !hasText("plan.pdf") {
				return false
			}
			for _, n := range nodes {
				if n.WebView {
					return true
				}
			}
			return false
		})
		if hasText("the system web engine is not available") {
			t.Fatal("the window says the web engine is missing")
		}
		checkPDFDrawn(t, c, id, outDir, nodes)
	}
	if zeroFleet {
		marks, err := os.ReadDir(filepath.Join(sh, "index"))
		if err != nil || len(marks) != 1 {
			t.Fatalf("want one bookmark in index: %d, %v", len(marks), err)
		}
		if n := find("button", "fleet:"+marks[0].Name(), ""); n == nil || !strings.HasPrefix(n.Label, fleetName+",") {
			t.Fatalf("the rail has no item for %q with the bookmarked id: %+v", fleetName, n)
		}
		if find("button", "nf:create", "") != nil || find("textField", "", "Fleet name") != nil {
			t.Fatal("the New fleet form is still open")
		}
	}

	var shot struct {
		PNG           string
		Width, Height int
	}
	if err := c.call("capture", map[string]any{"window": id}, &shot); err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(shot.PNG)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("the capture is not a PNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() < 200 || b.Dy() < 200 {
		t.Fatalf("the capture is %dx%d", b.Dx(), b.Dy())
	}
	colours := map[[4]uint32]bool{}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y && len(colours) < 8; y += 4 {
		for x := b.Min.X; x < b.Max.X && len(colours) < 8; x += 4 {
			r, g, bl, a := img.At(x, y).RGBA()
			colours[[4]uint32{r, g, bl, a}] = true
		}
	}
	if len(colours) < 8 {
		t.Fatalf("the capture is blank: %d colours", len(colours))
	}
	if err := os.WriteFile(filepath.Join(outDir, "window.png"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	_ = stdin.Close()
	select {
	case <-winDone:
		if winErr != nil {
			t.Fatalf("the window did not quit cleanly: %v", winErr)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the window did not end 30 s after it was told to quit")
	}
	if attention {
		untilTrue(t, "launcher count 0 after the window quit", 30*time.Second, func() bool { return lastLauncherCount(bus.seen()) == "0" })
	}
	if _, err := os.Stat(sock); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the window left its socket behind: %v", err)
	}
	if zeroFleet {
		checkMadeFleet(t, run, handBin, sh, good)
	}
}

func checkMadeFleet(t *testing.T, run func(*exec.Cmd) *exec.Cmd, handBin, sh, folder string) {
	t.Helper()
	if info, err := os.Stat(filepath.Join(folder, "hand.db")); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("the fleet folder holds no hand.db: %v", err)
	}
	marks, _ := os.ReadDir(filepath.Join(sh, "index"))
	if len(marks) != 1 {
		t.Fatalf("want one bookmark in index: %d", len(marks))
	}
	b, err := os.ReadFile(filepath.Join(sh, "index", marks[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(folder)
	if got, _ := filepath.EvalSymlinks(strings.TrimSpace(string(b))); got != want {
		t.Fatalf("the bookmark names %q, want %q", got, want)
	}

	addr, err := os.ReadFile(filepath.Join(sh, "board.addr"))
	if err != nil {
		t.Fatalf("the form started no board: %v", err)
	}
	host := strings.TrimSpace(string(addr))
	web := &http.Client{Timeout: 10 * time.Second}
	res, err := web.Get("http://" + host + "/api/v1/meta")
	if err != nil {
		t.Fatalf("the board does not answer at %s: %v", host, err)
	}
	_ = res.Body.Close()
	if res.StatusCode >= 500 {
		t.Fatalf("the board answered %s", res.Status)
	}

	if b, err := run(exec.Command(handBin, "board", "stop")).CombinedOutput(); err != nil || !strings.Contains(string(b), "board: stopped") {
		t.Fatalf("hand board stop: %v\n%s", err, b)
	}
	for i := 0; ; i++ {
		conn, err := net.DialTimeout("tcp", host, time.Second)
		if err != nil {
			break
		}
		_ = conn.Close()
		if i >= 150 {
			t.Fatalf("the board still answers at %s 15 s after it was stopped", host)
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, f := range []string{"board.pid", "board.addr"} {
		if _, err := os.Stat(filepath.Join(sh, f)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a stopped board left %s: %v", f, err)
		}
	}
	if b, err := run(exec.Command(handBin, "board", "stop")).CombinedOutput(); err != nil || !strings.Contains(string(b), "board: not running") {
		t.Errorf("a second hand board stop: %v\n%s", err, b)
	}
}

const tinyPDF = "%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R/OpenAction<</S/Named/N/Print>>>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n" +
	"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 300 200]/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>>>endobj\n" +
	"4 0 obj<</Length 44>>stream\nBT /F1 36 Tf 30 90 Td (PDF CHECK) Tj ET\nendstream\nendobj\n" +
	"5 0 obj<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>endobj\ntrailer<</Root 1 0 R/Size 6>>\n%%EOF\n"

func pdfMins(view *node) (dark, light int) {
	area := int(view.Bounds.Width) * int(view.Bounds.Height)
	return area / 80, area * 6 / 10
}

func needPixels(t *testing.T) bool {
	t.Helper()
	_, errImport := exec.LookPath("import")
	_, errXdo := exec.LookPath("xdotool")
	if errImport == nil && errXdo == nil && os.Getenv("DISPLAY") != "" {
		return true
	}
	if os.Getenv("CI") != "" {
		t.Fatalf("CI needs ImageMagick import, xdotool and an X display to check the PDF: import %v, xdotool %v, DISPLAY %q", errImport, errXdo, os.Getenv("DISPLAY"))
	}
	t.Log("no ImageMagick import, xdotool or X display: the PDF's pixels are not checked")
	return false
}

func printDialogs() []string {
	b, _ := exec.Command("xdotool", "search", "--name", "^Print").Output()
	return strings.Fields(string(b))
}

func failOnPrintDialog(t *testing.T, outDir string) {
	t.Helper()
	if w := printDialogs(); len(w) > 0 {
		_ = exec.Command("import", "-window", "root", filepath.Join(outDir, "print-dialog.png")).Run()
		t.Fatalf("a print dialog opened over the PDF (X windows %v); see print-dialog.png", w)
	}
}

func checkNoPrintDialog(t *testing.T, outDir string) {
	t.Helper()
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		failOnPrintDialog(t, outDir)
	}
}

func checkPDFDrawn(t *testing.T, c *rpc, id int, outDir string, nodes []node) {
	t.Helper()
	if !needPixels(t) {
		return
	}
	var view *node
	for i := range nodes {
		if nodes[i].WebView {
			view = &nodes[i]
		}
	}
	if view == nil {
		t.Fatal("the window has no web view node")
	}
	var wins struct {
		Windows []struct {
			ID            int
			ContentBounds struct{ X, Y, Width, Height float64 }
		}
	}
	if err := c.call("windows", nil, &wins); err != nil {
		t.Fatal(err)
	}
	var origin struct{ X, Y float64 }
	for _, w := range wins.Windows {
		if w.ID == id {
			origin.X, origin.Y = w.ContentBounds.X, w.ContentBounds.Y
		}
	}
	shot := filepath.Join(outDir, "screen.png")
	pdfDarkMin, pdfLightMin := pdfMins(view)
	var x0cl, y0cl int
	best, bestLight := 0, 0
	for deadline := time.Now().Add(30 * time.Second); (best < pdfDarkMin || bestLight < pdfLightMin) && time.Now().Before(deadline); {
		failOnPrintDialog(t, outDir)
		if b, err := exec.Command("import", "-window", "root", shot).CombinedOutput(); err != nil {
			t.Fatalf("import: %v\n%s", err, b)
		}
		f, err := os.Open(shot)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(f)
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		dark, light := 0, 0
		x0, y0 := int(origin.X+view.Bounds.X), int(origin.Y+view.Bounds.Y)
		x0cl, y0cl = x0+int(view.Bounds.Width)/3, y0+int(view.Bounds.Height)/3
		for y := y0; y < y0+int(view.Bounds.Height); y++ {
			for x := x0; x < x0+int(view.Bounds.Width); x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				if r+g+b < 3*0x2000 {
					dark++
				}
				if r+g+b > 3*0xe000 {
					light++
				}
			}
		}
		best, bestLight = max(best, dark), max(bestLight, light)
	}
	t.Logf("dark pixels in the web view: %d, light pixels: %d", best, bestLight)
	if best < pdfDarkMin || bestLight < pdfLightMin {
		t.Fatalf("the PDF is not drawn across the web view: %d dark pixels (want at least %d) and %d light pixels (want at least %d)", best, pdfDarkMin, bestLight, pdfLightMin)
	}
	checkNoPrintDialog(t, outDir)
	checkNoContextMenu(t, outDir, x0cl, y0cl)
}

func screenshot(t *testing.T, path string) image.Image {
	t.Helper()
	if b, err := exec.Command("import", "-window", "root", path).CombinedOutput(); err != nil {
		t.Fatalf("import: %v\n%s", err, b)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func checkNoContextMenu(t *testing.T, outDir string, x, y int) {
	t.Helper()
	before := screenshot(t, filepath.Join(outDir, "before-rclick.png"))
	if b, err := exec.Command("xdotool", "mousemove", strconv.Itoa(x), strconv.Itoa(y), "click", "3").CombinedOutput(); err != nil {
		t.Fatalf("xdotool: %v\n%s", err, b)
	}
	const watch = 5 * time.Second
	deadline := time.Now().Add(watch)
	changed, polls := 0, 0
	for {
		time.Sleep(250 * time.Millisecond)
		after := screenshot(t, filepath.Join(outDir, "after-rclick.png"))
		polls++
		changed = 0
		for yy := y; yy < y+300; yy++ {
			for xx := x; xx < x+300; xx++ {
				if before.At(xx, yy) != after.At(xx, yy) {
					changed++
				}
			}
		}
		if changed > 200 || time.Now().After(deadline) {
			break
		}
	}
	t.Logf("polls: %d over up to %s", polls, watch)
	t.Logf("pixels changed by a right-click: %d", changed)
	_ = exec.Command("xdotool", "key", "Escape").Run()
	if changed > 200 {
		t.Fatalf("a right-click in the web view changed %d pixels around the pointer: a context menu opened; see after-rclick.png", changed)
	}
}
