package board_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/harness"
)

const (
	claudeEfforts = "low medium high xhigh max"
	codexBundled  = `{"models":[{"slug":"gpt-6-luna","display_name":"GPT-6 Luna","supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"},{"effort":"high"}]},{"slug":"gpt-6-sol","display_name":"GPT-6 Sol","supported_reasoning_levels":[{"effort":"low"},{"effort":"ultra"}]},{"slug":"gpt-6-mini","display_name":"GPT-6 Mini"}]}`
)

func claudeReply(models ...map[string]any) string {
	b, _ := json.Marshal(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": "hand-models", "response": map[string]any{"models": models}}})
	return string(b) + "\n"
}

func claudeModel(value, label string, efforts ...string) map[string]any {
	return map[string]any{"value": value, "displayName": label, "supportsEffort": len(efforts) > 0, "supportedEffortLevels": efforts}
}

var claudeFixture = claudeReply(
	claudeModel("opus", "Opus 5.5", strings.Fields(claudeEfforts)...),
	claudeModel("haiku", "Haiku 5.5"),
	claudeModel("my-gw/claude-x", "Gateway X", "low", "high"),
	claudeModel("acme-opus", "Acme Opus", strings.Fields(claudeEfforts)...),
)

type modelRig struct {
	fx     *fixture
	bin    string
	claude string
	home   string
	env    harness.Env
}

func newModelRig(t *testing.T) *modelRig {
	t.Helper()
	r := &modelRig{fx: newFixture(t), bin: t.TempDir(), home: t.TempDir()}
	vars := map[string]string{"PATH": r.bin, "HOME": t.TempDir(), "SECONDHAND_HOME": r.home, "CODEX_HOME": t.TempDir()}
	r.env = harness.EnvOf(func(k string) string { return vars[k] })
	r.fx.options.Harness = r.env
	r.fx.options.Models = harness.Options{Environ: []string{"PATH=" + r.bin}}
	return r
}

func (r *modelRig) install(t *testing.T, name, behavior string, params map[string]string) string {
	t.Helper()
	return fakebin.Install(t, r.bin, name, behavior, params)
}

func (r *modelRig) refresh(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		if l, err := harness.Refresh(context.Background(), name, r.env, harness.Options{Environ: []string{"PATH=" + r.bin}}); err != nil || l.Failed != nil {
			t.Fatalf("listing %s: %+v, %v", name, l, err)
		}
	}
}

func (r *modelRig) all(t *testing.T) {
	t.Helper()
	r.claude = r.install(t, "claude", "printer", map[string]string{"out": claudeFixture})
	r.install(t, "codex", "printer", map[string]string{"out": codexBundled})
	r.install(t, "agy", "agy", map[string]string{"models": agyModels})
	r.install(t, "opencode", "agy", map[string]string{"models": "acme/acme-coder-1\nacme/acme-coder-2\n"})
	r.refresh(t, "claude", "codex", "agy", "opencode")
}

func (r *modelRig) cache(t *testing.T, name string, edit func(map[string]any)) {
	t.Helper()
	path := filepath.Join(r.home, "models", name+".json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	edit(m)
	if b, err = json.Marshal(m); err == nil {
		err = os.WriteFile(path, b, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func refreshRec(t *testing.T, h http.Handler, name string) *httptest.ResponseRecorder {
	t.Helper()
	var body any
	if name != "" {
		body = map[string]string{"harness": name}
	}
	return apiPost(t, h, "/api/v1/models/refresh", body, token, true)
}

func refreshModels(t *testing.T, h http.Handler, name string) (int, string, string) {
	t.Helper()
	rec := refreshRec(t, h, name)
	var got struct {
		Receipt string `json:"receipt"`
		Error   struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	return rec.Code, got.Receipt, got.Error.Message
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestTheRefreshRunsInTheBackgroundOncePerHarnessAndInterval(t *testing.T) {
	p := newCompanionRig(t)
	bin, home, gate, log := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "gate"), filepath.Join(t.TempDir(), "log")
	fakebin.Install(t, bin, "agy", "gated", map[string]string{"out": agyModels, "gate": gate, "log": log})
	t.Cleanup(func() { _ = os.WriteFile(gate, nil, 0o600) })
	vars := map[string]string{"PATH": bin, "HOME": t.TempDir(), "SECONDHAND_HOME": home}
	env := harness.EnvOf(func(k string) string { return vars[k] })
	p.fx.options.Harness = env
	p.fx.options.Models = harness.Options{Environ: []string{"PATH=" + bin}}
	p.h = p.fx.handler()
	refresh := func(name string) (int, string, string) {
		return refreshModels(t, p.h, name)
	}
	began := time.Now()
	code, receipt, _ := refresh("agy")
	if code != http.StatusOK || receipt != "Refreshing models…" || time.Since(began) > 5*time.Second {
		t.Fatalf("first refresh = %d %q after %v", code, receipt, time.Since(began))
	}
	waitFor(t, "the listing to start", func() bool { _, err := os.Stat(log); return err == nil })
	if code, _, msg := refresh("agy"); code != http.StatusTooManyRequests || msg != "agy models are already refreshing" {
		t.Fatalf("a second refresh while one runs = %d %q", code, msg)
	}
	if got := harness.StatusOf("agy", env, time.Now()); got.Found {
		t.Fatal("the cache was written before the listing finished")
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the cache", func() bool { return harness.StatusOf("agy", env, time.Now()).Found })
	waitFor(t, "the refresh to end", func() bool {
		code, _, msg := refresh("agy")
		return code == http.StatusTooManyRequests && strings.Contains(msg, "refreshed") && strings.Contains(msg, "s ago; try again in a moment")
	})
	if models, err := harness.Detected("agy", env); err != nil || len(models) != 1 {
		t.Fatalf("detected %v, %v", models, err)
	}
	p.advance(31 * time.Second)
	if code, _, msg := refresh("agy"); code != http.StatusOK {
		t.Fatalf("a refresh after the interval = %d %q", code, msg)
	}
	waitFor(t, "the third run", func() bool { b, _ := os.ReadFile(log); return strings.Count(string(b), "models") == 2 })
	waitFor(t, "the third refresh to end", func() bool {
		code, _, msg := refresh("agy")
		return code == http.StatusTooManyRequests && strings.Contains(msg, "refreshed") && strings.Contains(msg, "s ago; try again in a moment")
	})
	if code, _, _ := refresh("opencode"); code != http.StatusBadRequest {
		t.Fatalf("refreshing opencode = %d", code)
	}
	if rec := request(p.h, "GET", "/api/v1/models/refresh", nil, true); rec.Code != http.StatusNotFound {
		t.Fatalf("GET refresh = %d", rec.Code)
	}
	if b, _ := os.ReadFile(log); strings.Count(string(b), "models") != 2 {
		t.Fatalf("listings run: %q", b)
	}
}

func TestTheRefreshActionListsOmp(t *testing.T) {
	r := newModelRig(t)
	r.install(t, "omp", "printer", map[string]string{"out": `{"models":[{"selector":"commandcode/deepseek/deepseek-v4.1-flash","name":"DeepSeek V4.1 Flash","thinking":["low","high"]}]}`})
	if rec := refreshRec(t, r.fx.handler(), "omp"); rec.Code != http.StatusOK {
		t.Fatalf("refresh omp = %d", rec.Code)
	}
	waitFor(t, "the omp list", func() bool { return harness.StatusOf("omp", r.env, time.Now()).Found })
	if models, err := harness.Detected("omp", r.env); err != nil || len(models) != 1 || models[0].Name != "commandcode/deepseek/deepseek-v4.1-flash" {
		t.Fatalf("detected %v, %v", models, err)
	}
}

func TestTheRefreshActionListsCopilot(t *testing.T) {
	r := newModelRig(t)
	r.install(t, "copilot", "printer", map[string]string{"out": "  `model`: AI model\n    - \"gpt-6-luna\"\n\n  `other`: x\n"})
	if rec := refreshRec(t, r.fx.handler(), "copilot"); rec.Code != http.StatusOK {
		t.Fatalf("refresh copilot = %d", rec.Code)
	}
	waitFor(t, "the copilot list", func() bool { return harness.StatusOf("copilot", r.env, time.Now()).Found })
	if models, err := harness.Detected("copilot", r.env); err != nil || len(models) != 2 || models[0].Name != "auto" || models[1].Name != "gpt-6-luna" {
		t.Fatalf("detected %v, %v", models, err)
	}
}

func TestARefreshOfEveryHarnessAnswersAtOnceAndAReadOnlyBoardRefuses(t *testing.T) {
	r := newModelRig(t)
	gate := filepath.Join(t.TempDir(), "gate")
	r.install(t, "agy", "gated", map[string]string{"out": agyModels, "gate": gate, "log": filepath.Join(t.TempDir(), "log")})
	t.Cleanup(func() { _ = os.WriteFile(gate, nil, 0o600) })
	r.fx.options.Controls = false
	if rec := refreshRec(t, r.fx.handler(), ""); rec.Code != http.StatusForbidden {
		t.Fatalf("read-only refresh = %d", rec.Code)
	}
	r.fx.options.Controls = true
	began := time.Now()
	rec := refreshRec(t, r.fx.handler(), "")
	if rec.Code != http.StatusOK || time.Since(began) > 5*time.Second {
		t.Fatalf("refresh of every harness = %d after %v", rec.Code, time.Since(began))
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agy cache", func() bool { return harness.StatusOf("agy", r.env, time.Now()).Found })
}

func TestARefreshSearchesPathAfreshWhereTheBoardReadsAreCached(t *testing.T) {
	p := newCompanionRig(t)
	bin, home := t.TempDir(), t.TempDir()
	vars := map[string]string{"PATH": bin, "HOME": t.TempDir(), "SECONDHAND_HOME": home}
	env := harness.EnvOf(func(k string) string { return vars[k] })
	env.Finds = harness.NewFindCache(time.Hour, nil)
	p.fx.options.Harness = env
	p.fx.options.Models = harness.Options{Environ: []string{"PATH=" + bin}}
	p.h = p.fx.handler()
	if _, err := harness.Find("agy", env); err == nil {
		t.Fatal("found agy before it was installed")
	}
	fakebin.Install(t, bin, "agy", "agy", map[string]string{"models": agyModels})
	if _, err := harness.Find("agy", env); err == nil {
		t.Fatal("the cached miss was searched again")
	}
	rec := refreshRec(t, p.h, "agy")
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh = %d", rec.Code)
	}
	waitFor(t, "the listing of the harness installed after the cached miss", func() bool { return harness.StatusOf("agy", harness.EnvOf(env.Getenv), time.Now()).Found })
}
