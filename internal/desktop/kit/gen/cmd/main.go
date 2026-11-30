package main

import (
	"fmt"
	"os"

	"github.com/atqamz/hand/internal/desktop/kit/gen"
)

func main() {
	data, err := os.ReadFile(gen.Source)
	if err == nil {
		var goSrc, kotlinSrc []byte
		if goSrc, kotlinSrc, err = gen.Render(data); err == nil {
			if err = os.WriteFile(gen.GoFile, goSrc, 0o644); err == nil {
				err = os.WriteFile(gen.KotlinFile, kotlinSrc, 0o644)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tokens:", err)
		os.Exit(1)
	}
}
