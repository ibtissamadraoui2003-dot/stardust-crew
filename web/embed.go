// Package web contient le client navigateur (HTML/CSS/JavaScript). Les
// fichiers sont intégrés AU BINAIRE du serveur (go:embed) : rien à copier,
// rien à installer, le serveur les sert lui-même sur http://localhost:8080.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var files embed.FS

// Static renvoie les fichiers du client web.
func Static() fs.FS {
	sub, err := fs.Sub(files, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
