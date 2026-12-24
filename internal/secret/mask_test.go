package secret

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
)

func TestStreamMaskerReplacesAValueCutAtAnyPlace(t *testing.T) {
	const value = "made up/value+Zq7Kd2=&x"
	for _, form := range []string{value, url.QueryEscape(value), url.PathEscape(value), base64.StdEncoding.EncodeToString([]byte(value)), base64.URLEncoding.EncodeToString([]byte(value)), "k9"} {
		text := "before " + form + " after\n"
		for cut := range len(text) + 1 {
			var out strings.Builder
			m := NewStreamMasker(&out, []string{value, "k9"})
			for _, part := range []string{text[:cut], text[cut:]} {
				if _, err := m.Write([]byte(part)); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(out.String(), form) {
					t.Fatalf("cut %d wrote a form of the value", cut)
				}
			}
			if !strings.HasSuffix(out.String(), " after\n") {
				t.Fatalf("cut %d holds back a finished line: %q", cut, out.String())
			}
			if err := m.Flush(); err != nil {
				t.Fatal(err)
			}
			if out.String() != "before "+Mark+" after\n" {
				t.Fatalf("cut %d: %q", cut, out.String())
			}
		}
	}
}
