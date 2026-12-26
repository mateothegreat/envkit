package providers

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/mateothegreat/envkit/envkit"
)

var (
	// githubAPIBase is the GitHub REST API origin; overridden in tests.
	githubAPIBase = "https://api.github.com"
	// githubHTTPClient performs GitHub API and asset download requests; overridden in tests.
	githubHTTPClient = &http.Client{Timeout: 2 * time.Minute}
)

// GitHubProvider installs prebuilt release binaries from GitHub Releases.
//
// For each package, it queries all releases of the repository via the GitHub
// API (`/repos/<owner>/<repo>/releases`), selects either the newest non-draft
// stable release (when version is empty or "latest") or the matching pinned
// tag, picks the release asset matching runtime.GOOS and runtime.GOARCH,
// extracts the executable (supporting .tar.gz, .tgz, .zip, or raw binaries),
// and installs it into [binDir] (p.Target, Manager.InstallPath, or ~/.local/bin).
//
// Because each download writes an independent file, GitHubProvider runs
// concurrently across [envkit.Manager.Workers].
type GitHubProvider struct{}

// githubRelease models the subset of a GitHub Releases API item needed to
// select a release, display release metadata, and locate downloadable assets.
type githubRelease struct {
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	HTMLURL     string        `json:"html_url"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	PublishedAt time.Time     `json:"published_at"`
	CreatedAt   time.Time     `json:"created_at"`
	Assets      []githubAsset `json:"assets"`
}

// githubAsset represents one downloadable file attached to a [githubRelease].
type githubAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// CheckURL validates that p identifies a GitHub repository ("owner/repo") via
// p.URL (or p.Package when p.URL is empty). Accepted forms include
// "https://github.com/owner/repo", "https://github.com/owner/repo.git",
// "github.com/owner/repo", and "owner/repo".
//
// Parameters:
//   - p: package entry being validated.
func (GitHubProvider) CheckURL(p envkit.Package) error {
	if _, _, err := githubRepo(p); err != nil {
		return err
	}
	return nil
}

// Install fetches the repository's releases, resolves the target release
// (latest stable when version is empty or "latest", or the pinned tag), picks
// the matching OS/arch asset, downloads it, and installs the binary into
// [binDir] with mode 0755.
//
// In dry-run mode, release resolution still runs (read-only) and the planned
// download is logged via [envkit.Manager.Logf] without modifying the filesystem.
//
// Parameters:
//   - ctx: context controlling API and download cancellation.
//   - m: manager providing DryRun, InstallPath, and Logf.
//   - p: package entry specifying the repository, version, executable, and optional target.
func (GitHubProvider) Install(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	owner, repo, err := githubRepo(p)
	if err != nil {
		return err
	}
	releases, err := fetchGitHubReleases(ctx, owner, repo)
	if err != nil {
		return err
	}
	rel, err := selectGitHubRelease(releases, p.VersionOrLatest())
	if err != nil {
		return err
	}
	asset, err := selectGitHubAsset(rel.Assets, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return fmt.Errorf("release %s: %w", rel.TagName, err)
	}
	dir, err := binDir(m, p)
	if err != nil {
		return err
	}
	bin := filepath.Join(dir, p.BinName())
	m.Infof("%s", formatGitHubReleaseInfo(owner, repo, rel, asset, bin))
	m.Logf("    download %s (%s) -> %s", asset.BrowserDownloadURL, rel.TagName, bin)
	if m.DryRun {
		return nil
	}
	data, err := downloadBytes(ctx, asset.BrowserDownloadURL)
	if err != nil {
		return err
	}
	binary, err := extractBinary(asset.Name, data, p.BinName())
	if err != nil {
		return fmt.Errorf("extract %s: %w", asset.Name, err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".envkit-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(binary); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		return err
	}
	return os.Rename(tmpName, bin)
}

// Upgrade re-runs [GitHubProvider.Install], replacing the installed binary
// with the latest (or pinned) release asset.
//
// Parameters:
//   - ctx: context controlling API and download cancellation.
//   - m: manager used for installation.
//   - p: package entry to upgrade.
func (g GitHubProvider) Upgrade(ctx context.Context, m *envkit.Manager, p envkit.Package) error {
	return g.Install(ctx, m, p)
}

// Uninstall removes `<binDir>/<p.BinName()>` from disk via [removeBinary].
// Returns an error if the file is not present at the expected target path.
//
// Parameters:
//   - ctx: unused; file removal is local.
//   - m: manager providing InstallPath, DryRun, and Logf.
//   - p: package entry to remove.
func (GitHubProvider) Uninstall(_ context.Context, m *envkit.Manager, p envkit.Package) error {
	dir, err := binDir(m, p)
	if err != nil {
		return err
	}
	return removeBinary(m, dir, p.BinName())
}

// Status reports whether `<binDir>/<p.BinName()>` exists on disk.
//
// Parameters:
//   - ctx: unused; status is a local os.Stat call.
//   - m: manager providing InstallPath.
//   - p: package entry to inspect.
func (GitHubProvider) Status(_ context.Context, m *envkit.Manager, p envkit.Package) (bool, error) {
	dir, err := binDir(m, p)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(filepath.Join(dir, p.BinName()))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// githubRepo extracts the GitHub owner and repository name from p.URL (or
// p.Package when p.URL is empty).
//
// Parameters:
//   - p: package entry containing a GitHub repository reference.
//
// Returns owner, repo, or an error if neither field contains a valid
// "owner/repo" specification.
func githubRepo(p envkit.Package) (string, string, error) {
	raw := strings.TrimSpace(p.URL)
	if raw == "" {
		raw = strings.TrimSpace(p.Package)
	}
	if raw == "" {
		return "", "", errors.New("github provider requires url (e.g. https://github.com/owner/repo or owner/repo)")
	}
	s := strings.TrimPrefix(raw, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "github.com/")
	s = strings.TrimSuffix(strings.Trim(s, "/"), ".git")
	parts := strings.Split(s, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("invalid github repo %q (want owner/repo or https://github.com/owner/repo)", raw)
	}
	return parts[0], parts[1], nil
}

// fetchGitHubReleases lists releases for owner/repo from the GitHub REST API,
// requesting up to 100 entries per page. When GITHUB_TOKEN or GH_TOKEN is set
// in the environment, it is sent as a Bearer token to raise API rate limits.
//
// Parameters:
//   - ctx: context controlling request cancellation.
//   - owner: GitHub user or organization name.
//   - repo: GitHub repository name.
func fetchGitHubReleases(ctx context.Context, owner, repo string) ([]githubRelease, error) {
	url := fmt.Sprintf("%s/repos/%s/%s/releases?per_page=100", strings.TrimRight(githubAPIBase, "/"), owner, repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "envkit")
	if tok := githubToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := githubHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch github releases %s/%s: %w", owner, repo, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("github releases %s/%s: HTTP %d: %s", owner, repo, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var releases []githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, fmt.Errorf("decode github releases %s/%s: %w", owner, repo, err)
	}
	return releases, nil
}

// githubToken returns the first non-empty token from GITHUB_TOKEN or GH_TOKEN.
func githubToken() string {
	if t := os.Getenv("GITHUB_TOKEN"); t != "" {
		return t
	}
	return os.Getenv("GH_TOKEN")
}

// selectGitHubRelease picks the release matching version from releases.
//
// When version is "" or "latest", it inspects all non-draft releases and
// returns the most recently published stable (non-prerelease) release; if a
// repository has only prereleases, it falls back to the newest non-draft
// prerelease. When version is pinned, it matches tag_name with or without a
// leading "v".
//
// Parameters:
//   - releases: list of releases returned by [fetchGitHubReleases].
//   - version: desired version string ("", "latest", or a tag/version pin).
func selectGitHubRelease(releases []githubRelease, version string) (githubRelease, error) {
	if version == "" || version == "latest" {
		var bestStable, bestAny *githubRelease
		for i := range releases {
			r := &releases[i]
			if r.Draft {
				continue
			}
			if bestAny == nil || releaseTime(*r).After(releaseTime(*bestAny)) {
				bestAny = r
			}
			if !r.Prerelease && (bestStable == nil || releaseTime(*r).After(releaseTime(*bestStable))) {
				bestStable = r
			}
		}
		if bestStable != nil {
			return *bestStable, nil
		}
		if bestAny != nil {
			return *bestAny, nil
		}
		return githubRelease{}, errors.New("no published github releases found")
	}

	want := strings.TrimPrefix(version, "v")
	for _, r := range releases {
		if r.Draft {
			continue
		}
		if r.TagName == version || strings.TrimPrefix(r.TagName, "v") == want {
			return r, nil
		}
	}
	return githubRelease{}, fmt.Errorf("github release %q not found", version)
}

// releaseTime returns r.PublishedAt when set, falling back to r.CreatedAt.
func releaseTime(r githubRelease) time.Time {
	if !r.PublishedAt.IsZero() {
		return r.PublishedAt
	}
	return r.CreatedAt
}

// formatGitHubReleaseInfo builds a concise multi-line summary of the resolved
// GitHub release and chosen asset for display during installation.
func formatGitHubReleaseInfo(owner, repo string, rel githubRelease, asset githubAsset, dest string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "github release %s/%s %s", owner, repo, rel.TagName)
	if name := strings.TrimSpace(rel.Name); name != "" && name != rel.TagName {
		fmt.Fprintf(&b, " (%s)", name)
	}
	if rel.Prerelease {
		b.WriteString(" [prerelease]")
	}
	if ts := releaseTime(rel); !ts.IsZero() {
		fmt.Fprintf(&b, "\n  published: %s", ts.UTC().Format("2006-01-02"))
	}
	if rel.HTMLURL != "" {
		fmt.Fprintf(&b, "\n  url:       %s", rel.HTMLURL)
	}
	fmt.Fprintf(&b, "\n  asset:     %s", asset.Name)
	if asset.Size > 0 {
		fmt.Fprintf(&b, " (%s)", formatByteSize(asset.Size))
	}
	fmt.Fprintf(&b, " -> %s", dest)
	return b.String()
}

func formatByteSize(n int64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n >= gb:
		return fmt.Sprintf("%.1f GB", float64(n)/float64(gb))
	case n >= mb:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(mb))
	case n >= kb:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(kb))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// selectGitHubAsset chooses the release asset best matching goos and goarch,
// ignoring non-binary artifacts (checksums, signatures, packages, docs).
//
// Parameters:
//   - assets: candidate assets attached to a release.
//   - goos: target operating system (for example runtime.GOOS).
//   - goarch: target CPU architecture (for example runtime.GOARCH).
func selectGitHubAsset(assets []githubAsset, goos, goarch string) (githubAsset, error) {
	osTerms := osAliases(goos)
	archTerms := archAliases(goarch)

	var best *githubAsset
	bestScore := -1
	for i := range assets {
		name := strings.ToLower(assets[i].Name)
		if isIgnoredAsset(name) {
			continue
		}
		if !containsAny(name, osTerms) || !containsAny(name, archTerms) {
			continue
		}
		score := 0
		switch {
		case strings.HasSuffix(name, ".tar.gz"), strings.HasSuffix(name, ".tgz"):
			score = 3
		case strings.HasSuffix(name, ".zip"):
			score = 2
		case !strings.Contains(path.Base(name), "."):
			score = 1
		}
		if score > bestScore {
			bestScore = score
			best = &assets[i]
		}
	}
	if best == nil {
		return githubAsset{}, fmt.Errorf("no release asset matching %s/%s", goos, goarch)
	}
	return *best, nil
}

// osAliases returns lowercase filename substrings commonly used in GitHub
// release assets to identify goos.
func osAliases(goos string) []string {
	switch goos {
	case "darwin":
		return []string{"darwin", "macos", "osx", "apple-darwin"}
	case "linux":
		return []string{"linux"}
	case "windows":
		return []string{"windows", "win64", "win32"}
	default:
		return []string{goos}
	}
}

// archAliases returns lowercase filename substrings commonly used in GitHub
// release assets to identify goarch.
func archAliases(goarch string) []string {
	switch goarch {
	case "arm64":
		return []string{"arm64", "aarch64"}
	case "amd64":
		return []string{"amd64", "x86_64", "x64"}
	case "386":
		return []string{"386", "i386", "x86"}
	default:
		return []string{goarch}
	}
}

// isIgnoredAsset reports whether a lowercase asset filename is a checksum,
// signature, metadata, or OS installer package rather than an extractable
// binary archive or raw executable.
func isIgnoredAsset(name string) bool {
	for _, suf := range []string{
		".sha256", ".sha512", ".md5", ".sig", ".asc", ".pem",
		".txt", ".json", ".sbom", ".deb", ".rpm", ".apk",
		".msi", ".pkg", ".dmg", ".tar.xz", ".tar.bz2", ".zst",
	} {
		if strings.HasSuffix(name, suf) {
			return true
		}
	}
	return strings.Contains(name, "checksum") || strings.Contains(name, "sha256sum")
}

// containsAny reports whether s contains at least one substring from terms.
func containsAny(s string, terms []string) bool {
	for _, t := range terms {
		if strings.Contains(s, t) {
			return true
		}
	}
	return false
}

// downloadBytes fetches rawURL via githubHTTPClient and returns its body bytes.
//
// Parameters:
//   - ctx: context controlling request cancellation.
//   - rawURL: direct asset download URL.
func downloadBytes(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "envkit")
	if tok := githubToken(); tok != "" && strings.Contains(rawURL, "api.github.com") {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := githubHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %d", rawURL, resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// extractBinary unpacks the executable named binName from a downloaded asset.
// It supports .tar.gz / .tgz archives, .zip archives, and raw executables
// (returned as-is when assetName has no recognized archive extension).
//
// Parameters:
//   - assetName: filename of the downloaded release asset.
//   - data: raw bytes of the downloaded asset.
//   - binName: expected executable base name (for example "fzf").
func extractBinary(assetName string, data []byte, binName string) ([]byte, error) {
	lower := strings.ToLower(assetName)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return extractFromTarGz(data, binName)
	case strings.HasSuffix(lower, ".zip"):
		return extractFromZip(data, binName)
	default:
		return data, nil
	}
}

// extractFromTarGz reads a gzipped tar archive and returns the contents of the
// file matching binName (or binName+".exe"), falling back to the sole regular
// file when the archive contains only one file.
func extractFromTarGz(data []byte, binName string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var fallback []byte
	fileCount := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := path.Base(hdr.Name)
		if base == binName || base == binName+".exe" {
			return io.ReadAll(tr)
		}
		fileCount++
		if fileCount == 1 {
			fallback, err = io.ReadAll(tr)
			if err != nil {
				return nil, err
			}
		} else {
			fallback = nil
		}
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, fmt.Errorf("binary %q not found in tar.gz archive", binName)
}

// extractFromZip reads a zip archive and returns the contents of the entry
// matching binName (or binName+".exe"), falling back to the sole non-directory
// entry when the archive contains only one file.
func extractFromZip(data []byte, binName string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	var fallback *zip.File
	fileCount := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := path.Base(f.Name)
		if base == binName || base == binName+".exe" {
			return readZipFile(f)
		}
		fileCount++
		if fileCount == 1 {
			fallback = f
		} else {
			fallback = nil
		}
	}
	if fallback != nil {
		return readZipFile(fallback)
	}
	return nil, fmt.Errorf("binary %q not found in zip archive", binName)
}

// readZipFile opens f and returns all of its decompressed bytes.
func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}
