package web

import (
	"io/fs"
)

func mustSub() fs.FS {
	f, err := fs.Sub(ui, "ui")
	if err != nil {
		panic(err)
	}
	return f
}
