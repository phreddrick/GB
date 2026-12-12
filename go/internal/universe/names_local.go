//go:build !gb_packaged_names

package universe

import (
	"embed"
	"io/fs"
)

// Source builds work from any directory, including standalone makeuniv.
//
//go:embed classic/star.list classic/planet.list
var localLists embed.FS

func defaultLists() fs.FS {
	lists, _ := fs.Sub(localLists, "classic")
	return lists
}
