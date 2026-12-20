package board

import (
	"encoding/json"
	"os"
	"testing"
)

func TestOptionsReadPicturesFromTheSharedVectors(t *testing.T) {
	raw, err := os.ReadFile("../../docs/picture-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []struct {
			Name    string
			Body    string
			Options []struct {
				Key     string
				Picture *struct{ Caption, Path string }
			}
		}
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	for _, c := range file.Cases {
		if len(c.Options) == 0 {
			continue
		}
		got := options(c.Body)
		if len(got) != len(c.Options) {
			t.Errorf("%s: %d options, want %d", c.Name, len(got), len(c.Options))
			continue
		}
		for i, o := range got {
			w := c.Options[i]
			switch {
			case o.Key != w.Key:
				t.Errorf("%s: option %d key %q, want %q", c.Name, i, o.Key, w.Key)
			case (o.Picture == nil) != (w.Picture == nil):
				t.Errorf("%s: option %s picture %v, want %v", c.Name, o.Key, o.Picture, w.Picture)
			case o.Picture != nil && (o.Picture.Caption != w.Picture.Caption || o.Picture.Path != w.Picture.Path):
				t.Errorf("%s: option %s picture %+v, want %+v", c.Name, o.Key, *o.Picture, *w.Picture)
			}
		}
	}
}
