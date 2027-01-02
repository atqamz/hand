package flock

import "os"

func Take(path string, wait bool) (*os.File, bool, error) {
	for {
		f, err := openLock(path)
		if err != nil {
			return nil, false, err
		}
		ok, err := Lock(f, wait)
		same := false
		if ok {
			same, err = named(f, os.Stat)
		}
		if same {
			return f, true, nil
		}
		_ = Release(f)
		if !ok || err != nil {
			return nil, false, err
		}
	}
}

func Remove(path string) {
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return
	}
	if ok, err := Lock(f, false); ok && err == nil {
		if same, err := named(f, os.Lstat); same && err == nil {
			discard(f)
			return
		}
	}
	_ = Release(f)
}
