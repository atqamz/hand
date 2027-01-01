package fsx

import (
	"errors"

	"golang.org/x/sys/windows"
)

func held(err error) bool {
	return sharing(err) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

func sharing(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}
