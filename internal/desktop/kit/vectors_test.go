package kit

import (
	"encoding/json"
	"os"
	"testing"
)

type tokenVectors struct {
	Tint []struct {
		In  string
		Out int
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
