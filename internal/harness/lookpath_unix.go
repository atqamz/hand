//go:build unix

package harness

import "os"

func LookPath(name, path string) (string, error) {
	for _, p := range candidates(name, path) {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", notFound(name)
}
