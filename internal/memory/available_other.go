//go:build !linux

package memory

func AvailableMiB() (int64, bool) { return 0, false }
