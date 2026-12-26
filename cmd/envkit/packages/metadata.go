package packages

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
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
	default:
		return packageMetadata{}, nil
	}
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
