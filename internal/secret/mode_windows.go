package secret

import "io/fs"

func openToOthers(fs.FileInfo) bool { return false }
