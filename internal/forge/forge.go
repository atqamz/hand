package forge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/proc"
	"github.com/atqamz/hand/internal/state"
)

const readTimeout = 45 * time.Second

var (
	githubURL = regexp.MustCompile(`^https://([A-Za-z0-9.-]+(?::[0-9]+)?)/([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+)/pull/([1-9][0-9]*)/?$`)
	gitlabURL = regexp.MustCompile(`^https://([A-Za-z0-9.-]+(?::[0-9]+)?)/((?:[A-Za-z0-9._-]+/)+[A-Za-z0-9._-]+)/-/merge_requests/([1-9][0-9]*)/?$`)
)

type Ref struct {
	Tool   string
	Host   string
	Repo   string
	Number string
	URL    string
}

type Info struct {
	Head   string
	Open   bool
	Checks string
}

func Parse(raw string) (Ref, error) {
	if m := githubURL.FindStringSubmatch(raw); m != nil {
		r := Ref{Tool: "gh", Host: m[1], Repo: m[2] + "/" + m[3], Number: m[4]}
		r.URL = "https://" + r.Host + "/" + r.Repo + "/pull/" + r.Number
		return r, nil
	}
	if m := gitlabURL.FindStringSubmatch(raw); m != nil {
		r := Ref{Tool: "glab", Host: m[1], Repo: m[2], Number: m[3]}
		r.URL = "https://" + r.Host + "/" + r.Repo + "/-/merge_requests/" + r.Number
		return r, nil
	}
	return Ref{}, errors.New("pull request URL must be https://HOST/OWNER/REPO/pull/N or https://HOST/GROUP/PROJECT/-/merge_requests/N")
}

func (r Ref) MergeCommand(head string) string {
	if r.Tool == "gh" {
		return "gh pr merge " + r.URL + " --match-head-commit " + head
	}
	return "glab mr merge " + r.Number + " --repo " + r.Host + "/" + r.Repo + " --sha " + head
}

func Read(ctx context.Context, ref Ref, path string) (Info, error) {
	bin, err := harness.LookPath(ref.Tool, path)
	if err != nil {
		return Info{}, fmt.Errorf("%s is not installed", ref.Tool)
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if ref.Tool == "gh" {
		return readGitHub(ctx, bin, ref)
	}
	return readGitLab(ctx, bin, ref)
}

func run(ctx context.Context, bin string, args ...string) (stdout []byte, stderr string, err error) {
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_PROMPT=1", "NO_COLOR=1")
	proc.NoWindow(cmd)
	var outBuf bytes.Buffer
	var errBuf strings.Builder
	cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
	err = proc.Patient(ctx, cmd)
	return outBuf.Bytes(), strings.TrimSpace(errBuf.String()), err
}

func failed(tool string, stderr string, err error) error {
	if line, _, _ := strings.Cut(stderr, "\n"); line != "" {
		return fmt.Errorf("%s: %s", tool, strings.TrimSpace(line))
	}
	return fmt.Errorf("%s: %w", tool, err)
}

func readGitHub(ctx context.Context, bin string, ref Ref) (Info, error) {
	out, stderr, err := run(ctx, bin, "pr", "view", ref.URL, "--json", "headRefOid,state")
	if err != nil {
		return Info{}, failed("gh pr view", stderr, err)
	}
	var view struct {
		Head  string `json:"headRefOid"`
		State string `json:"state"`
	}
	if err := json.Unmarshal(out, &view); err != nil || view.Head == "" {
		return Info{}, errors.New("gh pr view: no head commit in the answer")
	}
	info := Info{Head: view.Head, Open: view.State == "OPEN"}
	if info.Checks, err = githubChecks(ctx, bin, ref); err != nil {
		return Info{}, err
	}
	return info, nil
}

func githubChecks(ctx context.Context, bin string, ref Ref) (string, error) {
	for _, required := range []bool{true, false} {
		args := []string{"pr", "checks", ref.URL, "--json", "bucket"}
		if required {
			args = append(args, "--required")
		}
		out, stderr, err := run(ctx, bin, args...)
		var rows []struct {
			Bucket string `json:"bucket"`
		}
		if json.Unmarshal(out, &rows) == nil {
			if len(rows) == 0 {
				if required {
					continue
				}
				return state.ChecksNone, nil
			}
			buckets := make([]string, len(rows))
			for i, r := range rows {
				buckets[i] = r.Bucket
			}
			return fold(buckets, map[string]string{"pass": state.ChecksGreen, "skipping": state.ChecksGreen, "fail": state.ChecksRed, "cancel": state.ChecksRed}), nil
		}
		switch {
		case required && strings.Contains(stderr, "no required checks"):
		case strings.Contains(stderr, "no checks reported"):
			return state.ChecksNone, nil
		default:
			return "", failed("gh pr checks", stderr, err)
		}
	}
	return state.ChecksNone, nil
}

func fold(raw []string, class map[string]string) string {
	out := state.ChecksGreen
	for _, s := range raw {
		switch class[s] {
		case state.ChecksGreen:
		case state.ChecksRed:
			return state.ChecksRed
		default:
			out = state.ChecksRunning
		}
	}
	return out
}

func readGitLab(ctx context.Context, bin string, ref Ref) (Info, error) {
	endpoint := "projects/" + url.PathEscape(ref.Repo) + "/merge_requests/" + ref.Number
	out, stderr, err := run(ctx, bin, "api", "--hostname", ref.Host, endpoint)
	if err != nil {
		return Info{}, failed("glab api", stderr, err)
	}
	var mr struct {
		SHA          string `json:"sha"`
		State        string `json:"state"`
		HeadPipeline *struct {
			SHA    string `json:"sha"`
			Status string `json:"status"`
		} `json:"head_pipeline"`
	}
	if err := json.Unmarshal(out, &mr); err != nil || mr.SHA == "" {
		return Info{}, errors.New("glab api: no head commit in the answer")
	}
	info := Info{Head: mr.SHA, Open: mr.State == "opened", Checks: state.ChecksNone}
	if mr.HeadPipeline != nil && mr.HeadPipeline.Status != "" && mr.HeadPipeline.SHA != mr.SHA {
		info.Checks = state.ChecksRunning
	} else if mr.HeadPipeline != nil && mr.HeadPipeline.Status != "" {
		info.Checks = fold([]string{mr.HeadPipeline.Status}, map[string]string{"success": state.ChecksGreen, "failed": state.ChecksRed, "canceled": state.ChecksRed, "canceling": state.ChecksRed})
	}
	return info, nil
}
