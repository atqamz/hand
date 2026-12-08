package board_test

import (
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/flock"
)

func mcpFixture(t *testing.T) (*fixture, http.Handler) {
	t.Helper()
	fx := apiFixture(t, func() time.Time { return frozen })
	if err := os.MkdirAll(filepath.Join(fx.options.Home, "mcp"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"web", "browser"} {
		if err := os.WriteFile(filepath.Join(fx.options.Home, "mcp", n+".json"), []byte(`{"mcpServers":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return fx, fx.handler()
}

func TestAPIMCPReadsTheDefaultsAndAnswersNotModified(t *testing.T) {
	fx, h := mcpFixture(t)
	env, data := apiInto[board.APIMCP](t, h, "/api/v1/mcp")
	if data.Default != "" || data.Projects == nil || len(data.Projects) != 0 || env.Cursor == "" {
		t.Fatalf("fresh = %+v, %+v", env, data)
	}
	if rec := request(h, "GET", "/api/v1/mcp?since="+url.QueryEscape(env.Cursor), nil, true); rec.Code != http.StatusNotModified {
		t.Fatalf("an unchanged read with its own cursor = %d", rec.Code)
	}
	if _, err := fx.st.SetMCPDefault(t.Context(), "", "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.SetMCPDefault(t.Context(), "hand", "none"); err != nil {
		t.Fatal(err)
	}
	if rec := request(h, "GET", "/api/v1/mcp?since="+url.QueryEscape(env.Cursor), nil, true); rec.Code != http.StatusOK {
		t.Fatalf("a changed read with the old cursor = %d", rec.Code)
	}
	_, data = apiInto[board.APIMCP](t, h, "/api/v1/mcp")
	if data.Default != "web" || !slices.Equal(data.Projects, []board.APIMCPProject{{Name: "hand", Set: "none"}}) {
		t.Fatalf("defaults = %+v", data)
	}
	testAPIError(t, request(h, "GET", "/api/v1/mcp", nil, false), http.StatusUnauthorized, "unauthorized")
	testAPIError(t, request(h, "GET", "/api/v1/mcp?since=nope", nil, true), http.StatusBadRequest, "bad_cursor")
}

func TestAPIMCPDefaultSetsClearsAndAnswersWithAReceipt(t *testing.T) {
	_, h := mcpFixture(t)
	for _, c := range []struct {
		body    map[string]string
		receipt string
		want    board.APIMCP
	}{
		{map[string]string{"set": "web"}, "Fleet MCP default set to web", board.APIMCP{Default: "web", Projects: []board.APIMCPProject{}}},
		{map[string]string{"set": "web"}, "Fleet MCP default already web", board.APIMCP{Default: "web", Projects: []board.APIMCPProject{}}},
		{map[string]string{"project": "hand", "set": "browser"}, "Project hand MCP default set to browser", board.APIMCP{Default: "web", Projects: []board.APIMCPProject{{Name: "hand", Set: "browser"}}}},
		{map[string]string{"project": "hand", "set": "none"}, "Project hand MCP default set to none", board.APIMCP{Default: "web", Projects: []board.APIMCPProject{{Name: "hand", Set: "none"}}}},
		{map[string]string{"project": "hand", "set": ""}, "Project hand MCP default cleared", board.APIMCP{Default: "web", Projects: []board.APIMCPProject{}}},
		{map[string]string{"project": "hand", "set": ""}, "Project hand MCP default already clear", board.APIMCP{Default: "web", Projects: []board.APIMCPProject{}}},
		{map[string]string{"set": ""}, "Fleet MCP default cleared", board.APIMCP{Default: "", Projects: []board.APIMCPProject{}}},
		{map[string]string{"set": ""}, "Fleet MCP default already clear", board.APIMCP{Default: "", Projects: []board.APIMCPProject{}}},
	} {
		env, got := apiBody[board.APIMCP](t, apiPost(t, h, "/api/v1/mcp/default", c.body, token, true))
		if env.Receipt != c.receipt || got.Default != c.want.Default || !slices.Equal(got.Projects, c.want.Projects) || got.Projects == nil {
			t.Fatalf("%v = %q, %+v; want %q, %+v", c.body, env.Receipt, got, c.receipt, c.want)
		}
	}
}

func TestAPIMCPDefaultRefusals(t *testing.T) {
	fx, h := mcpFixture(t)
	testAPIError(t, apiPost(t, h, "/api/v1/mcp/default", map[string]string{"set": "web"}, "", true), http.StatusForbidden, "csrf_required")
	testAPIError(t, apiPost(t, h, "/api/v1/mcp/default", map[string]string{"set": "web"}, "wrong", true), http.StatusForbidden, "csrf_required")
	testAPIError(t, apiPost(t, h, "/api/v1/mcp/default", map[string]string{"set": "web"}, token, false), http.StatusUnauthorized, "unauthorized")
	testAPIError(t, request(h, "GET", "/api/v1/mcp/default", nil, true), http.StatusNotFound, "not_found")
	testAPIError(t, apiPost(t, h, "/api/v1/mcp/default", nil, token, true), http.StatusBadRequest, "bad_request")
	testAPIError(t, apiPost(t, h, "/api/v1/mcp/default", map[string]string{"project": "hand"}, token, true), http.StatusBadRequest, "bad_request")
	testAPIError(t, apiPostRaw(t, h, "/api/v1/mcp/default", `{"set":"web"} {}`, token, true), http.StatusBadRequest, "bad_request")
	testAPIError(t, apiPostRaw(t, h, "/api/v1/mcp/default", `{"set":1}`, token, true), http.StatusBadRequest, "bad_request")
	for _, set := range []string{"../x", "Web", "a b"} {
		testAPIError(t, apiPost(t, h, "/api/v1/mcp/default", map[string]string{"set": set}, token, true), http.StatusBadRequest, "bad_request")
	}
	e := testAPIError(t, apiPost(t, h, "/api/v1/mcp/default", map[string]string{"set": "gone"}, token, true), http.StatusBadRequest, "bad_request")
	if !strings.Contains(e.Message, "no set mcp/gone.json in the fleet home") {
		t.Fatalf("message = %q", e.Message)
	}
	testAPIError(t, apiPost(t, h, "/api/v1/mcp/default", map[string]string{"project": "nope", "set": "web"}, token, true), http.StatusNotFound, "not_found")
	if d, err := fx.st.MCPDefaults(t.Context()); err != nil || d.Fleet != "" || len(d.Projects) != 0 {
		t.Fatalf("a refused write changed the defaults: %+v, %v", d, err)
	}
	fx.options.Controls = false
	testAPIError(t, apiPost(t, fx.handler(), "/api/v1/mcp/default", map[string]string{"set": "web"}, token, true), http.StatusForbidden, "forbidden")
	fx.options.Controls = true
	fx.options.Control = nil
	testAPIError(t, apiPost(t, fx.handler(), "/api/v1/mcp/default", map[string]string{"set": "web"}, token, true), http.StatusForbidden, "forbidden")
	if d, err := fx.st.MCPDefaults(t.Context()); err != nil || d.Fleet != "" {
		t.Fatalf("a controls-off write changed the defaults: %+v, %v", d, err)
	}
}

func TestAPairedPhoneReadsMCPDefaultsButCannotChangeThem(t *testing.T) {
	r := newPeerRig(t, "alpha")
	f := r.fleets[0]
	c := r.as(peerA)
	companion := r.mustPair(c, f)
	if rep := r.apiGet(c, f, "mcp", nil, companion); rep.Code != http.StatusOK {
		t.Fatalf("a phone's read = %d:\n%s", rep.Code, rep.Body)
	}
	csrf := r.csrfOf(c, f, companion)
	rep := r.post(c, f, "mcp/default", `{"set":"none"}`, csrf, companion)
	if rep.Code != http.StatusForbidden || !strings.Contains(rep.Body, `"code":"forbidden"`) || !strings.Contains(rep.Body, "a paired Companion cannot change MCP defaults; use the Hand window on the host") {
		t.Fatalf("a phone's change = %d:\n%s", rep.Code, rep.Body)
	}
}

func TestAPIMCPListsSetsAndFindingsWithoutValues(t *testing.T) {
	fx, h := mcpFixture(t)
	planted := "ghp_" + strings.Repeat("Z", 36)
	body := `{"mcpServers":{"web":{"command":"npx","args":["--key","` + planted + `"],"env":{"API_TOKEN":"plantedvalue1234"}},"docs":{"url":"https://u:plantedvalue1234@planted.example/mcp","headers":{"Authorization":"abcdefghijk"}},"safe":{"env":{"API_TOKEN":"${API_TOKEN}"}}}}`
	for name, content := range map[string]string{"browser": body, "broken": `{"mcpServers":{"a":"` + planted + `"`, "noservers": `{}`} {
		if err := os.WriteFile(filepath.Join(fx.options.Home, "mcp", name+".json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env, data := apiInto[board.APIMCP](t, h, "/api/v1/mcp")
	byName := map[string]board.APIMCPSet{}
	for _, s := range data.Sets {
		byName[s.Name] = s
	}
	if len(data.Sets) != 4 {
		t.Fatalf("sets = %+v", data.Sets)
	}
	wantServers := []board.APIMCPServer{{Name: "docs"}, {Name: "safe"}, {Name: "web"}}
	if b := byName["browser"]; b.State != "ok" || b.Error != "" || !slices.Equal(b.Servers, wantServers) {
		t.Fatalf("browser = %+v", b)
	}
	if e := byName["web"]; e.State != "ok" || len(e.Servers) != 0 {
		t.Fatalf("web = %+v", e)
	}
	for name, want := range map[string]string{"broken": "not valid JSON at byte ", "noservers": "has no mcpServers object"} {
		if s := byName[name]; s.State != "invalid" || !strings.HasPrefix(s.Error, want) || len(s.Servers) != 0 {
			t.Fatalf("%s = %+v", name, s)
		}
	}
	wantFindings := []board.APIMCPFinding{{Path: "browser.docs.headers.Authorization"}, {Path: "browser.docs.url"}, {Path: "browser.web.args"}, {Path: "browser.web.env.API_TOKEN"}}
	if !slices.Equal(data.Findings, wantFindings) {
		t.Fatalf("findings = %+v", data.Findings)
	}
	raw := request(h, "GET", "/api/v1/mcp", nil, true).Body.String()
	for _, secret := range []string{planted, "plantedvalue1234", "planted.example", "abcdefghijk", "npx"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("the response holds %q: %s", secret, raw)
		}
	}
	var generic struct {
		Data struct {
			Sets     []map[string]any `json:"sets"`
			Findings []map[string]any `json:"findings"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &generic); err != nil {
		t.Fatal(err)
	}
	for _, s := range generic.Data.Sets {
		for _, field := range []string{"name", "state", "error"} {
			if _, ok := s[field].(string); !ok {
				t.Fatalf("set field %s is not a string in %v", field, s)
			}
		}
		servers, ok := s["servers"].([]any)
		if !ok {
			t.Fatalf("servers is not an array in %v", s)
		}
		for _, v := range servers {
			if server, _ := v.(map[string]any); server["name"] == nil || server["shared"] != false {
				t.Fatalf("server = %v", v)
			}
		}
	}
	if len(generic.Data.Findings) != 4 {
		t.Fatalf("findings = %v", generic.Data.Findings)
	}
	if rec := request(h, "GET", "/api/v1/mcp?since="+url.QueryEscape(env.Cursor), nil, true); rec.Code != http.StatusNotModified {
		t.Fatalf("unchanged files, same cursor = %d", rec.Code)
	}
	if err := os.WriteFile(filepath.Join(fx.options.Home, "mcp", "noservers.json"), []byte(`{"mcpServers":{"x":{}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := request(h, "GET", "/api/v1/mcp?since="+url.QueryEscape(env.Cursor), nil, true); rec.Code != http.StatusOK {
		t.Fatalf("an edited set with the old cursor = %d", rec.Code)
	}
}

func TestAPIMCPWithoutAFolderHasEmptyListsNotNull(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	raw := request(fx.handler(), "GET", "/api/v1/mcp", nil, true).Body.String()
	for _, want := range []string{`"sets":[]`, `"findings":[]`, `"projects":[]`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("%s lacks %s", raw, want)
		}
	}
}

func TestAPIMCPNamesThatLookLikeSecretsAreNotReturned(t *testing.T) {
	fx, h := mcpFixture(t)
	tok := "gh" + "p_" + strings.Repeat("z", 36)
	files := map[string]string{
		"leaky":        `{"mcpServers":{"docs":{"env":{"` + tok + `":"abcdefghijklmnop"}},"` + tok + `":{"url":"https://h.example/mcp?k=` + tok + `"}}}`,
		"UPPER_" + tok: `{"mcpServers":{}}`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(fx.options.Home, "mcp", name+".json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	raw := request(h, "GET", "/api/v1/mcp", nil, true).Body.String()
	if strings.Contains(raw, tok) || strings.Contains(raw, "zzzz") {
		t.Fatalf("the response holds a name: %s", raw)
	}
	for _, want := range []string{`"name":"server #2"`, `"path":"leaky.docs.env.key #1"`, `"path":"leaky.server #2.url"`, `"name":"set #`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("%s lacks %s", raw, want)
		}
	}
}

func TestAPIMCPAValidSetNamedLikeASecretShowsAStandInInFindings(t *testing.T) {
	for _, file := range []string{"s" + "k-" + strings.Repeat("a", 24), "glp" + "at-" + strings.Repeat("a", 20), "xox" + "b-" + strings.Repeat("a", 24)} {
		fx, h := mcpFixture(t)
		body := `{"mcpServers":{"a":{"env":{"API_TOKEN":"abcdefghijklmnop"}}}}`
		if err := os.WriteFile(filepath.Join(fx.options.Home, "mcp", file+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		raw := request(h, "GET", "/api/v1/mcp", nil, true).Body.String()
		if strings.Contains(raw, file) {
			t.Fatalf("the response holds the name: %s", raw)
		}
		n := "2"
		if file > "web" {
			n = "3"
		}
		for _, want := range []string{`"name":"set #` + n + `"`, `"path":"set #` + n + `.a.env.API_TOKEN"`} {
			if !strings.Contains(raw, want) {
				t.Fatalf("%s lacks %s", raw, want)
			}
		}
	}
}

func TestAPIMCPDefaultNamingASecretShapedFileShowsAStandIn(t *testing.T) {
	for _, file := range []string{"s" + "k-" + strings.Repeat("a", 24), "glp" + "at-" + strings.Repeat("a", 20)} {
		fx, h := mcpFixture(t)
		if err := os.WriteFile(filepath.Join(fx.options.Home, "mcp", file+".json"), []byte(`{"mcpServers":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		n := "set #2"
		if file > "web" {
			n = "set #3"
		}
		for _, c := range []struct {
			body    map[string]string
			receipt string
		}{
			{map[string]string{"set": file}, "Fleet MCP default set to " + n},
			{map[string]string{"set": file}, "Fleet MCP default already " + n},
			{map[string]string{"project": "hand", "set": file}, "Project hand MCP default set to " + n},
		} {
			rec := apiPost(t, h, "/api/v1/mcp/default", c.body, token, true)
			if strings.Contains(rec.Body.String(), file) {
				t.Fatalf("the answer holds the name: %s", rec.Body.String())
			}
			env, got := apiBody[board.APIMCP](t, rec)
			if env.Receipt != c.receipt || got.Default != n {
				t.Fatalf("%v = %q, default %q; want %q, %q", c.body, env.Receipt, got.Default, c.receipt, n)
			}
		}
		raw := request(h, "GET", "/api/v1/mcp", nil, true).Body.String()
		if strings.Contains(raw, file) {
			t.Fatalf("the response holds the name: %s", raw)
		}
		for _, want := range []string{`"default":"` + n + `"`, `"set":"` + n + `"`, `"name":"` + n + `"`} {
			if !strings.Contains(raw, want) {
				t.Fatalf("%s lacks %s", raw, want)
			}
		}
	}
}

func TestAPIMCPMarksTheServersASetSharesAndShowsAnInvalidHandKey(t *testing.T) {
	fx, h := mcpFixture(t)
	good := `{"mcpServers":{"web":{"command":"npx"},"docs":{"command":"docs"}},"hand":{"shared":{"web":{}}}}`
	bad := `{"mcpServers":{"web":{"command":"npx"}},"hand":{"shared":{"nope":{}}}}`
	for name, content := range map[string]string{"shared": good, "badhand": bad} {
		if err := os.WriteFile(filepath.Join(fx.options.Home, "mcp", name+".json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, data := apiInto[board.APIMCP](t, h, "/api/v1/mcp")
	byName := map[string]board.APIMCPSet{}
	for _, s := range data.Sets {
		byName[s.Name] = s
	}
	want := []board.APIMCPServer{{Name: "docs"}, {Name: "web", Shared: true}}
	if s := byName["shared"]; s.State != "ok" || !slices.Equal(s.Servers, want) {
		t.Fatalf("shared = %+v", s)
	}
	if s := byName["badhand"]; s.State != "invalid" || !strings.HasPrefix(s.Error, "hand: ") || !slices.Equal(s.Servers, []board.APIMCPServer{{Name: "web"}}) {
		t.Fatalf("badhand = %+v", s)
	}
}

func holdMCPServiceFile(t *testing.T, home, name string) int {
	t.Helper()
	run := filepath.Join(home, "mcp-run")
	if err := os.MkdirAll(run, 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(run, name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := flock.Lock(lock, false); !ok || err != nil {
		t.Fatalf("lock = %v, %v", ok, err)
	}
	t.Cleanup(func() { _ = flock.Release(lock); _ = lock.Close() })
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	port := l.Addr().(*net.TCPAddr).Port
	for ext, body := range map[string]string{"port": strconv.Itoa(port) + "\n", "pid": "1\n", "restarts": frozen.Add(-time.Minute).Format(time.RFC3339) + "\n"} {
		if err := os.WriteFile(filepath.Join(run, name+"."+ext), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(filepath.Join(run, name+".pid"), frozen, frozen); err != nil {
		t.Fatal(err)
	}
	return port
}

func TestAPIMCPServicesAreAnEmptyListOnAFreshFleet(t *testing.T) {
	_, h := mcpFixture(t)
	rec := request(h, "GET", "/api/v1/mcp", nil, true)
	var raw struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if got := string(raw.Data["services"]); got != "[]" {
		t.Fatalf("services = %s, body %s", got, rec.Body.String())
	}
}

func TestAPIMCPServicesShowTheStateAndHideATokenName(t *testing.T) {
	fx, h := mcpFixture(t)
	port := holdMCPServiceFile(t, fx.options.Home, "browser")
	token := "sk-" + strings.Repeat("a", 24)
	holdMCPServiceFile(t, fx.options.Home, token)
	_, data := apiInto[board.APIMCP](t, h, "/api/v1/mcp")
	want := []board.APIMCPService{
		{Name: "browser", State: "idle", Port: port, Since: frozen.UTC().Format(time.RFC3339Nano), Restarts: 1},
		{Name: "service #2", State: "idle", Port: data.Services[1].Port, Since: frozen.UTC().Format(time.RFC3339Nano), Restarts: 1},
	}
	if !slices.Equal(data.Services, want) {
		t.Fatalf("services = %+v, want %+v", data.Services, want)
	}
	rec := request(h, "GET", "/api/v1/mcp", nil, true)
	if strings.Contains(rec.Body.String(), token) {
		t.Fatalf("a token-shaped service name is in the body: %s", rec.Body.String())
	}
	var raw struct {
		Data struct {
			Services []map[string]any `json:"services"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"name", "state", "since"} {
		if s, ok := raw.Data.Services[0][key].(string); !ok || s == "" {
			t.Fatalf("service %s = %v", key, raw.Data.Services[0][key])
		}
	}
	for _, key := range []string{"port", "restarts", "attempts"} {
		if _, ok := raw.Data.Services[0][key].(float64); !ok {
			t.Fatalf("service %s = %v", key, raw.Data.Services[0][key])
		}
	}
}

func TestAPIMCPServicesAreReadWhileAWriterHoldsTheStore(t *testing.T) {
	fx, h := mcpFixture(t)
	holdMCPServiceFile(t, fx.options.Home, "browser")
	db, err := sql.Open("sqlite", "file:"+filepath.Join(fx.options.Home, "hand.db")+"?_pragma=busy_timeout(10000)&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS held(x)`); err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	go func() { done <- request(h, "GET", "/api/v1/mcp", nil, true).Body.String() }()
	select {
	case body := <-done:
		if !strings.Contains(body, `"services":[{"name":"browser"`) {
			t.Fatalf("body = %s", body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read waited for the writer")
	}
}
