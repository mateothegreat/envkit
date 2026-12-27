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

	"github.com/mateothegreat/envkit/envkit/packages"
)

var (
	// githubAPIBase is the GitHub REST API origin used by
	// [fetchGitHubReleases]; tests override it with an httptest server URL.
	githubAPIBase = "https://api.github.com"
	// githubHTTPClient performs GitHub API and asset download requests with a
	// 2-minute overall timeout; tests override it alongside githubAPIBase.
	githubHTTPClient = &http.Client{Timeout: 2 * time.Minute}
)

// GitHubProvider installs prebuilt release binaries from GitHub Releases
// without shelling out to `gh` or `curl`.
//
// Purpose: resolves releases from `/repos/<owner>/<repo>/releases`, picks the
// archive or raw executable matching [runtime.GOOS] and [runtime.GOARCH],
// unpacks `.tar.gz`/`.tgz`/`.zip` assets in memory, and atomically installs
// the binary into [binDir] (p.Target, [envkit.Manager.InstallPath], or
// "~/.local/bin").
//
// Value: automates OS/arch asset matching, draft/prerelease filtering,
// archive extraction, and atomic temp-file-plus-rename replacement; honors
// `GITHUB_TOKEN` or `GH_TOKEN` to raise GitHub API rate limits.
//
// Impact: implements [envkit.Provider] and [envkit.URLChecker]; does not
// implement [envkit.SerialProvider] (runs concurrently across
// [envkit.Manager.Workers]) or [envkit.VersionProvider]. Only the first 100
// releases returned by the API are inspected, full asset payloads are buffered
// in memory during extraction, and p.Sudo is not applied.
//
// The zero value is ready to use and safe for concurrent calls (assuming
// tests are not mutating [githubAPIBase] or [githubHTTPClient]).
//
// Examples:
//
//	gh := providers.GitHubProvider{}
//	err := gh.Install(ctx, mgr, packages.Package{
//		Name:       "fzf",
//		Executable: "fzf",
//		Provider:   "github",
//		URL:        "https://github.com/junegunn/fzf",
//		Version:    "latest",
//	})
type GitHubProvider struct{}

// githubRelease decodes the fields of a GitHub Releases API object needed for
// release selection, display formatting, and asset lookup.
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

// githubAsset decodes one downloadable asset attached to a [githubRelease].
type githubAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// CheckURL validates that p identifies a GitHub repository ("owner/repo") via
// p.URL, or via p.Package when p.URL is empty.
//
// Arguments:
//   - p: package entry being validated. Accepted forms include
//     "https://github.com/owner/repo", "https://github.com/owner/repo.git",
//     "github.com/owner/repo", and "owner/repo".
//
// Returns nil when an owner and repository can be parsed via [githubRepo], or
// a descriptive error otherwise.
//
// Examples:
//
//	err := (providers.GitHubProvider{}).CheckURL(packages.Package{
//		URL: "https://github.com/junegunn/fzf",
//	})
func (GitHubProvider) CheckURL(p packages.Package) error {
	if _, _, err := githubRepo(p); err != nil {
		return err
	}
	return nil
}

// Install resolves the target GitHub release for p, downloads the matching
// OS/arch asset, extracts p.BinName(), and atomically installs it into
// [binDir] with mode 0755.
//
// Impact: performs live HTTP requests to the GitHub Releases API even when
// m.DryRun is true so the resolved tag and asset URL can be emitted via
// m.Infof and m.Logf; skips downloading and filesystem writes in dry-run mode.
// On real installs, buffers the full asset in memory, writes a temp file in
// [binDir], sets mode 0755, and atomically replaces `<binDir>/<p.BinName()>`
// via [os.Rename]. Does not apply p.Sudo.
//
// Arguments:
//   - ctx: context controlling HTTP API and asset download cancellation.
//   - m: non-nil manager providing DryRun, InstallPath, Infof, and Logf.
//   - p: package entry specifying the repo (URL or Package), optional Version
//     (""/"latest" or tag with/without leading "v"), Executable, and optional
//     Target.
//
// Returns any error from repository parsing, API fetch (including non-200 HTTP
// responses or rate limits), release/asset matching, download, archive
// extraction, or atomic file installation.
//
// Examples:
//
//	err := (providers.GitHubProvider{}).Install(ctx, mgr, packages.Package{
//		Name:       "fzf",
//		Executable: "fzf",
//		URL:        "https://github.com/junegunn/fzf",
//		Version:    "0.60.0",
//	})
func (GitHubProvider) Install(ctx context.Context, m *packages.Manager, p packages.Package) error {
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

// Upgrade re-runs [GitHubProvider.Install], atomically replacing the installed
// binary with the latest (or pinned) release asset.
//
// Arguments:
//   - ctx: context controlling API and download cancellation.
//   - m: non-nil manager used for installation.
//   - p: package entry to upgrade.
//
// Returns any error produced by [GitHubProvider.Install].
//
// Examples:
//
//	err := (providers.GitHubProvider{}).Upgrade(ctx, mgr, pkg)
func (g GitHubProvider) Upgrade(ctx context.Context, m *packages.Manager, p packages.Package) error {
	return g.Install(ctx, m, p)
}

// Uninstall deletes `<binDir>/<p.BinName()>` from disk via [removeBinary].
//
// Impact: deletes the local binary without sudo elevation; fails if the file
// does not exist at the resolved [binDir] path.
//
// Arguments:
//   - ctx: unused; file removal is local.
//   - m: non-nil manager providing InstallPath, DryRun, and Logf.
//   - p: package entry to remove.
//
// Returns nil on removal or dry run, or an error from [binDir] or
// [removeBinary].
//
// Examples:
//
//	err := (providers.GitHubProvider{}).Uninstall(ctx, mgr, packages.Package{
//		Name:       "fzf",
//		Executable: "fzf",
//	})
func (GitHubProvider) Uninstall(_ context.Context, m *packages.Manager, p packages.Package) error {
	dir, err := binDir(m, p)
	if err != nil {
		return err
	}
	return removeBinary(m, dir, p.BinName())
}

// Status reports whether `<binDir>/<p.BinName()>` exists on disk via [os.Stat].
//
// Arguments:
//   - ctx: unused; status is a local filesystem stat.
//   - m: non-nil manager providing InstallPath.
//   - p: package entry to inspect; p.Target overrides m.InstallPath.
//
// Returns (true, nil) if present, (false, nil) if absent, or (false, err) on
// other [binDir] or [os.Stat] errors.
//
// Examples:
//
//	ok, err := (providers.GitHubProvider{}).Status(ctx, mgr, packages.Package{
//		Name:       "fzf",
//		Executable: "fzf",
//	})
func (GitHubProvider) Status(_ context.Context, m *packages.Manager, p packages.Package) (bool, error) {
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

// githubRepo extracts owner and repo from p.URL (falling back to p.Package)
// by stripping optional "http(s)://", "github.com/", surrounding slashes, and
// a trailing ".git" suffix, returning the first two path segments.
func githubRepo(p packages.Package) (string, string, error) {
	raw := strings.TrimSpace(p.URL)
	if raw == "" {
		raw = strings.TrimSpace(p.Package)
	}
	if raw == "" {
		return "", "", errors.New(
			"github provider requires url (e.g. https://github.com/owner/repo or owner/repo)",
		)
	}
	s := strings.TrimPrefix(raw, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "github.com/")
	s = strings.TrimSuffix(strings.Trim(s, "/"), ".git")
	parts := strings.Split(s, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf(
			"invalid github repo %q (want owner/repo or https://github.com/owner/repo)",
			raw,
		)
	}
	return parts[0], parts[1], nil
}

// fetchGitHubReleases queries the GitHub REST API for up to 100 releases of
// owner/repo on page 1, authenticating with Bearer [githubToken] when set.
//
// Impact: performs a single HTTP GET without pagination, so pinned tags older
// than the newest 100 releases are not returned. Non-200 responses include up
// to 512 bytes of the response body in the returned error.
//
// Arguments:
//   - ctx: context controlling request cancellation.
//   - owner: non-empty GitHub user or organization name.
//   - repo: non-empty GitHub repository name.
//
// Returns the decoded slice of [githubRelease] items (possibly empty) or an
// error on request creation, transport failure, non-200 status, or JSON decode
// failure.
func fetchGitHubReleases(ctx context.Context, owner, repo string) ([]githubRelease, error) {
	url := fmt.Sprintf(
		"%s/repos/%s/%s/releases?per_page=100",
		strings.TrimRight(githubAPIBase, "/"),
		owner,
		repo,
	)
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
		return nil, fmt.Errorf(
			"github releases %s/%s: HTTP %d: %s",
			owner,
			repo,
			resp.StatusCode,
			strings.TrimSpace(string(body)),
		)
	}
	var releases []githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, fmt.Errorf("decode github releases %s/%s: %w", owner, repo, err)
	}
	return releases, nil
}

// githubToken returns GITHUB_TOKEN if non-empty, otherwise GH_TOKEN.
func githubToken() string {
	if t := os.Getenv("GITHUB_TOKEN"); t != "" {
		return t
	}
	return os.Getenv("GH_TOKEN")
}

// selectGitHubRelease picks the non-draft release matching version from
// releases.
//
// Purpose: resolves "" or "latest" to the newest stable release (falling back
// to the newest prerelease when a repository has only prereleases), and
// matches pinned versions with or without a leading "v" prefix.
//
// Arguments:
//   - releases: slice of candidate releases returned by [fetchGitHubReleases];
//     draft entries are always ignored.
//   - version: "", "latest", or a tag/version pin (for example "1.0.0" or
//     "v1.0.0"); pinned lookups match non-draft prereleases as well as stable
//     releases.
//
// Returns the selected [githubRelease], or an error if no published release
// exists or the pinned version is not found.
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

// releaseTime returns r.PublishedAt when non-zero, falling back to r.CreatedAt.
func releaseTime(r githubRelease) time.Time {
	if !r.PublishedAt.IsZero() {
		return r.PublishedAt
	}
	return r.CreatedAt
}

// formatGitHubReleaseInfo formats a multi-line summary of the selected release,
// publication date, URL, asset name/size, and destination path for m.Infof.
func formatGitHubReleaseInfo(
	owner, repo string,
	rel githubRelease,
	asset githubAsset,
	dest string,
) string {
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

// selectGitHubAsset selects the highest-scoring release asset matching goos
// and goarch after filtering out non-binary artifacts via [isIgnoredAsset].
//
// Purpose: heuristically chooses an extractable binary asset across diverse
// upstream naming conventions without requiring per-package asset templates.
//
// Value: ranks `.tar.gz`/`.tgz` (score 3) over `.zip` (score 2) over dotless
// raw binaries (score 1) over other matching filenames (score 0); ties go to
// the first asset encountered in assets.
//
// Arguments:
//   - assets: candidate assets from a [githubRelease].
//   - goos: target Go OS name (such as [runtime.GOOS]), matched via [osAliases].
//   - goarch: target Go arch name (such as [runtime.GOARCH]), matched via
//     [archAliases].
//
// Returns the chosen [githubAsset], or an error if no non-ignored asset
// contains both an OS alias and an arch alias.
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

// osAliases returns lowercase filename substrings that identify goos in GitHub
// release asset names, falling back to []string{goos} for unrecognized values.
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

// archAliases returns lowercase filename substrings that identify goarch in
// GitHub release asset names, falling back to []string{goarch}.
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

// isIgnoredAsset reports whether lowercase asset filename name is a checksum,
// signature, metadata file, OS installer package, or unsupported archive format
// (such as .tar.xz, .tar.bz2, or .zst) that [extractBinary] cannot unpack.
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

func containsAny(s string, terms []string) bool {
	for _, t := range terms {
		if strings.Contains(s, t) {
			return true
		}
	}
	return false
}

// downloadBytes fetches rawURL via [githubHTTPClient] and reads the entire
// response body into memory.
//
// Impact: attaches Bearer [githubToken] only when rawURL contains
// "api.github.com" (to avoid leaking tokens to third-party redirect hosts);
// buffers the complete response body without an upper size cap.
//
// Arguments:
//   - ctx: context controlling request cancellation.
//   - rawURL: asset download URL.
//
// Returns the response body bytes, or an error on request creation, transport
// failure, non-200 HTTP status, or body read failure.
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

// extractBinary unpacks the executable named binName from a downloaded release
// asset, supporting `.tar.gz`/`.tgz`, `.zip`, and raw binary passthrough.
//
// Arguments:
//   - assetName: asset filename; its lowercased suffix selects the extractor
//     (".tar.gz"/".tgz", ".zip", or raw passthrough for any other suffix).
//   - data: full downloaded asset bytes; returned directly without copying for
//     raw binaries.
//   - binName: expected executable basename (for example "fzf").
//
// Returns the extracted executable bytes, or an error if archive decoding
// fails or binName cannot be located in a multi-file archive.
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

// extractFromTarGz returns the regular file in a gzipped tar archive whose
// basename matches binName or binName+".exe", falling back to the archive's
// sole regular file when it contains only one regular entry.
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

// extractFromZip returns the non-directory entry in a zip archive whose
// basename matches binName or binName+".exe", falling back to the archive's
// sole file when it contains only one non-directory entry.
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

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}
