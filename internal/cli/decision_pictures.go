package cli

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/inbox"
	"github.com/atqamz/hand/internal/markdown"
	"github.com/atqamz/hand/internal/state"
)

func (r *runner) checkPictures(question string) error {
	for _, s := range markdown.Segments(question) {
		for _, p := range s.Pictures {
			if !r.drawable(p.Path) {
				return fmt.Errorf("%w: picture %s is missing or not a readable image in this fleet's folder; save it under reports/ first", state.ErrInvalid, p.Path)
			}
		}
	}
	return nil
}

func (r *runner) drawable(rel string) bool {
	root, real, fi, err := board.Resolve(r.home, r.root, rel)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(filepath.Join(root, real))
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := f.Read(head)
	_, image := inbox.ImageExt[http.DetectContentType(head[:n])]
	return image
}
