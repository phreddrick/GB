//go:build gb_packaged_names

package universe

import (
	"io/fs"
	"os"
)

// The release server has no embedded fallback and accepts no path from HTTP.
func defaultLists() fs.FS { return os.DirFS("/usr/share/gb/universe") }
