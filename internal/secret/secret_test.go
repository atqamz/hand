package secret_test

import (
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/redact"
	"github.com/atqamz/hand/internal/secret"
)

func TestSealedValueOpensOnlyWhereItWasMade(t *testing.T) {
	root := t.TempDir()
	if _, err := secret.Load(root); !errors.Is(err, secret.ErrNoKey) {
		t.Fatalf("load without a key: %v", err)
	}
	if _, err := secret.Create(root, true); !errors.Is(err, secret.ErrNoKey) {
		t.Fatalf("create while values exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, secret.KeyFile)); !os.IsNotExist(err) {
		t.Fatalf("a key was written: %v", err)
	}
	key, err := secret.Create(root, false)
	if err != nil {
		t.Fatal(err)
	}
	again, err := secret.Create(root, true)
	if err != nil {
		t.Fatalf("create with the key there: %v", err)
	}
	sealed, err := key.Seal([]byte("made up value"), "fleet", "value", "name")
	if err != nil {
		t.Fatal(err)
	}
	second, err := key.Seal([]byte("made up value"), "fleet", "value", "name")
	if err != nil || string(second) == string(sealed) {
		t.Fatalf("two seals of one value are the same, %v", err)
	}
	if plain, err := again.Open(sealed, "fleet", "value", "name"); err != nil || string(plain) != "made up value" {
		t.Fatalf("open: %v", err)
	}
	changed := append([]byte{}, sealed...)
	changed[len(changed)-1] ^= 1
	for _, c := range []struct {
		sealed []byte
		bind   []string
	}{
		{sealed, []string{"other", "value", "name"}},
		{sealed, []string{"fleet", "value", "other"}},
		{sealed, []string{"fleet", "output", "name"}},
		{sealed, []string{"fleetvalue", "", "name"}},
		{changed, []string{"fleet", "value", "name"}},
		{sealed[:5], []string{"fleet", "value", "name"}},
		{nil, []string{"fleet", "value", "name"}},
	} {
		if _, err := key.Open(c.sealed, c.bind...); !errors.Is(err, secret.ErrSealed) {
			t.Errorf("open %d bytes as %q: %v", len(c.sealed), c.bind, err)
		}
	}
}

func TestMaskerReplacesAValueInEveryFormAndSplit(t *testing.T) {
	const value, short = "made up/value+Zq7Kd2=&x\nsecond line", "Qm4"
	b64 := base64.StdEncoding.EncodeToString
	for name, text := range map[string]string{
		"plain":           value,
		"windows lines":   strings.ReplaceAll(value, "\n", "\r\n"),
		"base64":          b64([]byte(value)),
		"base64 of echo":  b64([]byte(value + "\n")),
		"raw url base64":  base64.RawURLEncoding.EncodeToString([]byte(value)),
		"query":           url.QueryEscape(value),
		"path":            url.PathEscape(value),
		"twice in a row":  value + value,
		"a short value":   short,
		"short in base64": b64([]byte(short)),
	} {
		in := "before " + text + " after"
		for cut := range in {
			m := secret.NewMasker(1<<16, []string{value, short})
			_, _ = m.Write([]byte(in[:cut]))
			_, _ = m.Write([]byte(in[cut:]))
			got := string(m.End(redact.Text))
			rest := strings.NewReplacer(secret.Mark, "", "=", "").Replace(got)
			if !strings.HasPrefix(rest, "before ") || !strings.HasSuffix(rest, " after") || len(rest) > len("before  after")+2 || !strings.Contains(got, secret.Mark) {
				t.Errorf("%s cut at %d: %d bytes are left around the mark", name, cut, len(rest))
				break
			}
		}
	}
}

func TestMaskerKeepsOnlyTheEnd(t *testing.T) {
	const value = "made-up-value-Zq7Kd2"
	m := secret.NewMasker(64, []string{value})
	for range 100 {
		_, _ = m.Write([]byte("line " + value + "\n"))
	}
	_, _ = m.Write([]byte("token=ghp_" + strings.Repeat("a1", 18) + "\nlast"))
	got := string(m.End(redact.Text))
	if len(got) != 64 || !strings.HasSuffix(got, "\nlast") || strings.Contains(got, "Zq7") || strings.Contains(got, "a1a1") {
		t.Fatalf("kept %d bytes: %q", len(got), got)
	}
}

func TestContainsSkipsValuesTooShortToTell(t *testing.T) {
	for text, want := range map[string]bool{
		"--token=made-up-value": true,
		base64.RawStdEncoding.EncodeToString([]byte("made-up-value")): true,
		"--port=8080":       false,
		"--token=made-up-v": false,
	} {
		if got := secret.Contains(text, []string{"made-up-value", "8080"}); got != want {
			t.Errorf("contains %q = %v", text, got)
		}
	}
}
