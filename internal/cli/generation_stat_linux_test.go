//go:build linux

package cli

import "testing"

func TestStatStateReadsAfterTheLastCommClose(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ line, want string }{
		{"4242 (x) S) Z 1 4242 4242 0 -1 4194560", "Z"},
		{"4242 (x) Z) S 1 4242 4242 0 -1 4194560", "S"},
		{"4242 (board) S 1 4242 4242 0 -1 4194560", "S"},
		{"4242 (x", ""},
	} {
		if got := statState(tc.line); got != tc.want {
			t.Fatalf("statState(%q) = %q, want %q", tc.line, got, tc.want)
		}
	}
}
