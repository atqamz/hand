package forge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/atqamz/hand/internal/harness"
)

const (
	prTimeout = 2 * time.Minute
	pageSize  = 100
	maxPages  = 31
)

type PR struct {
	Head     string
	Branch   string
	Author   string
	Me       string
	Open     bool
	Draft    bool
	Files    []string
	Runs     []CheckRun
	Suites   []CheckSuite
	Statuses []Status
}

type CheckRun struct {
	Name       string
	App        string
	Status     string
	Conclusion string
}

type CheckSuite struct {
	App        string
	Status     string
	Conclusion string
}

type Status struct {
	Context string `json:"context"`
	State   string `json:"state"`
}

type app struct {
	Slug string `json:"slug"`
}

type pull struct {
	State        string `json:"state"`
	Draft        bool   `json:"draft"`
	ChangedFiles int    `json:"changed_files"`
	User         struct {
		Login string `json:"login"`
	} `json:"user"`
	Head struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"head"`
}

type client struct {
	ctx  context.Context
	bin  string
	host string
}

func (c client) get(endpoint string, into any) error {
	out, stderr, err := run(c.ctx, c.bin, "api", "--hostname", c.host, endpoint)
	if err != nil {
		return failed("gh api", stderr, err)
	}
	if err := json.Unmarshal(out, into); err != nil {
		return fmt.Errorf("gh api %s: unreadable answer: %w", endpoint, err)
	}
	return nil
}

// list reads every page of an endpoint; key names the array inside an answer that also carries total_count.
func list[T any](c client, endpoint, key string) ([]T, error) {
	var all []T
	for page := 1; page <= maxPages; page++ {
		at := endpoint + "?per_page=" + strconv.Itoa(pageSize) + "&page=" + strconv.Itoa(page)
		var raw json.RawMessage
		if err := c.get(at, &raw); err != nil {
			return nil, err
		}
		total := -1
		if key != "" {
			var obj map[string]json.RawMessage
			if err := json.Unmarshal(raw, &obj); err != nil || obj[key] == nil || json.Unmarshal(obj["total_count"], &total) != nil {
				return nil, fmt.Errorf("gh api %s: no %s in the answer", endpoint, key)
			}
			raw = obj[key]
		}
		var rows []T
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, fmt.Errorf("gh api %s: unreadable answer: %w", endpoint, err)
		}
		all = append(all, rows...)
		if len(rows) < pageSize {
			if total >= 0 && len(all) != total {
				return nil, fmt.Errorf("gh api %s: read %d of %d rows", endpoint, len(all), total)
			}
			return all, nil
		}
	}
	return nil, fmt.Errorf("gh api %s: more than %d rows", endpoint, maxPages*pageSize)
}

func ReadPR(ctx context.Context, ref Ref, path string) (PR, error) {
	bin, err := harness.LookPath(ref.Tool, path)
	if err != nil {
		return PR{}, fmt.Errorf("%s is not installed", ref.Tool)
	}
	ctx, cancel := context.WithTimeout(ctx, prTimeout)
	defer cancel()
	c := client{ctx: ctx, bin: bin, host: ref.Host}
	at := "repos/" + ref.Repo + "/pulls/" + ref.Number
	var first pull
	if err := c.get(at, &first); err != nil {
		return PR{}, err
	}
	if first.Head.SHA == "" || first.User.Login == "" {
		return PR{}, errors.New("gh api: no head commit or author in the answer")
	}
	pr := PR{Head: first.Head.SHA, Branch: first.Head.Ref, Author: first.User.Login, Open: first.State == "open", Draft: first.Draft}
	files, err := list[struct {
		Name     string `json:"filename"`
		Previous string `json:"previous_filename"`
	}](c, at+"/files", "")
	if err != nil {
		return PR{}, err
	}
	if len(files) != first.ChangedFiles {
		return PR{}, fmt.Errorf("gh api: read %d of %d changed files", len(files), first.ChangedFiles)
	}
	for _, f := range files {
		pr.Files = append(pr.Files, f.Name)
		if f.Previous != "" {
			pr.Files = append(pr.Files, f.Previous)
		}
	}
	commit := "repos/" + ref.Repo + "/commits/" + pr.Head
	suites, err := list[struct {
		App        app    `json:"app"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	}](c, commit+"/check-suites", "check_suites")
	if err != nil {
		return PR{}, err
	}
	for _, s := range suites {
		pr.Suites = append(pr.Suites, CheckSuite{App: s.App.Slug, Status: s.Status, Conclusion: s.Conclusion})
	}
	runs, err := list[struct {
		Name       string `json:"name"`
		App        app    `json:"app"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	}](c, commit+"/check-runs", "check_runs")
	if err != nil {
		return PR{}, err
	}
	for _, r := range runs {
		pr.Runs = append(pr.Runs, CheckRun{Name: r.Name, App: r.App.Slug, Status: r.Status, Conclusion: r.Conclusion})
	}
	if pr.Statuses, err = list[Status](c, commit+"/status", "statuses"); err != nil {
		return PR{}, err
	}
	var me struct {
		Login string `json:"login"`
	}
	if err := c.get("user", &me); err != nil {
		return PR{}, err
	}
	if pr.Me = me.Login; pr.Me == "" {
		return PR{}, errors.New("gh api user: no login in the answer")
	}
	var last pull
	if err := c.get(at, &last); err != nil {
		return PR{}, err
	}
	if last.Head.SHA != pr.Head || last.State != first.State || last.Draft != first.Draft {
		return PR{}, errors.New("the pull request changed while it was read; run the check again")
	}
	return pr, nil
}
