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
	for name, c := range map[string]struct{ from, to, want string }{
		"colour":          {`"#1d55c4"`, `"#1D55C4"`, ""},
		"field":           {`"tints"`, `"tintz"`, ""},
		"fraction":        {`"radiusLG": 10`, `"radiusLG": 10.5`, ""},
		"tints":           {`"#407acc", `, ``, ""},
		"mode":            {`"accentBg": "#e5edfc",`, ``, ""},
		"alpha":           {`"rgba(20, 23, 26, 0.12)"`, `"rgba(20, 23, 26)"`, ""},
		"alphabet":        {`"monoAlphabet": "ABC`, `"monoAlphabet": "abc`, "monoAlphabet"},
		"alphabet repeat": {`"monoAlphabet": "ABC`, `"monoAlphabet": "AAC`, "repeats"},
		"unknown":         {`"monoUnknown": "?"`, `"monoUnknown": "??"`, "monoUnknown"},
		"unknown astral":  {`"monoUnknown": "?"`, `"monoUnknown": "🙂"`, "Basic Multilingual Plane"},
		"unknown dollar":  {`"monoUnknown": "?"`, `"monoUnknown": "$"`, "cannot quote"},
		"empty":           {`"stateEmpty": "idle"`, `"stateEmpty": ""`, "stateEmpty"},
		"state dollar":    {`"stateEmpty": "idle"`, `"stateEmpty": "i$d"`, "cannot quote"},
		"word dollar":     {`"Quiet turn"`, `"Quiet $turn"`, "cannot quote"},
		"key dollar":      {`"nosup":`, `"no$up":`, "cannot quote"},
		"word control":    {`"Quiet turn"`, `"Quiet\u0007turn"`, "cannot quote"},
		"word newline":    {`"Quiet turn"`, `"Quiet\nturn"`, "cannot quote"},
		"need empty key":  {`"quiet": "Quiet turn"`, `"": "Quiet turn"`, "empty key or word"},
		"need empty word": {`"quiet": "Quiet turn"`, `"quiet": ""`, "empty key or word"},
		"ref empty list":  {`["decision", "report", "attempt", "task"]`, `[]`, "needRef is empty"},
		"ref empty entry": {`["decision", "report", "attempt", "task"]`, `["decision", "", "attempt", "task"]`, "empty entry"},
		"ref unknown":     {`["decision", "report", "attempt", "task"]`, `["decision", "report", "attempt", "tsak"]`, "not a ref"},
		"ref duplicate":   {`["decision", "report", "attempt", "task"]`, `["decision", "decision", "attempt", "task"]`, "repeats"},
	} {
		if !strings.Contains(src, c.from) {
			t.Fatalf("%s: source has no %q", name, c.from)
		}
		_, _, err := Render([]byte(strings.Replace(src, c.from, c.to, 1)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want an error with %q, got %v", name, c.want, err)
		}
	}
}

func TestRenderRefusesBadVectors(t *testing.T) {
	src := tokensJSON(t)
	cut := strings.Index(src, ",\n  \"vectors\": {")
	if cut < 0 {
		t.Fatal("source has no vectors block")
	}
	for name, vectors := range map[string]string{
		"missing": ``,
		"null":    `,"vectors": null`,
		"array":   `,"vectors": []`,
		"string":  `,"vectors": "x"`,
	} {
		_, _, err := Render([]byte(src[:cut] + vectors + "\n}\n"))
		if err == nil || !strings.Contains(err.Error(), "vectors") {
			t.Errorf("%s: want a vectors error, got %v", name, err)
		}
	}
}
