package desktop

import (
	"encoding/json"
	"os"
	"testing"
)

func TestWordsMatchTheSharedVector(t *testing.T) {
	data, err := os.ReadFile("../../docs/tokens.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Vectors struct {
			StateWord []struct{ In, Out string }
			NeedWord  []struct{ In, Out string }
			NeedRef   []struct {
				In  map[string]string
				Out string
			}
		}
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	v := doc.Vectors
	if len(v.StateWord) == 0 || len(v.NeedWord) == 0 || len(v.NeedRef) == 0 {
		t.Fatal("a word case list is empty")
	}
	for _, c := range v.StateWord {
		if got := stateWord(c.In); got != c.Out {
			t.Errorf("stateWord(%q) = %q, want %q", c.In, got, c.Out)
		}
	}
	for _, c := range v.NeedWord {
		if got := needWord(c.In); got != c.Out {
			t.Errorf("needWord(%q) = %q, want %q", c.In, got, c.Out)
		}
	}
	for _, c := range v.NeedRef {
		n := Need{Task: c.In["task"], Decision: c.In["decision"], Report: c.In["report"], Attempt: c.In["attempt"]}
		if got := needRef(n); got != c.Out {
			t.Errorf("needRef(%v) = %q, want %q", c.In, got, c.Out)
		}
	}
}
