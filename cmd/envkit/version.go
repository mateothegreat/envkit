package main

// version is the CLI release version printed by `envkit --version` / `-v`.
// Rewritten in place by scripts/update-version.sh during `make release`;
// changing its format affects the `envkit {{.Version}}` output template.
const version = "0.18.0"

// buildVersion returns the static release version string embedded in version.
func buildVersion() string {
	return version
}
