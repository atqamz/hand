package harness

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func writeSetFile(t *testing.T, home, name, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, "mcp"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, "mcp", name+".json")
	if err := os.WriteFile(file, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, mode); err != nil {
		t.Fatal(err)
	}
}

func readOne(t *testing.T, body string) MCPSetInfo {
	t.Helper()
	home := t.TempDir()
	writeSetFile(t, home, "web", body, 0o600)
	sets, err := ReadMCPSets(home)
	if err != nil || len(sets) != 1 {
		t.Fatalf("sets = %+v, %v", sets, err)
	}
	return sets[0]
}

func TestReadMCPSetsParsesValidAndInvalidFiles(t *testing.T) {
	home := t.TempDir()
	planted := "ghp_" + strings.Repeat("q", 36)
	writeSetFile(t, home, "browser", `{"mcpServers":{"docs":{"url":"https://d.example/mcp"},"browser":{"command":"npx"}}}`, 0o600)
	writeSetFile(t, home, "empty", `{"mcpServers":{}}`, 0o600)
	writeSetFile(t, home, "broken", `{"mcpServers": {"a": {"env": {"K": "`+planted+`"`, 0o600)
	writeSetFile(t, home, "noservers", `{"servers":{}}`, 0o600)
	writeSetFile(t, home, "array", `["`+planted+`"]`, 0o600)
	writeSetFile(t, home, "Upper", `{"mcpServers":{}}`, 0o600)
	writeSetFile(t, home, "none", `{"mcpServers":{}}`, 0o600)
	if err := os.MkdirAll(filepath.Join(home, "mcp", "dir.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "mcp", "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sets, err := ReadMCPSets(home)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]MCPSetInfo{}
	var order []string
	for _, s := range sets {
		got[s.Name] = s
		order = append(order, s.Name)
	}
	if !slices.IsSorted(order) || len(order) != 7 {
		t.Fatalf("sets = %v", order)
	}
	if b := got["browser"]; b.Error != "" || !slices.Equal(b.Servers, []string{"browser", "docs"}) {
		t.Fatalf("browser = %+v", b)
	}
	if e := got["empty"]; e.Error != "" || len(e.Servers) != 0 {
		t.Fatalf("empty = %+v", e)
	}
	for name, want := range map[string]string{
		"broken":    "not valid JSON at byte ",
		"noservers": "has no mcpServers object",
		"array":     "not a JSON object",
		"Upper":     "not a set name",
		"none":      "not a set name",
	} {
		if e := got[name].Error; !strings.HasPrefix(e, want) || strings.Contains(e, planted) || len(got[name].Servers) != 0 {
			t.Fatalf("%s = %+v, want error %q", name, got[name], want)
		}
	}
}

func TestReadMCPSetsWithoutAFolderOrWithAnEscapingLink(t *testing.T) {
	home := t.TempDir()
	if sets, err := ReadMCPSets(home); sets != nil || err != nil {
		t.Fatalf("no mcp/ = %+v, %v", sets, err)
	}
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, []byte(`{"mcpServers":{"a":{}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "mcp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, "mcp", "link.json")); err != nil {
		t.Skip("symlinks are not available:", err)
	}
	sets, err := ReadMCPSets(home)
	if err != nil || len(sets) != 1 || sets[0].Error == "" || len(sets[0].Servers) != 0 || strings.Contains(sets[0].Error, outside) {
		t.Fatalf("link = %+v, %v", sets, err)
	}
}

func TestReadMCPSetsRefusesAFileOverTheLimit(t *testing.T) {
	set := readOne(t, `{"mcpServers":{},"pad":"`+strings.Repeat("x", mcpSetLimit)+`"}`)
	if set.Error != "larger than 1 MiB" {
		t.Fatalf("big = %+v", set)
	}
}

func TestMCPSecretHeuristic(t *testing.T) {
	gh := "gh" + "p_" + strings.Repeat("a", 36)
	sk := "sk-" + strings.Repeat("b", 24)
	aws := "AK" + "IA" + strings.Repeat("C", 16)
	jwt := "eyJhbGciOi.eyJzdWIiOiIx.c2ln"
	bearer := "Bearer " + strings.Repeat("d", 24)
	key := "-----BEGIN " + "PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----"
	for name, c := range map[string]struct {
		server string
		want   []string
	}{
		"1 token prefix in env":           {`{"env":{"GH":"` + gh + `"}}`, []string{"web.s.env.GH"}},
		"1 token prefix in url":           {`{"url":"https://h.example/mcp?k=` + sk + `"}`, []string{"web.s.url"}},
		"1 token prefix in args":          {`{"args":["-y","pkg","--key",` + `"` + aws + `"]}`, []string{"web.s.args"}},
		"1 token prefix in command":       {`{"command":"` + gh + `"}`, []string{"web.s.command"}},
		"2 command reference":             {`{"command":"${BIN}"}`, nil},
		"1 jwt in header":                 {`{"headers":{"X-Session":"` + jwt + `"}}`, []string{"web.s.headers.X-Session"}},
		"1 bearer in header value":        {`{"headers":{"X-Auth":"` + bearer + `"}}`, []string{"web.s.headers.X-Auth"}},
		"1 url userinfo":                  {`{"url":"https://user:hunter22@h.example/mcp"}`, []string{"web.s.url"}},
		"1 private key in env":            {`{"env":{"K":` + jsonString(key) + `}}`, []string{"web.s.env.K"}},
		"3 secret-named key, 12 chars":    {`{"env":{"API_TOKEN":"abcdefghijkl"}}`, []string{"web.s.env.API_TOKEN"}},
		"3 secret-named key, 11 chars":    {`{"env":{"API_TOKEN":"abcdefghijk"}}`, nil},
		"3 secret-named key, digits":      {`{"env":{"API_TOKEN":"123456789012345"}}`, nil},
		"3 plain key, long value":         {`{"env":{"NODE_PATH":"/usr/lib/node_modules/some/pkg"}}`, nil},
		"3 secret-named header":           {`{"headers":{"X-Api-Key":"abcdefghijklmnop"}}`, []string{"web.s.headers.X-Api-Key"}},
		"2 env reference braces":          {`{"env":{"API_TOKEN":"${API_TOKEN}"}}`, nil},
		"2 env reference default":         {`{"env":{"API_TOKEN":"${API_TOKEN:-fallbackvalue12}"}}`, nil},
		"2 env reference bare":            {`{"env":{"API_TOKEN":"$API_TOKEN"}}`, nil},
		"2 env reference in url":          {`{"url":"https://u:${PASS}@h.example/mcp"}`, nil},
		"2 env reference in bearer":       {`{"headers":{"Authorization":"Bearer ${TOKEN}"}}`, nil},
		"2 env reference whole auth":      {`{"headers":{"Authorization":"${AUTH_HEADER}"}}`, nil},
		"2 literal with $word, key name":  {`{"env":{"API_TOKEN":"abc$defghijklmnop"}}`, []string{"web.s.env.API_TOKEN"}},
		"2 bearer with $word":             {`{"headers":{"X-Auth":"Bearer abc$def12345678901234567890"}}`, []string{"web.s.headers.X-Auth"}},
		"2 key prefix with $word":         {`{"env":{"OPENAI_API_KEY":"sk-abc$defghijklmnopqrstuvwxyz"}}`, []string{"web.s.env.OPENAI_API_KEY"}},
		"2 long $NAME as the whole value": {`{"env":{"API_TOKEN":"$A_VERY_LONG_VARIABLE_NAME"}}`, nil},
		"2 default as the whole value":    {`{"env":{"API_TOKEN":"${API_TOKEN:-fallbackvalue12}"}}`, nil},
		"2 bare $NAME in a bearer":        {`{"headers":{"Authorization":"Bearer $TOKEN"}}`, []string{"web.s.headers.Authorization"}},
		"2 braced in a literal":           {`{"env":{"API_TOKEN":"${X}abcdefghijkl"}}`, []string{"web.s.env.API_TOKEN"}},
		"4 authorization 8 chars":         {`{"headers":{"Authorization":"abcdefgh"}}`, []string{"web.s.headers.Authorization"}},
		"4 authorization 7 chars":         {`{"headers":{"Authorization":"abcdefg"}}`, nil},
		"4 authorization any case":        {`{"headers":{"AUTHORIZATION":"abcdefgh"}}`, []string{"web.s.headers.AUTHORIZATION"}},
		"4 proxy-authorization":           {`{"headers":{"proxy-authorization":"abcdefgh"}}`, []string{"web.s.headers.proxy-authorization"}},
		"4 other header, 8 chars":         {`{"headers":{"X-Trace":"abcdefghij"}}`, nil},
		"4 authorization in env":          {`{"env":{"Authorization":"abcdefgh"}}`, nil},
		"non-string values":               {`{"env":{"A":1,"B":null,"C":["x"]},"headers":{"D":true},"args":[1,{"a":"b"}],"url":5}`, nil},
		"server not an object":            {`"just text"`, nil},
		"clean server":                    {`{"command":"npx","args":["-y","@playwright/mcp@0.0.84"],"env":{"PLAYWRIGHT_BROWSERS_PATH":"/home/me/pw"}}`, nil},
	} {
		set := readOne(t, `{"mcpServers":{"s":`+c.server+`}}`)
		if set.Error != "" || !slices.Equal(set.Findings, c.want) {
			t.Errorf("%s: findings = %v, error %q, want %v", name, set.Findings, set.Error, c.want)
		}
	}
}

func jsonString(s string) string {
	return `"` + strings.NewReplacer("\n", `\n`, `"`, `\"`).Replace(s) + `"`
}

func TestMCPSecretsFixNamesPathsAndTheModeOnUnixOnly(t *testing.T) {
	home := t.TempDir()
	body := `{"mcpServers":{"s":{"env":{"API_TOKEN":"abcdefghijklmnop"}}}}`
	writeSetFile(t, home, "loose", body, 0o644)
	writeSetFile(t, home, "tight", body, 0o600)
	writeSetFile(t, home, "clean", `{"mcpServers":{"s":{}}}`, 0o644)
	sets, err := ReadMCPSets(home)
	if err != nil {
		t.Fatal(err)
	}
	fix := MCPSecretsFix(sets)
	for _, want := range []string{"mcp/loose.json: loose.s.env.API_TOKEN", "mcp/tight.json: tight.s.env.API_TOKEN"} {
		if !strings.Contains(fix, want) {
			t.Fatalf("fix = %q, want %q", fix, want)
		}
	}
	if strings.Contains(fix, "abcdefghijklmnop") || strings.Contains(fix, "clean") {
		t.Fatalf("fix = %q", fix)
	}
	if strings.Contains(fix, "chmod 600 mcp/tight.json") {
		t.Fatalf("a 0600 file gets no chmod: %q", fix)
	}
	if got := strings.Contains(fix, "chmod 600 mcp/loose.json"); got != (runtime.GOOS != "windows") {
		t.Fatalf("chmod hint = %v on %s: %q", got, runtime.GOOS, fix)
	}
	if MCPSecretsFix(sets[:1]) != "" {
		t.Fatalf("a clean set has no fix")
	}
}

func TestMCPNamesFromAFileAreShownOnlyWhenTheyLookSafe(t *testing.T) {
	home := t.TempDir()
	tok := "gh" + "p_" + strings.Repeat("z", 36)
	body := `{"mcpServers":{"docs":{"env":{"` + tok + `":"abcdefghijklmnop","API_TOKEN":"abcdefghijklmnop"},"headers":{"X-` + tok + `":"abcdefghijklmnop"}},"` + tok + `":{"url":"https://h.example/mcp?k=` + tok + `"},"` + strings.Repeat("n", 65) + `":{},"a,b\nc":{},"x y.z@h:p/q-1":{}}}`
	writeSetFile(t, home, "web", body, 0o600)
	writeSetFile(t, home, "UPPER_"+tok, `{"mcpServers":{}}`, 0o600)
	writeSetFile(t, home, tok, `{"mcpServers":{}}`, 0o600)
	writeSetFile(t, home, "Upper", `{"mcpServers":{}}`, 0o600)
	sets, err := ReadMCPSets(home)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range sets {
		names = append(names, s.Name)
	}
	if want := []string{"set #1", "Upper", "set #3", "web"}; !slices.Equal(names, want) {
		t.Fatalf("set names = %q, want %q", names, want)
	}
	web := sets[3]
	if want := []string{"server #1", "docs", "server #3", "server #4", "x y.z@h:p/q-1"}; !slices.Equal(web.Servers, want) {
		t.Fatalf("servers = %q, want %q", web.Servers, want)
	}
	wantFindings := []string{"web.docs.env.API_TOKEN", "web.docs.env.key #2", "web.docs.headers.key #1", "web.server #3.url"}
	if !slices.Equal(web.Findings, wantFindings) {
		t.Fatalf("findings = %q, want %q", web.Findings, wantFindings)
	}
	all := strings.Join(append(append(names, web.Servers...), web.Findings...), "\n") + MCPSecretsFix(sets)
	for _, leak := range []string{tok, "zzzz", strings.Repeat("n", 65)} {
		if strings.Contains(all, leak) {
			t.Fatalf("a name leaked %q: %s", leak, all)
		}
	}
}

func TestReadMCPSetsSkipsDotFilesAndRefusesAFolderLinkedOutside(t *testing.T) {
	home := t.TempDir()
	writeSetFile(t, home, "web", `{"mcpServers":{}}`, 0o600)
	writeSetFile(t, home, "._web", `{"mcpServers":{}}`, 0o600)
	writeSetFile(t, home, ".hidden", `{"mcpServers":{}}`, 0o600)
	sets, err := ReadMCPSets(home)
	if err != nil || len(sets) != 1 || sets[0].Name != "web" {
		t.Fatalf("sets = %+v, %v", sets, err)
	}
	other := t.TempDir()
	writeSetFile(t, other, "elsewhere", `{"mcpServers":{}}`, 0o600)
	linked := t.TempDir()
	if err := os.Symlink(filepath.Join(other, "mcp"), filepath.Join(linked, "mcp")); err != nil {
		t.Skip("symlinks are not available:", err)
	}
	if sets, err := ReadMCPSets(linked); err == nil || !errors.Is(err, state.ErrInvalid) || sets != nil || strings.Contains(err.Error(), "elsewhere") {
		t.Fatalf("outside link = %+v, %v", sets, err)
	}
	inside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(inside, "real"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeSetFile(t, filepath.Join(inside, "real"), "kept", `{"mcpServers":{}}`, 0o600)
	if err := os.Symlink(filepath.Join(inside, "real", "mcp"), filepath.Join(inside, "mcp")); err != nil {
		t.Fatal(err)
	}
	if sets, err := ReadMCPSets(inside); err != nil || len(sets) != 1 || sets[0].Name != "kept" {
		t.Fatalf("inside link = %+v, %v", sets, err)
	}
}

func secretShapedSetNames() []string {
	return []string{
		"s" + "k-" + strings.Repeat("a", 24),
		"glp" + "at-" + strings.Repeat("a", 20),
		"xox" + "b-" + strings.Repeat("a", 24),
	}
}

func TestMCPValidSetNamedLikeASecretKeepsItsFileAndShowsAStandIn(t *testing.T) {
	for _, file := range secretShapedSetNames() {
		home := t.TempDir()
		writeSetFile(t, home, file, `{"mcpServers":{"a":{"env":{"API_TOKEN":"abcdefghijklmnop"}}}}`, 0o644)
		sets, err := ReadMCPSets(home)
		if err != nil || len(sets) != 1 {
			t.Fatalf("%s: %v %v", file, sets, err)
		}
		set := sets[0]
		if set.File != file || set.Name != "set #1" || set.Error != "" {
			t.Fatalf("%s: file %q name %q error %q", file, set.File, set.Name, set.Error)
		}
		if want := []string{"set #1.a.env.API_TOKEN"}; !slices.Equal(set.Findings, want) {
			t.Fatalf("%s: findings = %q, want %q", file, set.Findings, want)
		}
		fix := MCPSecretsFix(sets)
		if strings.Contains(fix, file) || strings.Contains(fix, "mcp/set #1.json") {
			t.Fatalf("%s: fix = %q", file, fix)
		}
		if got := strings.Contains(fix, "(chmod 600 the file)"); got != (runtime.GOOS != "windows") {
			t.Fatalf("%s: chmod hint = %v on %s: %q", file, got, runtime.GOOS, fix)
		}
	}
}

func TestMCPNameCatchesATokenAfterEachSeparatorAndInsideAWord(t *testing.T) {
	tok := func(prefix string) string { return prefix + strings.Repeat("z", 36) }
	for _, c := range []struct{ name, in string }{
		{"plain", tok("gh" + "p_")},
		{"upper prefix", "UPPER_" + tok("gh"+"p_")},
		{"dash", "my-" + tok("gh"+"p_")},
		{"dot", "a." + tok("gh"+"p_")},
		{"colon", "a:" + tok("gh"+"p_")},
		{"slash", "a/" + tok("gh"+"p_")},
		{"at", "a@" + tok("gh"+"p_")},
		{"space", "a " + tok("gh"+"p_")},
		{"sk live", "s" + "k_live_" + strings.Repeat("z", 24)},
		{"x sk live", "xs" + "k_live_" + strings.Repeat("z", 24)},
		{"aiza", "Q_" + "AI" + "za" + strings.Repeat("z", 35)},
		{"github pat", "x_" + "github_" + "pat_" + strings.Repeat("z", 30)},
		{"npm", "Zx_" + "npm_" + strings.Repeat("z", 36)},
		{"gitlab", "A_" + "glp" + "at-" + strings.Repeat("z", 20)},
		{"jwt", "ey" + "Jx.a.b"},
	} {
		if got := MCPName(c.in, "X"); got != "X" {
			t.Errorf("%s: %q shown", c.name, got)
		}
	}
	for _, ok := range []string{"docs", "x y.z@h:p/q-1", "my-server", strings.Repeat("a", 64)} {
		if got := MCPName(ok, "X"); got != ok {
			t.Errorf("%q became %q", ok, got)
		}
	}
}
