package packages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

// importProviders lists the providers `packages import` can scan, in scan order.
var importProviders = []string{"brew", "uvx", "asdf", "npm", "pnpm", "helm", "macports", "go"}

// helmGitHubSearcher resolves a Helm plugin name (for example "diff") to a
// GitHub repository URL when local plugin metadata does not contain one.
// Replaced in unit tests to avoid network calls.
var helmGitHubSearcher = searchHelmPluginOnGitHub

// newImportCmd builds the `packages import [--provider brew|uvx|asdf]`
// subcommand, which discovers tools installed locally that are not yet
// declared in opts.File and lets the user add them interactively (or
// non-interactively with `--all`). Without `--provider` it scans every
// provider in [importProviders] and lists the results together.
func newImportCmd(opts *Options) *cobra.Command {
	var provider string
	var all bool
	cmd := &cobra.Command{
		Use:     "import",
		Aliases: []string{"im"},
		Short:   "Discover locally installed tools missing from packages.yaml and import them",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := envkit.Load(opts.File)
			if err != nil {
				return err
			}
			var candidates []envkit.Package
			if provider != "" {
				candidates, err = discoverImportCandidates(cmd.Context(), envkit.ExecRunner{}, provider, cfg.Plugins)
				if err != nil {
					return err
				}
			} else {
				var skipped []error
				candidates, skipped = discoverAllImportCandidates(cmd.Context(), envkit.ExecRunner{}, cfg.Plugins)
				if len(skipped) == len(importProviders) {
					return fmt.Errorf("no provider could be scanned: %w", errors.Join(skipped...))
				}
				for _, skipErr := range skipped {
					fmt.Fprintf(cmd.ErrOrStderr(), "skipped %v\n", skipErr)
				}
			}
			scope := provider
			if scope == "" {
				scope = "all (" + strings.Join(importProviders, ", ") + ")"
			}
			if len(candidates) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "no new packages found to import (providers: %s)\n", scope)
				return nil
			}

			selected := candidates
			if !all {
				var pickErr error
				selected, pickErr = runImportPicker(cmd, scope, candidates)
				if errors.Is(pickErr, ErrWizardCancelled) {
					fmt.Fprintln(cmd.OutOrStdout(), "cancelled")
					return nil
				}
				if pickErr != nil {
					return pickErr
				}
			}

			// Look up description and docs before writing, so imported
			// entries arrive documented.
			fmt.Fprintf(cmd.ErrOrStderr(), "fetching description and docs for %d package(s)...\n", len(selected))
			selected = enrichImportedPackages(cmd.Context(), selected, opts.Workers)

			for _, p := range selected {
				if opts.DryRun {
					fmt.Fprintf(cmd.OutOrStdout(), "[dry-run] would import %s (%s)\n", p.Label(), p.Provider)
					continue
				}
				if err := envkit.AddPackage(opts.File, p); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "imported %s (%s) into %s\n", p.Label(), p.Provider, opts.File)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&provider, "provider", "", "provider to scan: "+strings.Join(importProviders, ", ")+" (default: all of them)")
	cmd.Flags().BoolVarP(&all, "all", "a", false, "import all discovered packages without interactive prompt")
	_ = cmd.RegisterFlagCompletionFunc("provider", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return []string{
			"brew\tHomebrew formulae (brew leaves) and casks",
			"uvx\tuv tool list entries",
			"asdf\tasdf plugin list entries",
			"npm\tGlobal npm packages (npm list -g)",
			"pnpm\tGlobal pnpm packages (pnpm list -g)",
			"helm\tInstalled Helm plugins (helm plugin list)",
			"macports\tRequested MacPorts ports (port echo requested)",
			"go\tGo tools installed in GOBIN / GOPATH/bin",
		}, cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}

// discoverAllImportCandidates scans every provider in [importProviders] and
// returns the combined candidates sorted by name. A provider whose tool is
// missing or fails is skipped and reported in the returned errors. A name
// found by an earlier provider is not offered again by a later one, because
// the packages file allows each name once.
func discoverAllImportCandidates(ctx context.Context, runner envkit.Runner, existing []envkit.Package) ([]envkit.Package, []error) {
	known := slices.Clone(existing)
	var found []envkit.Package
	var skipped []error
	for _, prov := range importProviders {
		cands, err := discoverImportCandidates(ctx, runner, prov, known)
		if err != nil {
			skipped = append(skipped, fmt.Errorf("%s: %w", prov, err))
			continue
		}
		found = append(found, cands...)
		known = append(known, cands...)
	}
	slices.SortFunc(found, func(a, b envkit.Package) int {
		return strings.Compare(strings.ToLower(a.Label()), strings.ToLower(b.Label()))
	})
	return found, skipped
}

func discoverImportCandidates(ctx context.Context, runner envkit.Runner, provider string, existing []envkit.Package) ([]envkit.Package, error) {
	have := make(map[string]bool, len(existing)*2)
	for _, p := range existing {
		have[strings.ToLower(p.Label())] = true
		if p.Executable != "" {
			have[strings.ToLower(p.Executable)] = true
		}
		if base := path.Base(p.PkgName()); base != "" && base != "." {
			have[strings.ToLower(base)] = true
		}
	}

	var found []envkit.Package
	seen := make(map[string]bool)
	addCand := func(p envkit.Package) {
		key := strings.ToLower(p.Label())
		if key == "" || have[key] || seen[key] {
			return
		}
		seen[key] = true
		found = append(found, p)
	}

	switch provider {
	case "brew":
		if leavesOut, err := runner.Run(ctx, "brew", "leaves"); err == nil {
			for _, line := range strings.Split(leavesOut, "\n") {
				raw := strings.TrimSpace(line)
				if raw == "" {
					continue
				}
				name := path.Base(raw)
				pkg := envkit.Package{
					Name:       name,
					Executable: name,
					Provider:   "brew",
					Version:    "latest",
				}
				if parts := strings.Split(raw, "/"); len(parts) == 3 {
					pkg.Tap = parts[0] + "/" + parts[1]
					pkg.Package = raw
				}
				addCand(pkg)
			}
		} else {
			return nil, fmt.Errorf("brew leaves: %w", err)
		}
		if caskOut, err := runner.Run(ctx, "brew", "list", "--cask", "-1"); err == nil {
			for _, line := range strings.Split(caskOut, "\n") {
				name := strings.TrimSpace(line)
				if name == "" {
					continue
				}
				addCand(envkit.Package{
					Name:       name,
					Executable: name,
					Provider:   "brew",
					Version:    "latest",
					Cask:       true,
				})
			}
		}

	case "uvx":
		out, err := runner.Run(ctx, "uv", "tool", "list")
		if err != nil {
			return nil, fmt.Errorf("uv tool list: %w", err)
		}
		for _, line := range strings.Split(out, "\n") {
			if line == "" || strings.HasPrefix(line, "-") || strings.HasPrefix(line, " ") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			name := fields[0]
			addCand(envkit.Package{
				Name:       name,
				Executable: name,
				Provider:   "uvx",
				Package:    name,
				Version:    "latest",
			})
		}

	case "asdf":
		// `--urls` adds each plugin's repository, which is the asdf `url`
		// field. Fall back to the plain list when it yields nothing.
		out, err := runner.Run(ctx, "asdf", "plugin", "list", "--urls")
		if err != nil || strings.TrimSpace(out) == "" {
			out, err = runner.Run(ctx, "asdf", "plugin", "list")
		}
		if err != nil {
			return nil, fmt.Errorf("asdf plugin list: %w", err)
		}
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			pkg := envkit.Package{
				Name:       fields[0],
				Executable: fields[0],
				Provider:   "asdf",
				Version:    "latest",
			}
			if len(fields) > 1 && (isHTTPURL(fields[1]) || strings.HasPrefix(fields[1], "git@")) {
				pkg.URL = fields[1]
			}
			addCand(pkg)
		}

	case "npm":
		out, err := runner.Run(ctx, "npm", "list", "-g", "--depth=0", "--json")
		if err != nil && strings.TrimSpace(out) == "" {
			return nil, fmt.Errorf("npm list -g: %w", err)
		}
		var payload struct {
			Dependencies map[string]struct {
				Version  string `json:"version"`
				Resolved string `json:"resolved"`
			} `json:"dependencies"`
		}
		if strings.TrimSpace(out) != "" {
			if jerr := json.Unmarshal([]byte(out), &payload); jerr != nil {
				if err != nil {
					return nil, fmt.Errorf("npm list -g: %w", err)
				}
				return nil, fmt.Errorf("parse npm list -g output: %w", jerr)
			}
		}
		npmRoot := ""
		if rootOut, rerr := runner.Run(ctx, "npm", "root", "-g"); rerr == nil {
			npmRoot = strings.TrimSpace(rootOut)
		}
		for name, dep := range payload.Dependencies {
			if name == "npm" || name == "corepack" {
				continue
			}
			if isLocalNodeDep(dep.Resolved) || isLocalNodeDep(dep.Version) {
				continue
			}
			execName := nodePackageBin(filepath.Join(npmRoot, filepath.FromSlash(name)), name)
			addCand(envkit.Package{
				Name:       name,
				Executable: execName,
				Provider:   "npm",
				Package:    name,
				Version:    "latest",
			})
		}

	case "pnpm":
		out, err := runner.Run(ctx, "pnpm", "list", "-g", "--depth=0", "--json")
		if err != nil && strings.TrimSpace(out) == "" {
			return nil, fmt.Errorf("pnpm list -g: %w", err)
		}
		var entries []struct {
			Dependencies map[string]struct {
				Version string `json:"version"`
				Path    string `json:"path"`
			} `json:"dependencies"`
		}
		if strings.TrimSpace(out) != "" {
			if jerr := json.Unmarshal([]byte(out), &entries); jerr != nil {
				if err != nil {
					return nil, fmt.Errorf("pnpm list -g: %w", err)
				}
				return nil, fmt.Errorf("parse pnpm list -g output: %w", jerr)
			}
		}
		for _, entry := range entries {
			for name, dep := range entry.Dependencies {
				if name == "pnpm" || name == "corepack" {
					continue
				}
				if isLocalNodeDep(dep.Version) {
					continue
				}
				execName := nodePackageBin(dep.Path, name)
				addCand(envkit.Package{
					Name:       name,
					Executable: execName,
					Provider:   "pnpm",
					Package:    name,
					Version:    "latest",
				})
			}
		}

	case "helm":
		out, err := runner.Run(ctx, "helm", "plugin", "list")
		if err != nil {
			return nil, fmt.Errorf("helm plugin list: %w", err)
		}
		pluginsDir := helmPluginsDir(ctx, runner)
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 || strings.EqualFold(fields[0], "NAME") {
				continue
			}
			name := fields[0]
			if have[strings.ToLower(name)] || have["helm-"+strings.ToLower(name)] {
				continue
			}
			repoURL := resolveHelmPluginURL(ctx, pluginsDir, name)
			addCand(envkit.Package{
				Name:       name,
				Executable: "helm-" + name,
				Provider:   "helm",
				URL:        repoURL,
				Version:    "latest",
			})
		}

	case "macports":
		out, err := runner.Run(ctx, "port", "echo", "requested")
		if err != nil {
			return nil, fmt.Errorf("port echo requested: %w", err)
		}
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			name := fields[0]
			var variants []string
			for _, tok := range fields[1:] {
				if strings.HasPrefix(tok, "+") || strings.HasPrefix(tok, "-") {
					variants = append(variants, tok)
				}
			}
			pkg := envkit.Package{
				Name:       name,
				Executable: name,
				Provider:   "macports",
				Version:    "latest",
			}
			if len(variants) > 0 {
				pkg.Package = name + " " + strings.Join(variants, " ")
			}
			addCand(pkg)
		}

	case "go":
		binDir, err := resolveGoBinDir(ctx, runner)
		if err != nil {
			return nil, err
		}
		entries, err := os.ReadDir(binDir)
		if err != nil {
			return nil, fmt.Errorf("read go bin dir %s: %w", binDir, err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || strings.HasPrefix(name, ".") {
				continue
			}
			if have[strings.ToLower(name)] {
				continue
			}
			binPath := filepath.Join(binDir, name)
			out, err := runner.Run(ctx, "go", "version", "-m", binPath)
			if err != nil {
				continue
			}
			importPath, ok := parseGoInstallModule(out)
			if !ok {
				continue
			}
			addCand(envkit.Package{
				Name:       name,
				Executable: name,
				Provider:   "go",
				URL:        importPath,
				Version:    "latest",
			})
		}

	default:
		return nil, fmt.Errorf("import not supported for provider %q (supported: %s)", provider, strings.Join(importProviders, ", "))
	}

	slices.SortFunc(found, func(a, b envkit.Package) int {
		return strings.Compare(strings.ToLower(a.Label()), strings.ToLower(b.Label()))
	})
	return found, nil
}

func isLocalNodeDep(v string) bool {
	return strings.HasPrefix(v, "file:") || strings.HasPrefix(v, "link:")
}

// nodePackageBin reads package.json inside pkgDir (when available) to discover
// the installed CLI executable name, falling back to path.Base(pkgName).
func nodePackageBin(pkgDir, pkgName string) string {
	fallback := path.Base(pkgName)
	if pkgDir == "" {
		return fallback
	}
	data, err := os.ReadFile(filepath.Join(pkgDir, "package.json"))
	if err != nil {
		return fallback
	}
	var manifest struct {
		Bin any `json:"bin"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return fallback
	}
	switch v := manifest.Bin.(type) {
	case string:
		if strings.TrimSpace(v) != "" {
			return fallback
		}
	case map[string]any:
		if len(v) == 0 {
			return fallback
		}
		if _, ok := v[fallback]; ok {
			return fallback
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		return keys[0]
	}
	return fallback
}

// helmPluginsDir returns HELM_PLUGINS from `helm env`, or "" on error.
func helmPluginsDir(ctx context.Context, runner envkit.Runner) string {
	out, err := runner.Run(ctx, "helm", "env")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if val, ok := strings.CutPrefix(line, "HELM_PLUGINS="); ok {
			return strings.Trim(val, `"'`)
		}
	}
	return ""
}

// resolveHelmPluginURL looks up a Helm plugin's GitHub repository URL, first
// inspecting local plugin git remotes under pluginsDir and falling back to a
// GitHub repository search.
func resolveHelmPluginURL(ctx context.Context, pluginsDir, pluginName string) string {
	if pluginsDir != "" {
		if u := helmPluginURLFromDir(pluginsDir, pluginName); u != "" {
			return u
		}
	}
	if helmGitHubSearcher != nil {
		if u, err := helmGitHubSearcher(ctx, pluginName); err == nil && u != "" {
			return u
		}
	}
	return ""
}

func helmPluginURLFromDir(pluginsDir, pluginName string) string {
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		dir := filepath.Join(pluginsDir, e.Name())
		// Match either plugin.yaml `name: <pluginName>` or directory name.
		matched := e.Name() == pluginName || e.Name() == "helm-"+pluginName
		if !matched {
			if raw, rerr := os.ReadFile(filepath.Join(dir, "plugin.yaml")); rerr == nil {
				for _, line := range strings.Split(string(raw), "\n") {
					if val, ok := strings.CutPrefix(strings.TrimSpace(line), "name:"); ok {
						if strings.Trim(strings.TrimSpace(val), `"'`) == pluginName {
							matched = true
							break
						}
					}
				}
			}
		}
		if !matched {
			continue
		}
		if u := gitOriginURL(filepath.Join(dir, ".git", "config")); u != "" {
			if repo := gitHubRepoFromURL(u); repo != "" {
				return "https://github.com/" + repo
			}
			if isHTTPURL(u) {
				return strings.TrimSuffix(u, ".git")
			}
		}
	}
	return ""
}

func gitOriginURL(gitConfigPath string) string {
	data, err := os.ReadFile(gitConfigPath)
	if err != nil {
		return ""
	}
	inOrigin := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			inOrigin = trimmed == `[remote "origin"]`
			continue
		}
		if inOrigin {
			if val, ok := strings.CutPrefix(trimmed, "url"); ok {
				val = strings.TrimSpace(val)
				if after, hasEq := strings.CutPrefix(val, "="); hasEq {
					return strings.TrimSpace(after)
				}
			}
		}
	}
	return ""
}

// searchHelmPluginOnGitHub queries GitHub's repository search API to find the
// canonical GitHub repository for a Helm plugin (such as "diff" ->
// https://github.com/databus23/helm-diff).
func searchHelmPluginOnGitHub(ctx context.Context, pluginName string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	q := url.QueryEscape("helm-" + pluginName + " in:name")
	apiURL := "https://api.github.com/search/repositories?q=" + q + "&sort=stars&order=desc&per_page=5"
	var payload struct {
		Items []struct {
			Name    string `json:"name"`
			HTMLURL string `json:"html_url"`
		} `json:"items"`
	}
	if err := getJSON(ctx, apiURL, &payload); err != nil {
		return "", err
	}
	if len(payload.Items) == 0 {
		return "", fmt.Errorf("no GitHub repository found for helm-%s", pluginName)
	}
	want := strings.ToLower("helm-" + pluginName)
	for _, it := range payload.Items {
		if strings.ToLower(it.Name) == want {
			return it.HTMLURL, nil
		}
	}
	return payload.Items[0].HTMLURL, nil
}

func resolveGoBinDir(ctx context.Context, runner envkit.Runner) (string, error) {
	out, err := runner.Run(ctx, "go", "env", "GOBIN")
	if err != nil {
		return "", fmt.Errorf("go env GOBIN: %w", err)
	}
	if dir := strings.TrimSpace(out); dir != "" {
		return dir, nil
	}
	out, err = runner.Run(ctx, "go", "env", "GOPATH")
	if err != nil {
		return "", fmt.Errorf("go env GOPATH: %w", err)
	}
	gopath := filepath.SplitList(strings.TrimSpace(out))
	if len(gopath) == 0 || gopath[0] == "" {
		return "", fmt.Errorf("could not determine GOPATH")
	}
	return filepath.Join(gopath[0], "bin"), nil
}

// parseGoInstallModule extracts the installable Go import path from `go version
// -m` output. Only binaries built from a remote module with a recorded module
// checksum (`h1:...`) are returned, filtering out locally built `(devel)` and
// `+dirty` binaries.
func parseGoInstallModule(out string) (string, bool) {
	var importPath, modSum string
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "path":
			importPath = fields[1]
		case "mod":
			if len(fields) >= 4 {
				modSum = fields[3]
			}
		}
	}
	if importPath == "" || importPath == "command-line-arguments" {
		return "", false
	}
	firstSeg, _, _ := strings.Cut(importPath, "/")
	if !strings.Contains(firstSeg, ".") {
		return "", false
	}
	if !strings.HasPrefix(modSum, "h1:") {
		return "", false
	}
	return importPath, true
}

// enrichImportedPackages fills the empty Description and Docs of each package
// from the provider's metadata source. Lookups run concurrently; a failed
// lookup leaves that package unchanged.
//
// asdf packages are skipped: their only source is the plugin repository, which
// describes the plugin ("asdf plugin for X") rather than the tool.
func enrichImportedPackages(ctx context.Context, pkgs []envkit.Package, workers int) []envkit.Package {
	if workers <= 0 {
		workers = 8
	}
	out := slices.Clone(pkgs)
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i := range out {
		p := out[i]
		if p.Provider == "asdf" || (p.Description != "" && p.Docs != "") {
			continue
		}
		key, tap := metadataLookupKey(p)
		if key == "" {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			meta, err := metadataFetcher(ctx, p.Provider, key, tap)
			if err != nil {
				return
			}
			if out[i].Description == "" {
				out[i].Description = meta.Description
			}
			if out[i].Docs == "" {
				out[i].Docs = meta.Docs
			}
		}()
	}
	wg.Wait()
	return out
}

type importPickerModel struct {
	provider  string
	all       []envkit.Package
	filtered  []int
	cursor    int
	selected  map[int]bool
	filter    textinput.Model
	filtering bool
	errMsg    string
	done      bool
	cancelled bool
}

func newImportPickerModel(provider string, pkgs []envkit.Package) importPickerModel {
	fi := textinput.New()
	fi.Placeholder = "filter discovered tools..."
	fi.Width = 40
	m := importPickerModel{
		provider: provider,
		all:      pkgs,
		selected: make(map[int]bool),
		filter:   fi,
	}
	m.rebuild()
	return m
}

func (m *importPickerModel) rebuild() {
	q := strings.ToLower(strings.TrimSpace(m.filter.Value()))
	m.filtered = m.filtered[:0]
	for i, p := range m.all {
		if q == "" || strings.Contains(strings.ToLower(p.Label()), q) || p.Provider == q || (p.Cask && q == "cask") {
			m.filtered = append(m.filtered, i)
		}
	}
	if m.cursor >= len(m.filtered) {
		m.cursor = max(0, len(m.filtered)-1)
	}
}

func (m importPickerModel) Init() tea.Cmd { return nil }

func (m importPickerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	km, ok := msg.(tea.KeyMsg)
	if !ok {
		if m.filtering {
			var cmd tea.Cmd
			m.filter, cmd = m.filter.Update(msg)
			return m, cmd
		}
		return m, nil
	}
	if km.String() == "ctrl+c" {
		m.cancelled = true
		return m, tea.Quit
	}
	if m.filtering {
		switch km.String() {
		case "esc", "enter":
			m.filtering = false
			m.filter.Blur()
			return m, nil
		}
		var cmd tea.Cmd
		m.filter, cmd = m.filter.Update(km)
		m.rebuild()
		return m, cmd
	}
	m.errMsg = ""
	switch km.String() {
	case "q", "esc":
		m.cancelled = true
		return m, tea.Quit
	case "/":
		m.filtering = true
		return m, m.filter.Focus()
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.filtered)-1 {
			m.cursor++
		}
	case " ":
		if m.cursor >= 0 && m.cursor < len(m.filtered) {
			idx := m.filtered[m.cursor]
			m.selected[idx] = !m.selected[idx]
			if !m.selected[idx] {
				delete(m.selected, idx)
			}
		}
	case "a":
		if len(m.selected) == len(m.filtered) {
			m.selected = make(map[int]bool)
		} else {
			for _, idx := range m.filtered {
				m.selected[idx] = true
			}
		}
	case "enter":
		if len(m.selected) == 0 {
			m.errMsg = "Select at least one package with Space (or press a to select all)."
			return m, nil
		}
		m.done = true
		return m, tea.Quit
	}
	return m, nil
}

func (m importPickerModel) chosen() []envkit.Package {
	var out []envkit.Package
	for i, p := range m.all {
		if m.selected[i] {
			out = append(out, p)
		}
	}
	return out
}

func (m importPickerModel) View() string {
	var b strings.Builder
	b.WriteString(wizHeaderStyle.Render("envkit packages import"))
	b.WriteString("  " + wizBadgeStyle.Render("provider: "+m.provider) + "\n\n")
	b.WriteString(wizSubtitleStyle.Render(fmt.Sprintf("Discovered %d installed package(s) missing from the manifest (%d selected):", len(m.all), len(m.selected))) + "\n")
	if m.filtering || m.filter.Value() != "" {
		b.WriteString("Filter: " + m.filter.View() + "\n")
	}
	b.WriteString("\n")

	const maxVisible = 14
	start := 0
	if m.cursor >= maxVisible {
		start = m.cursor - maxVisible + 1
	}
	end := min(len(m.filtered), start+maxVisible)
	// Size the name column to the longest visible name so providers line up.
	nameW := 0
	for pos := start; pos < end; pos++ {
		nameW = max(nameW, len([]rune(m.all[m.filtered[pos]].Label())))
	}
	for pos := start; pos < end; pos++ {
		idx := m.filtered[pos]
		p := m.all[idx]
		cursor := "  "
		check := "[ ]"
		if m.selected[idx] {
			check = wizSelectedStyle.Render("[x]")
		}
		extra := ""
		if p.Cask {
			extra = " [cask]"
		}
		if p.Tap != "" {
			extra += " (" + p.Tap + ")"
		}
		label := fmt.Sprintf("%-*s", nameW, p.Label())
		if pos == m.cursor {
			cursor = wizSelectedStyle.Render("> ")
			label = wizSelectedStyle.Render(label)
		}
		b.WriteString(fmt.Sprintf("%s%s %s  %s%s\n", cursor, check, label,
			browseProviderStyle(p.Provider).Render(p.Provider), wizHelpStyle.Render(extra)))
	}
	if m.errMsg != "" {
		b.WriteString("\n" + wizErrStyle.Render("✗ "+m.errMsg) + "\n")
	}
	b.WriteString("\n" + wizHelpStyle.Render("↑/↓: move • Space: toggle • a: toggle all • /: filter • Enter: import • q: cancel\n"))
	return b.String()
}

func runImportPicker(cmd *cobra.Command, provider string, pkgs []envkit.Package) ([]envkit.Package, error) {
	model := newImportPickerModel(provider, pkgs)
	prog := tea.NewProgram(model, tea.WithInput(cmd.InOrStdin()), tea.WithOutput(cmd.OutOrStdout()))
	finalModel, err := prog.Run()
	if err != nil {
		return nil, err
	}
	fm, ok := finalModel.(importPickerModel)
	if !ok || fm.cancelled || !fm.done {
		return nil, ErrWizardCancelled
	}
	return fm.chosen(), nil
}
