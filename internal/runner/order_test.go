package runner

import "testing"

func TestOriginNamesARepositoryWithoutTheUserOrPasswordOfItsRemote(t *testing.T) {
	const want = "github.com/atqamz/hand"
	for remote, origin := range map[string]string{
		"https://github.com/atqamz/hand":                            want,
		"https://x-access-token:s3cret@GitHub.com/atqamz/hand.git/": want,
		"ssh://git@github.com:22/atqamz/hand.git\n":                 want,
		"git@github.com:atqamz/hand.git":                            want,
		"user:s3cret@github.com:atqamz/hand":                        want,
		"file:///srv/git/hand.git":                                  "/srv/git/hand",
		"/srv/git/hand.git":                                         "/srv/git/hand",
		"https://github.com":                                        "",
		"https://s3cret@%zz/atqamz/hand":                            "",
		"":                                                          "",
	} {
		if got := Origin(remote); got != origin {
			t.Errorf("Origin(%q) = %q, want %q", remote, got, origin)
		}
	}
}
