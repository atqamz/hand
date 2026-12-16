//go:build windows

package cli

import "os"

func waitExitCode(st *os.ProcessState) (int, bool) {
	code := st.ExitCode()
	return code, code >= 0
}
