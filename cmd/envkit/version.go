package main

// version is the release version, automatically updated at build time.
// Use `make release` to bump version, tag, build, and install.
// Updated by: scripts/update-version.sh
const version = "0.17.0"

// buildVersion returns the version printed by `envkit --version`.
func buildVersion() string {
	return version
}
