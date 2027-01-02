package redact

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"sync"
)

type rule struct {
	re   *regexp.Regexp
	repl string
}

func mark(kind string) string { return "[redacted:" + kind + "]" }

var rules = []rule{
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----.*?(?:-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-----|\z)`), mark("private-key")},
	{regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}`), mark("github-token")},
	{regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{22,}`), mark("github-token")},
	{regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`), mark("gitlab-token")},
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`), mark("api-key")},
	{regexp.MustCompile(`\b[rs]k_(?:live|test)_[A-Za-z0-9]{16,}`), mark("api-key")},
	{regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36,}`), mark("npm-token")},
	{regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]+`), mark("slack-token")},
	{regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), mark("aws-key")},
	{regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`), mark("google-key")},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`), mark("jwt")},
	{regexp.MustCompile(`(?i)\bbearer[ \t]+[A-Za-z0-9._~+/=-]{20,}`), mark("bearer")},
	{regexp.MustCompile(`(?i)(authorization["']?[ \t]*[:=][ \t]*["']?basic[ \t]+)[A-Za-z0-9+/]{8,}={0,2}`), "${1}" + mark("basic-auth")},
	{regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^\s/:@]*:[^\s/@]+@`), "${1}" + mark("url-credentials") + "@"},
}

const secretName = `(?i)((?:secret|token|password|passwd|passphrase|api[_.-]?key|private_key|credential)(?:s|[_.-]?(?:key|id|token|secret|value|string|access|base))*)`

var (
	quotedAssignment = regexp.MustCompile(secretName + `(["']?[ \t]*[:=][ \t]*)("(?:[^"\\\n]|\\.){12,}"|'(?:[^'\\\n]|\\.){12,}')`)
	assignment       = regexp.MustCompile(secretName + `(["']?[ \t]*[:=][ \t]*)(["']?)([^\s"']{12,})`)
)

var marker = regexp.MustCompile(`^\[redacted:[a-z-]+\]$`)

func secretValue(v string) bool {
	return !marker.MatchString(v) && strings.Trim(v, "0123456789") != ""
}

func Text(s string) string {
	for _, r := range rules {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	s = quotedAssignment.ReplaceAllStringFunc(s, func(m string) string {
		p := quotedAssignment.FindStringSubmatch(m)
		if !secretValue(p[3][1 : len(p[3])-1]) {
			return m
		}
		return p[1] + p[2] + p[3][:1] + mark("assignment") + p[3][len(p[3])-1:]
	})
	return assignment.ReplaceAllStringFunc(s, func(m string) string {
		p := assignment.FindStringSubmatch(m)
		if !secretValue(p[4]) {
			return m
		}
		return p[1] + p[2] + p[3] + mark("assignment")
	})
}

var lineEnd = regexp.MustCompile(`[ \t]*\\?\r?\n[ \t>|]*`)

func Split(s string, find func(joined string, ends []int) [][]int) string {
	ends := lineEnd.FindAllStringIndex(s, -1)
	if len(ends) == 0 {
		return s
	}
	var hide [][]int
	for _, glue := range []string{"", " "} {
		joined := make([]byte, 0, len(s))
		at := make([]int, 0, len(s)+1)
		var joins []int
		from := 0
		for _, end := range append(ends, []int{len(s), len(s)}) {
			for i := from; i < end[0]; i++ {
				joined, at = append(joined, s[i]), append(at, i)
			}
			from = end[1]
			if end[0] < len(s) {
				joins = append(joins, len(joined))
				for range len(glue) {
					joined, at = append(joined, glue...), append(at, end[0])
				}
			}
		}
		for _, m := range find(string(joined), joins) {
			next, _ := slices.BinarySearch(joins, m[0]+1)
			if next < len(joins) && joins[next]+len(glue) < m[1] {
				hide = append(hide, []int{at[m[2]], at[m[1]-1] + 1})
			}
		}
	}
	slices.SortFunc(hide, func(a, b []int) int { return cmp.Compare(a[0], b[0]) })
	var out strings.Builder
	from := 0
	for _, h := range hide {
		if h[0] >= from {
			out.WriteString(s[from:h[0]])
			out.WriteString(mark("split"))
		}
		from = max(from, h[1])
	}
	return out.String() + s[from:]
}

var joinedRules = sync.OnceValue(func() []*regexp.Regexp {
	var out []*regexp.Regexp
	for _, r := range rules {
		out = append(out, regexp.MustCompile(strings.ReplaceAll(r.re.String(), `\b`, "")))
	}
	return append(out, quotedAssignment, assignment)
})

var plainWord = regexp.MustCompile(`^ ?[A-Z]?[a-z]{0,10}[.,:;!?)]*$`)

func Lines(s string) string {
	return Text(Split(s, func(joined string, ends []int) [][]int {
		var out [][]int
		for rule, re := range joinedRules() {
			for _, m := range re.FindAllStringSubmatchIndex(joined, -1) {
				start := m[0]
				switch re.NumSubexp() {
				case 1:
					start = m[3]
				case 3, 4:
					start = m[len(m)-2]
					if !secretValue(strings.Trim(joined[start:m[1]], `"'`)) {
						continue
					}
				}
				if strings.Contains(joined[m[0]:m[1]], "[redacted:") {
					continue
				}
				end := m[1]
				for _, at := range slices.Backward(ends) {
					if rule == 0 {
						break
					}
					if at <= start || at >= end {
						continue
					}
					if alone := joined[m[0]:at]; !plainWord.MatchString(joined[at:end]) || Text(alone) == alone {
						break
					}
					end = at
				}
				out = append(out, []int{m[0], end, start})
			}
		}
		return out
	}))
}
