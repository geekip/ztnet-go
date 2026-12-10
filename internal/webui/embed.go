// SPDX-License-Identifier: GPL-3.0-only
package webui

import (
	"embed"
	"io/fs"
)

// Built by scripts/build.sh; the marker keeps source-only Go tests buildable.
//
//go:embed all:dist
var embedded embed.FS

func FS() fs.FS {
	assets, err := fs.Sub(embedded, "dist")
	if err != nil {
		panic(err) // The compile-time embed pattern guarantees this directory.
	}
	return assets
}
