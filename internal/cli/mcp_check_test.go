package cli_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

const (
	plantedToken = "ghp_PLANTEDsecretPLANTEDsecretPLANTEDsecret"
	plantedKey   = "PLANTEDapikeyvalue99"
	plantedHost  = "planted-host.example"
)

func writeSet(t *testing.T, home, name, body string, mode os.FileMode) {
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

func plantSets(t *testing.T, home string) {
	t.Helper()
	plantBrowser(t, home)
	writeSet(t, home, "clean", `{"mcpServers":{"fs":{"command":"npx","env":{"API_TOKEN":"${API_TOKEN}"}}}}`, 0o600)
	writeSet(t, home, "broken", `{"mcpServers":{"a":{"env":{"K":"`+plantedToken+`"`, 0o600)
}

func plantBrowser(t *testing.T, home string) {
	t.Helper()
	writeSet(t, home, "browser", `{"mcpServers":{"web":{"command":"npx","args":["--key","`+plantedToken+`"],"env":{"API_TOKEN":"`+plantedKey+`"}},"docs":{"type":"http","url":"https://u:`+plantedKey+`@`+plantedHost+`/mcp","headers":{"Authorization":"Basic `+plantedKey+`"}}}}`, 0o644)
}

func TestMCPListShowsServersDefaultsAndInvalidFiles(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	if out := fx.h.ok("mcp", "list"); !strings.Contains(out, "sets[0]{set,servers,shared,default_for,state,error}:") {
		t.Fatalf("no sets = %q", out)
	}
	plantSets(t, fx.h.home)
	fx.h.ok("mcp", "default", "browser")
	fx.h.ok("mcp", "default", "--project", "app", "browser")
	out := fx.h.ok("mcp", "list")
	for _, want := range []string{
		"sets[3]{set,servers,shared,default_for,state,error}:",
		"\n  broken,\"\",\"\",\"\",invalid,not valid JSON at byte ",
		"\n  browser,\"docs,web\",\"\",\"fleet,project:app\",ok,\"\"\n",
		"\n  clean,fs,\"\",\"\",ok,\"\"\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("list lacks %q in %q", want, out)
		}
	}
	for _, secret := range []string{plantedToken, plantedKey, plantedHost, "npx"} {
		if strings.Contains(out, secret) {
			t.Fatalf("list printed %q: %q", secret, out)
		}
	}
}

func TestMCPCheckNamesPathsNeverValues(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	plantSets(t, fx.h.home)
	out := fx.h.ok("mcp", "check")
	for _, want := range []string{
		"checked: 3\n",
		"findings[5]{set,path,problem}:",
		"\n  broken,\"\",\"invalid: not valid JSON at byte ",
		"\n  browser,browser.docs.headers.Authorization,looks like a literal secret\n",
		"\n  browser,browser.docs.url,looks like a literal secret\n",
		"\n  browser,browser.web.args,looks like a literal secret\n",
		"\n  browser,browser.web.env.API_TOKEN,looks like a literal secret\n",
		"mcp/browser.json: browser.docs.headers.Authorization",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("check lacks %q in %q", want, out)
		}
	}
	if runtime.GOOS != "windows" && !strings.Contains(out, "chmod 600 mcp/browser.json") {
		t.Fatalf("no chmod hint for the 0644 file in %q", out)
	}
	if strings.Contains(out, "mcp/clean.json") || strings.Contains(out, "mcp/broken.json") {
		t.Fatalf("a clean or invalid set is in the secret fix: %q", out)
	}
	for _, secret := range []string{plantedToken, plantedKey, plantedHost} {
		if strings.Contains(out, secret) {
			t.Fatalf("check printed %q: %q", secret, out)
		}
	}
	one := fx.h.ok("mcp", "check", "clean")
	if !strings.Contains(one, "checked: 1\n") || !strings.Contains(one, "findings[0]{set,path,problem}:") || strings.Contains(one, "chmod") {
		t.Fatalf("check clean = %q", one)
	}
	if _, errOut, code := fx.h.run("mcp", "check", "absent"); code == 0 || !strings.Contains(errOut, "no set mcp/absent.json") {
		t.Fatalf("check absent = %d, %q", code, errOut)
	}
	if _, _, code := fx.h.run("mcp", "check", "a", "b"); code == 0 {
		t.Fatal("two names accepted")
	}
}

func TestDoctorMCPRows(t *testing.T) {
	for _, c := range []struct {
		name         string
		sets, secret [2]string
		arrange      func(fx *doctorFixture)
	}{
		{"no folder", [2]string{"info", "create mcp/NAME.json"}, [2]string{}, func(*doctorFixture) {}},
		{"clean set", [2]string{"ok", ""}, [2]string{"ok", ""}, func(fx *doctorFixture) {
			writeSet(fx.h.t, fx.h.home, "clean", `{"mcpServers":{"fs":{"env":{"API_TOKEN":"${API_TOKEN}"}}}}`, 0o600)
		}},
		{"invalid set", [2]string{"warn", "mcp/broken.json is invalid: not valid JSON at byte "}, [2]string{"ok", ""}, func(fx *doctorFixture) {
			writeSet(fx.h.t, fx.h.home, "ok", `{"mcpServers":{}}`, 0o600)
			writeSet(fx.h.t, fx.h.home, "broken", `{"mcpServers":{"a":{"env":{"K":"`+plantedToken+`"`, 0o600)
		}},
		{"only an invalid set", [2]string{"warn", "mcp/broken.json is invalid: has no mcpServers object"}, [2]string{"ok", ""}, func(fx *doctorFixture) {
			writeSet(fx.h.t, fx.h.home, "broken", `{}`, 0o600)
		}},
		{"default names a missing set", [2]string{"warn", "the fleet default names set gone, which has no mcp/gone.json; fix: `hand mcp default --clear`"}, [2]string{}, func(fx *doctorFixture) {
			writeSet(fx.h.t, fx.h.home, "gone", `{"mcpServers":{}}`, 0o600)
			fx.h.ok("mcp", "default", "gone")
			fx.remove(filepath.Join(fx.h.home, "mcp", "gone.json"))
		}},
		{"project default names a missing set", [2]string{"warn", "project app defaults to set gone, which has no mcp/gone.json; fix: `hand mcp default --project app --clear`"}, [2]string{}, func(fx *doctorFixture) {
			st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), time.Now)
			if err != nil {
				fx.h.t.Fatal(err)
			}
			defer st.Close()
			if _, err := st.AddProject(context.Background(), "app", fx.h.t.TempDir(), ""); err != nil {
				fx.h.t.Fatal(err)
			}
			writeSet(fx.h.t, fx.h.home, "gone", `{"mcpServers":{}}`, 0o600)
			fx.h.ok("mcp", "default", "--project", "app", "gone")
			fx.remove(filepath.Join(fx.h.home, "mcp", "gone.json"))
		}},
		{"secret", [2]string{"ok", ""}, [2]string{"warn", "looks like a literal secret at mcp/browser.json: browser.docs.headers.Authorization, browser.docs.url, browser.web.args, browser.web.env.API_TOKEN"}, func(fx *doctorFixture) {
			plantBrowser(fx.h.t, fx.h.home)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := newDoctorFixture(t)
			c.arrange(fx)
			out, errOut, code := fx.h.run("doctor")
			rows := checkRows(t, out)
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errOut)
			}
			if row := rows["mcp sets"]; row[0] != c.sets[0] || !strings.Contains(row[1], c.sets[1]) {
				t.Fatalf("mcp sets = %q, want %q in %q", row, c.sets, out)
			}
			row, has := rows["mcp secrets"]
			if c.secret == [2]string{} {
				if has {
					t.Fatalf("mcp secrets = %q, want no row", row)
				}
			} else if row[0] != c.secret[0] || !strings.Contains(row[1], c.secret[1]) {
				t.Fatalf("mcp secrets = %q, want %q in %q", row, c.secret, out)
			}
			for _, secret := range []string{plantedToken, plantedKey, plantedHost} {
				if strings.Contains(out, secret) {
					t.Fatalf("doctor printed %q: %q", secret, out)
				}
			}
			for _, level := range []string{rows["mcp sets"][0], row[0]} {
				if level == "fail" {
					t.Fatalf("an mcp row failed: %q", out)
				}
			}
		})
	}
}

func plantNamedSecrets(t *testing.T, home, tok string) {
	t.Helper()
	writeSet(t, home, "web", `{"mcpServers":{"docs":{"env":{"`+tok+`":"abcdefghijklmnop"},"headers":{"X-`+tok+`":"abcdefghijklmnop"}},"`+tok+`":{"url":"https://h.example/mcp?k=`+tok+`"}}}`, 0o600)
	writeSet(t, home, "UPPER_"+tok, `{"mcpServers":{}}`, 0o600)
}

func TestMCPNamesThatLookLikeSecretsAreNotPrinted(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	tok := "gh" + "p_" + strings.Repeat("z", 36)
	plantNamedSecrets(t, fx.h.home, tok)
	list := fx.h.ok("mcp", "list")
	check := fx.h.ok("mcp", "check")
	for name, out := range map[string]string{"list": list, "check": check} {
		if strings.Contains(out, tok) || strings.Contains(out, "zzzz") {
			t.Fatalf("%s printed a name: %q", name, out)
		}
	}
	for _, want := range []string{"\n  set #1,", "\n  web,\"docs,server #2\",", "web.server #2.url", "web.docs.env.key #1", "web.docs.headers.key #1"} {
		if !strings.Contains(list+check, want) {
			t.Fatalf("no %q in %q", want, list+check)
		}
	}
}

func TestDoctorNamesThatLookLikeSecretsAreNotPrinted(t *testing.T) {
	fx := newDoctorFixture(t)
	tok := "gh" + "p_" + strings.Repeat("z", 36)
	plantNamedSecrets(t, fx.h.home, tok)
	out, _, _ := fx.h.run("doctor")
	rows := checkRows(t, out)
	if strings.Contains(out, tok) || strings.Contains(out, "zzzz") {
		t.Fatalf("doctor printed a name: %q", out)
	}
	if row := rows["mcp secrets"]; row[0] != "warn" || !strings.Contains(row[1], "web.server #2.url") {
		t.Fatalf("mcp secrets = %q", row)
	}
	if row := rows["mcp sets"]; row[0] != "warn" || strings.Contains(row[1], tok) {
		t.Fatalf("mcp sets = %q", row)
	}
}

func TestDoctorKeepsMCPSecretsWhenTheDefaultsCannotBeRead(t *testing.T) {
	fx := newDoctorFixture(t)
	plantBrowser(fx.h.t, fx.h.home)
	db, err := sql.Open("sqlite", filepath.Join(fx.h.home, "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE fleet RENAME COLUMN mcp TO mcp_gone`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	out, _, _ := fx.h.run("doctor")
	rows := checkRows(t, out)
	if row := rows["mcp sets"]; row[0] != "warn" || row[1] == "" {
		t.Fatalf("mcp sets = %q in %q", row, out)
	}
	if row := rows["mcp secrets"]; row[0] != "warn" || !strings.Contains(row[1], "browser.web.env.API_TOKEN") {
		t.Fatalf("mcp secrets = %q in %q", row, out)
	}
}

func secretShapedSetNames() []string {
	return []string{
		"s" + "k-" + strings.Repeat("a", 24),
		"glp" + "at-" + strings.Repeat("a", 20),
		"xox" + "b-" + strings.Repeat("a", 24),
	}
}

const namedSetBody = `{"mcpServers":{"a":{"env":{"API_TOKEN":"abcdefghijklmnop"}}}}`

func TestMCPValidSetNamedLikeASecretIsOneSetWhateverTheCommand(t *testing.T) {
	t.Parallel()
	for _, file := range secretShapedSetNames() {
		fx := newAttemptFixture(t)
		writeSet(t, fx.h.home, file, namedSetBody, 0o644)
		fx.h.ok("mcp", "default", file)
		list := fx.h.ok("mcp", "list")
		check := fx.h.ok("mcp", "check")
		one := fx.h.ok("mcp", "check", file)
		for name, out := range map[string]string{"list": list, "check": check, "check NAME": one} {
			if strings.Contains(out, file) {
				t.Fatalf("%s printed the name: %q", name, out)
			}
		}
		if !strings.Contains(list, "\n  set #1,a,\"\",fleet,ok,") {
			t.Fatalf("list = %q", list)
		}
		for name, out := range map[string]string{"check": check, "check NAME": one} {
			for _, want := range []string{"set #1.a.env.API_TOKEN", "(chmod 600 the file)"} {
				if runtime.GOOS == "windows" && strings.Contains(want, "chmod") {
					continue
				}
				if !strings.Contains(out, want) {
					t.Fatalf("%s lacks %q: %q", name, want, out)
				}
			}
			if strings.Contains(out, "mcp/set #1.json") {
				t.Fatalf("%s names a file that does not exist: %q", name, out)
			}
		}
	}
}

func TestDoctorTakesASetNamedLikeASecretForTheFileItIs(t *testing.T) {
	for _, file := range secretShapedSetNames() {
		fx := newDoctorFixture(t)
		writeSet(t, fx.h.home, file, namedSetBody, 0o644)
		fx.h.ok("mcp", "default", file)
		out, _, _ := fx.h.run("doctor")
		rows := checkRows(t, out)
		if strings.Contains(out, file) {
			t.Fatalf("doctor printed the name: %q", out)
		}
		if row := rows["mcp sets"]; row[0] != "ok" {
			t.Fatalf("mcp sets = %q", row)
		}
		if row := rows["mcp secrets"]; row[0] != "warn" || !strings.Contains(row[1], "set #1.a.env.API_TOKEN") || strings.Contains(row[1], "set #1.json") {
			t.Fatalf("mcp secrets = %q", row)
		}
	}
}

func TestDoctorDoesNotPrintADefaultNamedLikeASecretWhoseFileIsGone(t *testing.T) {
	fx := newDoctorFixture(t)
	file := secretShapedSetNames()[0]
	writeSet(t, fx.h.home, file, namedSetBody, 0o644)
	fx.h.ok("mcp", "default", file)
	if err := os.Remove(filepath.Join(fx.h.home, "mcp", file+".json")); err != nil {
		t.Fatal(err)
	}
	out, _, _ := fx.h.run("doctor")
	if strings.Contains(out, file) {
		t.Fatalf("doctor printed the default: %q", out)
	}
	if row := checkRows(t, out)["mcp sets"]; row[0] != "warn" || !strings.Contains(row[1], "has no mcp/") {
		t.Fatalf("mcp sets = %q", row)
	}
}

func TestMCPDefaultCommandShowsAStandInForASetNamedLikeASecret(t *testing.T) {
	t.Parallel()
	for _, file := range secretShapedSetNames() {
		fx := newAttemptFixture(t)
		writeSet(t, fx.h.home, file, namedSetBody, 0o600)
		set := fx.h.ok("mcp", "default", file)
		project := fx.h.ok("mcp", "default", "--project", "app", file)
		show := fx.h.ok("mcp", "default")
		for name, out := range map[string]string{"set": set, "project": project, "show": show} {
			if strings.Contains(out, file) {
				t.Fatalf("%s printed the name: %q", name, out)
			}
		}
		if !strings.Contains(set, "default: set #1\nstatus: set\n") || !strings.Contains(project, "project: app\ndefault: set #1\n") || !strings.Contains(show, "default: set #1\n") || !strings.Contains(show, "app,set #1") {
			t.Fatalf("set = %q, project = %q, show = %q", set, project, show)
		}
	}
}

func TestDoctorNamesAMaskedInvalidSetWithoutAFileName(t *testing.T) {
	fx := newDoctorFixture(t)
	file := "gh" + "p_" + strings.Repeat("z", 36)
	writeSet(t, fx.h.home, file, namedSetBody, 0o600)
	writeSet(t, fx.h.home, "broken", `{}`, 0o600)
	out, _, _ := fx.h.run("doctor")
	if strings.Contains(out, file) {
		t.Fatalf("doctor printed the name: %q", out)
	}
	row := checkRows(t, out)["mcp sets"]
	if row[0] != "warn" || !strings.Contains(row[1], "set #2 (mcp/*.json) is invalid: ") || !strings.Contains(row[1], "mcp/broken.json is invalid: ") || strings.Contains(row[1], "set #2.json") {
		t.Fatalf("mcp sets = %q", row)
	}
}
