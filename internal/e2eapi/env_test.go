package e2eapi_test

import (
	"slices"
	"strings"
	"testing"
)

func webEntries(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return !strings.HasPrefix(kv, "HAND_WEB=") })
}

func TestABoxTurnsTheWebPagesOnForEveryHandItRuns(t *testing.T) {
	t.Setenv("HAND_WEB", "0")
	b := &box{bin: t.TempDir()}
	if got := webEntries(b.env(nil, []string{b.bin}, "harness")); !slices.Equal(got, []string{"HAND_WEB=1"}) {
		t.Fatalf("the box env holds %q, want only HAND_WEB=1", got)
	}
}

func TestACheckCanTurnTheWebPagesOff(t *testing.T) {
	b := &box{bin: t.TempDir()}
	if got := webEntries(b.env(map[string]string{"HAND_WEB": ""}, []string{b.bin}, "harness")); !slices.Equal(got, []string{"HAND_WEB="}) {
		t.Fatalf("the box env holds %q, want only HAND_WEB=", got)
	}
}
