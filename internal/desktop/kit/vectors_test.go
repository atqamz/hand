package kit

import (
	"encoding/json"
	"maps"
	"os"
	"testing"
)

type tokenVectors struct {
	Tint []struct {
		In  string
		Out int
	}
	Monograms []struct {
		Name string
		In   []Named
		Out  map[string]string
	}
}

func readVectors(t *testing.T) tokenVectors {
	t.Helper()
	data, err := os.ReadFile("../../../docs/tokens.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Vectors tokenVectors }
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Vectors
}

func TestTintOfMatchesTheSharedVector(t *testing.T) {
	v := readVectors(t)
	if len(v.Tint) == 0 {
		t.Fatal("no tint cases")
	}
	for _, c := range v.Tint {
		if got := TintOf(c.In); got != c.Out {
			t.Errorf("TintOf(%q) = %d, want %d", c.In, got, c.Out)
		}
	}
}

func TestMonogramsMatchTheSharedVector(t *testing.T) {
	v := readVectors(t)
	if len(v.Monograms) == 0 {
		t.Fatal("no monogram cases")
	}
	for _, c := range v.Monograms {
		if got := Monograms(c.In); !maps.Equal(got, c.Out) {
			t.Errorf("%s: got %v, want %v", c.Name, got, c.Out)
		}
	}
}
