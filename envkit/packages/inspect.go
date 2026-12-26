// Live PATH lookup and binary version probing for packages.
//
// Purpose: inspect whether manifest packages resolve on PATH and extract a
// human-readable installed version line directly from each executable.
//
// Value: lets search tables and Tier 2 version fallback report installed
// binary locations and versions for any tool—including standalone curl or
// GitHub binaries without a package-manager registry—without hanging on
// interactive or slow executables.
//
// Impact: backs `envkit packages search` via [Manager.Inspect] and serves as
// the Tier 2 fallback in [Manager.ResolveVersion]. Spawns up to five bounded
// subprocess probes per found binary when invoked on real hosts.

package packages

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// versionProbeTimeout caps each version-detection subprocess at 2 seconds so
// interactive, network-blocked, or hung binaries cannot stall inspection.
const versionProbeTimeout = 2 * time.Second

// InspectResult holds a [Package] paired with its live PATH lookup and
// probed version line returned by [Manager.Inspect].
//
// Role and lifecycle: immutable value snapshot returned per input package.
// Safe to copy and share across goroutines.
//
// Zero value: represents a package whose binary was not found on PATH and has
// no detected version.
//
// Field invariants: when InPath is false, Path and InstalledVersion are always
// empty. When InPath is true, Path is non-empty, while InstalledVersion may
// still be empty if no version probe succeeded or matched a version line.
type InspectResult struct {
	// Package is the manifest entry that was inspected.
	Package Package
	// InPath is true when the package's executable ([Package.BinName]) resolved
	// to a non-empty path via [Manager.LookPath] (or [os/exec.LookPath]).
	InPath bool
	// Path is the resolved filesystem path of the executable on PATH, or empty
	// when InPath is false.
	Path string
	// InstalledVersion is the single best version line extracted from the
	// binary's probe output (ANSI-stripped, whitespace-collapsed, capped to 120
	// bytes), or empty when not on PATH or undetectable.
	InstalledVersion string
}

// Inspect checks whether each package in pkgs resolves on PATH and probes each
// found binary for its version line.
//
// Arguments:
//   - ctx: context propagated to version probe subprocesses; cancelling ctx
//     aborts remaining probes for in-flight binaries (each probe also enforces
//     a 2-second timeout).
//   - pkgs: slice of packages to inspect; empty or nil returns an empty slice.
//
// Returns a slice of [InspectResult] matching len(pkgs) and preserving input
// order. Lookup and probe failures are non-fatal and leave InPath false or
// InstalledVersion empty rather than returning an error.
//
// Constraints: fans out across min([Manager.Workers], len(pkgs)) goroutines
// (defaulting to [DefaultWorkers] when Workers <= 0). Does not consult
// [Provider.Status] or [VersionProvider]; for fast provider-backed version
// lookups, use [Manager.InstalledVersions] or [Manager.ResolveVersion].
//
// Examples:
//
//	results := mgr.Inspect(ctx, matched)
//	for _, r := range results {
//		if r.InPath {
//			fmt.Printf("%s -> %s (%s)\n", r.Package.Label(), r.Path, r.InstalledVersion)
//		}
//	}
func (m *Manager) Inspect(ctx context.Context, pkgs []Package) []InspectResult {
	out := make([]InspectResult, len(pkgs))
	if len(pkgs) == 0 {
		return out
	}
	workers := min(m.workers(), len(pkgs))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				out[i] = m.inspectOne(ctx, pkgs[i])
			}
		}()
	}
	for i := range pkgs {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return out
}

// inspectOne resolves p's executable via m.LookPath (falling back to
// [os/exec.LookPath]) and probes its version when found. Also called directly
// by [Manager.ResolveVersion] for Tier 2 version fallback.
func (m *Manager) inspectOne(ctx context.Context, p Package) InspectResult {
	res := InspectResult{Package: p}
	bin := p.BinName()
	if bin == "" {
		return res
	}
	lp := m.LookPath
	if lp == nil {
		lp = exec.LookPath
	}
	resolved, err := lp(bin)
	if err != nil || resolved == "" {
		return res
	}
	res.InPath = true
	res.Path = resolved
	res.InstalledVersion = m.detectVersion(ctx, resolved)
	return res
}

// Patterns, ordered probe arguments, and error/usage rejection phrases used by
// detectVersion and extractVersionLine to separate real version lines from
// banners and unsupported-flag diagnostics.
var (
	ansiPattern    = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)
	semverPattern  = regexp.MustCompile(`\d+\.\d+`)
	digitPattern   = regexp.MustCompile(`\d`)
	versionProbes  = [][]string{{"--version"}, {"version"}, {"-V"}, {"-version"}, {"-v"}}
	rejectPrefixes = []string{
		"unknown flag",
		"unknown option",
		"unknown command",
		"unknown shorthand",
		"unrecognized option",
		"invalid option",
		"illegal option",
		"usage:",
		"error:",
	}
)

// detectVersion probes binPath sequentially with versionProbes (each bounded
// by versionProbeTimeout) and returns the first plausible version line,
// handling CLIs like kubectl that print "Client Version:" before exiting
// non-zero on server connection failure.
func (m *Manager) detectVersion(ctx context.Context, binPath string) string {
	for _, args := range versionProbes {
		if ctx.Err() != nil {
			return ""
		}
		probeCtx, cancel := context.WithTimeout(ctx, versionProbeTimeout)
		out, err := m.runVersionProbe(probeCtx, binPath, args...)
		cancel()
		if err == nil {
			if v := extractVersionLine(out); v != "" {
				return v
			}
			continue
		}
		// Some CLIs (notably kubectl) print client version to stdout before
		// failing to contact a remote server.
		if len(args) == 1 && args[0] == "version" && strings.Contains(out, "Client Version:") {
			if v := extractVersionLine(out); v != "" {
				return v
			}
		}
	}
	return ""
}

// runVersionProbe executes binPath with args in non-interactive capture mode.
// When [Manager.Runner] is an [ExecRunner] (or nil), it runs
// [os/exec.Cmd.CombinedOutput] directly with stdin closed so tools that print
// versions to stderr (such as ffmpeg or java) are captured without leaking to
// terminal streams; custom [Runner] implementations (test fakes) are called
// through [Runner.Run].
func (m *Manager) runVersionProbe(
	ctx context.Context,
	binPath string,
	args ...string,
) (string, error) {
	if _, ok := m.runner().(ExecRunner); ok {
		cmd := exec.CommandContext(ctx, binPath, args...)
		// Without WaitDelay, a child that inherits the output pipe (for example a
		// version wrapper that spawns a daemon) keeps Wait blocked after the
		// timeout kills the probe, which hangs `packages search` and `list`.
		cmd.WaitDelay = 500 * time.Millisecond
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	return m.runner().Run(ctx, binPath, args...)
}

// extractVersionLine selects the single most informative version line from raw
// probe output while filtering out ANSI escapes, ASCII banners, and usage or
// unknown-flag errors.
//
// Purpose: normalize heterogeneous CLI `--version` outputs into one displayable
// line without maintaining per-tool parsers.
//
// Algorithm:
//  1. Strip ANSI SGR sequences, collapse runs of whitespace per line, and keep
//     at most the first 15 non-empty lines.
//  2. Reject the entire output if the first non-empty line contains any
//     rejectPrefixes phrase (case-insensitive).
//  3. Pass 1: return the first non-rejected line matching `\d+\.\d+` (skipping
//     ASCII banners printed ahead of the version line, such as k9s).
//  4. Pass 2: fall back to the first line containing any digit.
//
// Arguments:
//   - raw: combined stdout/stderr output from a single version probe.
//
// Returns the chosen line capped to 120 bytes (with "..." suffix if truncated),
// or "" when raw is empty, rejected, or contains no digits.
func extractVersionLine(raw string) string {
	cleaned := ansiPattern.ReplaceAllString(raw, "")
	lines := strings.Split(cleaned, "\n")

	var nonEmpty []string
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			continue
		}
		nonEmpty = append(nonEmpty, line)
		if len(nonEmpty) >= 15 {
			break
		}
	}
	if len(nonEmpty) == 0 {
		return ""
	}
	firstLower := strings.ToLower(nonEmpty[0])
	for _, bad := range rejectPrefixes {
		if strings.Contains(firstLower, bad) {
			return ""
		}
	}
	// Prefer a line containing a dotted version number (e.g. 1.2.3) so ASCII
	// banners printed ahead of the version line are skipped.
	for _, line := range nonEmpty {
		lower := strings.ToLower(line)
		rejected := false
		for _, bad := range rejectPrefixes {
			if strings.Contains(lower, bad) {
				rejected = true
				break
			}
		}
		if rejected {
			continue
		}
		if semverPattern.MatchString(line) {
			return capVersionLen(line)
		}
	}
	// Fall back to the first line containing any digit.
	for _, line := range nonEmpty {
		if digitPattern.MatchString(line) {
			return capVersionLen(line)
		}
	}
	return ""
}

func capVersionLen(s string) string {
	const maxLen = 120
	if len(s) > maxLen {
		return s[:maxLen-3] + "..."
	}
	return s
}
