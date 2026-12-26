package envkit

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// versionProbeTimeout bounds each version-detection command so interactive or
// slow binaries cannot stall `packages search`.
const versionProbeTimeout = 2 * time.Second

// InspectResult holds a [Package] together with live PATH lookup and detected
// version information returned by [Manager.Inspect].
type InspectResult struct {
	// Package is the manifest entry that was inspected.
	Package Package
	// InPath is true when the package's executable ([Package.BinName]) was
	// resolved on PATH.
	InPath bool
	// Path is the resolved filesystem path of the executable on PATH, or empty
	// when InPath is false.
	Path string
	// InstalledVersion is the detected version string reported by the binary,
	// or empty when the binary is not on PATH or its version could not be
	// determined.
	InstalledVersion string
}

// Inspect checks whether each package in pkgs is available on PATH and probes
// the installed binary for its version string.
//
// Checks run concurrently across a worker pool of size [Manager.Workers]
// (defaulting to [DefaultWorkers]), preserving input order.
//
// Parameters:
//   - ctx: context propagated to version probe subprocesses.
//   - pkgs: packages to inspect.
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

// detectVersion probes binPath with common version flags until one succeeds
// and emits a plausible version line.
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
// When Manager.Runner is an [ExecRunner] (or nil), it captures combined stdout
// and stderr with stdin closed so binaries that print versions to stderr (for
// example ffmpeg or java) are still detected cleanly. Custom [Runner]
// implementations (such as test fakes) are invoked directly.
func (m *Manager) runVersionProbe(ctx context.Context, binPath string, args ...string) (string, error) {
	if _, ok := m.runner().(ExecRunner); ok {
		cmd := exec.CommandContext(ctx, binPath, args...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	return m.runner().Run(ctx, binPath, args...)
}

// extractVersionLine picks the most informative version line from raw command
// output, stripping ANSI color sequences and rejecting usage/error banners.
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
