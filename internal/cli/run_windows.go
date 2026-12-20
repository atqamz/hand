//go:build windows

package cli

import "os"

func waitExitCode(st *os.ProcessState) (int, bool) {
	code := st.ExitCode()
	return code, code >= 0
}

func runSignals() []os.Signal { return []os.Signal{os.Interrupt} }

func runSignalAction(os.Signal) (bool, int) { return false, 0 }

func signalExitCode(os.Signal) int { return 130 }
