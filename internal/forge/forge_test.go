package forge

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		in, tool, host, repo, number, merge string
	}{
		{"https://github.com/acme/app/pull/7", "gh", "github.com", "acme/app", "7", "gh pr merge https://github.com/acme/app/pull/7 --match-head-commit SHA"},
		{"https://ghe.example.com:8443/acme/app.git-x/pull/12/", "gh", "ghe.example.com:8443", "acme/app.git-x", "12", "gh pr merge https://ghe.example.com:8443/acme/app.git-x/pull/12 --match-head-commit SHA"},
		{"https://gitlab.com/team/app/-/merge_requests/3", "glab", "gitlab.com", "team/app", "3", "glab mr merge 3 --repo gitlab.com/team/app --sha SHA"},
		{"https://git.example.com/a/b/c/-/merge_requests/9/", "glab", "git.example.com", "a/b/c", "9", "glab mr merge 9 --repo git.example.com/a/b/c --sha SHA"},
	} {
		r, err := Parse(tc.in)
		if err != nil || r.Tool != tc.tool || r.Host != tc.host || r.Repo != tc.repo || r.Number != tc.number || r.MergeCommand("SHA") != tc.merge {
			t.Fatalf("Parse(%q) = %+v, %v; merge %q", tc.in, r, err, r.MergeCommand("SHA"))
		}
	}
	for _, bad := range []string{
		"", "http://github.com/acme/app/pull/7", "https://github.com/acme/app/pull/0", "https://github.com/acme/app/pull/7?x=1",
		"https://github.com/acme/app/issues/7", "https://github.com/acme/app/pull/7/files", "https://github.com/acme//pull/7",
		"https://user@github.com/acme/app/pull/7", "--web", "https://github.com/acme/app/pull/7 --admin", "https://gitlab.com/app/-/merge_requests/3",
		"https://github.com/acme/app/pull/7\n", "https://gitlab.com/a/../b/-/merge_requests/3x",
	} {
		if r, err := Parse(bad); err == nil {
			t.Fatalf("Parse(%q) = %+v, want an error", bad, r)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"https://github.com/acme/app/pull/7", "https://gitlab.com/a/b/-/merge_requests/3/", "-x", "https://h/a/b/pull/1 "} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		r, err := Parse(in)
		if err != nil {
			return
		}
		again, err := Parse(r.URL)
		if err != nil || again != r {
			t.Fatalf("Parse(%q).URL = %q reparses to %+v, %v", in, r.URL, again, err)
		}
		if !strings.HasPrefix(r.URL, "https://") || strings.ContainsAny(r.URL, " \t\r\n?#@") {
			t.Fatalf("Parse(%q).URL = %q", in, r.URL)
		}
	})
}
