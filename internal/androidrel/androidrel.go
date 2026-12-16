package androidrel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"
)

const (
	API        = "https://api.github.com/repos/atqamz/hand/releases?per_page=100"
	successTTL = 6 * time.Hour
	failureTTL = 30 * time.Minute
	maxBody    = 4 << 20
)

var tagRe = regexp.MustCompile(`^android-v(\d{1,4})\.(\d{1,3})\.(\d{1,3})$`)

type release struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

func Newest(ctx context.Context, c *http.Client, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("androidrel: releases answered %d", resp.StatusCode)
	}
	var all []release
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&all); err != nil {
		return "", fmt.Errorf("androidrel: %w", err)
	}
	var best []int
	for _, r := range all {
		m := tagRe.FindStringSubmatch(r.Tag)
		if m == nil || r.Draft || r.Prerelease {
			continue
		}
		v := make([]int, 3)
		for i := range v {
			v[i], _ = strconv.Atoi(m[i+1])
		}
		if best == nil || slices.Compare(v, best) > 0 {
			best = v
		}
	}
	if best == nil {
		return "", nil
	}
	return fmt.Sprintf("%d.%d.%d", best[0], best[1], best[2]), nil
}

type Latest struct {
	URL    string
	Client *http.Client
	Now    func() time.Time

	mu      sync.Mutex
	version string
	next    time.Time
	busy    bool
}

func (l *Latest) Version() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.busy && !l.Now().Before(l.next) {
		l.busy = true
		go l.refresh()
	}
	return l.version
}

func (l *Latest) refresh() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	v, err := Newest(ctx, l.Client, l.URL)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.busy = false
	if err != nil {
		l.next = l.Now().Add(failureTTL)
		return
	}
	l.version, l.next = v, l.Now().Add(successTTL)
}
