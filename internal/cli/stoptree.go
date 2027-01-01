package cli

import (
	"errors"
	"fmt"
	"time"

	"github.com/atqamz/hand/internal/state"
)

var errProcessList = errors.New("the processes could not be listed")

type member struct {
	pid, parent uint32
	born        int64
	marker      string
	release     func()
}

type processTable interface {
	snapshot() (map[uint32][]uint32, error)
	pin(pid uint32) (member, bool)
	terminate(member)
	waitGone(member, time.Duration) bool
}

func growTree(t processTable, tree []member) ([]member, error) {
	children, err := t.snapshot()
	if err != nil {
		return tree, fmt.Errorf("%w: %w", errProcessList, err)
	}
	seen := map[uint32]bool{}
	for _, m := range tree {
		seen[m.pid] = true
	}
	for i := 0; i < len(tree); i++ {
		for _, pid := range children[tree[i].pid] {
			if seen[pid] {
				continue
			}
			c, ok := t.pin(pid)
			if !ok {
				continue
			}
			if c.parent != tree[i].pid || c.born < tree[i].born {
				c.release()
				continue
			}
			seen[pid] = true
			tree = append(tree, c)
		}
	}
	return tree, nil
}

func stopTree(t processTable, pid uint32, marker string, grace time.Duration) error {
	root, ok := t.pin(pid)
	if !ok {
		return nil
	}
	tree := []member{root}
	defer func() {
		for _, m := range tree {
			m.release()
		}
	}()
	if root.marker != marker {
		return nil
	}
	tree, err := growTree(t, tree)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(grace)
	for {
		for i := len(tree) - 1; i >= 0; i-- {
			t.terminate(tree[i])
		}
		if !t.waitGone(root, time.Until(deadline)) {
			return fmt.Errorf("%w: root process %d is still alive after TerminateProcess", state.ErrConflict, pid)
		}
		for _, m := range tree[1:] {
			t.waitGone(m, time.Until(deadline))
		}
		had := len(tree)
		tree, err = growTree(t, tree)
		if err != nil || len(tree) == had || time.Now().After(deadline) {
			return err
		}
	}
}

func secondLook(first error, stop func() error) error {
	if err := stop(); err != nil || !errors.Is(first, errProcessList) {
		return err
	}
	return first
}
