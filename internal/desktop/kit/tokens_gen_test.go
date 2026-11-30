package kit

import (
	"bytes"
	"os"
	"testing"

	"github.com/atqamz/hand/internal/desktop/kit/gen"
)

func TestGeneratedTokensMatchSource(t *testing.T) {
	data, err := os.ReadFile(gen.Source)
	if err != nil {
		t.Fatal(err)
	}
	goSrc, kotlinSrc, err := gen.Render(data)
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string][]byte{gen.GoFile: goSrc, gen.KotlinFile: kotlinSrc} {
		got, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from docs/tokens.json; run `%s` and commit the result", file, gen.Command)
		}
	}
}
