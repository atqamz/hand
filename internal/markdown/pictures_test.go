package markdown_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/atqamz/hand/internal/markdown"
)

type vectorPicture struct {
	Caption string `json:"caption"`
	Path    string `json:"path"`
}

type vectorSegment struct {
	Text     string          `json:"text"`
	Pictures []vectorPicture `json:"pictures"`
}

type vectorOption struct {
	Key     string         `json:"key"`
	Picture *vectorPicture `json:"picture"`
}

type vectorCase struct {
	Name     string          `json:"name"`
	Body     string          `json:"body"`
	Options  []vectorOption  `json:"options"`
	Segments []vectorSegment `json:"segments"`
}

func TestPictureVectors(t *testing.T) {
	raw, err := os.ReadFile("../../docs/picture-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Cases []vectorCase }
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	for _, c := range file.Cases {
		if len(c.Options) > 0 {
			continue
		}
		var got []vectorSegment
		for _, s := range markdown.Segments(c.Body) {
			seg := vectorSegment{Text: s.Text}
			for _, p := range s.Pictures {
				seg.Pictures = append(seg.Pictures, vectorPicture(p))
			}
			got = append(got, seg)
		}
		if !reflect.DeepEqual(got, c.Segments) && (len(got) != 0 || len(c.Segments) != 0) {
			t.Errorf("%s: got %+v, want %+v", c.Name, got, c.Segments)
		}
	}
}
