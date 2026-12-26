package providers

import (
	"context"
	"debug/buildinfo"
	"encoding/json"
	"os/exec"
	"path"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
)

// InstalledVersion returns the installed Homebrew formula or cask version from
// the memoized `brew list --versions` / `brew list --cask --versions` output.
func (BrewProvider) InstalledVersion(ctx context.Context, m *envkit.Manager, p envkit.Package) string {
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

// LatestVersion returns the newest Homebrew version available for the
// installed package p, using one memoized `brew outdated --json=v2` query for
// all packages. A package missing from that list is already current, so its
// installed version is returned. ok is false when the query fails, its output
// cannot be parsed, or p is not installed.
func (b BrewProvider) LatestVersion(ctx context.Context, m *envkit.Manager, p envkit.Package) (string, bool) {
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
func (AsdfProvider) InstalledVersion(ctx context.Context, m *envkit.Manager, p envkit.Package) string {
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
		if ver == "" || strings.HasPrefix(ver, "_") || strings.EqualFold(ver, "no") || strings.EqualFold(ver, "not") {
			return ""
		}
		return ver
	}
	return ""
}

// InstalledVersion returns the installed uv tool version from the memoized
// `uv tool list` output.
func (UvxProvider) InstalledVersion(ctx context.Context, m *envkit.Manager, p envkit.Package) string {
	out, err := m.Memo("uv tool list", func() (string, error) {
		return m.Query(ctx, "uv", "tool", "list")
	})
	if err != nil {
		return ""
	}
	want := normalizePyPkg(pyBasePackage(p.PkgName()))
	for _, line := range strings.Split(out, "\n") {
		if line == "" || strings.HasPrefix(line, "-") || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		f := strings.Fields(line)
		if len(f) >= 2 && normalizePyPkg(f[0]) == want {
			return strings.TrimPrefix(f[1], "v")
		}
	}
	return ""
}

// InstalledVersion returns the installed Python distribution version from the
// memoized `pip3 list --format=freeze` output.
func (PipProvider) InstalledVersion(ctx context.Context, m *envkit.Manager, p envkit.Package) string {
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

// InstalledVersion returns the active MacPorts version from the memoized
// `port installed` output.
func (MacPortsProvider) InstalledVersion(ctx context.Context, m *envkit.Manager, p envkit.Package) string {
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

// InstalledVersion returns the installed Helm plugin version from the memoized
// `helm plugin list` output.
func (HelmProvider) InstalledVersion(ctx context.Context, m *envkit.Manager, p envkit.Package) string {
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

// InstalledVersion returns the globally installed npm package version from the
// memoized `npm list -g --depth=0 --json` output.
func (NpmProvider) InstalledVersion(ctx context.Context, m *envkit.Manager, p envkit.Package) string {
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

// InstalledVersion returns the globally installed pnpm package version from the
// memoized `pnpm list -g --depth=0 --json` output.
func (PnpmProvider) InstalledVersion(ctx context.Context, m *envkit.Manager, p envkit.Package) string {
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

// InstalledVersion inspects the Go binary's embedded module build info via
// stdlib [debug/buildinfo.ReadFile] with zero subprocesses.
func (GoProvider) InstalledVersion(_ context.Context, m *envkit.Manager, p envkit.Package) string {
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

// InstalledVersion returns the checked-out git tag (or short commit hash) for
// saved git checkouts (`save: true`).
func (GitProvider) InstalledVersion(ctx context.Context, m *envkit.Manager, p envkit.Package) string {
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
