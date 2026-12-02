// Package web serves the built PWA, embedded into the binary with go:embed
// (AC-07). `make web` builds web/ into internal/web/dist before `go build`.
package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:dist
var dist embed.FS

const notBuiltPage = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>thin-HA</title></head>
<body><p>The UI is not part of this build. Run <code>make web</code>, then build again.</p></body></html>
`

// Handler serves the embedded UI. When the binary was built without the UI,
// it answers every request with a short page that says so.
func Handler() http.Handler {
	return handlerFor(dist)
}

func handlerFor(fsys fs.FS) http.Handler {
	sub, err := fs.Sub(fsys, "dist")
	if err == nil {
		_, err = fs.Stat(sub, "index.html")
	}
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(notBuiltPage))
		})
	}
	return http.FileServerFS(sub)
}
