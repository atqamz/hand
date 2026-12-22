package skills

import (
	"embed"
	"io/fs"
	"path"
)

//go:embed secondhand/SKILL.md
var Secondhand string

//go:embed bootstrap.md
var Bootstrap string

//go:embed secondhand-cleanup/SKILL.md
var Cleanup string

//go:embed secondhand/SKILL.md secondhand/references/*.md secondhand-cleanup/SKILL.md
var files embed.FS

const ReferenceMarker = "<!-- managed-by: hand -->"

func Files() map[string]string {
	out := map[string]string{}
	err := fs.WalkDir(files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := files.ReadFile(p)
		out[path.Clean(p)] = string(b)
		return err
	})
	if err != nil {
		panic(err)
	}
	return out
}
