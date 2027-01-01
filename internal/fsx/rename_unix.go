//go:build unix

package fsx

func held(error) bool { return false }

func sharing(error) bool { return false }
