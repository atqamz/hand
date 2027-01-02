package transcript

import (
	"slices"
	"strings"
	"testing"
)

func TestACommandShowsOnlyItsProgramAndHarmlessWords(t *testing.T) {
	long := strings.Repeat("aB3dE5gH7j", 4)
	for command, want := range map[string]string{
		"go test ./harbour": "go test ./harbour",
		"go test -race -run TestTide ./harbour ./quay/...":               "go test ./harbour ./quay/...",
		"cd /home/someone/work && go vet ./... 2>&1 | tail -5":           "go vet ./...",
		"GOMAXPROCS=8 timeout 300 go build ./cmd/x":                      "go build ./cmd/x",
		"git -C ../other push origin main":                               "git",
		"git commit -m 'swordfish opens it'":                             "git commit",
		"gh pr checks 12 --watch":                                        "gh pr checks",
		"./scripts/build.sh --key swordfish":                             "./scripts/build.sh",
		"/usr/bin/git status":                                            "git status",
		"export TOKEN=swordfish":                                         "",
		"export TOKEN=swordfish; go test ./x":                            "go test ./x",
		"export TOKEN='sword\nfish' go":                                  "",
		"TOKEN='sword fish' go test ./x":                                 "",
		"TOKEN=$(pass show swordfish) go test":                           "",
		"curl -H 'Authorization: Bearer " + long + "' https://x.org":     "curl",
		"curl -u someone:swordfish https://x.org":                        "curl",
		"curl \\\n  -H 'X-Key: swordfish' \\\n  https://x.org/swordfish": "curl",
		"psql postgres://someone:swordfish@db/x":                         "psql",
		"mysql -u root -pswordfish":                                      "mysql",
		"mysql --password ./swordfish":                                   "mysql",
		"sshpass -p swordfish ssh host":                                  "",
		"swordfish":                                                      "",
		"echo swordfish | docker login --password-stdin":                 "echo",
		"docker login -p swordfish":                                      "docker",
		"cat ./" + long:                                                  "cat",
		"cat <<'EOF' > ./x\nswordfish\nEOF":                              "cat",
		"python3 - <<EOF\npassword = 'swordfish'\nEOF":                   "python3",
		"# swordfish\nls ./quay":                                         "ls ./quay",
		"bash -c 'swordfish ./x'":                                        "bash",
		"  \n ":                                                          "",
	} {
		if got := safeCommand(command); got != want {
			t.Errorf("%q -> %q, want %q", command, got, want)
		}
	}
}

func FuzzACommandShowsNoWordOfItsOwn(f *testing.F) {
	for _, seed := range []string{"go test ./x", "A=b git push 'x; y'", "export A=\"b\nc\" && curl x", "timeout 3 ./run.sh"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, command string) {
		for _, word := range strings.Fields(safeCommand(command)) {
			known := slices.Contains(commandNames, word) || harmlessPath(word)
			for name, subs := range commandWords {
				known = known || word == name || slices.Contains(subs, word)
			}
			if !known {
				t.Fatalf("%q shows %q", command, word)
			}
		}
	})
}
