package harness

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/lazy"
)

var commandCodeTimeout = 15 * time.Second

var commandCodeModelLine = lazy.MustCompile(`^(\S+) {2,}(\S.*)$`)

var commandCodeLister = lister{
	ttl:      6 * time.Hour,
	prefixes: []string{"COMMAND_CODE_", "COMMANDCODE_", "CMD_LOCAL_ONLY", "CMD_DISABLE_REMOTE_MODEL_CATALOG"},
	files:    func(Env) []string { return nil },
	list: func(ctx context.Context, x runner, _ Env) ([]Model, bool, error) {
		out, _, err := x.run(ctx, commandCodeTimeout, "", "--list-models")
		if err != nil {
			return nil, false, fmt.Errorf("cmd --list-models %w", err)
		}
		var models []Model
		for _, line := range strings.Split(string(out), "\n") {
			m := commandCodeModelLine.FindStringSubmatch(strings.TrimRight(line, "\r \t"))
			if m == nil || strings.HasSuffix(m[1], ":") {
				continue
			}
			models = append(models, Model{Name: m[1], Label: m[2], Efforts: commandCodeEfforts, Source: SourceDiscovered, Unverified: true})
		}
		if len(models) == 0 {
			return nil, false, errors.New("cmd --list-models listed no models; its format may have changed")
		}
		return models, true, nil
	},
}
