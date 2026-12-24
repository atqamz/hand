package cli

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/secret"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

func hiddenRune(c rune) bool {
	return !unicode.IsPrint(c) || unicode.In(c, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) ||
		c == 0x2800 || c == '⟨' || c == '⟩' ||
		c >= 0x0590 && c <= 0x08ff || c >= 0xfb1d && c <= 0xfdff || c >= 0xfe70 && c <= 0xfeff || c >= 0x10800 && c <= 0x10fff || c >= 0x1e800 && c <= 0x1efff
}

func visible(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case c == utf8.RuneError && n == 1:
			fmt.Fprintf(&b, "⟨0x%02X⟩", s[i])
		case hiddenRune(c):
			fmt.Fprintf(&b, "⟨U+%04X⟩", c)
		default:
			b.WriteRune(c)
		}
		i += n
	}
	return b.String()
}

func visibleWord(s string) string {
	if s == "" || strings.ContainsAny(s, " '\"\\$`;&|<>()*?") {
		return toon.ShellQuote(visible(s))
	}
	return visible(s)
}

const (
	cardColumns = 42
	cardLabel   = 13
	cardTurn    = "  » "
	cardJoin    = "⟨+⟩"
)

func cardCells(s string) []string {
	var cells []string
	for s != "" {
		_, n := utf8.DecodeRuneInString(s)
		if strings.HasPrefix(s, "⟨") {
			n = strings.Index(s, "⟩") + len("⟩")
		}
		cells, s = append(cells, s[:n]), s[n:]
	}
	return cells
}

func cellWidth(cell string) int {
	switch {
	case len(cell) == 1:
		return 1
	case strings.HasPrefix(cell, "⟨"):
		return utf8.RuneCountInString(cell)
	}
	return 2
}

func cardLines(value string) []string {
	cells := cardCells(value)
	room := cardColumns - cardLabel
	var lines []string
	for {
		n, width, space := 0, 0, 0
		for ; n < len(cells); n++ {
			if n > 0 && n+1 < len(cells) && cells[n] == " " && cells[n-1] != " " && cells[n+1] != " " {
				space = n
			}
			if width+cellWidth(cells[n]) > room {
				break
			}
			width += cellWidth(cells[n])
		}
		switch {
		case n == len(cells):
			return append(lines, strings.Join(cells, ""))
		case space > 0:
			lines, cells = append(lines, strings.Join(cells[:space], "")), cells[space+1:]
		default:
			for width > room-utf8.RuneCountInString(cardJoin) {
				n--
				width -= cellWidth(cells[n])
			}
			lines, cells = append(lines, strings.Join(cells[:n], "")+cardJoin), cells[n:]
		}
		room = cardColumns - utf8.RuneCountInString(cardTurn)
	}
}

func cardBody(headline string, fields [][2]string, rest ...string) string {
	lines := []string{headline, "", "```"}
	for _, f := range fields {
		value := cardLines(f[1])
		lines = append(lines, fmt.Sprintf("%-*s%s", cardLabel, f[0], value[0]))
		for _, more := range value[1:] {
			lines = append(lines, cardTurn+more)
		}
	}
	return strings.Join(append(append(lines, "```", ""), rest...), "\n")
}

func secretRunCard(program string) func(state.SecretUse) string {
	return func(u state.SecretUse) string {
		task := state.TaskRef(u.TaskID)
		var names, given []string
		for _, ref := range u.Secrets {
			names = append(names, ref.Name)
			given = append(given, ref.Name+", as "+ref.Env)
		}
		label := "Secret"
		if len(given) > 1 {
			label = "Secrets"
		}
		command := []string{visibleWord(program)}
		for _, a := range u.Command[1:] {
			command = append(command, visibleWord(a))
		}
		it := "it"
		if len(given) > 1 && len(u.Checked.Asked) == 1 {
			it = u.Checked.Asked[0]
		}
		notes := map[string]string{
			state.GrantOnce:   "runs once",
			state.GrantTask:   "the same command runs again without asking until " + task + " ends",
			state.GrantAlways: "any command of any worker in this fleet gets " + it + " without asking (host only)",
			state.GrantNotNow: "nothing runs",
			state.GrantNever:  "nothing gets " + it + " until you change this on the host",
		}
		var options []string
		if len(u.Checked.Asked) > 1 {
			options = append(options, "Always and Never take one secret at a time: set each on the Secrets page of the Hand window on the host or with `hand secret allow` in a terminal there.", "")
		}
		for _, c := range state.OfferedChoices(u) {
			options = append(options, c.Key+". "+c.Label+" — "+notes[c.Grant])
		}
		headline := task + " asks to run " + clipRunes(visible(filepath.Base(program)), 40) + " with " + clipRunes(strings.Join(names, ", "), 40)
		return cardBody(headline, [][2]string{
			{label, strings.Join(given, "; ")},
			{"Runs", strings.Join(command, " ")},
			{"Folder", visible(u.Folder)},
			{"Checked", checkedFiles(u.Checked.Files) + ". Files the program opens itself are not checked."},
			{"Worker says", `"` + visible(u.Purpose) + `"`},
			{"Use", state.SecretUseRef(u.ID)},
		}, options...)
	}
}

func checkedFiles(files []secret.File) string {
	var out []string
	for _, f := range files {
		note := ""
		switch f.By {
		case secret.ByPath:
			note = " (by its path only)"
		case secret.Unchecked:
			note = " (not a plain file, not checked)"
		}
		out = append(out, visibleWord(f.Path)+note)
	}
	return strings.Join(out, ", ")
}

func secretAskCard(u state.SecretUse) string {
	name := u.Secrets[0].Name
	return cardBody(state.TaskRef(u.TaskID)+" needs a secret: "+name, [][2]string{
		{"Secret", name},
		{"Worker says", `"` + visible(u.Purpose) + `"`},
		{"Where", `"` + visible(u.Place) + `"`},
		{"Use", state.SecretUseRef(u.ID)},
	}, "Give the value in the Hand window on the host, or type `hand secret add "+name+"` in a terminal there. Adding the value answers this card.", "", "1. Not now — the name stays without a value")
}
