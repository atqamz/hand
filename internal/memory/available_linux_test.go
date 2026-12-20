//go:build linux

package memory

import (
	"strings"
	"testing"
)

func TestParseAvailableMiB(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       int64
		ok         bool
	}{
		{"memavailable", "MemTotal:       8388608 kB\nMemAvailable:   2097152 kB\n", 2048, true},
		{"fractional floor", "MemAvailable:   1535 kB\n", 1, true},
		{"missing", "MemTotal:       8388608 kB\n", 0, false},
		{"bad value", "MemAvailable:   nope kB\n", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseAvailableMiB(strings.NewReader(tc.body))
			if got != tc.want || ok != tc.ok {
				t.Fatalf("parseAvailableMiB = %d, %v; want %d, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}
