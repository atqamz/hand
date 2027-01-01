package runner

import (
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

type StartOrder struct {
	Attempt int64  `json:"attempt"`
	Task    int64  `json:"task"`
	Project string `json:"project"`
	Title   string `json:"title"`
	Goal    string `json:"goal"`
	Harness string `json:"harness"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
	Origin  string `json:"origin"`
	Brief   string `json:"brief"`
	Account string `json:"account,omitempty"`

	Files []AttachedFile `json:"files,omitempty"`

	Continues          int64  `json:"continues,omitempty"`
	ContinuesCreatedAt string `json:"continues_created_at,omitempty"`
}

type AttachedFile struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type AttemptOrder struct {
	Attempt     int64  `json:"attempt"`
	Lines       int    `json:"lines,omitempty"`
	Text        string `json:"text,omitempty"`
	Discard     bool   `json:"discard,omitempty"`
	KeepScratch bool   `json:"keep_scratch,omitempty"`

	StartCreatedAt string `json:"start_created_at,omitempty"`
}

type Answer struct {
	Output  string `json:"output,omitempty"`
	Error   string `json:"error,omitempty"`
	Unknown bool   `json:"unknown,omitempty"`
}

var scpRemote = regexp.MustCompile(`^(?:[^/@]*@)?([^/:]{2,}):(.*)$`)

func Origin(remote string) string {
	remote = strings.TrimSpace(remote)
	host, path := "", remote
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil {
			return ""
		}
		host, path = strings.ToLower(u.Hostname()), u.Path
	} else if m := scpRemote.FindStringSubmatch(remote); m != nil {
		host, path = strings.ToLower(m[1]), m[2]
	}
	if path == "" {
		return ""
	}
	path = strings.TrimSuffix(strings.TrimRight(filepath.ToSlash(path), "/"), ".git")
	if host == "" {
		return path
	}
	return host + "/" + strings.TrimLeft(path, "/")
}
