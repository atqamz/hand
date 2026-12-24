//go:build !windows

package cli

import (
	"os"
	"syscall"
)

func mcpNeutralDir() string { return "/" }

func runMCPServer(program string, argv []string, dir string, env []string) error {
	if err := os.Chdir(dir); err != nil {
		return err
	}
	return syscall.Exec(program, argv, env)
}
