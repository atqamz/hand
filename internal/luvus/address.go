package luvus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

var ErrNoSession = errors.New("no address and session_dir")

func Address(ctx context.Context, bin, session string, environ []string) (addr, dir string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	limit, _ := ctx.Deadline()
	given := time.Until(limit).Round(100 * time.Millisecond)
	out, err := command(ctx, Scrub(environ), bin, "session", "list", "--json").Output()
	if err != nil {
		var exit *exec.ExitError
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			err = fmt.Errorf("took over %g s", given.Seconds())
		case errors.As(err, &exit) && len(bytes.TrimSpace(exit.Stderr)) > 0:
			err = fmt.Errorf("%w: %s", err, bytes.TrimSpace(exit.Stderr))
		}
		return "", "", fmt.Errorf("luvus session list: %w", err)
	}
	var list struct {
		Sessions []struct {
			Name     string `json:"name"`
			Dir      string `json:"session_dir"`
			Endpoint struct {
				Address string `json:"address"`
			} `json:"endpoint"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return "", "", fmt.Errorf("luvus session list: bad output: %w", err)
	}
	for _, s := range list.Sessions {
		if s.Name == session && s.Endpoint.Address != "" && s.Dir != "" {
			return s.Endpoint.Address, s.Dir, nil
		}
	}
	return "", "", fmt.Errorf("luvus session list: %w for session %s", ErrNoSession, session)
}
