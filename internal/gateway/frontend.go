package gateway

import (
	"embed"
	"io/fs"
	"net/http"
)

// The React build output is copied here by scripts/build.ps1 before
// `go build` runs, and embedded into the binary. There is no runtime
// dependency on the web/ directory.
//
//go:embed all:dist
var distFS embed.FS

// frontendFS is the embedded React build, rooted at dist/.
var frontendFS fs.FS

// fileServer serves frontendFS. It is built in init, after frontendFS
// is set: package-level vars initialize before init runs, so building
// it at declaration time would capture a nil FS.
var fileServer http.Handler

func init() {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic("musebridge: embedded frontend is missing dist: " + err.Error())
	}
	frontendFS = sub
	fileServer = http.FileServer(http.FS(frontendFS))
}
