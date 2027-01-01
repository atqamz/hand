package cli

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

type fakeProc struct {
	parent               uint32
	born                 int64
	deaf, sealed, listed bool
}

type fakeTable struct {
	alive  map[uint32]fakeProc
	held   map[uint32]int
	clock  int64
	shots  int
	broken int
	onKill func(pid uint32)
	onDead func()
}

func (f *fakeTable) spawn(want, parent uint32) uint32 {
	for f.held[want] > 0 {
		want += 1000
	}
	f.clock++
	f.alive[want] = fakeProc{parent: parent, born: f.clock}
	return want
}

func (f *fakeTable) snapshot() (map[uint32][]uint32, error) {
	f.shots++
	if f.shots == f.broken {
		return nil, errors.New("no snapshot")
	}
	children := map[uint32][]uint32{}
	for pid, p := range f.alive {
		parent := p.parent
		if p.listed {
			parent = 100
		}
		children[parent] = append(children[parent], pid)
	}
	return children, nil
}

func (f *fakeTable) pin(pid uint32) (member, bool) {
	p, ok := f.alive[pid]
	if !ok || p.sealed {
		return member{}, false
	}
	f.held[pid]++
	return member{pid: pid, parent: p.parent, born: p.born, marker: strconv.FormatInt(p.born, 10), release: func() { f.held[pid]-- }}, true
}

func (f *fakeTable) terminate(m member) {
	p, ok := f.alive[m.pid]
	if !ok || p.deaf || p.born != m.born {
		return
	}
	if f.onKill != nil {
		f.onKill(m.pid)
	}
	delete(f.alive, m.pid)
}

func (f *fakeTable) waitGone(m member, _ time.Duration) bool {
	if f.onDead != nil {
		f.onDead()
		f.onDead = nil
	}
	p, ok := f.alive[m.pid]
	return !ok || p.born != m.born
}

func TestAStopTakesOnlyTheTreeOfItsRoot(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*fakeTable)
		marker string
		left   []uint32
		err    error
		fails  bool
	}{
		"the tree is stopped": {},
		"a child born between two snapshots is stopped": {change: func(f *fakeTable) {
			f.onKill = func(pid uint32) {
				if pid == 200 {
					f.spawn(300, 200)
				}
			}
		}},
		"the id of a dead member is not reused": {change: func(f *fakeTable) {
			f.onDead = func() { f.spawn(300, f.spawn(200, 1)) }
		}, left: []uint32{300, 1200}},
		"a parent id left by a dead process is no link": {change: func(f *fakeTable) {
			f.alive[500] = fakeProc{parent: 200, born: 1}
			f.alive[600] = fakeProc{parent: 999, born: 50}
		}, left: []uint32{500, 600}},
		"an id taken after the snapshot is not joined": {change: func(f *fakeTable) {
			f.alive[700] = fakeProc{parent: 7, born: 50, listed: true}
		}, left: []uint32{700}},
		"a member that cannot be opened hides its children": {change: func(f *fakeTable) {
			f.alive[200] = fakeProc{parent: 100, born: 3, sealed: true}
			f.alive[300] = fakeProc{parent: 200, born: 4}
		}, left: []uint32{200, 300}},
		"a root started at another time is left alone": {marker: "9", left: []uint32{100, 200}},
		"a root that will not die is an error": {change: func(f *fakeTable) {
			f.alive[100] = fakeProc{born: 2, deaf: true}
		}, left: []uint32{100}, err: state.ErrConflict, fails: true},
		"a failing second snapshot is an error": {change: func(f *fakeTable) { f.broken = 2 }, fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := &fakeTable{alive: map[uint32]fakeProc{100: {born: 2}, 200: {parent: 100, born: 3}}, held: map[uint32]int{}, clock: 10}
			if c.change != nil {
				c.change(f)
			}
			marker := c.marker
			if marker == "" {
				marker = "2"
			}
			err := stopTree(f, 100, marker, time.Minute)
			if (err != nil) != c.fails || c.err != nil && !errors.Is(err, c.err) {
				t.Fatalf("err = %v, want failure %v", err, c.fails)
			}
			if again := secondLook(err, func() error { return nil }); (again != nil) != (c.fails && c.err == nil) {
				t.Fatalf("a second look that finds nothing makes %v of %v", again, err)
			}
			var left []uint32
			for pid := range f.alive {
				left = append(left, pid)
			}
			slices.Sort(left)
			if !slices.Equal(left, c.left) {
				t.Fatalf("alive = %v, want %v", left, c.left)
			}
			for pid, n := range f.held {
				if n != 0 {
					t.Fatalf("process %d has %d handles open", pid, n)
				}
			}
		})
	}
}
