package desktop_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

const madeUpSecret = "made up/value+Zq7Kd2=&x"

func secretsFixture(t *testing.T) *fixture {
	t.Helper()
	f := goldenFixture(t)
	f.features = []string{"secrets"}
	f.sec.list = desktop.SecretList{Secrets: []desktop.SecretEntry{
		{Name: "deploy-key", Note: "made up key", Value: "not set", Permission: "ask"},
		{Name: "mail-token", Value: "set", Permission: "never", LastUse: "2026-10-31T05:00:00Z"},
	}}
	f.sec.uses = map[string][]desktop.SecretUse{"mail-token": {{Ref: "u1", Kind: "run", State: "done", Task: "t1", Command: "made-up-send", Output: true}}}
	f.sec.output = map[string]string{"u1": "a made up line"}
	return f
}

func askingForValue(f *fixture) *fixture {
	for id, d := range f.decision {
		d.Secret = &desktop.SecretAsk{Name: "deploy-key"}
		f.decision[id] = d
	}
	return f
}

func secretsPage(t *testing.T, f *fixture) (*desktop.App, *ui.Tester) {
	t.Helper()
	app := newApp(t, f)
	tt := newTester(app)
	app.ShowSecrets(true)
	tt.Frame()
	return app, tt
}

func secretCardPage(t *testing.T, f *fixture) (*desktop.App, *ui.Tester) {
	t.Helper()
	app := newApp(t, askingForValue(f))
	tt := newTester(app)
	openDecisionPage(app, tt)
	return app, tt
}

func step(t *testing.T, tt *ui.Tester, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v in %q", label, err, tt.Texts())
		}
		tt.Frame()
	}
}

func typeIn(tt *ui.Tester, text string) {
	tt.Type(text)
	tt.Frame()
}

func paste(tt *ui.Tester, text string) {
	tt.SetClipboard(text)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
}

func press(tt *ui.Tester, key ui.Key) {
	tt.Key(0, key)
	tt.Frame()
}

func notShown(t *testing.T, app *desktop.App, tt *ui.Tester, value string) {
	t.Helper()
	for _, shown := range append(tt.Texts(), tt.Announcements()...) {
		if strings.Contains(shown, value) {
			t.Error("the value is on the screen or announced")
		}
	}
	err := filepath.WalkDir(app.DraftDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if strings.Contains(string(b), value) {
			t.Errorf("the value is stored in %s", filepath.Base(path))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func changes(f *fixture) []desktop.SecretChange {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sec.log)
}

func cardValues(f *fixture) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.sec.cards {
		out = append(out, c[0]+" "+c[1])
	}
	return out
}

func wantValues(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		var lengths []int
		for _, g := range got {
			lengths = append(lengths, len(g))
		}
		t.Fatalf("%s: %d sends of lengths %v, want %d", what, len(got), lengths, len(want))
	}
}

func TestASecretCardSendsTheValueAloneAndKeepsNone(t *testing.T) {
	for _, c := range []struct {
		name    string
		refused error
		shown   string
	}{
		{"saved", nil, "d1 answered"},
		{"refused", &desktop.APIError{Status: 400, Code: "bad_request", Message: "made up refusal"}, "made up refusal"},
		{"board away", errors.New("made up: no route to the board"), "no route to the board"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := secretsFixture(t)
			f.sec.cardErr = c.refused
			app, tt := secretCardPage(t, f)
			step(t, tt, "Value of deploy-key")
			if active, plain := tt.TextInputActive(); !active || !plain {
				t.Fatalf("the field takes text %t and keeps input methods off %t", active, plain)
			}
			typeIn(tt, madeUpSecret[:8])
			paste(tt, madeUpSecret[8:])
			notShown(t, app, tt, madeUpSecret)
			tt.SetClipboard("before")
			for _, key := range []ui.Key{ui.KeyA, ui.KeyC, ui.KeyX} {
				tt.Key(ui.Cmd, key)
				tt.Frame()
			}
			if tt.Clipboard() != "before" {
				t.Error("the field wrote to the clipboard")
			}
			step(t, tt, "Save value")
			wantValues(t, "save", cardValues(f), "d1 "+madeUpSecret)
			notShown(t, app, tt, madeUpSecret)
			if f.choice != "" || f.answerNote != "" {
				t.Error("saving a value also sent an answer")
			}
			mustText(t, tt, c.shown)
			if c.refused == nil {
				mustNotText(t, tt, "Save value")
				return
			}
			step(t, tt, "Value of deploy-key")
			tt.Key(ui.Cmd, ui.KeyZ)
			tt.Frame()
			step(t, tt, "Save value")
			wantValues(t, "save again", cardValues(f), "d1 "+madeUpSecret, "d1 ")
			typeIn(tt, "made-up-more")
			press(tt, ui.KeyEnter)
			wantValues(t, "typed after a refusal", cardValues(f), "d1 "+madeUpSecret, "d1 ", "d1 made-up-more")
		})
	}
}

func TestASecretValueDoesNotOutliveItsField(t *testing.T) {
	for _, c := range []struct {
		name  string
		leave func(*testing.T, *desktop.App, *ui.Tester)
	}{
		{"another section", func(t *testing.T, app *desktop.App, tt *ui.Tester) {
			app.Show(desktop.TasksScreen)
			tt.Frame()
			openDecisionPage(app, tt)
		}},
		{"another page", func(t *testing.T, app *desktop.App, tt *ui.Tester) {
			app.OpenRef("t1")
			tt.Frame()
			openDecisionPage(app, tt)
		}},
		{"another fleet", func(t *testing.T, app *desktop.App, tt *ui.Tester) {
			app.SelectFleet(secondID)
			tt.Frame()
			app.SelectFleet(fleetID)
			openDecisionPage(app, tt)
			later := app.Now().Add(time.Minute)
			app.Now = func() time.Time { return later }
			tt.Frame()
		}},
		{"the page closed", func(t *testing.T, app *desktop.App, tt *ui.Tester) {
			app.CloseViewer()
			tt.Frame()
			openDecisionPage(app, tt)
		}},
		{"back", func(t *testing.T, app *desktop.App, tt *ui.Tester) {
			app.Back()
			tt.Frame()
			openDecisionPage(app, tt)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := secretsFixture(t)
			app, tt := secretCardPage(t, f)
			step(t, tt, "Value of deploy-key")
			typeIn(tt, madeUpSecret)
			c.leave(t, app, tt)
			notShown(t, app, tt, madeUpSecret)
			step(t, tt, "Value of deploy-key")
			tt.Key(ui.Cmd, ui.KeyZ)
			tt.Frame()
			step(t, tt, "Save value")
			wantValues(t, "save", cardValues(f), "d1 ")
		})
	}
}

func TestNotNowAnswersTheCardWithoutTheValue(t *testing.T) {
	f := secretsFixture(t)
	app, tt := secretCardPage(t, f)
	step(t, tt, "Value of deploy-key")
	typeIn(tt, madeUpSecret)
	step(t, tt, "Not now")
	wantValues(t, "card", cardValues(f))
	if f.choice != f.decision[fleetID].Decision.Answer || f.choice != "1. Yes, keep it" || f.answerNote != "" {
		t.Errorf("not now sent choice %q", f.choice)
	}
	notShown(t, app, tt, madeUpSecret)
}

func TestAPastedSecretKeepsItsLines(t *testing.T) {
	for _, c := range []struct{ name, typed, pasted, sent, shown string }{
		{"one line with its newline", "", "made up one\r\n", "made up one", ""},
		{"one line after typed text", "typed first, ", "made up one\n", "typed first, made up one", ""},
		{"more lines", "", "made up one\nmade up two\n", "made up one\nmade up two\n", "Pasted value · 2 lines"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := secretsFixture(t)
			app, tt := secretCardPage(t, f)
			step(t, tt, "Value of deploy-key")
			typeIn(tt, c.typed)
			paste(tt, c.pasted)
			if c.shown != "" {
				mustText(t, tt, c.shown)
			}
			notShown(t, app, tt, "made up one")
			press(tt, ui.KeyEnter)
			wantValues(t, "save", cardValues(f), "d1 "+c.sent)
		})
	}
}

func TestSecretsPageAddsAndSetsValues(t *testing.T) {
	f := secretsFixture(t)
	app, tt := secretsPage(t, f)
	mustText(t, tt, "deploy-key", "not set", "made up key", "never used", "mail-token", "set")

	step(t, tt, "Add secret")
	typeIn(tt, "db-password")
	press(tt, ui.KeyTab)
	typeIn(tt, "made up note")
	press(tt, ui.KeyTab)
	typeIn(tt, madeUpSecret)
	notShown(t, app, tt, madeUpSecret)
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	step(t, tt, "Save")
	waitPost(t, posted)()
	tt.Frame()
	waitPost(t, posted)()
	tt.Frame()
	app.Post = nil
	log := changes(f)
	if len(log) != 1 || log[0].Verb != "add" || log[0].Name != "db-password" || log[0].Note != "made up note" || log[0].Value.Reveal() != madeUpSecret {
		t.Fatalf("add sent %d changes", len(log))
	}
	if strings.Contains(fmt.Sprintf("%v %+v %#v", log[0], log[0], log[0]), madeUpSecret) {
		t.Error("a debug print of the change shows the value")
	}
	mustText(t, tt, "db-password")
	notShown(t, app, tt, madeUpSecret)

	press(tt, ui.KeyEnter)
	mustText(t, tt, "Save value")
	typeIn(tt, madeUpSecret)
	press(tt, ui.KeyEnter)
	log = changes(f)
	if len(log) != 2 || log[1].Verb != "value" || log[1].Name != "db-password" || log[1].Value.Reveal() != madeUpSecret {
		t.Fatalf("Enter in the field did not send the value: %d changes", len(log))
	}
	mustNotText(t, tt, "Save value")
	notShown(t, app, tt, madeUpSecret)
}

func TestARefusedSecretEmptiesItsField(t *testing.T) {
	for _, c := range []struct {
		name  string
		open  []string
		field string
		save  string
		told  string
		leave func(*desktop.App)
	}{
		{"add", []string{"Add secret"}, "Value of the new secret", "Save", "The secret was not added", nil},
		{"new value", []string{"New value for mail-token"}, "New value of mail-token", "Save value", "Secret mail-token was not changed", nil},
		{"add, then another fleet", []string{"Add secret"}, "Value of the new secret", "Save", "The secret was not added in golden",
			func(app *desktop.App) { app.SelectFleet(secondID) }},
		{"new value, then another fleet", []string{"New value for mail-token"}, "New value of mail-token", "Save value",
			"Secret mail-token was not changed in golden", func(app *desktop.App) { app.SelectFleet(secondID) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := secretsFixture(t)
			f.sec.runErr = &desktop.APIError{Status: 400, Code: "bad_request", Message: "made up refusal"}
			app, tt := secretsPage(t, f)
			step(t, tt, c.open...)
			step(t, tt, c.field)
			typeIn(tt, madeUpSecret)
			step(t, tt, c.save)
			mustText(t, tt, "made up refusal", "deploy-key", c.save)
			notShown(t, app, tt, madeUpSecret)
			step(t, tt, c.save)
			log := changes(f)
			if len(log) != 2 || log[1].Value.Reveal() != "" {
				t.Fatalf("after a refusal the field still held the value: %d changes", len(log))
			}
			typeIn(tt, "made-up-more")
			press(tt, ui.KeyEnter)
			if log := changes(f); len(log) != 3 || log[2].Value.Reveal() != "made-up-more" {
				t.Fatalf("after a refusal the field had no focus: %d changes", len(log))
			}
			posted := postLater(app)
			typeIn(tt, "made-up-late")
			press(tt, ui.KeyEnter)
			refused := waitPost(t, posted)
			app.Post = nil
			if c.leave == nil {
				app.Show(desktop.TasksScreen)
			} else {
				c.leave(app)
			}
			tt.Frame()
			refused()
			tt.Frame()
			mustText(t, tt, "made up refusal")
			if !slices.Contains(tt.Texts(), c.told) {
				t.Errorf("no notice %q", c.told)
			}
		})
	}
}

func TestARefusedCardSaveAfterAFleetChangeNamesTheFleet(t *testing.T) {
	f := secretsFixture(t)
	f.sec.cardErr = madeUpRefusal
	app, tt := secretCardPage(t, f)
	step(t, tt, "Value of deploy-key")
	posted := postLater(app)
	typeIn(tt, madeUpSecret)
	press(tt, ui.KeyEnter)
	refused := waitPost(t, posted)
	app.Post = nil
	app.SelectFleet(secondID)
	tt.Frame()
	refused()
	tt.Frame()
	mustText(t, tt, "Secret deploy-key was not changed in golden", "made up refusal")
}

func TestSecretsPageChangesPermissionAndRemovesAfterAsking(t *testing.T) {
	f := secretsFixture(t)
	_, tt := secretsPage(t, f)
	step(t, tt, "Permission of deploy-key", "always")
	step(t, tt, "Remove mail-token")
	mustText(t, tt, "Remove mail-token and its value?")
	if !slices.Contains(tt.Announcements(), "Remove mail-token and its value?") {
		t.Error("the question is not announced")
	}
	press(tt, ui.KeyEnter)
	mustNotText(t, tt, "Remove mail-token and its value?")
	press(tt, ui.KeyEnter)
	mustText(t, tt, "Save value")
	step(t, tt, "Cancel")
	step(t, tt, "Remove mail-token", "Yes, remove mail-token")
	mustNotText(t, tt, "mail-token and its value?")
	press(tt, ui.KeyEnter)
	mustText(t, tt, "Save value")
	var sent []string
	for _, c := range changes(f) {
		sent = append(sent, strings.TrimSpace(c.Verb+" "+c.Name+" "+c.Permission))
	}
	if want := []string{"allow deploy-key always", "remove mail-token"}; !slices.Equal(sent, want) {
		t.Fatalf("sent %q, want %q", sent, want)
	}
}

func TestSecretHistoryOpensKeptOutput(t *testing.T) {
	f := secretsFixture(t)
	_, tt := secretsPage(t, f)
	step(t, tt, "History of mail-token")
	mustText(t, tt, "u1 · run · done", "made-up-send")
	step(t, tt, "Output of u1")
	mustText(t, tt, "a made up line")
	step(t, tt, "History of deploy-key")
	mustText(t, tt, "No uses.")
	mustNotText(t, tt, "a made up line")
}

func TestAPairedHostOnlyShowsSecrets(t *testing.T) {
	paired := func() *fixture {
		f := secretsFixture(t)
		for i := range f.fleets {
			f.fleets[i].Host = rtHostA
		}
		return f
	}
	f := paired()
	_, tt := secretsPage(t, f)
	mustText(t, tt, "Paired host · change secrets in the Hand window there", "deploy-key", "not set", "permission ask", "permission never")
	step(t, tt, "History of mail-token")
	mustText(t, tt, "u1 · run · done")
	for _, gone := range []string{"Add secret", "Set value for deploy-key", "New value for mail-token", "Permission of deploy-key", "Remove mail-token", "Output of u1"} {
		if _, ok := tt.Find(gone); ok {
			t.Errorf("a paired host offers %q", gone)
		}
	}

	_, tt = secretCardPage(t, paired())
	mustText(t, tt, "Paired host · give the value in the Hand window there", "Send answer")
	for _, gone := range []string{"Value of deploy-key", "Save value"} {
		if _, ok := tt.Find(gone); ok {
			t.Errorf("a paired card offers %q", gone)
		}
	}
}

func TestSecretsPageShowsItsState(t *testing.T) {
	away := errors.New("made up: no route to the board")
	for _, c := range []struct {
		name  string
		given func(*fixture)
		open  []string
		then  func(*fixture)
		want  []string
	}{
		{"none", func(f *fixture) { f.sec.list.Secrets = nil }, nil, nil, []string{"No secrets.", "Add secret"}},
		{"key refused", func(f *fixture) { f.sec.list.Problem = "made up key problem" }, nil, nil, []string{"Values cannot be read", "made up key problem", "deploy-key"}},
		{"board away", func(f *fixture) { f.sec.listErr = away }, nil, nil, []string{"The secrets could not be read", "Retry"}},
		{"older host", func(f *fixture) { f.features = []string{"skills"} }, nil, nil, []string{"This host has no secrets page"}},
		{"board gone later", nil, nil, func(f *fixture) { f.sec.listErr = away }, []string{"Retry", "deploy-key"}},
		{"added in another window", nil, nil, func(f *fixture) {
			f.sec.list.Secrets = append(f.sec.list.Secrets, desktop.SecretEntry{Name: "from_elsewhere", Value: "set", Permission: "ask"})
		}, []string{"from_elsewhere"}},
		{"removed in another window", nil, []string{"New value for mail-token"}, func(f *fixture) {
			f.sec.list.Secrets = f.sec.list.Secrets[:1]
		}, []string{"mail-token was removed meanwhile", "deploy-key"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := secretsFixture(t)
			if c.given != nil {
				c.given(f)
			}
			app, tt := secretsPage(t, f)
			clock := newFakeClock()
			app.Clock = clock
			app.StartRefresh()
			step(t, tt, c.open...)
			if c.then != nil {
				f.mu.Lock()
				c.then(f)
				f.mu.Unlock()
				for range 6 {
					clock.Advance(desktop.FocusedRefresh)
				}
				tt.Frame()
			}
			mustText(t, tt, c.want...)
		})
	}
}

func TestHTTPClientCarriesASecretOnlyInItsBody(t *testing.T) {
	var carried, leaked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "Zq7Kd2") {
			carried = append(carried, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/"+fleetID+"/api/v1"))
		}
		if strings.Contains(fmt.Sprint(r.URL.RequestURI(), r.URL.Path, r.Header), "Zq7Kd2") {
			leaked = append(leaked, r.URL.Path)
		}
		if strings.HasSuffix(r.URL.Path, "/proof") {
			mac := hmac.New(sha256.New, []byte(testToken))
			mac.Write([]byte(r.URL.Query().Get("nonce")))
			io.WriteString(w, hex.EncodeToString(mac.Sum(nil)))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/session") {
			io.WriteString(w, `{"version":1,"fleet":{"id":"`+fleetID+`"},"data":{"csrf":"made-up-csrf"}}`)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"status":400,"code":"bad_request","message":"made up refusal"}}`)
	}))
	defer srv.Close()
	ctx := context.Background()
	value := desktop.Secret(madeUpSecret)
	send := func(c *desktop.HTTPClient) []error {
		var errs []error
		for _, ch := range []desktop.SecretChange{
			{Verb: "add", Name: "one", Value: value},
			{Verb: "value", Name: "one", Value: value},
			{Verb: "allow", Name: "one", Permission: "always", Value: value},
			{Verb: "remove", Name: "one", Value: value},
		} {
			_, err := c.SecretsRun(ctx, fleetID, ch)
			errs = append(errs, err)
		}
		_, err := c.SecretCard(ctx, fleetID, "d1", value)
		_, outErr := c.SecretOutput(ctx, fleetID, "u1")
		return append(errs, err, outErr)
	}
	errs := send(goldenClient(t, srv.URL))
	if want := []string{"POST /secrets", "POST /secret/one/value", "POST /decision/d1/secret"}; !slices.Equal(carried, want) || len(leaked) != 0 {
		t.Errorf("the value was in the bodies of %q and in the address or headers of %q", carried, leaked)
	}
	paired := goldenClient(t, srv.URL)
	paired.Paired = true
	carried = nil
	for _, err := range send(paired) {
		if err == nil || !strings.Contains(err.Error(), "paired Companion cannot") {
			errs = append(errs, err)
			t.Errorf("a paired client answered %v", err)
		}
	}
	if len(carried) != 0 {
		t.Errorf("a paired client sent the value to %q", carried)
	}
	srv.Close()
	for _, err := range append(errs, send(goldenClient(t, srv.URL))...) {
		if err != nil && strings.Contains(err.Error(), "Zq7Kd2") {
			t.Error("an error text holds the value")
		}
	}
}

func TestScenesSecrets(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			f := secretsFixture(t)
			const headline = "t1 needs a secret: deploy-key"
			body := headline + "\n\n```\nSecret       deploy-key\nWorker says  \"the release step signs with it\"\nWhere        \"the deploy settings page\"\nUse          u2\n```\n\n" +
				"Give the value in the Hand window on the host, or type `hand secret add deploy-key` in a terminal there. Adding the value answers this card."
			for id, d := range askingForValue(f).decision {
				d.Decision.Headline, d.Decision.Question, d.Body = headline, body, body
				d.Options = []desktop.Option{{Key: "1", Value: "1", Label: "Not now", Note: "the name stays without a value"}}
				f.decision[id] = d
			}
			app := newApp(t, f)
			tt := sized(t, app, windowWidth, windowHeight, dark)
			openDecisionPage(app, tt)
			step(t, tt, "Value of deploy-key")
			typeIn(tt, madeUpSecret)
			mustText(t, tt, "Save value")
			notShown(t, app, tt, madeUpSecret)
			shot(t, tt, "219-secret-card-1100x760-"+theme(dark))

			for _, size := range []struct {
				name          string
				width, height int
				open          []string
			}{
				{"220-secrets-1100x760-", windowWidth, windowHeight, []string{"History of mail-token", "Output of u1", "Set value for deploy-key"}},
				{"221-secrets-add-860x480-", desktop.MinWindowWidth, desktop.MinWindowHeight, []string{"Add secret"}},
			} {
				app := newApp(t, secretsFixture(t))
				tt := sized(t, app, size.width, size.height, dark)
				app.ShowSecrets(true)
				tt.Frame()
				step(t, tt, size.open...)
				notShown(t, app, tt, madeUpSecret)
				shotSized(t, tt, size.name+theme(dark), size.width, size.height)
			}
		})
	}
}
