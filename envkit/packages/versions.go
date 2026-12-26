// Two-tier version detection and upgrade short-circuiting for envkit.
//
// Purpose: resolve installed and latest package versions quickly in batch views
// while still supporting standalone binaries that have no package-manager
// registry.
//
// Value: batch screens (`packages list`, `packages browse`) pay at most one
// memoized bulk query per provider (Tier 1 via [VersionProvider]) instead of
// spawning a `--version` subprocess per tool, while single-package detail views
// and [Manager.Upgrade] fall back to binary probing (Tier 2 via
// [Manager.ResolveVersion] and [ShortVersion]).
//
// Impact: drives version columns in `packages list` and `packages browse`,
// before/after version reporting and skip optimization in [Manager.Upgrade],
// and all 10 built-in [VersionProvider] implementations in `envkit/providers`.

package packages

import (
	"context"
	"regexp"
	"strings"
	"sync"
)

// VersionProvider is an optional interface implemented by a [Provider] that
// can cheaply resolve the currently installed version of a package (Tier 1).
//
// Why it exists: spawning per-binary `--version` subprocesses scales poorly
// across dozens of packages, whereas package managers such as Homebrew, asdf,
// npm, pip, and Go build info can answer for an entire manifest in one
// memoized query or zero subprocesses.
//
// Constraints: implementations are invoked concurrently by
// [Manager.InstalledVersions] and should use [Manager.Memo] for bulk queries
// and [Manager.Query] so output never streams to the terminal.
type VersionProvider interface {
	// InstalledVersion returns the trimmed installed version of p, or "" when
	// p is not installed or its version cannot be determined.
	InstalledVersion(ctx context.Context, m *Manager, p Package) string
}

// LatestProvider is an optional interface implemented by a [Provider] that can
// cheaply determine the newest available version of an installed package.
//
// Purpose: lets [Manager.Upgrade] detect already-current packages up front and
// skip slow, serialized upgrade commands (such as `brew upgrade`).
//
// Value: cuts upgrade time dramatically on manifests where most packages are
// already up to date while still reporting [StatusAlreadyLatest].
//
// Impact: currently implemented by BrewProvider via one memoized
// `brew outdated --json=v2` query; providers that do not implement
// LatestProvider always run [Provider.Upgrade].
type LatestProvider interface {
	// LatestVersion returns the newest available version of installed package p.
	// When ok is false (for example on query failure, parse error, or when p is
	// not installed), [Manager.Upgrade] proceeds to run [Provider.Upgrade].
	LatestVersion(ctx context.Context, m *Manager, p Package) (latest string, ok bool)
}

// InstalledVersions resolves currently installed versions for pkgs using fast
// Tier 1 [VersionProvider] lookups across a concurrent worker pool.
//
// Purpose: populate version columns for batch listings (`packages list` and
// `packages browse`) without spawning slow per-binary `--version` probes.
//
// Value: shares memoized provider queries across workers and reports progress
// to [Manager.OnStatusProgress] while skipping providers without a
// [VersionProvider] implementation (such as curl and github).
//
// Impact: callers needing versions for standalone binaries must resolve them
// lazily with [Manager.ResolveVersion]. Emits `"start"` and `"done"`
// [ProgressEvent] callbacks to [Manager.OnStatusProgress] (with empty Status)
// serialized under logMu.
//
// Arguments:
//   - ctx: context propagated to each [VersionProvider.InstalledVersion] call.
//   - pkgs: slice of packages to query; empty or nil returns an empty non-nil
//     map without spawning workers.
//
// Returns a non-nil map from [Package.Label] to trimmed non-empty version
// string. Packages with unknown/empty providers, providers not implementing
// [VersionProvider], or empty version results are omitted. If pkgs contains
// duplicate labels with non-empty versions, later entries overwrite earlier
// ones.
//
// Constraints: runs up to min([Manager.Workers], len(pkgs)) concurrent workers
// (defaulting to [DefaultWorkers]). Safe for concurrent provider memoization
// via [Manager.Memo].
//
// Examples:
//
//	versions := mgr.InstalledVersions(ctx, installedPkgs)
//	for _, p := range installedPkgs {
//		fmt.Printf("%s: %s\n", p.Label(), versions[p.Label()])
//	}
func (m *Manager) InstalledVersions(ctx context.Context, pkgs []Package) map[string]string {
	out := make(map[string]string, len(pkgs))
	if len(pkgs) == 0 {
		return out
	}

	type item struct {
		label string
		ver   string
	}
	results := make([]item, len(pkgs))

	workers := min(m.workers(), len(pkgs))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				p := pkgs[i]
				m.logMu.Lock()
				if m.OnStatusProgress != nil {
					m.OnStatusProgress(ProgressEvent{Phase: "start", Package: p})
				}
				m.logMu.Unlock()

				prov, err := m.provider(p)
				if err != nil {
					m.logMu.Lock()
					if m.OnStatusProgress != nil {
						m.OnStatusProgress(ProgressEvent{Phase: "done", Package: p})
					}
					m.logMu.Unlock()
					continue
				}
				vp, ok := prov.(VersionProvider)
				if !ok {
					m.logMu.Lock()
					if m.OnStatusProgress != nil {
						m.OnStatusProgress(ProgressEvent{Phase: "done", Package: p})
					}
					m.logMu.Unlock()
					continue
				}
				if v := strings.TrimSpace(vp.InstalledVersion(ctx, m, p)); v != "" {
					results[i] = item{label: p.Label(), ver: v}
				}
				m.logMu.Lock()
				if m.OnStatusProgress != nil {
					m.OnStatusProgress(ProgressEvent{Phase: "done", Package: p})
				}
				m.logMu.Unlock()
			}
		}()
	}
	for i := range pkgs {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	for _, r := range results {
		if r.label != "" && r.ver != "" {
			out[r.label] = r.ver
		}
	}
	return out
}

// ResolveVersion determines the installed version of a single package p using
// Tier 1 ([VersionProvider]) first and falling back to Tier 2 (binary PATH
// lookup and `--version` probing condensed via [ShortVersion]) when needed.
//
// Purpose: give single-package flows a best-effort compact version string even
// when p's provider does not implement [VersionProvider] or returns empty.
//
// Value: callers get fast provider metadata when available and automatic
// `--version` fallback for curl, GitHub, and ad-hoc binaries through one call.
//
// Impact: invoked before and after each [Provider.Upgrade] in [Manager.Upgrade]
// and lazily by `packages browse` detail panels. Tier 2 fallback spawns up to
// five 2-second-bounded subprocesses when the binary is on PATH.
//
// Arguments:
//   - ctx: context propagated to [VersionProvider.InstalledVersion] and Tier 2
//     version probes.
//   - p: package entry whose installed version is resolved.
//
// Returns a compact version string, or "" when neither Tier 1 nor Tier 2 can
// determine a version.
//
// Examples:
//
//	before := mgr.ResolveVersion(ctx, pkg)
func (m *Manager) ResolveVersion(ctx context.Context, p Package) string {
	if prov, err := m.provider(p); err == nil {
		if vp, ok := prov.(VersionProvider); ok {
			if v := strings.TrimSpace(vp.InstalledVersion(ctx, m, p)); v != "" {
				return v
			}
		}
	}
	res := m.inspectOne(ctx, p)
	if res.InstalledVersion == "" {
		return ""
	}
	return ShortVersion(res.InstalledVersion)
}

// shortSemverRe matches the first dotted major.minor[.patch][-prerelease]
// token with an optional leading "v"/"V", dropping build metadata ("+...").
var shortSemverRe = regexp.MustCompile(
	`(?i)\bv?(\d+\.\d+(?:\.\d+)?(?:-[0-9A-Za-z][0-9A-Za-z.-]*)?)`,
)

// ShortVersion extracts a compact version token from verbose CLI `--version`
// output for narrow table cells and upgrade diffs.
//
// Purpose: normalize noisy probe lines (such as "ripgrep 14.1.1 (rev ...)" or
// "Client Version: v1.32.0") into short comparable strings ("14.1.1", "1.32.0").
//
// Value: ensures [Manager.Upgrade] before/after comparisons and TUI badges
// stay consistent across tools with different version banner formats.
//
// Impact: called by [Manager.ResolveVersion] on Tier 2 probe results. Strips
// any leading "v"/"V" and ignores semver build metadata ("+...").
//
// Arguments:
//   - raw: raw or single-line version output from a binary probe.
//
// Returns "" when trimmed raw is empty; the first `major.minor[.patch][-pre]`
// match without a leading "v"/"V"; or trimmed raw truncated to 40 bytes with a
// "..." suffix when no dotted version number appears. Safe for concurrent use.
//
// Examples:
//
//	envkit.ShortVersion("ripgrep 14.1.1 (rev 4649aa9707)") // "14.1.1"
//	envkit.ShortVersion("Client Version: v1.32.0")         // "1.32.0"
//	envkit.ShortVersion("fzf 0.56.3-rc1 (brew)")           // "0.56.3-rc1"
func ShortVersion(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if m := shortSemverRe.FindStringSubmatch(s); len(m) >= 2 {
		return m[1]
	}
	if len(s) > 40 {
		return s[:37] + "..."
	}
	return s
}
