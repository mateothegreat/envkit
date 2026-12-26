package envkit

import (
	"context"
	"regexp"
	"strings"
	"sync"
)

// VersionProvider is an optional interface implemented by providers that can
// cheaply resolve the currently installed version of a package (typically via
// a single memoized bulk query per provider or stdlib binary metadata inspection)
// without spawning per-package `--version` subprocesses.
type VersionProvider interface {
	InstalledVersion(ctx context.Context, m *Manager, p Package) string
}

// LatestProvider is an optional interface implemented by providers that can
// cheaply tell the newest available version of an installed package (typically
// from one memoized "outdated" query), so [Manager.Upgrade] can skip the
// upgrade command for packages that are already current.
type LatestProvider interface {
	// LatestVersion returns the newest available version of the installed
	// package p. ok is false when the provider cannot tell, in which case
	// the caller must run the upgrade to find out.
	LatestVersion(ctx context.Context, m *Manager, p Package) (latest string, ok bool)
}

// InstalledVersions resolves currently installed versions for pkgs using fast
// Tier 1 provider lookups ([VersionProvider]) across concurrent workers.
//
// Providers without a [VersionProvider] implementation (such as standalone
// `github` or `curl` binaries) are skipped here so batch screens stay fast;
// callers can resolve those lazily on demand via [Manager.ResolveVersion].
//
// Returns a map from package [Package.Label] to detected version string.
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
// Tier 1 ([VersionProvider]) first and falling back to Tier 2 ([Manager.Inspect]
// binary `--version` probing condensed via [ShortVersion]) when needed.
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

var shortSemverRe = regexp.MustCompile(`(?i)\bv?(\d+\.\d+(?:\.\d+)?(?:-[0-9A-Za-z][0-9A-Za-z.-]*)?)`)

// ShortVersion extracts a compact version number (such as "1.32.0" or
// "0.56.3-rc1") from verbose CLI `--version` output (such as
// "kubectl Client Version: v1.32.0" or "ripgrep 14.1.1 (rev ...)"). If no
// dotted version number is present, it returns the trimmed input capped to 40
// characters.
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
