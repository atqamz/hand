package secret

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/url"
	"slices"
	"strings"
)

const Mark = "[redacted:secret]"

type Masker struct {
	forms   [][]byte
	longest int
	pending []byte
	covered int
	keep    int
	out     []byte
	to      io.Writer
}

func NewMasker(keep int, values []string) *Masker {
	m := &Masker{keep: keep}
	for _, v := range values {
		for _, f := range forms(v) {
			m.forms = append(m.forms, []byte(f))
			m.longest = max(m.longest, len(f))
		}
	}
	return m
}

func NewStreamMasker(to io.Writer, values []string) *Masker {
	m := NewMasker(0, values)
	m.to = to
	return m
}

func forms(v string) []string {
	if v == "" {
		return nil
	}
	out := []string{v}
	for _, text := range []string{v, strings.ReplaceAll(v, "\n", "\r\n")} {
		out = append(out, text, url.QueryEscape(text), url.PathEscape(text))
		for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
			whole := enc.EncodeToString([]byte(text))
			out = append(out, whole)
			if len(text) >= 6 {
				out = append(out, enc.EncodeToString([]byte(text + "\n"))[:len(text)*4/3])
			}
			if pad := len(whole) % 4; pad != 0 {
				out = append(out, whole+strings.Repeat("=", 4-pad))
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func Contains(text string, values []string) bool {
	for _, v := range values {
		if len(v) < 8 {
			continue
		}
		for _, f := range forms(v) {
			if strings.Contains(text, f) {
				return true
			}
		}
	}
	return false
}

func Mask(text string, values []string) string {
	held := slices.DeleteFunc(slices.Clone(values), func(v string) bool {
		return !slices.ContainsFunc(forms(v), func(f string) bool { return strings.Contains(text, f) })
	})
	if len(held) == 0 {
		return text
	}
	var out bytes.Buffer
	m := NewStreamMasker(&out, held)
	_, _ = m.Write([]byte(text))
	_ = m.Flush()
	return out.String()
}

func (m *Masker) Write(p []byte) (int, error) {
	m.pending = append(m.pending, p...)
	if m.to != nil {
		m.mask(m.open())
		return len(p), m.drain()
	}
	m.mask(len(m.pending) - max(m.longest, 1) + 1)
	return len(p), nil
}

func (m *Masker) open() int {
	for i := max(0, len(m.pending)-m.longest+1); i < len(m.pending); i++ {
		rest := m.pending[i:]
		if slices.ContainsFunc(m.forms, func(f []byte) bool { return len(f) > len(rest) && bytes.HasPrefix(f, rest) }) {
			return i
		}
	}
	return len(m.pending)
}

func (m *Masker) drain() error {
	_, err := m.to.Write(m.out)
	m.out = m.out[:0]
	return err
}

func (m *Masker) Flush() error {
	m.mask(len(m.pending))
	return m.drain()
}

func (m *Masker) mask(limit int) {
	i := 0
	for ; i < limit; i++ {
		n := 0
		for _, f := range m.forms {
			if len(f) > n && bytes.HasPrefix(m.pending[i:], f) {
				n = len(f)
			}
		}
		if n > 0 {
			if m.covered == 0 {
				m.out = append(m.out, Mark...)
			}
			m.covered = max(m.covered, n)
		} else if m.covered == 0 {
			m.out = append(m.out, m.pending[i])
		}
		if m.covered > 0 {
			m.covered--
		}
	}
	m.pending = append(m.pending[:0], m.pending[i:]...)
	if m.to == nil && len(m.out) > 3*m.keep {
		m.out = append(m.out[:0], m.out[len(m.out)-2*m.keep:]...)
	}
}

func (m *Masker) End(clean func(string) string) []byte {
	m.mask(len(m.pending))
	out := []byte(clean(string(m.out)))
	if len(out) > m.keep {
		out = out[len(out)-m.keep:]
	}
	return out
}
