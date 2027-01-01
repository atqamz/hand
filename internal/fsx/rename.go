package fsx

import (
	"os"
	"time"
)

func Rename(oldpath, newpath string) error {
	return retry(held, func() error { return os.Rename(oldpath, newpath) })
}

func ReadFile(path string) (b []byte, err error) {
	err = retry(sharing, func() error {
		b, err = os.ReadFile(path)
		return err
	})
	return b, err
}

func retry(again func(error) bool, do func() error) error {
	deadline := time.Now().Add(2 * time.Second)
	for delay := time.Millisecond; ; delay *= 2 {
		err := do()
		if err == nil || !again(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(min(delay, 100*time.Millisecond))
	}
}
