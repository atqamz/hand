package e2eapi_test

import (
	"slices"
	"testing"
)

func TestABoxTurnsTheWebPagesOnForEveryHandItRuns(t *testing.T) {
	t.Setenv("HAND_WEB", "0")
	b := &box{bin: t.TempDir()}
	if env := b.env(nil, []string{b.bin}, "harness"); !slices.Contains(env, "HAND_WEB=1") || slices.Contains(env, "HAND_WEB=0") {
		t.Fatalf("HAND_WEB is not 1 in the box env: %v", env)
	}
}

func TestACheckCanTurnTheWebPagesOff(t *testing.T) {
	b := &box{bin: t.TempDir()}
	if env := b.env(map[string]string{"HAND_WEB": ""}, []string{b.bin}, "harness"); !slices.Contains(env, "HAND_WEB=") || slices.Contains(env, "HAND_WEB=1") {
		t.Fatalf("an extra HAND_WEB did not win: %v", env)
	}
}
