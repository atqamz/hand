//go:build unix

package cli

import (
	"os"
	"syscall"
)

func waitExitCode(st *os.ProcessState) (int, bool) {
	if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal()), true
	}
	code := st.ExitCode()
	return code, code >= 0
}
