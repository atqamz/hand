package runner

import (
	"errors"
	"strings"

	"github.com/atqamz/hand/internal/desktop/remote"
)

const (
	linkHead      = "handboard://r#"
	companionHead = "handboard://c#"
)

var ErrCompanionLink = errors.New("this is a Companion pairing link; a runner pairs with the link `hand runner link` prints on the host")

func ParseLink(text string) (remote.Link, error) {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, companionHead) {
		return remote.Link{}, ErrCompanionLink
	}
	rest, ok := strings.CutPrefix(text, linkHead)
	if !ok {
		return remote.Parse(text)
	}
	return remote.Parse(companionHead + rest)
}
