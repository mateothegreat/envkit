// Tier-1 version detection ([envkit.VersionProvider]) and newest-version
// resolution ([envkit.LatestProvider]) implementations for built-in providers.
//
// Purpose: resolves installed versions in bulk during [envkit.Manager.InstalledVersions],
// [envkit.Manager.ResolveVersion], and [envkit.Manager.Upgrade] without
// spawning per-package `--version` probes.
//
// Value: most methods run one memoized query per provider per [envkit.Manager]
// (reusing the same [envkit.Manager.Memo] keys as Status where possible), while
// [GoProvider.InstalledVersion] inspects Go binary build metadata with zero
// subprocesses.
//
// Impact: [CurlProvider] and [GitHubProvider] intentionally do not implement
// [envkit.VersionProvider], so [envkit.Manager.ResolveVersion] falls back to
// Tier-2 binary `--version` probing for standalone downloads. Every
// InstalledVersion method returns "" (never an error) when the tool is not
// installed or its version cannot be determined.

package providers

import (
	"context"
	"debug/buildinfo"
	"encoding/json"
	"os/exec"
	"path"
	"strings"

	"github.com/mateothegreat/envkit/envkit/packages"
)

// InstalledVersion returns the installed Homebrew formula or cask version for
// p from the memoized `brew list [--cask] --versions` output.
//
// Value: checks p.Cask's list first and falls back to the opposite list
// (`!p.Cask`) so casks declared before `cask: true` existed still report a
// version; when Homebrew lists multiple installed versions on one line,
// returns the rightmost (newest) token.
//
// Impact: shares memo cache keys "brew list --versions" and
// "brew list --cask --versions" with [BrewProvider.Status].
//
// Arguments:
//   - ctx: context controlling cancellation of `brew list`.
//   - m: non-nil manager providing Memo and Query.
//   - p: package entry; path.Base(p.PkgName()) is matched against column 1.
//
// Returns the installed version string, or "" if the query fails or p is not
// installed. Safe for concurrent use via [envkit.Manager.Memo].
//
// Examples:
//
//	ver := (providers.BrewProvider{}).InstalledVersion(ctx, mgr, packages.Package{
//		Name:    "kube-capacity",
//		Package: "robscott/tap/kube-capacity",
//	})
func (BrewProvider) InstalledVersion(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
) string {
	lookup := func(cask bool) string {
		memoKey := "brew list --versions"
		queryArgs := []string{"list", "--versions"}
		if cask {
			memoKey = "brew list --cask --versions"
			queryArgs = []string{"list", "--cask", "--versions"}
		}
		out, err := m.Memo(memoKey, func() (string, error) {
			return m.Query(ctx, "brew", queryArgs...)
		})
		if err != nil {
			return ""
		}
		want := path.Base(p.PkgName())
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 && f[0] == want {
				return f[len(f)-1]
			}
		}
		return ""
	}
	if v := lookup(p.Cask); v != "" {
		return v
	}
	// Fallback to the opposite list (for casks declared before `cask: true` existed).
	return lookup(!p.Cask)
}

// LatestVersion implements [envkit.LatestProvider] by returning the newest
// Homebrew version available for installed package p from a single memoized
// `brew outdated --json=v2` query.
//
// Purpose: lets [envkit.Manager.Upgrade] skip slow serialized `brew upgrade`
// commands for packages that are already current.
//
// Value: searches both `formulae` and `casks` arrays (matching
// path.Base(e.Name) against path.Base(p.PkgName())); when p is absent from
// `brew outdated`, assumes p is already current and returns its
// [BrewProvider.InstalledVersion].
//
// Arguments:
//   - ctx: context controlling cancellation of `brew outdated` / `brew list`.
//   - m: non-nil manager providing Memo and Query.
//   - p: installed package entry to check.
//
// Returns (latest, true) when the newest version is known (either from
// `brew outdated` or from [BrewProvider.InstalledVersion] when up to date), or
// ("", false) when the query fails, JSON decoding fails, or p is not installed.
// Safe for concurrent use via [envkit.Manager.Memo].
//
// Examples:
//
//	if latest, ok := (providers.BrewProvider{}).LatestVersion(ctx, mgr, pkg); ok {
//		fmt.Println("latest:", latest)
//	}
func (b BrewProvider) LatestVersion(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
) (string, bool) {
	out, err := m.Memo("brew outdated --json=v2", func() (string, error) {
		return m.Query(ctx, "brew", "outdated", "--json=v2")
	})
	if err != nil {
		return "", false
	}
	type entry struct {
		Name           string `json:"name"`
		CurrentVersion string `json:"current_version"`
	}
	var payload struct {
		Formulae []entry `json:"formulae"`
		Casks    []entry `json:"casks"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		return "", false
	}
	// brew reports tap formulae by full name ("owner/tap/name") and core
	// formulae by short name, so compare the last path element.
	want := path.Base(p.PkgName())
	for _, list := range [][]entry{payload.Formulae, payload.Casks} {
		for _, e := range list {
			if path.Base(e.Name) == want && e.CurrentVersion != "" {
				return e.CurrentVersion, true
			}
		}
	}
	installed := b.InstalledVersion(ctx, m, p)
	return installed, installed != ""
}

// InstalledVersion returns the active version for p from the memoized
// `asdf current` output.
//
// Arguments:
//   - ctx: context controlling cancellation of `asdf current`.
//   - m: non-nil manager providing Memo and Query.
//   - p: package entry; p.Label() is matched against column 1.
//
// Returns the active version string, or "" if the query fails, p is absent, or
// asdf reports an unset placeholder (starting with "_", or case-insensitively
// equal to "no" or "not"). Safe for concurrent use via [envkit.Manager.Memo].
//
// Examples:
//
//	ver := (providers.AsdfProvider{}).InstalledVersion(ctx, mgr, packages.Package{Name: "golang"})
func (AsdfProvider) InstalledVersion(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
) string {
	out, err := m.Memo("asdf current", func() (string, error) {
		return m.Query(ctx, "asdf", "current")
	})
	if err != nil {
		return ""
	}
	want := p.Label()
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != want {
			continue
		}
		ver := f[1]
		if ver == "" || strings.HasPrefix(ver, "_") || strings.EqualFold(ver, "no") ||
			strings.EqualFold(ver, "not") {
			return ""
		}
		return ver
	}
	return ""
}

// InstalledVersion returns the installed uv tool version for p from the
// memoized `uv tool list` output, stripping any leading "v" prefix.
//
// Impact: shares the memo cache key "uv tool list" with [UvxProvider.Status].
//
// Arguments:
//   - ctx: context controlling cancellation of `uv tool list`.
//   - m: non-nil manager providing Memo and Query.
//   - p: package entry; matched after [pyBasePackage] and [normalizePyPkg].
//
// Returns the version string (without leading "v"), or "" if the query fails
// or p is not listed. Safe for concurrent use via [envkit.Manager.Memo].
//
// Examples:
//
//	ver := (providers.UvxProvider{}).InstalledVersion(ctx, mgr, packages.Package{
//		Name:    "httptap",
//		Package: "httptap[completion]",
//	})
func (UvxProvider) InstalledVersion(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
) string {
	out, err := m.Memo("uv tool list", func() (string, error) {
		return m.Query(ctx, "uv", "tool", "list")
	})
	if err != nil {
		return ""
	}
	want := normalizePyPkg(pyBasePackage(p.PkgName()))
	for _, line := range strings.Split(out, "\n") {
		if line == "" || strings.HasPrefix(line, "-") || strings.HasPrefix(line, " ") ||
			strings.HasPrefix(line, "\t") {
			continue
		}
		f := strings.Fields(line)
		if len(f) >= 2 && normalizePyPkg(f[0]) == want {
			return strings.TrimPrefix(f[1], "v")
		}
	}
	return ""
}

// InstalledVersion returns the installed Python distribution version for p
// from the memoized `pip3 list --format=freeze` output.
//
// Impact: shares the memo cache key "pip3 list --format=freeze" with
// [PipProvider.Status]. Only `name==version` entries yield a version; editable
// (`-e `) and direct-URL (`name @ url`) entries return "".
//
// Arguments:
//   - ctx: context controlling cancellation of `pip3 list`.
//   - m: non-nil manager providing Memo and Query.
//   - p: package entry; matched after [pyBasePackage] and [normalizePyPkg].
//
// Returns the pinned version string, or "" if unavailable. Safe for concurrent
// use via [envkit.Manager.Memo].
//
// Examples:
//
//	ver := (providers.PipProvider{}).InstalledVersion(ctx, mgr, packages.Package{
//		Name:    "pre-commit",
//		Package: "pre_commit",
//	})
func (PipProvider) InstalledVersion(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
) string {
	out, err := m.Memo("pip3 list --format=freeze", func() (string, error) {
		return m.Query(ctx, "pip3", "list", "--format=freeze")
	})
	if err != nil {
		return ""
	}
	want := normalizePyPkg(pyBasePackage(p.PkgName()))
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-e ") {
			continue
		}
		if name, ver, ok := strings.Cut(line, "=="); ok {
			if normalizePyPkg(name) == want {
				return strings.TrimSpace(ver)
			}
		}
	}
	return ""
}

// InstalledVersion returns the active MacPorts version for p from the memoized
// `port installed` output, stripping the leading "@" and any "+variant" suffix.
//
// Impact: shares the memo cache key "port installed" with
// [MacPortsProvider.Status]; inactive ports return "".
//
// Arguments:
//   - ctx: context controlling cancellation of `port installed`.
//   - m: non-nil manager providing Memo and Query.
//   - p: package entry; port name is normalized via [macportsBasePort] and
//     matched case-insensitively.
//
// Returns the active port version (for example "7.1_0"), or "" if not actively
// installed or the query fails. Safe for concurrent use via
// [envkit.Manager.Memo].
//
// Examples:
//
//	ver := (providers.MacPortsProvider{}).InstalledVersion(ctx, mgr, packages.Package{
//		Name:    "ffmpeg",
//		Package: "ffmpeg +gpl2",
//	})
func (MacPortsProvider) InstalledVersion(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
) string {
	out, err := m.Memo("port installed", func() (string, error) {
		return m.Query(ctx, "port", "installed")
	})
	if err != nil {
		return ""
	}
	want := macportsBasePort(p.PkgName())
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.HasPrefix(fields[1], "@") {
			continue
		}
		if strings.EqualFold(fields[0], want) && strings.Contains(line, "(active)") {
			ver := strings.TrimPrefix(fields[1], "@")
			if base, _, ok := strings.Cut(ver, "+"); ok {
				return base
			}
			return ver
		}
	}
	return ""
}

// InstalledVersion returns the installed Helm plugin version for p from the
// memoized `helm plugin list` output.
//
// Impact: shares the memo cache key "helm plugin list" with
// [HelmProvider.Status] and skips the "NAME" header row.
//
// Arguments:
//   - ctx: context controlling cancellation of `helm plugin list`.
//   - m: non-nil manager providing Memo and Query.
//   - p: package entry; p.Label() is matched case-sensitively against column 1.
//
// Returns the column-2 version string, or "" if the query fails or p is absent.
// Safe for concurrent use via [envkit.Manager.Memo].
//
// Examples:
//
//	ver := (providers.HelmProvider{}).InstalledVersion(ctx, mgr, packages.Package{Name: "diff"})
func (HelmProvider) InstalledVersion(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
) string {
	out, err := m.Memo("helm plugin list", func() (string, error) {
		return m.Query(ctx, "helm", "plugin", "list")
	})
	if err != nil {
		return ""
	}
	want := p.Label()
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == want && !strings.EqualFold(f[0], "NAME") {
			return f[1]
		}
	}
	return ""
}

// InstalledVersion returns the globally installed npm package version for p
// from the memoized `npm list -g --depth=0 --json` output.
//
// Arguments:
//   - ctx: context controlling cancellation of `npm list`.
//   - m: non-nil manager providing Memo and Query.
//   - p: package entry; p.PkgName() is looked up in top-level `dependencies`.
//
// Returns the trimmed version string, or "" if the query fails, JSON decoding
// fails, or p is not a top-level global dependency. Safe for concurrent use
// via [envkit.Manager.Memo].
//
// Examples:
//
//	ver := (providers.NpmProvider{}).InstalledVersion(ctx, mgr, packages.Package{
//		Name:    "opencode",
//		Package: "@opencode/cli",
//	})
func (NpmProvider) InstalledVersion(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
) string {
	out, err := m.Memo("npm list -g --depth=0 --json", func() (string, error) {
		return m.Query(ctx, "npm", "list", "-g", "--depth=0", "--json")
	})
	if err != nil || strings.TrimSpace(out) == "" {
		return ""
	}
	var payload struct {
		Dependencies map[string]struct {
			Version string `json:"version"`
		} `json:"dependencies"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		return ""
	}
	if dep, ok := payload.Dependencies[p.PkgName()]; ok {
		return strings.TrimSpace(dep.Version)
	}
	return ""
}

// InstalledVersion returns the globally installed pnpm package version for p
// from the memoized `pnpm list -g --depth=0 --json` output.
//
// Arguments:
//   - ctx: context controlling cancellation of `pnpm list`.
//   - m: non-nil manager providing Memo and Query.
//   - p: package entry; p.PkgName() is searched across each returned JSON entry's
//     top-level `dependencies` map.
//
// Returns the first non-empty trimmed version string found, or "" on query
// failure, decode failure, or miss. Safe for concurrent use via
// [envkit.Manager.Memo].
//
// Examples:
//
//	ver := (providers.PnpmProvider{}).InstalledVersion(ctx, mgr, packages.Package{Name: "vercel"})
func (PnpmProvider) InstalledVersion(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
) string {
	out, err := m.Memo("pnpm list -g --depth=0 --json", func() (string, error) {
		return m.Query(ctx, "pnpm", "list", "-g", "--depth=0", "--json")
	})
	if err != nil || strings.TrimSpace(out) == "" {
		return ""
	}
	var payload []struct {
		Dependencies map[string]struct {
			Version string `json:"version"`
		} `json:"dependencies"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		return ""
	}
	for _, entry := range payload {
		if dep, ok := entry.Dependencies[p.PkgName()]; ok && dep.Version != "" {
			return strings.TrimSpace(dep.Version)
		}
	}
	return ""
}

// InstalledVersion reads the embedded Go module version from p's resolved
// executable using [debug/buildinfo.ReadFile] without spawning any subprocess.
//
// Value: extracts exact module versions in microseconds using the Go standard
// library, avoiding `go version -m` or `--version` subprocess overhead.
//
// Arguments:
//   - ctx: unused; lookup is local filesystem metadata inspection.
//   - m: non-nil manager providing optional LookPath override (defaults to
//     [os/exec.LookPath]).
//   - p: package entry whose p.BinName() is located on PATH.
//
// Returns the main module version with any leading "v" stripped, or "" when
// p.BinName() is empty, not found on PATH, unreadable as a Go binary, or built
// with version "(devel)". Safe for concurrent use.
//
// Examples:
//
//	ver := (providers.GoProvider{}).InstalledVersion(ctx, mgr, packages.Package{
//		Name:       "air",
//		Executable: "air",
//	})
func (GoProvider) InstalledVersion(_ context.Context, m *packages.Manager, p packages.Package) string {
	bin := p.BinName()
	if bin == "" {
		return ""
	}
	lp := m.LookPath
	if lp == nil {
		lp = exec.LookPath
	}
	resolved, err := lp(bin)
	if err != nil || resolved == "" {
		return ""
	}
	bi, err := buildinfo.ReadFile(resolved)
	if err != nil || bi == nil {
		return ""
	}
	v := strings.TrimSpace(bi.Main.Version)
	if v == "" || v == "(devel)" {
		return ""
	}
	return strings.TrimPrefix(v, "v")
}

// InstalledVersion returns the checked-out git tag (or abbreviated commit hash)
// for a saved git repository (`p.Save == true`) via
// `git -C <dest> describe --tags --always --abbrev=0`, stripping any leading
// "v" prefix.
//
// Arguments:
//   - ctx: context controlling cancellation of `git describe`.
//   - m: non-nil manager providing InstallPath and Query.
//   - p: package entry; returns "" immediately when p.Save is false.
//
// Returns the tag or commit string without a leading "v", or "" when p is
// unsaved, [gitTargetDir] fails, or `git describe` fails. Runs one unmemoized
// `git` subprocess per saved package.
//
// Examples:
//
//	ver := (providers.GitProvider{}).InstalledVersion(ctx, mgr, packages.Package{
//		Name:   "fzf-tab",
//		Target: "~/.zsh/fzf-tab",
//		Save:   true,
//	})
func (GitProvider) InstalledVersion(
	ctx context.Context,
	m *packages.Manager,
	p packages.Package,
) string {
	if !p.Save {
		return ""
	}
	dest, err := gitTargetDir(m, p)
	if err != nil {
		return ""
	}
	out, err := m.Query(ctx, "git", "-C", dest, "describe", "--tags", "--always", "--abbrev=0")
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(out), "v")
}
