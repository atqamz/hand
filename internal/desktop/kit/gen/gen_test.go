package gen

import (
	"os"
	"strings"
	"testing"
)

func tokensJSON(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../" + Source)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRenderIsDeterministic(t *testing.T) {
	src := []byte(tokensJSON(t))
	g1, k1, err := Render(src)
	if err != nil {
		t.Fatal(err)
	}
	g2, k2, _ := Render(src)
	if string(g1) != string(g2) || string(k1) != string(k2) {
		t.Error("two renders of one source differ")
	}
}

func TestRenderRefusesBadSource(t *testing.T) {
	src := tokensJSON(t)
	for name, c := range map[string]struct{ from, to string }{
		"colour":   {`"#1d55c4"`, `"#1D55C4"`},
		"field":    {`"tints"`, `"tintz"`},
		"fraction": {`"radiusLG": 10`, `"radiusLG": 10.5`},
		"tints":    {`"#407acc", `, ``},
		"mode":     {`"accentBg": "#e5edfc",`, ``},
		"alpha":    {`"rgba(20, 23, 26, 0.12)"`, `"rgba(20, 23, 26)"`},
		"alphabet": {`"monoAlphabet": "ABC`, `"monoAlphabet": "abc`},
		"unknown":  {`"monoUnknown": "?"`, `"monoUnknown": "??"`},
		"empty":    {`"stateEmpty": "idle"`, `"stateEmpty": ""`},
	} {
		if !strings.Contains(src, c.from) {
			t.Fatalf("%s: source has no %q", name, c.from)
		}
		if _, _, err := Render([]byte(strings.Replace(src, c.from, c.to, 1))); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
