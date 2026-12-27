package packages

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/mateothegreat/envkit/envkit/packages"
)

// packageMetadata holds auto-fetched package description, documentation URL,
// Homebrew formula/cask detection flags, and the originating Source label used
// by `add` (wizard), `edit`, and `import`.
type packageMetadata struct {
	Description string
	Docs        string
	HasCask     bool
	IsCask      bool
	Source      string
}

type metadataFetchedMsg struct {
	provider string
	key      string
	meta     packageMetadata
}

// metadataFetcher is the package-level seam for fetching package metadata
// (defaulting to [defaultFetchMetadata]). Overridden in tests to stub HTTP
// registry/GitHub requests and `brew info`/`port info` subprocess calls; not
// safe for concurrent mutation across parallel tests.
var metadataFetcher = defaultFetchMetadata

// defaultFetchMetadata fetches description, documentation URL, and Homebrew
// cask metadata for a package within a 4-second timeout.
//
// Purpose: automatically pre-fills package descriptions and docs during the
// interactive `add` wizard, `edit`, and `import` without blocking the UI.
//
// Value: abstracts provider-specific registries and CLIs behind one function
// and falls back to GitHub API metadata whenever key points to a GitHub URL.
//
// Impact: performs outbound HTTP requests via [http.DefaultClient] (GitHub,
// npm, PyPI) or executes local `brew`/`port` subprocesses, each bounded by a
// derived 4-second [context.WithTimeout].
//
// Arguments:
//   - ctx: parent context; derived with a 4-second timeout.
//   - provider: provider name (e.g. "github", "brew", "npm", "pnpm",
//     "macports", "pip", "uvx", "go", "git", "curl", "helm", "asdf").
//   - key: provider-specific lookup identifier from [metadataLookupKey].
//   - tap: optional Homebrew tap (`owner/tap`) used only when provider is "brew".
//
// Returns populated [packageMetadata], or an error if the provider has no
// metadata source or the upstream lookup fails.
//
// Examples:
//
//	meta, err := defaultFetchMetadata(ctx, "brew", "jq", "")
//	meta, err = defaultFetchMetadata(ctx, "go", "golang.org/x/tools/gopls", "")
func defaultFetchMetadata(ctx context.Context, provider, key, tap string) (packageMetadata, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	switch provider {
	case "github":
		return fetchGitHubMetadata(ctx, key)
	case "brew":
		return fetchBrewMetadata(ctx, key, tap)
	case "npm", "pnpm":
		return fetchNpmMetadata(ctx, key)
	case "macports":
		return fetchMacPortsMetadata(ctx, key)
	}
	// Remaining providers install from a URL or a PyPI name. A GitHub URL is
	// the best source whichever provider installs it.
	if repo := gitHubRepoFromURL(key); repo != "" {
		return fetchGitHubMetadata(ctx, repo)
	}
	switch provider {
	case "pip", "uvx":
		return fetchPyPIMetadata(ctx, key)
	case "go":
		// Module paths hosted elsewhere still have a pkg.go.dev page.
		return packageMetadata{Docs: "https://pkg.go.dev/" + key, Source: "pkg.go.dev"}, nil
	}
	return packageMetadata{}, fmt.Errorf("no metadata source for %s %q", provider, key)
}

// metadataLookupKey returns the provider-specific lookup identifier and
// optional Homebrew tap used to fetch metadata for p.
//
// Purpose: maps heterogeneous [packages.Package] fields (`Name`, `Package`,
// `URL`, `Tap`) into the uniform `(key, tap)` inputs expected by
// [metadataFetcher].
//
// Value: lets the add wizard, edit TUI, and import enrichment share identical
// lookup rules across all 12 providers.
//
// Impact: returns an empty key when p does not yet hold the required field for
// its provider, signaling callers to skip fetching.
//
// Arguments:
//   - p: package entry whose Provider and identifier fields are inspected.
//
// Returns `(key, tap)` where tap is non-empty only for `"brew"` packages with
// p.Tap set.
//
// Examples:
//
//	key, tap := metadataLookupKey(packages.Package{Name: "jq", Provider: "brew"})
//	key, _ = metadataLookupKey(packages.Package{Name: "ts", Provider: "npm", Package: "typescript"})
func metadataLookupKey(p packages.Package) (key, tap string) {
	switch p.Provider {
	case "brew":
		key = p.Package
		if key == "" {
			key = p.Name
		}
		return key, p.Tap
	case "npm", "pnpm":
		return p.PkgName(), ""
	case "macports":
		return p.Name, ""
	case "pip", "uvx":
		if p.URL != "" {
			return p.URL, ""
		}
		return p.PkgName(), ""
	default:
		// github, go, git, helm, asdf and curl are identified by URL.
		return p.URL, ""
	}
}

// gitHubRepoFromURL extracts `"owner/repo"` from any URL, SSH remote, or Go
// module path pointing at GitHub, returning `""` for non-GitHub inputs.
//
// Purpose: identifies GitHub repositories embedded inside `curl`, `git`, `go`,
// `helm`, `pip`, `uvx`, and npm `repository` URLs so [defaultFetchMetadata]
// and `import` can fetch repository descriptions and docs.
//
// Value: handles HTTPS, `git+https`, SSH (`git@github.com:o/r.git`),
// `www.github.com`, `raw.githubusercontent.com`, and subpath/versioned forms
// while rejecting look-alike domains such as `notgithub.com`.
//
// Impact: strips trailing `.git` suffixes and `@`/`?`/`#` fragments from the
// repo segment; never makes network calls.
//
// Arguments:
//   - raw: URL, SSH spec, or module path string (leading/trailing whitespace trimmed).
//
// Returns `"owner/repo"` when matched, or `""` otherwise.
//
// Examples:
//
//	gitHubRepoFromURL("git@github.com:junegunn/fzf.git") // "junegunn/fzf"
//	gitHubRepoFromURL("https://notgithub.com/o/r")       // ""
func gitHubRepoFromURL(raw string) string {
	s := strings.TrimSpace(raw)
	for _, host := range []string{"raw.githubusercontent.com/", "github.com/", "github.com:"} {
		i := strings.Index(s, host)
		if i < 0 {
			continue
		}
		// Reject look-alike hosts such as "notgithub.com/".
		if i > 0 && !strings.ContainsRune("/@.", rune(s[i-1])) {
			continue
		}
		if i > 0 && s[i-1] == '.' && !strings.HasSuffix(s[:i], "www.") {
			continue
		}
		parts := strings.Split(s[i+len(host):], "/")
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return ""
		}
		repo := parts[1]
		if j := strings.IndexAny(repo, "@?#"); j >= 0 {
			repo = repo[:j]
		}
		repo = strings.TrimSuffix(repo, ".git")
		if repo == "" {
			return ""
		}
		return parts[0] + "/" + repo
	}
	return ""
}

// getJSON performs an HTTP GET to rawURL with `Accept: application/json` and
// `User-Agent: envkit` via [http.DefaultClient], requiring HTTP 200 and
// JSON-decoding the body into out.
func getJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "envkit")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d", rawURL, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func isHTTPURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

// fetchNpmMetadata queries the npm registry for a package's description and
// documentation URL, falling back to GitHub when the registry description is
// empty.
//
// Purpose: auto-fills metadata for `npm` and `pnpm` packages.
//
// Value: normalizes versioned specs (`pkg@1.2.3`) without mangling scoped
// names (`@scope/pkg`), falls back non-HTTP homepages to the npmjs.com page,
// and enriches missing descriptions from the declared GitHub repository.
//
// Impact: issues an HTTP GET to `registry.npmjs.org/<pkg>/latest` and, when
// description is empty and `repository` resolves to GitHub, a second HTTP GET
// via [fetchGitHubMetadata].
//
// Arguments:
//   - ctx: context governing HTTP request cancellation and timeouts.
//   - name: npm package spec (scoped or unscoped, optionally with `@version`).
//
// Returns [packageMetadata] with Source `"npm"` or `"npm and github"`, or an
// error if name is empty or the registry request/decode fails.
//
// Examples:
//
//	meta, err := fetchNpmMetadata(ctx, "@scope/cli@1.2.3")
func fetchNpmMetadata(ctx context.Context, name string) (packageMetadata, error) {
	name = strings.TrimSpace(name)
	// Drop a trailing version such as "pkg@1.2.3" while keeping "@scope/pkg".
	if i := strings.LastIndex(name, "@"); i > 0 {
		name = name[:i]
	}
	if name == "" {
		return packageMetadata{}, fmt.Errorf("empty npm package name")
	}
	var payload struct {
		Description string `json:"description"`
		Homepage    string `json:"homepage"`
		Repository  any    `json:"repository"`
	}
	if err := getJSON(
		ctx,
		"https://registry.npmjs.org/"+url.PathEscape(name)+"/latest",
		&payload,
	); err != nil {
		return packageMetadata{}, err
	}
	docs := strings.TrimSpace(payload.Homepage)
	if !isHTTPURL(docs) {
		docs = "https://www.npmjs.com/package/" + name
	}
	meta := packageMetadata{
		Description: strings.TrimSpace(payload.Description),
		Docs:        docs,
		Source:      "npm",
	}
	// Some packages publish no description. Their GitHub repository, when
	// declared, usually has one.
	if meta.Description == "" {
		if repo := gitHubRepoFromURL(npmRepositoryURL(payload.Repository)); repo != "" {
			if gh, err := fetchGitHubMetadata(ctx, repo); err == nil && gh.Description != "" {
				meta.Description = gh.Description
				meta.Source = "npm and github"
			}
		}
	}
	return meta, nil
}

// npmRepositoryURL extracts a repository URL from an npm `repository` JSON
// value (either a string or a `{"url": "..."}` object), expanding `"github:o/r"`
// and `"o/r"` shorthands to `"github.com/o/r"`.
func npmRepositoryURL(repository any) string {
	switch v := repository.(type) {
	case string:
		// Shorthand "github:owner/repo" and "owner/repo" both name GitHub.
		if rest, ok := strings.CutPrefix(v, "github:"); ok {
			return "github.com/" + rest
		}
		if !strings.Contains(v, ":") && strings.Count(v, "/") == 1 {
			return "github.com/" + v
		}
		return v
	case map[string]any:
		if u, ok := v["url"].(string); ok {
			return u
		}
	}
	return ""
}

// fetchPyPIMetadata queries PyPI's JSON API for a package's summary and best
// documentation URL.
//
// Purpose: auto-fills metadata for `pip` and `uvx` packages installed by PyPI
// distribution name.
//
// Value: strips PEP 508 extras and version specifiers (such as
// `pkg[extra]>=1.0`) and picks the best HTTP(S) docs link from `project_urls`
// (`documentation`, `docs`, `homepage`, `home`) before falling back to
// `home_page` and `package_url`.
//
// Impact: issues an HTTP GET to `pypi.org/pypi/<name>/json` via [getJSON].
//
// Arguments:
//   - ctx: context governing HTTP request cancellation and timeouts.
//   - name: PyPI package spec; inputs containing `/` or `:` are rejected.
//
// Returns [packageMetadata] with Source `"pypi"`, or an error if name is
// invalid or the PyPI request fails.
//
// Examples:
//
//	meta, err := fetchPyPIMetadata(ctx, "httptap[completion]>=0.1")
func fetchPyPIMetadata(ctx context.Context, name string) (packageMetadata, error) {
	name = strings.TrimSpace(name)
	// Drop extras and version specifiers such as "pkg[extra]>=1.0".
	if i := strings.IndexAny(name, "[<>=!~@; "); i >= 0 {
		name = name[:i]
	}
	if name == "" || strings.ContainsAny(name, "/:") {
		return packageMetadata{}, fmt.Errorf("not a PyPI package name")
	}
	var payload struct {
		Info struct {
			Summary     string            `json:"summary"`
			HomePage    string            `json:"home_page"`
			PackageURL  string            `json:"package_url"`
			ProjectURLs map[string]string `json:"project_urls"`
		} `json:"info"`
	}
	if err := getJSON(
		ctx,
		"https://pypi.org/pypi/"+url.PathEscape(name)+"/json",
		&payload,
	); err != nil {
		return packageMetadata{}, err
	}
	docs := ""
	for _, want := range []string{"documentation", "docs", "homepage", "home"} {
		for label, link := range payload.Info.ProjectURLs {
			if docs == "" && strings.EqualFold(label, want) && isHTTPURL(link) {
				docs = link
			}
		}
	}
	for _, fallback := range []string{payload.Info.HomePage, payload.Info.PackageURL} {
		if docs == "" && isHTTPURL(strings.TrimSpace(fallback)) {
			docs = strings.TrimSpace(fallback)
		}
	}
	return packageMetadata{
		Description: strings.TrimSpace(payload.Info.Summary),
		Docs:        docs,
		Source:      "pypi",
	}, nil
}

// fetchMacPortsMetadata runs `port info --description --homepage` to retrieve
// metadata for a MacPorts port.
//
// Purpose: auto-fills description and homepage for `macports` packages using
// the local MacPorts index.
//
// Value: parses MacPorts' `label: value` output without scraping the web.
//
// Impact: executes the local `port` binary via [exec.CommandContext]; fails
// when `port` is absent or returns neither description nor homepage.
//
// Arguments:
//   - ctx: context controlling subprocess cancellation/timeout.
//   - name: MacPorts port name (trimmed); empty returns an error.
//
// Returns [packageMetadata] with Source `"macports"`, or an error on empty
// name, command failure, or empty metadata.
//
// Examples:
//
//	meta, err := fetchMacPortsMetadata(ctx, "htop")
func fetchMacPortsMetadata(ctx context.Context, name string) (packageMetadata, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return packageMetadata{}, fmt.Errorf("empty port name")
	}
	out, err := exec.CommandContext(ctx, "port", "info", "--description", "--homepage", name).Output()
	if err != nil {
		return packageMetadata{}, err
	}
	meta := packageMetadata{Source: "macports"}
	for _, line := range strings.Split(string(out), "\n") {
		label, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(label) {
		case "description":
			meta.Description = strings.TrimSpace(value)
		case "homepage":
			meta.Docs = strings.TrimSpace(value)
		}
	}
	if meta.Description == "" && meta.Docs == "" {
		return packageMetadata{}, fmt.Errorf("no port info for %q", name)
	}
	return meta, nil
}

// fetchGitHubMetadata queries the GitHub REST API for a repository's
// description and documentation URL.
//
// Purpose: provides descriptions and docs for `github` packages and as a
// fallback for any provider referencing a GitHub URL.
//
// Value: normalizes URLs and slugs via [normalizeGitHubRepoSlug], prefers an
// HTTP(S) `homepage` over `html_url`, and attaches `GITHUB_TOKEN` when present
// to avoid anonymous rate limits.
//
// Impact: sends an HTTP GET to `https://api.github.com/repos/<owner>/<repo>`
// via [http.DefaultClient], including `Authorization: Bearer $GITHUB_TOKEN`
// when `GITHUB_TOKEN` is non-empty in the process environment.
//
// Arguments:
//   - ctx: context governing HTTP request cancellation and timeouts.
//   - raw: GitHub repo slug (`"owner/repo"`) or `github.com` URL.
//
// Returns [packageMetadata] with Source `"github"`, or an error for invalid
// slugs, non-200 HTTP responses, or network/JSON failures.
//
// Examples:
//
//	meta, err := fetchGitHubMetadata(ctx, "https://github.com/junegunn/fzf")
func fetchGitHubMetadata(ctx context.Context, raw string) (packageMetadata, error) {
	repo := normalizeGitHubRepoSlug(raw)
	if repo == "" {
		return packageMetadata{}, fmt.Errorf("invalid github repo %q", raw)
	}
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		"https://api.github.com/repos/"+repo,
		nil,
	)
	if err != nil {
		return packageMetadata{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "envkit")
	if tok := os.Getenv("GITHUB_TOKEN"); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return packageMetadata{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return packageMetadata{}, fmt.Errorf("github api status %d", resp.StatusCode)
	}
	var payload struct {
		Description string `json:"description"`
		Homepage    string `json:"homepage"`
		HTMLURL     string `json:"html_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return packageMetadata{}, err
	}
	docs := strings.TrimSpace(payload.Homepage)
	if docs == "" || (!strings.HasPrefix(docs, "http://") && !strings.HasPrefix(docs, "https://")) {
		docs = strings.TrimSpace(payload.HTMLURL)
	}
	return packageMetadata{
		Description: strings.TrimSpace(payload.Description),
		Docs:        docs,
		Source:      "github",
	}, nil
}

// normalizeGitHubRepoSlug normalizes a bare `"owner/repo"` slug or
// `http(s)://github.com/owner/repo[.git]` URL into `"owner/repo"`, returning
// `""` when fewer than two non-empty path segments remain.
func normalizeGitHubRepoSlug(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "https://github.com/")
	s = strings.TrimPrefix(s, "http://github.com/")
	s = strings.TrimPrefix(s, "github.com/")
	s = strings.TrimSuffix(s, ".git")
	s = strings.Trim(s, "/")
	parts := strings.Split(s, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	return parts[0] + "/" + parts[1]
}

// fetchBrewMetadata runs `brew info --json=v2` to retrieve description,
// homepage, and formula-vs-cask classification for a Homebrew package.
//
// Purpose: auto-fills metadata and auto-detects cask-only Homebrew packages
// during `add` (wizard), `edit`, and `import`.
//
// Value: qualifies unqualified names with tap when provided and prefers
// formulae over casks when Homebrew returns both.
//
// Impact: executes the local `brew` binary via [exec.CommandContext]. Sets
// `HasCask: true` whenever a formula or cask matches (`IsCask: false` for a
// formula, `IsCask: true` for a cask-only match).
//
// Arguments:
//   - ctx: context controlling subprocess cancellation/timeout.
//   - name: Homebrew formula or cask name (trimmed); empty returns zero
//     metadata and a nil error without running `brew`.
//   - tap: optional Homebrew tap (`owner/tap`) prepended when name has no `/`.
//
// Returns [packageMetadata] with Source `"brew"`, or an error if `brew info`
// fails, returns invalid JSON, or matches neither formulae nor casks.
//
// Examples:
//
//	meta, err := fetchBrewMetadata(ctx, "ghostty", "")
func fetchBrewMetadata(ctx context.Context, name, tap string) (packageMetadata, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return packageMetadata{}, nil
	}
	target := name
	if tap != "" && !strings.Contains(name, "/") {
		target = tap + "/" + name
	}
	out, err := exec.CommandContext(ctx, "brew", "info", "--json=v2", target).Output()
	if err != nil {
		return packageMetadata{}, err
	}
	var payload struct {
		Formulae []struct {
			Desc     string `json:"desc"`
			Homepage string `json:"homepage"`
		} `json:"formulae"`
		Casks []struct {
			Desc     string `json:"desc"`
			Homepage string `json:"homepage"`
		} `json:"casks"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return packageMetadata{}, err
	}
	if len(payload.Formulae) > 0 {
		return packageMetadata{
			Description: strings.TrimSpace(payload.Formulae[0].Desc),
			Docs:        strings.TrimSpace(payload.Formulae[0].Homepage),
			HasCask:     true,
			IsCask:      false,
			Source:      "brew",
		}, nil
	}
	if len(payload.Casks) > 0 {
		return packageMetadata{
			Description: strings.TrimSpace(payload.Casks[0].Desc),
			Docs:        strings.TrimSpace(payload.Casks[0].Homepage),
			HasCask:     true,
			IsCask:      true,
			Source:      "brew",
		}, nil
	}
	return packageMetadata{}, fmt.Errorf("not found in brew info")
}
