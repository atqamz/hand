package forge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/harness"
)

const (
	prTimeout = 2 * time.Minute
	pageSize  = 100
	maxPages  = 31
)

type PR struct {
	Head          string
	Branch        string
	Base          string
	DefaultBranch string
	BaseChanged   time.Time
	Author        string
	Me            string
	Open          bool
	Draft         bool
	Files         []string
	Runs          []CheckRun
	Suites        []CheckSuite
	Statuses      []Status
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
	Base struct {
		Ref  string `json:"ref"`
		Repo struct {
			DefaultBranch string `json:"default_branch"`
		} `json:"repo"`
	} `json:"base"`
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
	if first.Base.Ref == "" || first.Base.Repo.DefaultBranch == "" {
		return PR{}, errors.New("gh api: no base or default branch in the answer")
	}
	pr := PR{Head: first.Head.SHA, Branch: first.Head.Ref, Base: first.Base.Ref, DefaultBranch: first.Base.Repo.DefaultBranch, Author: first.User.Login, Open: first.State == "open", Draft: first.Draft}
	commit := "repos/" + ref.Repo + "/commits/" + pr.Head
	reads := []func() error{
		func() error {
			files, err := list[struct {
				Name     string `json:"filename"`
				Previous string `json:"previous_filename"`
			}](c, at+"/files", "")
			if err != nil {
				return err
			}
			if len(files) != first.ChangedFiles {
				return fmt.Errorf("gh api: read %d of %d changed files", len(files), first.ChangedFiles)
			}
			for _, f := range files {
				pr.Files = append(pr.Files, f.Name)
				if f.Previous != "" {
					pr.Files = append(pr.Files, f.Previous)
				}
			}
			return nil
		},
		func() error {
			suites, err := list[struct {
				App        app    `json:"app"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
			}](c, commit+"/check-suites", "check_suites")
			if err != nil {
				return err
			}
			for _, s := range suites {
				pr.Suites = append(pr.Suites, CheckSuite{App: s.App.Slug, Status: s.Status, Conclusion: s.Conclusion})
			}
			return nil
		},
		func() error {
			runs, err := list[struct {
				Name       string `json:"name"`
				App        app    `json:"app"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
			}](c, commit+"/check-runs", "check_runs")
			if err != nil {
				return err
			}
			for _, r := range runs {
				pr.Runs = append(pr.Runs, CheckRun{Name: r.Name, App: r.App.Slug, Status: r.Status, Conclusion: r.Conclusion})
			}
			return nil
		},
		func() (err error) {
			pr.Statuses, err = list[Status](c, commit+"/status", "statuses")
			return err
		},
		func() error {
			var me struct {
				Login string `json:"login"`
			}
			if err := c.get("user", &me); err != nil {
				return err
			}
			if pr.Me = me.Login; pr.Me == "" {
				return errors.New("gh api user: no login in the answer")
			}
			return nil
		},
		func() error {
			events, err := list[struct {
				Event   string `json:"event"`
				Created string `json:"created_at"`
			}](c, "repos/"+ref.Repo+"/issues/"+ref.Number+"/events", "")
			if err != nil {
				return err
			}
			for _, e := range events {
				if e.Event != "base_ref_changed" && e.Event != "automatic_base_change_succeeded" {
					continue
				}
				at, err := time.Parse(time.RFC3339, e.Created)
				if err != nil {
					return errors.New("gh api: a base change with no readable time in the answer")
				}
				if at.After(pr.BaseChanged) {
					pr.BaseChanged = at
				}
			}
			return nil
		},
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	results := make([]chan error, len(reads))
	for i, read := range reads {
		results[i] = make(chan error, 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] <- read()
		}()
	}
	for _, result := range results {
		if err := <-result; err != nil {
			return PR{}, err
		}
	}
	var last pull
	if err := c.get(at, &last); err != nil {
		return PR{}, err
	}
	if last.Head.SHA != pr.Head || last.Base.Ref != pr.Base || last.State != first.State || last.Draft != first.Draft {
		return PR{}, errors.New("the pull request changed while it was read; run the check again")
	}
	return pr, nil
}
