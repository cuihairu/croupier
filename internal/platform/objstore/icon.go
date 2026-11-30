package objstore

import (
	"path/filepath"
)

// IconPrefix is the conventional prefix for game icon object keys.
const IconPrefix = "icons/"

// IconGamesPrefix is the business directory for game icons under the icons
// subtree (key = games/<hash>.<ext>).
const IconGamesPrefix = IconPrefix + "games/"

// IconPublicPrefix is the path prefix under which game icons are exposed via
// HTTP static routing when the file driver is in use.
//
// Same decision as avatars: expose **only** the icons subtree, not the whole
// uploads directory — the generic storage API (POST /api/v1/storage/objects)
// also writes files to the same baseDir, and sensitive content such as defect
// attachments and exports must not be reachable via <img src>/direct links.
// Icons must be loadable directly by <img> (browsers send <img> requests
// without an Authorization header, so authenticated routes can never match),
// hence this subtree goes on the unauthenticated whitelist (see
// AuthMiddleware publicReadPrefixes).
const IconPublicPrefix = PublicUploadPrefix + IconPrefix

// LocalIconDir returns the absolute path of the icons subdirectory under the
// file driver (for mounting by the static route).
func LocalIconDir(baseDir string) (string, error) {
	abs, err := LocalBaseDir(baseDir)
	if err != nil {
		return "", err
	}
	// The directory name is a package constant, not external input; here we
	// only join and then run the traversal check once more.
	return LocalBaseDir(filepath.Join(abs, IconPrefix))
}
