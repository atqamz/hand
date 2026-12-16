//go:build !linux

package memory

import "testing"

func TestAvailableMiBIsUnknownOffLinux(t *testing.T) {
	if got, ok := AvailableMiB(); got != 0 || ok {
		t.Fatalf("AvailableMiB = %d, %v; want 0, false", got, ok)
	}
}
