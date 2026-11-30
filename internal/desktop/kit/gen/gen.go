package gen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"regexp"
	"sort"
	"strconv"
	"strings"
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
	Desktop struct {
		Colors  palette            `json:"colors"`
		Shapes  map[string]float64 `json:"shapes"`
		Lengths map[string]float64 `json:"lengths"`
	} `json:"desktop"`
}

var (
	hex  = regexp.MustCompile(`^#[0-9a-f]{6}$`)
	rgba = regexp.MustCompile(`^rgba\((\d{1,3}), (\d{1,3}), (\d{1,3}), (0|1|0\.\d+)\)$`)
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
			if _, dup := p.desktop[k]; dup {
				return fmt.Errorf("%s colour %s is both shared and desktop", mode, k)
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
	for k, r := range s.Type {
		if r.Size != float64(int(r.Size)) || r.Line != float64(int(r.Line)) {
			return fmt.Errorf("type %s is not whole numbers", k)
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
			names[goColorName(k)] = k
			fields = append(fields, goColorName(k))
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
			v, ok := shared[k]
			if !ok {
				v = desktop[k]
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
	for _, k := range keys(s.Type) {
		b.WriteString("\t" + upper(k) + " = Role{" + num(s.Type[k].Size) + ", " + num(s.Type[k].Line) + "}\n")
	}
	b.WriteString(")\n")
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
	return []byte(b.String())
}
