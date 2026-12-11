//go:build linux

package cli

import (
	"os"
	"strconv"
	"strings"
)

func generationAdoptable(pid int, marker string) bool {
	return rootAlive(pid, marker) && !processDead(pid)
}

func processDead(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	state := statState(string(b))
	return state != "" && strings.ContainsRune("ZXx", rune(state[0]))
}

func statState(stat string) string {
	i := strings.LastIndex(stat, ") ")
	if i < 0 {
		return ""
	}
	f := strings.Fields(stat[i+2:])
	if len(f) == 0 {
		return ""
	}
	return f[0]
}
