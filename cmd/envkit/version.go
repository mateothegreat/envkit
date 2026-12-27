package main

import "runtime/debug"

// version is the CLI release version printed by `envkit --version` / `-v`.
// Rewritten in place by scripts/update-version.sh during `make release`. When
// empty, buildVersion derives the version from the Go build info instead.
// Changing its format affects the `envkit {{.Version}}` output template.
var version = "0.20.0"

// buildVersion returns the release version when one is set, otherwise the
// version recorded in the binary's build info.
func buildVersion() string {
	if version != "" {
		return version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	return versionFromBuildInfo(info)
}

// versionFromBuildInfo derives a version string from info. A module version
// (for example from `go install ...@v1.2.3`) is used as-is. Otherwise the
// result is "dev" with the short VCS revision, and "-dirty" when the working
// tree had uncommitted changes.
func versionFromBuildInfo(info *debug.BuildInfo) string {
	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v
	}

	var revision, modified string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			modified = s.Value
		}
	}
	if revision == "" {
		return "dev"
	}
	if len(revision) > 7 {
		revision = revision[:7]
	}
	if modified == "true" {
		return "dev (" + revision + "-dirty)"
	}
	return "dev (" + revision + ")"
}
