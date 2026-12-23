package cli_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/sidecar"
)

func startBoardProcess(t *testing.T, h *harness, args ...string) (string, <-chan error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var vars []string
	for k, v := range h.vars {
		vars = append(vars, k+"="+v)
	}
	var out syncBuffer
	cmd := exec.Command(exe, append([]string{"--home", h.home, "board", "--addr", "127.0.0.1:0"}, args...)...)
	cmd.Env = environment(os.Environ(), vars...)
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		exited <- cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-done
		if t.Failed() {
			t.Log("board:", out.String())
		}
	})
	var addr string
	eventually(t, func() bool {
		b, err := os.ReadFile(addrFile(h))
		addr = strings.TrimSpace(string(b))
		return err == nil && addr != ""
	})
	return "http://" + addr, exited
}

type answer struct {
	status int
	body   string
	err    error
}

func send(client *http.Client, req *http.Request) <-chan answer {
	got := make(chan answer, 1)
	go func() {
		res, err := client.Do(req)
		if err != nil {
			got <- answer{err: err}
			return
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		got <- answer{res.StatusCode, string(b), err}
	}()
	return got
}

func TestTheStoppingBoardFinishesWhatItAccepted(t *testing.T) {
	t.Parallel()
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	tools, sidecarLog := t.TempDir(), filepath.Join(t.TempDir(), "log")
	fakebin.Install(t, tools, "hand-iroh", "sidecar", map[string]string{"log": sidecarLog, "version": sidecar.Version})
	h.vars["PATH"] = tools + string(os.PathListSeparator) + h.vars["PATH"]
	sidecarSaid := func(line string) bool {
		b, _ := os.ReadFile(sidecarLog)
		return strings.Contains(string(b), line)
	}
	typing, release := make(chan struct{}, 4), make(chan struct{})
	finishTyping := sync.OnceFunc(func() { close(release) })
	t.Cleanup(finishTyping)
	rt.srv.Handle("agent.prompt", func(p json.RawMessage) (any, error) {
		typing <- struct{}{}
		<-release
		return rt.prompt(p)
	})
	base, exited := startBoardProcess(t, h, "--iroh")
	eventually(t, func() bool {
		b, _ := os.ReadFile(filepath.Join(h.vars["SECONDHAND_HOME"], "board.iroh"))
		return strings.HasPrefix(string(b), "ready ")
	})
	fleetURL, token := fleetPage(t, base, h)
	client := &http.Client{Transport: &http.Transport{ExpectContinueTimeout: time.Minute}}
	t.Cleanup(client.CloseIdleConnections)
	csrf := ""
	request := func(method, path string, body io.Reader) *http.Request {
		t.Helper()
		req, err := http.NewRequest(method, fleetURL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(hostCookie(fleetURL, token))
		req.Header.Set("X-Hand-CSRF", csrf)
		return req
	}
	var session struct {
		Data struct {
			CSRF string `json:"csrf"`
		} `json:"data"`
	}
	got := <-send(client, request("GET", "/api/v1/session", nil))
	if err := json.Unmarshal([]byte(got.body), &session); err != nil || session.Data.CSRF == "" {
		t.Fatalf("session = %d %q, %v", got.status, got.body, got.err)
	}
	csrf = session.Data.CSRF

	events, err := client.Do(request("GET", "/api/v1/events", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer events.Body.Close()
	streamed := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, events.Body)
		streamed <- err
	}()
	var feed struct {
		Cursor int64 `json:"cursor"`
	}
	got = <-send(client, request("GET", "/alerts/feed", nil))
	if err := json.Unmarshal([]byte(got.body), &feed); err != nil {
		t.Fatalf("alert feed = %d %q, %v", got.status, got.body, got.err)
	}
	waiting := send(client, request("GET", "/alerts/feed?wait=25&after="+strconv.FormatInt(feed.Cursor, 10), nil))

	const text = "please merge the branch"
	message := send(client, request("POST", "/api/v1/message", strings.NewReader(`{"text":"`+text+`"}`)))
	<-typing

	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	part, err := w.CreateFormFile("file", "note.txt")
	if err != nil {
		t.Fatal(err)
	}
	content := strings.Repeat("a line of the upload\n", 4096)
	_, _ = io.WriteString(part, content)
	_ = w.Close()
	body, rest := io.Pipe()
	req := request("POST", "/api/v1/inbox", body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Expect", "100-continue")
	req.ContentLength = int64(form.Len())
	upload := send(client, req)
	if _, err := rest.Write(form.Next(form.Len() / 2)); err != nil {
		t.Fatal(err)
	}

	stopped := make(chan answer, 1)
	go func() {
		out, errOut, code := h.run("board", "stop")
		stopped <- answer{status: code, body: out + errOut}
	}()
	eventually(t, func() bool {
		conn, err := net.Dial("tcp", strings.TrimPrefix(base, "http://"))
		if err == nil {
			_ = conn.Close()
		}
		return err != nil
	})
	if err := <-streamed; err != nil {
		t.Errorf("the event stream was cut instead of ended: %v", err)
	}
	if got := <-waiting; got.err != nil || got.status != http.StatusOK || !strings.Contains(got.body, `"alerts"`) {
		t.Errorf("the waiting alert feed = %d %q, %v", got.status, got.body, got.err)
	}
	if _, err := rest.Write(form.Bytes()); err != nil {
		t.Errorf("the rest of the upload: %v", err)
	}
	_ = rest.Close()
	if got := <-upload; got.err != nil || got.status != http.StatusOK {
		t.Errorf("upload = %d %q, %v", got.status, got.body, got.err)
	}
	saved, _ := filepath.Glob(filepath.Join(h.home, "inbox", "*note.txt"))
	if len(saved) != 1 {
		t.Errorf("inbox holds %v", saved)
	} else if b, err := os.ReadFile(saved[0]); err != nil || string(b) != content {
		t.Errorf("the saved upload holds %d of %d bytes, %v", len(b), len(content), err)
	}
	if sidecarSaid("stdin closed") {
		t.Error("the sidecar stopped before the accepted requests finished")
	}
	finishTyping()
	if got := <-message; got.err != nil || got.status != http.StatusOK {
		t.Errorf("message = %d %q, %v", got.status, got.body, got.err)
	}
	if got := <-stopped; got.status != 0 {
		t.Errorf("board stop = %d %q", got.status, got.body)
	}
	if err := <-exited; err != nil {
		t.Errorf("the board ended with %v", err)
	}
	if sent := rt.prompts(); len(slices.DeleteFunc(sent, func(s string) bool { return s != text })) != 1 {
		t.Errorf("the supervisor got %q", rt.prompts())
	}
	if !sidecarSaid("stdin closed") {
		t.Error("the stop did not close the sidecar's stdin")
	}
	has(t, "show", h.ok("supervisor", "show"), "pending: 0")
}
