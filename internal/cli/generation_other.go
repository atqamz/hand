//go:build !linux

package cli

func generationAdoptable(pid int, marker string) bool {
	return rootAlive(pid, marker)
}
