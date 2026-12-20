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

func runSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
}

func runSignalAction(s os.Signal) (forward bool, exit int) {
	if sig, ok := s.(syscall.Signal); ok && (sig == syscall.SIGTERM || sig == syscall.SIGHUP) {
		return true, 128 + int(sig)
	}
	return false, 0
}

func signalExitCode(s os.Signal) int {
	if sig, ok := s.(syscall.Signal); ok {
		return 128 + int(sig)
	}
	return 130
}
