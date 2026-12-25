package toon

import (
	"fmt"
	"io"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode"
)

type blockKind int

const (
	blockField blockKind = iota
	blockRows
	blockList
	blockText
)

type block struct {
	kind   blockKind
	name   string
	value  string
	fields []string
	rows   [][]string
	items  []string
}

type Doc struct {
	blocks []block
}

var (
	lineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n")
	escapes  = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]|\x1b[P\\]X^_][^\x07\x1b]*(?:\x07|\x1b\\\\)?")
)

func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, escapes.ReplaceAllString(lineEnds.Replace(s), ""))
}

func (d *Doc) Field(key, value string) {
	d.blocks = append(d.blocks, block{kind: blockField, name: key, value: value})
}

func (d *Doc) Text(key, value string) {
	d.blocks = append(d.blocks, block{kind: blockText, name: key, value: value})
}

func (d *Doc) Bool(key string, v bool) {
	d.Field(key, strconv.FormatBool(v))
}

func (d *Doc) Rows(name string, fields []string, rows [][]string) {
	d.blocks = append(d.blocks, block{kind: blockRows, name: name, fields: fields, rows: rows})
}

func (d *Doc) List(name string, items []string) {
	d.blocks = append(d.blocks, block{kind: blockList, name: name, items: items})
}

func (d *Doc) Help(lines ...string) {
	if len(lines) == 0 {
		return
	}
	d.List("help", lines)
}

func (d *Doc) ReplaceHints(old, new string) {
	for i, b := range d.blocks {
		switch {
		case b.kind == blockList && b.name == "help":
			for j, item := range b.items {
				d.blocks[i].items[j] = strings.ReplaceAll(item, old, new)
			}
		case b.kind == blockField && (strings.HasSuffix(b.name, "_more") || b.name == "offers"):
			d.blocks[i].value = strings.ReplaceAll(b.value, old, new)
		}
	}
}

func (d *Doc) Render(w io.Writer) error {
	var b strings.Builder
	for _, blk := range d.blocks {
		switch blk.kind {
		case blockField:
			fmt.Fprintf(&b, "%s: %s\n", blk.name, Value(blk.value))
		case blockText:
			text := strings.TrimRight(plain(blk.value), "\n")
			if text == "" {
				fmt.Fprintf(&b, "%s: \"\"\n", blk.name)
				break
			}
			fmt.Fprintf(&b, "%s: |\n", blk.name)
			for _, line := range strings.Split(text, "\n") {
				if line == "" {
					b.WriteString("\n")
					continue
				}
				fmt.Fprintf(&b, "  %s\n", line)
			}
		case blockRows:
			fmt.Fprintf(&b, "%s[%d]{%s}:\n", blk.name, len(blk.rows), strings.Join(blk.fields, ","))
			for _, row := range blk.rows {
				cells := make([]string, len(row))
				for i, cell := range row {
					cells[i] = Value(cell)
				}
				fmt.Fprintf(&b, "  %s\n", strings.Join(cells, ","))
			}
		case blockList:
			fmt.Fprintf(&b, "%s[%d]:\n", blk.name, len(blk.items))
			for _, item := range blk.items {
				fmt.Fprintf(&b, "  - %s\n", oneLine(item))
			}
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func (d *Doc) String() string {
	var b strings.Builder
	_ = d.Render(&b)
	return b.String()
}

func Value(s string) string {
	if s == "" {
		return `""`
	}
	if strings.ContainsAny(s, ",:\"\n\r\t") || strings.TrimSpace(s) != s {
		return strconv.Quote(s)
	}
	return s
}

func ShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

var powerShellLiteral = strings.NewReplacer("'", "''", "\u2018", "\u2018\u2018", "\u2019", "\u2019\u2019", "\u201a", "\u201a\u201a", "\u201b", "\u201b\u201b")

func PowerShellQuote(s string) string { return "'" + powerShellLiteral.Replace(s) + "'" }

func ShellWord(s string) string { return shellWord(runtime.GOOS, s) }

func shellWord(goos, s string) string {
	if goos != "windows" {
		return ShellQuote(s)
	}
	if strings.ContainsAny(s, "$`\u201c\u201d\u201e") {
		return PowerShellQuote(s)
	}
	return `"` + s + `"`
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
