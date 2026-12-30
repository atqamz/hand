package gen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"maps"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	Source     = "../../../docs/tokens.json"
	GoFile     = "tokens_gen.go"
	KotlinFile = "../../../android/src-tauri/gen/android/app/src/main/java/io/github/atqamz/handcompanion/HandThemeTokens.kt"
	Command    = "go generate ./internal/desktop/kit"
)

type role struct{ Size, Line float64 }

type palette struct {
	Light map[string]string `json:"light"`
	Dark  map[string]string `json:"dark"`
}

type source struct {
	Colors palette `json:"colors"`
	Tints  struct {
		Light []string `json:"light"`
		Dark  []string `json:"dark"`
	} `json:"tints"`
	Shapes  map[string]float64 `json:"shapes"`
	Lengths map[string]float64 `json:"lengths"`
	Type    map[string]role    `json:"type"`
	Words   struct {
		MonoAlphabet string            `json:"monoAlphabet"`
		MonoUnknown  string            `json:"monoUnknown"`
		Need         map[string]string `json:"need"`
		NeedRef      []string          `json:"needRef"`
		StateEmpty   string            `json:"stateEmpty"`
	} `json:"words"`
	Vectors json.RawMessage `json:"vectors"`
	Desktop struct {
		Colors  palette            `json:"colors"`
		Shapes  map[string]float64 `json:"shapes"`
		Lengths map[string]float64 `json:"lengths"`
		Type    map[string]role    `json:"type"`
	} `json:"desktop"`
}

var needRefKeys = map[string]bool{"decision": true, "report": true, "attempt": true, "task": true}

var (
	hex      = regexp.MustCompile(`^#[0-9a-f]{6}$`)
	alphabet = regexp.MustCompile(`^[A-Z0-9]+$`)
	rgba     = regexp.MustCompile(`^rgba\((\d{1,3}), (\d{1,3}), (\d{1,3}), (0|1|0\.\d+)\)$`)
)

func Render(data []byte) (goSrc, kotlinSrc []byte, err error) {
	var s source
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, nil, err
	}
	if err := s.check(); err != nil {
		return nil, nil, err
	}
	goSrc, err = format.Source(s.goFile())
	if err != nil {
		return nil, nil, err
	}
	return goSrc, s.kotlinFile(), nil
}

func (s *source) check() error {
	for mode, p := range map[string]struct {
		shared, desktop map[string]string
		tints           []string
	}{
		"light": {s.Colors.Light, s.Desktop.Colors.Light, s.Tints.Light},
		"dark":  {s.Colors.Dark, s.Desktop.Colors.Dark, s.Tints.Dark},
	} {
		if len(p.tints) != 12 {
			return fmt.Errorf("%s tints: want 12, got %d", mode, len(p.tints))
		}
		for _, v := range p.tints {
			if !hex.MatchString(v) {
				return fmt.Errorf("%s tint %q is not #rrggbb", mode, v)
			}
		}
		for k, v := range p.shared {
			if !hex.MatchString(v) {
				return fmt.Errorf("%s colour %s %q is not #rrggbb", mode, k, v)
			}
		}
		for k, v := range p.desktop {
			if !hex.MatchString(v) && !rgba.MatchString(v) {
				return fmt.Errorf("%s desktop colour %s %q is not #rrggbb or rgba(r, g, b, a)", mode, k, v)
			}
		}
	}
	if !sameKeys(s.Colors.Light, s.Colors.Dark) || !sameKeys(s.Desktop.Colors.Light, s.Desktop.Colors.Dark) {
		return fmt.Errorf("light and dark colours name different tokens")
	}
	for _, m := range []map[string]float64{s.Shapes, s.Lengths, s.Desktop.Shapes, s.Desktop.Lengths} {
		for k, v := range m {
			if v != float64(int(v)) {
				return fmt.Errorf("%s = %v is not a whole number", k, v)
			}
		}
	}
	w := s.Words
	if w.StateEmpty == "" {
		return fmt.Errorf("words.stateEmpty is empty")
	}
	if err := plain("words.stateEmpty", w.StateEmpty); err != nil {
		return err
	}
	if len(w.MonoAlphabet) < 2 || !alphabet.MatchString(w.MonoAlphabet) {
		return fmt.Errorf("words.monoAlphabet %q is not two or more of A-Z and 0-9", w.MonoAlphabet)
	}
	for i := 1; i < len(w.MonoAlphabet); i++ {
		if strings.IndexByte(w.MonoAlphabet[:i], w.MonoAlphabet[i]) >= 0 {
			return fmt.Errorf("words.monoAlphabet %q repeats %q", w.MonoAlphabet, w.MonoAlphabet[i])
		}
	}
	if utf8.RuneCountInString(w.MonoUnknown) != 1 {
		return fmt.Errorf("words.monoUnknown %q is not one character", w.MonoUnknown)
	}
	if r, _ := utf8.DecodeRuneInString(w.MonoUnknown); r > 0xFFFF {
		return fmt.Errorf("words.monoUnknown %q is outside the Basic Multilingual Plane", w.MonoUnknown)
	}
	if err := plain("words.monoUnknown", w.MonoUnknown); err != nil {
		return err
	}
	for k, v := range w.Need {
		if k == "" || v == "" {
			return fmt.Errorf("words.need has an empty key or word")
		}
		if err := plain("words.need key", k); err != nil {
			return err
		}
		if err := plain("words.need word", v); err != nil {
			return err
		}
	}
	if len(w.NeedRef) == 0 {
		return fmt.Errorf("words.needRef is empty")
	}
	seen := map[string]bool{}
	for _, k := range w.NeedRef {
		switch {
		case k == "":
			return fmt.Errorf("words.needRef has an empty entry")
		case !needRefKeys[k]:
			return fmt.Errorf("words.needRef %q is not a ref the ports know", k)
		case seen[k]:
			return fmt.Errorf("words.needRef repeats %q", k)
		}
		seen[k] = true
	}
	if v := bytes.TrimSpace(s.Vectors); !bytes.HasPrefix(v, []byte("{")) {
		return fmt.Errorf("vectors is missing or not an object")
	}
	for _, m := range []map[string]role{s.Type, s.Desktop.Type} {
		for k, r := range m {
			if r.Size != float64(int(r.Size)) || r.Line != float64(int(r.Line)) {
				return fmt.Errorf("type %s is not whole numbers", k)
			}
		}
	}
	return nil
}

func plain(label, v string) error {
	for _, r := range v {
		if r == '$' || !unicode.IsPrint(r) {
			return fmt.Errorf("%s %q holds %q, which the generated Kotlin cannot quote", label, v, r)
		}
	}
	return nil
}

func sameKeys(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func upper(name string) string { return strings.ToUpper(name[:1]) + name[1:] }

func goColorName(name string) string {
	n := upper(name)
	switch {
	case n == "Bg", n == "Fg":
		return strings.ToUpper(n)
	case strings.HasSuffix(n, "Bg"), strings.HasSuffix(n, "Fg"):
		return n[:len(n)-2] + strings.ToUpper(n[len(n)-2:])
	}
	return n
}

func goColor(v string) string {
	if m := rgba.FindStringSubmatch(v); m != nil {
		return fmt.Sprintf("ui.RGBA(%s, %s, %s, %s)", m[1], m[2], m[3], m[4])
	}
	return fmt.Sprintf("ui.Hex(%q)", v)
}

func (s *source) goFile() []byte {
	var b strings.Builder
	b.WriteString("// Code generated from docs/tokens.json by `" + Command + "`; DO NOT EDIT.\n\n")
	b.WriteString("package kit\n\nimport \"github.com/egoist/mygo/ui\"\n\n")
	names := map[string]string{}
	var fields []string
	for _, m := range []map[string]string{s.Colors.Light, s.Desktop.Colors.Light} {
		for k := range m {
			if _, seen := names[goColorName(k)]; !seen {
				names[goColorName(k)] = k
				fields = append(fields, goColorName(k))
			}
		}
	}
	sort.Strings(fields)
	b.WriteString("type Colors struct {\n")
	for _, f := range fields {
		b.WriteString("\t" + f + " ui.Color\n")
	}
	b.WriteString("\tTint [12]ui.Color\n}\n\n")
	b.WriteString("func ColorsFor(dark bool) Colors {\n")
	for _, mode := range []string{"dark", "light"} {
		shared, desktop, tints := s.Colors.Light, s.Desktop.Colors.Light, s.Tints.Light
		if mode == "dark" {
			shared, desktop, tints = s.Colors.Dark, s.Desktop.Colors.Dark, s.Tints.Dark
			b.WriteString("\tif dark {\n")
		}
		b.WriteString("\treturn Colors{\n")
		for _, f := range fields {
			k := names[f]
			v, ok := desktop[k]
			if !ok {
				v = shared[k]
			}
			b.WriteString("\t" + f + ": " + goColor(v) + ",\n")
		}
		b.WriteString("\tTint: [12]ui.Color{\n")
		for _, t := range tints {
			b.WriteString("\tui.Hex(" + strconv.Quote(t) + "),\n")
		}
		b.WriteString("\t},\n\t}\n")
		if mode == "dark" {
			b.WriteString("\t}\n")
		}
	}
	b.WriteString("}\n\n")
	consts := map[string]float64{}
	for _, m := range []map[string]float64{s.Shapes, s.Lengths, s.Desktop.Shapes, s.Desktop.Lengths} {
		for k, v := range m {
			consts[upper(k)] = v
		}
	}
	b.WriteString("const (\n")
	for _, k := range keys(consts) {
		b.WriteString("\t" + k + " = " + num(consts[k]) + "\n")
	}
	b.WriteString(")\n\nvar (\n")
	roles := maps.Clone(s.Type)
	maps.Copy(roles, s.Desktop.Type)
	for _, k := range keys(roles) {
		b.WriteString("\t" + upper(k) + " = Role{" + num(roles[k].Size) + ", " + num(roles[k].Line) + "}\n")
	}
	b.WriteString(")\n\n")
	w := s.Words
	b.WriteString("const (\n\tStateEmptyWord = " + strconv.Quote(w.StateEmpty) + "\n")
	b.WriteString("\tMonoAlphabet = " + strconv.Quote(w.MonoAlphabet) + "\n")
	r, _ := utf8.DecodeRuneInString(w.MonoUnknown)
	b.WriteString("\tMonoUnknown = " + strconv.QuoteRune(r) + "\n)\n\n")
	b.WriteString("var NeedWords = map[string]string{\n")
	for _, k := range keys(w.Need) {
		b.WriteString("\t" + strconv.Quote(k) + ": " + strconv.Quote(w.Need[k]) + ",\n")
	}
	b.WriteString("}\n\nvar NeedRefOrder = []string{")
	for i, k := range w.NeedRef {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.Quote(k))
	}
	b.WriteString("}\n")
	return []byte(b.String())
}

func kotlinColor(v string) string { return "Color(0xFF" + strings.ToUpper(v[1:]) + ")" }

func (s *source) kotlinFile() []byte {
	var b strings.Builder
	b.WriteString("// Code generated from docs/tokens.json by `" + Command + "`; DO NOT EDIT.\n\n")
	b.WriteString("package io.github.atqamz.handcompanion\n\nimport androidx.compose.ui.graphics.Color\n")
	for _, mode := range []struct {
		name   string
		colors map[string]string
		tints  []string
	}{{"Light", s.Colors.Light, s.Tints.Light}, {"Dark", s.Colors.Dark, s.Tints.Dark}} {
		b.WriteString("\ninternal object HandTokens" + mode.name + " {\n")
		for _, k := range keys(mode.colors) {
			b.WriteString("  val " + k + " = " + kotlinColor(mode.colors[k]) + "\n")
		}
		b.WriteString("  val tints =\n    listOf(\n")
		for i, t := range mode.tints {
			sep := ","
			if i == len(mode.tints)-1 {
				sep = ""
			}
			b.WriteString("      " + kotlinColor(t) + sep + "\n")
		}
		b.WriteString("    )\n}\n")
	}
	for _, g := range []struct {
		name string
		vals map[string]float64
	}{{"Shapes", s.Shapes}, {"Lengths", s.Lengths}} {
		b.WriteString("\ninternal object HandToken" + g.name + " {\n")
		for _, k := range keys(g.vals) {
			b.WriteString("  const val " + k + " = " + num(g.vals[k]) + "\n")
		}
		b.WriteString("}\n")
	}
	b.WriteString("\ninternal object HandTokenType {\n")
	for _, k := range keys(s.Type) {
		b.WriteString("  const val " + k + "Size = " + num(s.Type[k].Size) + "\n")
		b.WriteString("  const val " + k + "Line = " + num(s.Type[k].Line) + "\n")
	}
	b.WriteString("}\n")
	w := s.Words
	b.WriteString("\ninternal object HandTokenWords {\n")
	b.WriteString("  const val stateEmpty = " + strconv.Quote(w.StateEmpty) + "\n")
	b.WriteString("  const val monoAlphabet = " + strconv.Quote(w.MonoAlphabet) + "\n")
	b.WriteString("  const val monoUnknown = " + strconv.QuoteRune([]rune(w.MonoUnknown)[0]) + "\n")
	b.WriteString("  val need =\n    mapOf(\n")
	for i, k := range keys(w.Need) {
		sep := ","
		if i == len(w.Need)-1 {
			sep = ""
		}
		b.WriteString("      " + strconv.Quote(k) + " to " + strconv.Quote(w.Need[k]) + sep + "\n")
	}
	b.WriteString("    )\n  val needRef = listOf(")
	for i, k := range w.NeedRef {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.Quote(k))
	}
	b.WriteString(")\n}\n")
	return []byte(b.String())
}
