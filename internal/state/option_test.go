package state

import "testing"

func TestOptionsSkipTildeFences(t *testing.T) {
	for _, c := range []struct {
		name, body string
		want       []string
	}{
		{"tilde fence", "Pick\n\n~~~\n1. keep\n~~~\n\n1. Ship it\n2. Wait", []string{"Ship it", "Wait"}},
		{"tilde fence keeps backticks inside", "~~~\n```\n1. keep\n~~~\n\n2. Wait", []string{"Wait"}},
		{"tilde fence closes on a longer run", "~~~\n1. keep\n~~~~\n2. Wait", []string{"Wait"}},
		{"tilde info string does not close", "~~~\n~~~go\n1. keep\n~~~\n\n2. Wait", []string{"Wait"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Options(c.body)
			var labels []string
			for _, o := range got {
				labels = append(labels, o.Label)
			}
			if len(labels) != len(c.want) {
				t.Fatalf("Options(%q) = %+v, want labels %q", c.body, got, c.want)
			}
			for i := range c.want {
				if labels[i] != c.want[i] {
					t.Fatalf("Options(%q) = %+v, want labels %q", c.body, got, c.want)
				}
			}
		})
	}
}
