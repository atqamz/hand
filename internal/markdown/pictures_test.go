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

func TestAPictureLineInAFenceStaysText(t *testing.T) {
	const line = "![a](a.png)"
	for name, row := range map[string]struct {
		body string
		want int
	}{
		"backticks":                      {"```\n" + line + "\n```", 0},
		"tildes":                         {"~~~\n" + line + "\n~~~", 0},
		"tildes with an info string":     {"~~~ md `x`\n" + line + "\n~~~", 0},
		"after tildes close":             {"~~~\ncode\n~~~\n" + line, 1},
		"backticks inside tildes":        {"~~~\n```\n" + line + "\n~~~", 0},
		"a shorter run does not close":   {"````\n```\n" + line + "\n````", 0},
		"an info string does not close":  {"```\n```go\n" + line + "\n```", 0},
		"inline code does not open":      {"```a``` b\n" + line, 1},
		"two characters do not open":     {"~~\n" + line, 1},
		"a longer run closes":            {"```\n`````\n" + line, 1},
		"an open fence holds to the end": {"~~~\n" + line, 0},
		"an indented fence still counts": {"  ~~~\n" + line + "\n  ~~~", 0},
	} {
		t.Run(name, func(t *testing.T) {
			for _, segments := range []func(string) []markdown.Segment{markdown.Segments, markdown.Typed} {
				got := 0
				for _, s := range segments(row.body) {
					got += len(s.Pictures)
				}
				if got != row.want {
					t.Errorf("%q drew %d pictures, want %d", row.body, got, row.want)
				}
			}
		})
	}
}
