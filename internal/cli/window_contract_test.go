package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

type sentRequest struct {
	path   string
	body   desktop.Switch
	status int
	answer string
}

type handWindow struct {
	t      *testing.T
	h      *harness
	rt     *fakeRuntime
	app    *desktop.App
	tt     *ui.Tester
	lists  map[string]desktop.Harness
	posted []sentRequest
	read   time.Duration
}

func (w *handWindow) RoundTrip(req *http.Request) (*http.Response, error) {
	var sent sentRequest
	if req.Method == http.MethodPost && req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		_ = json.Unmarshal(body, &sent.body)
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || req.Method != http.MethodPost {
		return res, err
	}
	answer, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		return nil, err
	}
	res.Body = io.NopCloser(bytes.NewReader(answer))
	_, sent.path, _ = strings.Cut(req.URL.Path, "/api/v1")
	sent.status, sent.answer = res.StatusCode, string(answer)
	w.posted = append(w.posted, sent)
	return res, nil
}

func newHandWindow(t *testing.T) *handWindow {
	t.Helper()
	h, rt := newSupervisorFixture(t)
	codexCache(t, h)
	fakebin.Install(t, h.vars["PATH"], "opencode", "fake", map[string]string{"on --version": "fake 1.0\n", "on models": "acme/fast\nanthropic/sonnet\n", "on api": "", "on auth": "", "on session": "", "sleep": "300s"})
	fakebin.Install(t, h.vars["PATH"], "agy", "fake", map[string]string{"on --version": "fake 1.0\n", "on models": "gemini-3.8-flash-low\tLow\ngemini-3.8-flash-high\tHigh\n", "sleep": "300s"})
	h.ok("models", "opencode", "--refresh")
	base, _ := startBoard(t, h, "127.0.0.1")
	fleetPage(t, base, h)
	w := &handWindow{t: t, h: h, rt: rt, lists: map[string]desktop.Harness{}}
	connect := func() (*desktop.HTTPClient, error) {
		c, err := desktop.NewLocal(func(k string) string { return h.vars[k] })
		if err == nil {
			c.HTTP = &http.Client{Transport: w, Timeout: time.Minute}
		}
		return c, err
	}
	c, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	fleet := c.Fleets()[0].ID
	if _, err := c.RefreshModels(context.Background(), fleet, ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		m, err := c.Models(context.Background(), fleet)
		if err != nil {
			return false
		}
		for _, l := range m.Harnesses {
			w.lists[l.Name] = l
		}
		return !slices.ContainsFunc(supervisorHarnesses(), func(name string) bool { return len(w.lists[name].Groups) == 0 })
	})
	w.app = desktop.New(func() (desktop.ReadModel, error) { return connect() })
	w.app.DraftDir = t.TempDir()
	t.Cleanup(w.app.FlushDrafts)
	w.app.Now = func() time.Time { return time.Now().Add(w.read) }
	w.app.Boot()
	w.tt = ui.NewTester(w.app.View, 1280, 1400)
	w.tt.Frame()
	w.read += time.Second
	w.tt.Frame()
	return w
}

func (w *handWindow) click(labels ...string) {
	w.t.Helper()
	for _, label := range labels {
		if err := w.tt.Click(label); err != nil {
			w.t.Fatalf("click %q: %v in %q", label, err, w.tt.Texts())
		}
		w.tt.Frame()
	}
}

func (w *handWindow) writesSession() {
	w.t.Helper()
	st := openStore(w.t, w.h)
	sup, _, err := st.LatestSupervisor(context.Background())
	if err == nil {
		err = st.SetSupervisorSession(context.Background(), sup.ID, "session-"+sup.Harness)
	}
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *handWindow) screen(status string) {
	w.rt.set(func(rt *fakeRuntime) { rt.status = status })
	w.app.Refresh()
	w.tt.Frame()
	w.read += time.Second
	w.tt.Frame()
}

func (w *handWindow) act(what string, do func()) []sentRequest {
	w.t.Helper()
	before := len(w.posted)
	on := ""
	if sup := w.app.Status.Supervisor; sup != nil {
		on = " on " + sup.Harness
	}
	do()
	w.tt.Frame()
	for _, r := range w.posted[before:] {
		if r.status != http.StatusOK && !strings.Contains(r.answer, "already runs") {
			w.t.Errorf("%s%s sent POST %s %+v, refused with %d: %s", what, on, r.path, r.body, r.status, strings.TrimSpace(r.answer))
		}
	}
	return w.posted[before:]
}

func (w *handWindow) press(label string) []sentRequest {
	w.t.Helper()
	return w.act(label, func() { w.click(label) })
}

func (w *handWindow) one(what, path string, sent []sentRequest) desktop.Switch {
	w.t.Helper()
	if len(sent) != 1 || sent[0].path != path {
		w.t.Fatalf("%s sent %+v, want one POST %s; window shows %q", what, sent, path, w.tt.Texts())
	}
	return sent[0].body
}

func (w *handWindow) sends(label, path string) desktop.Switch {
	w.t.Helper()
	return w.one(label, path, w.press(label))
}

func (w *handWindow) start(harness string) {
	w.t.Helper()
	if harness != "claude" {
		w.click("claude", harness)
	}
	if got := w.sends("Start supervisor", "/supervisor/start"); got.Harness != harness {
		w.t.Fatalf("start of %s sent %+v", harness, got)
	}
}

func (w *handWindow) openMenu() {
	w.t.Helper()
	sup := w.app.Status.Supervisor
	line := strings.TrimSpace(sup.Model + " " + sup.Effort)
	if sup.Model != "" && sup.Effort != "" {
		line = sup.Model + " · " + sup.Effort
	}
	if line == "" {
		line = sup.Harness
	}
	w.click("Model: " + line)
}

func (w *handWindow) choose(trigger string, nth int) {
	w.t.Helper()
	w.click(trigger)
	for range nth {
		w.tt.Key(0, ui.KeyDown)
	}
	w.tt.Key(0, ui.KeyEnter)
	w.tt.Frame()
}

func (w *handWindow) sweepMenu(harness string) {
	w.t.Helper()
	w.screen("working")
	list := w.lists[harness]
	kept := func(v string) string {
		if v == "" {
			return "keep current"
		}
		return "keep " + v
	}
	models := []desktop.ModelOption{{Efforts: list.Efforts}}
	for _, g := range list.Groups {
		models = append(models, g.Models...)
	}
	for i, m := range models {
		for j, effort := range append([]string{""}, m.Efforts...) {
			if i > 0 && j > 0 && j != 1+i%len(m.Efforts) {
				continue
			}
			w.openMenu()
			keepModel, keepEffort := kept(w.app.Models.Model), kept(w.app.Models.Effort)
			if i > 0 {
				w.choose(keepModel, i)
			}
			if j > 0 {
				w.choose(keepEffort, j)
			}
			if m.Name == "" && effort == "" {
				w.press("Switch after this turn")
				if w.tt.HasText("Running now") {
					w.openMenu()
				}
			} else if got := w.sends("Switch after this turn", "/supervisor/switch"); got.Model != m.Name || got.Effort != effort {
				w.t.Fatalf("%s menu sent model %q effort %q, want %q %q", harness, got.Model, got.Effort, m.Name, effort)
			}
			if w.tt.HasText("Cancel switch") {
				w.sends("Cancel switch", "/supervisor/switch")
			}
		}
	}
}

func supervisorHarnesses() []string {
	return slices.DeleteFunc(slices.Clone(state.Harnesses), func(h string) bool {
		return h == "copilot" || h == "commandcode" && runtime.GOOS == "windows"
	})
}

func TestTheWindowsStartRequestsAreAcceptedByTheCommand(t *testing.T) {
	setWait(t, cli.PrefillWait, 600*time.Millisecond)
	for _, harness := range supervisorHarnesses() {
		t.Run(harness, func(t *testing.T) {
			w := newHandWindow(t)
			w.start(harness)
			if sup := w.app.Status.Supervisor; sup == nil || sup.Harness != harness {
				t.Fatalf("supervisor = %+v after Start %s", sup, harness)
			}
		})
	}
}

func TestTheWindowsSwitchRequestsAreAcceptedByTheCommand(t *testing.T) {
	setWait(t, cli.PrefillWait, 600*time.Millisecond)
	w := newHandWindow(t)
	harnesses := supervisorHarnesses()
	current := harnesses[0]
	w.start(current)
	for _, next := range append(harnesses[1:], harnesses[0]) {
		w.screen("idle")
		w.openMenu()
		w.click(current+" (running)", next)
		if got := w.sends("Switch to "+next, "/supervisor/switch"); got.Harness != next {
			t.Fatalf("switch to %s sent %+v", next, got)
		}
		if next != "claude" && next != "opencode" {
			w.writesSession()
		}
		current = next
		w.sweepMenu(current)
	}
}

func TestTheWindowsSupervisorControlsAreAcceptedByTheCommand(t *testing.T) {
	w := newHandWindow(t)
	w.start("claude")
	w.screen("working")
	w.sends("Interrupt", "/supervisor/interrupt")
	w.screen("blocked")
	w.sends("1 Yes", "/supervisor/keys")
	w.rt.set(func(rt *fakeRuntime) {
		rt.revision, rt.ready, rt.screen = 9, false, "────\n❯\u00a0\n────"
	})
	w.screen("blocked")
	w.sends("Force", "/supervisor/force")
	w.screen("idle")
	stop := func() {
		w.press("Stop")
		w.sends("Confirm: press again to stop", "/supervisor/stop")
	}
	stop()
	w.sends("Resume", "/supervisor/resume")
	w.screen("idle")
	w.click("Message the supervisor")
	w.tt.Type("hello")
	w.tt.Frame()
	w.one("Ctrl+Enter", "/message", w.act("Ctrl+Enter", func() { w.tt.Key(ui.Ctrl, ui.KeyEnter) }))
	w.screen("idle")
	stop()
	w.click("More")
	w.sends("New session", "/supervisor/start")
}
