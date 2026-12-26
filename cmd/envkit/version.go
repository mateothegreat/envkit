package main

import (
	"runtime/debug"
	"strings"
)

// version is the release version. Release builds set it with
// `-ldflags "-X main.version=v1.2.3"`; otherwise [buildVersion] derives a
// value from the build information embedded by the Go toolchain.
var version = ""

// buildVersion returns the version printed by `envkit --version`.
//
// It prefers the linker-provided version, then the module version recorded by
// `go install <module>@<version>`, and finally "dev" with the short VCS commit
// (plus "-dirty" for a modified working tree) when one is available.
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

// versionFromBuildInfo derives a version string from info as described on
// [buildVersion].
func versionFromBuildInfo(info *debug.BuildInfo) string {
	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	var revision string
	var dirty bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if revision == "" {
		return "dev"
	}
	if len(revision) > 7 {
		revision = revision[:7]
	}
	var b strings.Builder
	b.WriteString("dev (")
	b.WriteString(revision)
	if dirty {
		b.WriteString("-dirty")
	}
	b.WriteString(")")
	return b.String()
}
