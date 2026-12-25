package desktop

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/atqamz/hand/internal/markdown"
)

func TestQuestionBodyHidesOptionLinesInTildeFences(t *testing.T) {
	body := "Pick one\n\n~~~\n1. keep\n```\n2. keep too\n~~~\n\n1. Drop\n2. Keep"
	options := []Option{{Key: "1", Label: "Drop"}, {Key: "2", Label: "Keep"}}
	want := "Pick one\n\n~~~\n1. keep\n```\n2. keep too\n~~~"
	if got := questionBody(body, "", options); got != want {
		t.Errorf("questionBody = %q, want %q", got, want)
	}
}

func TestQuestionBodyDrawsTheSharedPictureVectors(t *testing.T) {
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
				Picture *Picture
			}
			Segments []struct {
				Text     string
				Pictures []Picture
			}
		}
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	for _, c := range file.Cases {
		var options []Option
		for _, o := range c.Options {
			options = append(options, Option{Key: o.Key, Picture: o.Picture})
		}
		var got, want [][]Picture
		var gotText, wantText []string
		for _, s := range markdown.Segments(questionBody(c.Body, "", options)) {
			var ps []Picture
			for _, p := range s.Pictures {
				ps = append(ps, Picture(p))
			}
			got, gotText = append(got, ps), append(gotText, s.Text)
		}
		for _, s := range c.Segments {
			want, wantText = append(want, s.Pictures), append(wantText, s.Text)
		}
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(gotText, wantText) {
			t.Errorf("%s: got %q %v, want %q %v", c.Name, gotText, got, wantText, want)
		}
	}
}
