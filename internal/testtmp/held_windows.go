package testtmp

import "os"

func keepInChildren(*os.File) error { return nil }

func mine(string) bool { return true }

func inUse(dir string) bool {
	probe := dir + ".probe"
	if os.Rename(dir, probe) != nil {
		return true
	}
	return os.Rename(probe, dir) != nil
}
