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

	"github.com/mateothegreat/envkit/envkit"
)

// packageMetadata holds optional auto-fetched metadata used by the interactive
// wizard to pre-fill description, docs, and Homebrew formula/cask detection.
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

// metadataFetcher allows tests to stub out GitHub HTTP and `brew info` calls.
var metadataFetcher = defaultFetchMetadata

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

// metadataLookupKey returns the identifier (and Homebrew tap) used to look up
// description and documentation metadata for p. The key is empty when p does
// not yet hold enough information for a lookup.
func metadataLookupKey(p envkit.Package) (key, tap string) {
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

// gitHubRepoFromURL extracts "owner/repo" from any URL or module path that
// points at GitHub, such as "git@github.com:o/r.git", "git+https://github.com/o/r",
// "github.com/o/r/cmd/tool" or a raw.githubusercontent.com download link.
// It returns "" for anything else.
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

// getJSON decodes the JSON document at rawURL into out.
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

// isHTTPURL reports whether s is an absolute http(s) URL.
func isHTTPURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

// fetchNpmMetadata reads description and homepage from the npm registry.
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
	if err := getJSON(ctx, "https://registry.npmjs.org/"+url.PathEscape(name)+"/latest", &payload); err != nil {
		return packageMetadata{}, err
	}
	docs := strings.TrimSpace(payload.Homepage)
	if !isHTTPURL(docs) {
		docs = "https://www.npmjs.com/package/" + name
	}
	meta := packageMetadata{Description: strings.TrimSpace(payload.Description), Docs: docs, Source: "npm"}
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

// npmRepositoryURL extracts the URL from an npm `repository` field, which is
// either a string or an object with a `url` key.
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

// fetchPyPIMetadata reads summary and documentation links from PyPI.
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
	if err := getJSON(ctx, "https://pypi.org/pypi/"+url.PathEscape(name)+"/json", &payload); err != nil {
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
	return packageMetadata{Description: strings.TrimSpace(payload.Info.Summary), Docs: docs, Source: "pypi"}, nil
}

// fetchMacPortsMetadata reads description and homepage from `port info`.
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

func fetchGitHubMetadata(ctx context.Context, raw string) (packageMetadata, error) {
	repo := normalizeGitHubRepoSlug(raw)
	if repo == "" {
		return packageMetadata{}, fmt.Errorf("invalid github repo %q", raw)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+repo, nil)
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
