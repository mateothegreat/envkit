// Re-exports from envkit/util/paths.go for backward compatibility.
//
// This file exists to maintain the public API surface at envkit.PackagesFileCandidates,
// envkit.ResolvePackagesFile, etc., while the actual implementation lives in
// envkit/util/paths.go to avoid circular imports.
package envkit

import "github.com/mateothegreat/envkit/envkit/util"

// Backward-compatible re-exports from util.
type (
	PathOptions   = util.PathOptions
	PathCandidate = util.PathCandidate
)

const (
	EnvPathVar          = util.EnvPathVar
	DefaultPackagesFile = util.DefaultPackagesFile
)

var (
	DefaultPathOptions       = util.DefaultPathOptions
	SearchDirs              = util.SearchDirs
	ResolvePackagesFile     = util.ResolvePackagesFile
	ResolveConfigDir        = util.ResolveConfigDir
	PackagesFileCandidates  = util.PackagesFileCandidates
)
