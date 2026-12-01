// Package web embeds the built interface (web/dist).
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the built interface with dist as its root.
func FS() (fs.FS, error) { return fs.Sub(dist, "dist") }
