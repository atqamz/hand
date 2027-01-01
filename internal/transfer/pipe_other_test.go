//go:build !unix

package transfer

import "testing"

const havePipes = false

func makePipe(*testing.T, string) {}
