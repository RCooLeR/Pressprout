package bundledthemes

import (
	"embed"
	"io/fs"
)

//go:embed all:starter-1.2.0
var packages embed.FS

// Starter returns the bundled starter package rooted at its theme.json.
func Starter() fs.FS {
	starter, err := fs.Sub(packages, "starter-1.2.0")
	if err != nil {
		panic(err)
	}
	return starter
}
