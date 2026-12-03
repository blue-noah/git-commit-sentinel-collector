// Package web embeds the dashboard's static files (ADR 0023).
package web

import (
	"embed"
	"io/fs"
)

//go:embed dashboard
var files embed.FS

// Dashboard holds index.html and assets/.
func Dashboard() fs.FS {
	sub, err := fs.Sub(files, "dashboard")
	if err != nil {
		panic(err) // the directory is embedded at build time
	}
	return sub
}
