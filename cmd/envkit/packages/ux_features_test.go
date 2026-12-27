package packages

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/spf13/cobra"
)

type stubRunner struct {
	outputs map[string]string
	errs    map[string]error
}

func (s stubRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	key := name + " " + strings.Join(args, " ")
	if err, ok := s.errs[key]; ok {
		return s.outputs[key], err
	}
	if out, ok := s.outputs[key]; ok {
		return out, nil
	}
	return "", nil
}

func writeUXManifest(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "packages.yaml")
	content := `---
install_path: ` + dir + `
packages:
  - name: kubectl
    executable: definitely-missing-kubectl-bin
    provider: brew
    version: latest
    description: Kubernetes CLI
    docs: https://kubernetes.io
    tags:
      - k8s
      - ops
  - name: helm
    executable: sh
    provider: brew
    version: latest
    description: Helm charts
    tags:
      - k8s
  - name: ruff
    executable: definitely-missing-ruff-bin
    provider: uvx
    package: ruff
    version: latest
    description: Python linter
    tags:
      - python
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCompletionsDynamic(t *testing.T) {
	file := writeUXManifest(t)
	opts := &Options{File: file, Workers: 2}

	// Package names completion (prefix + skip already used).
	fn := completePackageNames(opts)
	items, dir := fn(nil, []string{"kubectl"}, "")
	if dir != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("unexpected directive: %v", dir)
	}
	joined := strings.Join(items, "\n")
	if strings.Contains(joined, "kubectl") {
		t.Fatalf("already-used package should be omitted, got: %v", items)
	}
	if !strings.Contains(joined, "helm\tbrew: Helm charts") ||
		!strings.Contains(joined, "ruff\tuvx: Python linter") {
		t.Fatalf("expected helm and ruff with descriptions, got: %v", items)
	}

	// Provider completion lists all 13 providers and supports comma-separated values.
	pfn := completeProviders()
	allProvs, _ := pfn(nil, nil, "")
	if len(allProvs) != 13 {
		t.Fatalf("expected 13 providers, got %d: %v", len(allProvs), allProvs)
	}
	commaProvs, _ := pfn(nil, nil, "brew,m")
	if len(commaProvs) != 1 || !strings.HasPrefix(commaProvs[0], "brew,macports\t") {
		t.Fatalf("expected brew,macports completion, got: %v", commaProvs)
	}

	// Tag completion supports comma-separated values and omits duplicates.
	tfn := completeTags(opts)
	tags, _ := tfn(nil, nil, "k8s,p")
	if len(tags) != 1 || tags[0] != "k8s,python" {
		t.Fatalf("expected [k8s,python], got: %v", tags)
	}
}

func TestWizardAutoFetchMetadataGitHubAndBrew(t *testing.T) {
	origFetcher := metadataFetcher
	t.Cleanup(func() { metadataFetcher = origFetcher })

	metadataFetcher = func(_ context.Context, provider, target, tap string) (packageMetadata, error) {
		switch provider {
		case "github":
			return packageMetadata{
				Description: "Fast fuzzy finder",
				Docs:        "https://github.com/junegunn/fzf",
				Source:      "GitHub API",
			}, nil
		case "brew":
			return packageMetadata{
				Description: "Desktop terminal",
				Docs:        "https://ghostty.org",
				HasCask:     true,
				IsCask:      true,
				Source:      "brew",
			}, nil
		default:
			return packageMetadata{}, nil
		}
	}

	// GitHub: entering repo on `url` step triggers async metadata fetch -> fills description and docs.
	cfg := &envkit.Config{}
	m := newWizardModel(wizardModeAdd, cfg, wizardResult{IsNewPackage: true})
	m.fetchMeta = true
	// Pick github provider.
	for i, opt := range wizardProviders {
		if opt.name == "github" {
			m.provCursor = i
			break
		}
	}
	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(wizardModel)
	// Step 0: name = fzf
	m.input.SetValue("fzf")
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(wizardModel)
	// Step 1: executable (blank -> defaults to fzf)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(wizardModel)
	// Step 2: url = https://github.com/junegunn/fzf
	m.input.SetValue("https://github.com/junegunn/fzf")
	nm, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(wizardModel)
	if cmd == nil {
		t.Fatal("expected async metadata fetch cmd after entering github repo")
	}
	// Run cmd(s) to get metadataFetchedMsg.
	msg := extractMetadataMsg(cmd)
	if msg == nil {
		t.Fatal("expected metadataFetchedMsg from github fetch cmd")
	}
	nm, _ = m.Update(*msg)
	m = nm.(wizardModel)
	if m.res.Package.Description != "Fast fuzzy finder" ||
		m.res.Package.Docs != "https://github.com/junegunn/fzf" {
		t.Fatalf(
			"expected github metadata auto-filled, got desc=%q docs=%q",
			m.res.Package.Description,
			m.res.Package.Docs,
		)
	}

	// Brew: entering cask-only package auto-detects Cask=true and fills desc/docs.
	m2 := newWizardModel(wizardModeAdd, cfg, wizardResult{IsNewPackage: true})
	m2.fetchMeta = true
	for i, opt := range wizardProviders {
		if opt.name == "brew" {
			m2.provCursor = i
			break
		}
	}
	nm, _ = m2.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m2 = nm.(wizardModel)
	// Step 0 is name for brew.
	m2.input.SetValue("ghostty")
	nm, cmd = m2.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m2 = nm.(wizardModel)
	msg = extractMetadataMsg(cmd)
	if msg == nil {
		t.Fatal("expected metadataFetchedMsg from brew fetch cmd")
	}
	nm, _ = m2.Update(*msg)
	m2 = nm.(wizardModel)
	if !m2.res.Package.Cask {
		t.Fatalf("expected Cask=true auto-detected for cask-only brew package")
	}
	if m2.res.Package.Description != "Desktop terminal" ||
		m2.res.Package.Docs != "https://ghostty.org" {
		t.Fatalf(
			"expected brew metadata auto-filled, got desc=%q docs=%q",
			m2.res.Package.Description,
			m2.res.Package.Docs,
		)
	}
}

func extractMetadataMsg(cmd tea.Cmd) *metadataFetchedMsg {
	if cmd == nil {
		return nil
	}
	res := cmd()
	if m, ok := res.(metadataFetchedMsg); ok {
		return &m
	}
	if batch, ok := res.(tea.BatchMsg); ok {
		for _, c := range batch {
			if found := extractMetadataMsg(c); found != nil {
				return found
			}
		}
	}
	return nil
}

func TestAddDryRunDoesNotWriteManifest(t *testing.T) {
	file := writeUXManifest(t)
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	opts := &Options{File: file, DryRun: true, Workers: 2}
	cmd := NewCmd(opts)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"add", "bat", "--provider", "brew", "--tags", "cli"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("add --dry-run failed: %v", err)
	}
	after, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("add --dry-run mutated packages.yaml")
	}
	if !strings.Contains(out.String(), "[dry-run] would add bat") {
		t.Fatalf("expected dry-run message, got:\n%s", out.String())
	}
}

func TestFilterActionsAndSaferUninstall(t *testing.T) {
	file := writeUXManifest(t)

	// list --missing excludes `helm` (executable: sh) and keeps `kubectl` + `ruff`.
	opts := &Options{File: file, Workers: 2}
	cmd := NewCmd(opts)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"list", "--missing"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("list --missing failed: %v", err)
	}
	if strings.Contains(out.String(), "helm") || !strings.Contains(out.String(), "kubectl") ||
		!strings.Contains(out.String(), "ruff") {
		t.Fatalf("unexpected list --missing output:\n%s", out.String())
	}

	// list --provider uvx only shows ruff.
	out.Reset()
	cmd = NewCmd(opts)
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"list", "--provider", "uvx"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("list --provider uvx failed: %v", err)
	}
	if !strings.Contains(out.String(), "ruff") || strings.Contains(out.String(), "kubectl") {
		t.Fatalf("unexpected list --provider uvx output:\n%s", out.String())
	}

	// status --missing --provider brew only shows kubectl.
	out.Reset()
	cmd = NewCmd(opts)
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"status", "--missing", "--provider", "brew"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("status --missing --provider brew failed: %v", err)
	}
	if !strings.Contains(out.String(), "kubectl") || strings.Contains(out.String(), "helm") ||
		strings.Contains(out.String(), "ruff") {
		t.Fatalf("unexpected status --missing --provider brew output:\n%s", out.String())
	}

	// install --dry-run --tags k8s installs kubectl & helm only (not ruff).
	dryOpts := &Options{File: file, DryRun: true, Workers: 2}
	out.Reset()
	cmd = NewCmd(dryOpts)
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"install", "--tags", "k8s"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("install --tags k8s failed: %v", err)
	}
	if !strings.Contains(out.String(), "kubectl") || strings.Contains(out.String(), "ruff") {
		t.Fatalf("unexpected install --tags k8s output:\n%s", out.String())
	}

	// upgrade --dry-run --provider uvx upgrades only ruff.
	out.Reset()
	cmd = NewCmd(dryOpts)
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"upgrade", "--provider", "uvx"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("upgrade --provider uvx failed: %v", err)
	}
	if !strings.Contains(out.String(), "ruff") || strings.Contains(out.String(), "kubectl") {
		t.Fatalf("unexpected upgrade --provider uvx output:\n%s", out.String())
	}

	// uninstall --remove without target fails safely.
	cmd = NewCmd(dryOpts)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"uninstall", "--remove"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected uninstall --remove without target to fail")
	}

	// uninstallPickerModel selects, toggles --remove, confirms.
	cfg, _ := envkit.Load(file)
	up := newUninstallPickerModel(cfg.Packages)
	m, _ := up.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	up = m.(uninstallPickerModel)
	m, _ = up.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	up = m.(uninstallPickerModel)
	m, _ = up.Update(tea.KeyMsg{Type: tea.KeyEnter}) // -> confirm stage
	up = m.(uninstallPickerModel)
	if up.stage != 1 || !up.removeYAML || len(up.chosenPackages()) != 1 {
		t.Fatalf(
			"unexpected uninstall picker state: stage=%d remove=%v chosen=%d",
			up.stage,
			up.removeYAML,
			len(up.chosenPackages()),
		)
	}
	m, _ = up.Update(tea.KeyMsg{Type: tea.KeyEnter})
	up = m.(uninstallPickerModel)
	if !up.done || up.cancelled {
		t.Fatalf("expected uninstall picker done=true cancelled=false")
	}
}

func TestEditModelFieldUpdate(t *testing.T) {
	file := writeUXManifest(t)
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	em := newEditModel(cfg, cfg.Packages[0]) // kubectl (brew)
	// Find "Description" menu item.
	descIdx := -1
	for i, it := range em.menuItems {
		if it.stepKey == "description" {
			descIdx = i
			break
		}
	}
	if descIdx < 0 {
		t.Fatalf("expected description item in edit menu, got: %+v", em.menuItems)
	}
	em.menuCursor = descIdx
	nm, _ := em.Update(tea.KeyMsg{Type: tea.KeyEnter})
	em = nm.(editModel)
	if em.stage != editStageField {
		t.Fatalf("expected editStageField, got %v", em.stage)
	}
	em.wiz.input.SetValue("Updated k8s CLI")
	nm, _ = em.Update(tea.KeyMsg{Type: tea.KeyEnter})
	em = nm.(editModel)
	if em.stage != editStageMenu {
		t.Fatalf("expected return to editStageMenu after field edit, got %v", em.stage)
	}
	if em.wiz.res.Package.Description != "Updated k8s CLI" {
		t.Fatalf("expected updated description, got %q", em.wiz.res.Package.Description)
	}
	// Press 's' to save.
	nm, _ = em.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	em = nm.(editModel)
	if !em.done || em.cancelled {
		t.Fatalf("expected done=true cancelled=false after pressing s")
	}
}

func TestDoctorDiagnosticsAndUntrustedTaps(t *testing.T) {
	file := writeUXManifest(t)
	opts := &Options{File: file, Workers: 2}
	lookPath := func(name string) (string, error) {
		switch name {
		case "brew", "sh":
			return "/usr/bin/" + name, nil
		default:
			return "", errors.New("not found")
		}
	}
	runner := stubRunner{
		outputs: map[string]string{
			"brew tap":                    "homebrew/core\nowner/trusted\nowner/untrusted\n",
			"brew trust --json=v1":        `{"taps":["owner/trusted"],"formulae":[],"casks":[],"commands":[]}`,
			"brew list --versions":        "helm 3.16.0\n",
			"brew list --cask --versions": "",
		},
	}

	rep := runDoctor(context.Background(), opts, lookPath, runner)
	if !rep.ConfigValid {
		t.Fatalf("expected valid config, got error: %s", rep.ConfigError)
	}
	if len(rep.UntrustedBrewTaps) != 1 || rep.UntrustedBrewTaps[0] != "owner/untrusted" {
		t.Fatalf("expected [owner/untrusted], got: %v", rep.UntrustedBrewTaps)
	}
	// uv CLI is missing while ruff uses uvx, plus missing packages -> issues > 0.
	if rep.Issues == 0 {
		t.Fatalf("expected doctor issues > 0")
	}
	var buf bytes.Buffer
	if err := writeDoctorReport(&buf, rep, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "owner/untrusted") || !strings.Contains(buf.String(), "uvx") {
		t.Fatalf("unexpected doctor report output:\n%s", buf.String())
	}
}

func TestImportDiscoveryBrewUvxAsdf(t *testing.T) {
	existing := []packages.Package{
		{Name: "helm", Executable: "helm", Provider: "brew"},
		{Name: "ruff", Executable: "ruff", Provider: "uvx", Package: "ruff"},
		{Name: "nodejs", Executable: "node", Provider: "asdf"},
	}
	runner := stubRunner{
		outputs: map[string]string{
			"brew leaves":         "helm\nripgrep\nowner/tap/mytool\n",
			"brew list --cask -1": "ghostty\n",
			"uv tool list":        "ruff v0.8.0\n- ruff\nhttpie v3.2.0\n- http\n",
			"asdf plugin list":    "nodejs\npython\n",
		},
	}

	brewCands, err := discoverImportCandidates(context.Background(), runner, "brew", existing)
	if err != nil {
		t.Fatalf("brew import failed: %v", err)
	}
	if len(brewCands) != 3 {
		t.Fatalf("expected 3 new brew candidates (ghostty, mytool, ripgrep), got %+v", brewCands)
	}
	if brewCands[0].Name != "ghostty" || !brewCands[0].Cask {
		t.Fatalf("expected ghostty cask, got %+v", brewCands[0])
	}
	if brewCands[1].Name != "mytool" || brewCands[1].Tap != "owner/tap" {
		t.Fatalf("expected mytool with tap owner/tap, got %+v", brewCands[1])
	}

	uvxCands, err := discoverImportCandidates(context.Background(), runner, "uvx", existing)
	if err != nil {
		t.Fatalf("uvx import failed: %v", err)
	}
	if len(uvxCands) != 1 || uvxCands[0].Name != "httpie" || uvxCands[0].Package != "httpie" {
		t.Fatalf("expected [httpie], got %+v", uvxCands)
	}

	asdfCands, err := discoverImportCandidates(context.Background(), runner, "asdf", existing)
	if err != nil {
		t.Fatalf("asdf import failed: %v", err)
	}
	if len(asdfCands) != 1 || asdfCands[0].Name != "python" {
		t.Fatalf("expected [python], got %+v", asdfCands)
	}

	// importPickerModel select all with 'a' and submit.
	ip := newImportPickerModel("brew", brewCands)
	m, _ := ip.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	ip = m.(importPickerModel)
	m, _ = ip.Update(tea.KeyMsg{Type: tea.KeyEnter})
	ip = m.(importPickerModel)
	if !ip.done || len(ip.chosen()) != 3 {
		t.Fatalf("expected 3 chosen from import picker, got done=%v len=%d", ip.done, len(ip.chosen()))
	}
}

func TestBrowseModelFilterAndActions(t *testing.T) {
	file := writeUXManifest(t)
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	bm := newBrowseModel(nil, &Options{File: file, Workers: 2}, cfg)
	// Simulate status loaded.
	nm, _ := bm.Update(browseStatusLoadedMsg{
		statuses: map[string]envkit.StatusResult{
			"kubectl": {Package: cfg.Packages[0], Installed: false},
			"helm":    {Package: cfg.Packages[1], Installed: true},
			"ruff":    {Package: cfg.Packages[2], Installed: false},
		},
	})
	bm = nm.(browseModel)
	if len(bm.filtered) != 3 {
		t.Fatalf("expected 3 items, got %d", len(bm.filtered))
	}

	// Press 'f' -> Installed only (helm).
	nm, _ = bm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	bm = nm.(browseModel)
	if len(bm.filtered) != 1 || bm.pkgs[bm.filtered[0]].Label() != "helm" {
		t.Fatalf("expected only helm in installed filter, got %d", len(bm.filtered))
	}
	// Press 'f' -> Missing only (kubectl, ruff).
	nm, _ = bm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	bm = nm.(browseModel)
	if len(bm.filtered) != 2 {
		t.Fatalf("expected 2 missing packages, got %d", len(bm.filtered))
	}

	// Fuzzy match test.
	if !fuzzyMatch("kctl", "kubectl") || fuzzyMatch("zzz", "kubectl") {
		t.Fatalf("unexpected fuzzyMatch result")
	}

	// Press 'e' -> sets pendingEdit.
	nm, _ = bm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	bm = nm.(browseModel)
	if bm.pendingEdit == nil || bm.pendingEdit.Label() != "kubectl" {
		t.Fatalf("expected pendingEdit=kubectl, got %+v", bm.pendingEdit)
	}
	view := bm.View()
	if !strings.Contains(view, "envkit packages browse") ||
		!strings.Contains(view, "tags: k8s, ops") {
		t.Fatalf("expected browse title and tags in View(), got:\n%s", view)
	}
}

func TestBatchProgressModelEventsAndView(t *testing.T) {
	pkgs := []packages.Package{
		{Name: "kubectl", Provider: "brew"},
		{Name: "helm", Provider: "brew"},
		{Name: "ruff", Provider: "uvx"},
	}
	pm := newBatchProgressModel("install", pkgs)
	nm, _ := pm.Update(batchProgressMsg(envkit.ProgressEvent{Package: pkgs[0], Phase: "start"}))
	pm = nm.(batchProgressModel)
	nm, _ = pm.Update(
		batchProgressMsg(envkit.ProgressEvent{Package: pkgs[0], Phase: "done", Status: "installed"}),
	)
	pm = nm.(batchProgressModel)
	nm, _ = pm.Update(
		batchProgressMsg(envkit.ProgressEvent{Package: pkgs[2], Phase: "done", Status: "failed"}),
	)
	pm = nm.(batchProgressModel)

	if pm.done != 2 || pm.failed != 1 {
		t.Fatalf("expected done=2 failed=1, got done=%d failed=%d", pm.done, pm.failed)
	}
	view := pm.View()
	if !strings.Contains(view, "Progress:") || !strings.Contains(view, "2/3") ||
		strings.Contains(view, "brew") ||
		strings.Contains(view, "uvx") {
		t.Fatalf("unexpected progress view:\n%s", view)
	}
}

func TestBrowseCurrentVersionAndSudoPrompt(t *testing.T) {
	file := writeUXManifest(t)
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Packages[0].Version = "1.32.0"
	cfg.Packages[0].Sudo = true

	bm := newBrowseModel(nil, &Options{File: file, Workers: 2}, cfg)
	nm, _ := bm.Update(browseStatusLoadedMsg{
		statuses: map[string]envkit.StatusResult{
			"kubectl": {Package: cfg.Packages[0], Installed: true},
			"helm":    {Package: cfg.Packages[1], Installed: true},
		},
		versions: map[string]string{
			"kubectl": "1.31.0",
			"helm":    "3.16.4",
		},
	})
	bm = nm.(browseModel)
	view := bm.View()
	if !strings.Contains(view, "version: 1.31.0 (pinned: 1.32.0)") ||
		!strings.Contains(view, "status: installed") {
		t.Fatalf("expected installed + pinned version in detail box, got:\n%s", view)
	}

	// Verify lazy Tier 2 version message updates detail view.
	nm, _ = bm.Update(browseVersionLoadedMsg{label: "ruff", version: "0.8.2"})
	bm = nm.(browseModel)
	if bm.versions["ruff"] != "0.8.2" {
		t.Fatalf("expected ruff version 0.8.2, got %q", bm.versions["ruff"])
	}

	// Verify ensureSudoAuth prompts when sudoNeedsPromptFn returns true.
	origNeeds := sudoNeedsPromptFn
	origPrompt := sudoPromptFn
	t.Cleanup(func() {
		sudoNeedsPromptFn = origNeeds
		sudoPromptFn = origPrompt
	})

	prompted := false
	sudoNeedsPromptFn = func(context.Context) bool { return true }
	sudoPromptFn = func(*cobra.Command) error {
		prompted = true
		return nil
	}
	dummyCmd := &cobra.Command{}
	dummyCmd.SetErr(&bytes.Buffer{})
	if err := ensureSudoAuth(dummyCmd); err != nil {
		t.Fatalf("ensureSudoAuth failed: %v", err)
	}
	if !prompted {
		t.Fatal("expected sudoPromptFn to be called")
	}

	// Browse triggerPkgAction returns ExecProcess cmd when sudo required.
	if !anyNeedsSudo([]packages.Package{cfg.Packages[0]}) {
		t.Fatal("expected anyNeedsSudo=true for sudo:true package")
	}
	if cmd := bm.triggerPkgAction("install", cfg.Packages[0], false); cmd == nil {
		t.Fatal("expected sudo ExecProcess tea.Cmd for sudo:true package")
	}
}

func TestBrowseLayoutFilterRefreshAndDialog(t *testing.T) {
	file := writeUXManifest(t)
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	// Many packages in a short terminal must not push the header off screen.
	for i := 0; i < 100; i++ {
		cfg.Packages = append(cfg.Packages, packages.Package{
			Name: fmt.Sprintf("pkg%03d", i), Provider: "brew", Tags: []string{"bulk"},
		})
	}
	bm := newBrowseModel(nil, &Options{File: file, Workers: 2}, cfg)
	nm, _ := bm.Update(tea.WindowSizeMsg{Width: 90, Height: 20})
	bm = nm.(browseModel)
	key := func(r rune) {
		t.Helper()
		nm, _ := bm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		bm = nm.(browseModel)
	}
	assertFits := func(view string) {
		t.Helper()
		lines := strings.Split(view, "\n")
		if len(lines) > 20 {
			t.Fatalf("view has %d lines, terminal has 20:\n%s", len(lines), view)
		}
		for _, line := range lines {
			if w := lipgloss.Width(line); w > 90 {
				t.Fatalf("line is %d cells wide, terminal has 90: %q", w, line)
			}
		}
	}
	assertFits(bm.View())

	// A single "/" opens the search input, and typed text filters at once.
	key('/')
	view := bm.View()
	assertFits(view)
	if !bm.filtering || !strings.Contains(strings.Split(view, "\n")[1], "Filter: >") {
		t.Fatalf("expected search input on line 2 after one '/', got:\n%s", view)
	}
	key('s')
	if got := bm.filterInput.Value(); got != "s" {
		t.Fatalf("expected filter value %q, got %q", "s", got)
	}
	if !strings.Contains(strings.Split(bm.View(), "\n")[1], "> s") {
		t.Fatalf("expected typed filter text on line 2, got:\n%s", bm.View())
	}
	nm, _ = bm.Update(tea.KeyMsg{Type: tea.KeyEsc})
	bm = nm.(browseModel)
	nm, _ = bm.Update(tea.KeyMsg{Type: tea.KeyEsc})
	bm = nm.(browseModel)
	if bm.filtering || bm.filterInput.Value() != "" {
		t.Fatalf("expected esc to close and clear the filter")
	}

	// Refresh progress shows "<current>/<total> <package>" and ends cleanly.
	bm.statusGen = 7
	bm.loading = true
	nm, _ = bm.Update(browseStatusItemMsg{
		gen:   7,
		res:   envkit.StatusResult{Package: cfg.Packages[1], Installed: true},
		done:  12,
		total: 103,
	})
	bm = nm.(browseModel)
	if view := bm.View(); !strings.Contains(view, "12/103 helm") {
		t.Fatalf("expected live refresh progress, got:\n%s", view)
	}
	if !bm.statuses["helm"].Installed {
		t.Fatal("expected streamed status to apply immediately")
	}
	// Messages from a superseded refresh are ignored.
	nm, _ = bm.Update(browseStatusLoadedMsg{gen: 6, statuses: map[string]envkit.StatusResult{}})
	bm = nm.(browseModel)
	if !bm.loading {
		t.Fatal("stale refresh result must not end the current refresh")
	}
	nm, _ = bm.Update(browseStatusLoadedMsg{gen: 7, statuses: map[string]envkit.StatusResult{
		"helm": {Package: cfg.Packages[1], Installed: true},
	}})
	bm = nm.(browseModel)
	if bm.loading || strings.Contains(bm.View(), "12/103") {
		t.Fatalf("expected progress to clear when refresh completes, got:\n%s", bm.View())
	}

	// Upgrading shows "upgrading <name>..." until the result arrives.
	bm.cursor = 1 // helm, installed
	key('u')
	if view := bm.View(); !bm.busy || !strings.Contains(view, "upgrading helm...") {
		t.Fatalf("expected upgrading notice while busy, got:\n%s", view)
	}
	bm.busy = false
	bm.applyActionResult(browseActionDoneMsg{action: "upgrade", pkg: "helm", outcome: "upgraded"})
	if view := bm.View(); !strings.Contains(view, "upgrade helm succeeded") {
		t.Fatalf("expected success notice, got:\n%s", view)
	}
	// Upgrading a package that is not installed does not claim success.
	bm.statuses["kubectl"] = envkit.StatusResult{Package: cfg.Packages[0]}
	bm.cursor = 0
	key('u')
	if bm.busy || !strings.Contains(bm.notice, "not installed") {
		t.Fatalf("expected not-installed notice, got busy=%v notice=%q", bm.busy, bm.notice)
	}

	// "a" opens the add wizard as a dialog over the list; Esc closes it.
	key('a')
	view = bm.View()
	assertFits(view)
	nm, _ = bm.Update(tea.WindowSizeMsg{Width: 90, Height: 32})
	bm = nm.(browseModel)
	view = bm.View()
	if bm.wizard == nil || !strings.Contains(view, "Select a provider:") ||
		!strings.Contains(view, "envkit packages browse") {
		t.Fatalf("expected add wizard dialog over browse view, got:\n%s", view)
	}
	nm, cmd := bm.Update(tea.KeyMsg{Type: tea.KeyEsc})
	bm = nm.(browseModel)
	if bm.wizard != nil || cmd != nil {
		t.Fatalf("expected Esc to close the dialog without quitting browse")
	}
	if !strings.Contains(browseHelpText, "a: add") ||
		!strings.Contains(browseHelpText, "i: install") {
		t.Fatalf("expected help to list add and install keys")
	}
}

func TestEditAutofillsMissingDocsAndDescription(t *testing.T) {
	orig := metadataFetcher
	t.Cleanup(func() { metadataFetcher = orig })
	var gotProv, gotKey string
	metadataFetcher = func(_ context.Context, provider, key, _ string) (packageMetadata, error) {
		gotProv, gotKey = provider, key
		return packageMetadata{
			Description: "Fetched desc",
			Docs:        "https://fetched.example",
			Source:      "brew",
		}, nil
	}
	cfg := &envkit.Config{}

	// Both empty: both are filled.
	em := newEditModel(cfg, packages.Package{Name: "jq", Provider: "brew"})
	cmd := em.fetchMissingMetadataCmd()
	if cmd == nil {
		t.Fatal("expected a metadata fetch when docs and description are empty")
	}
	nm, _ := em.Update(cmd())
	em = nm.(editModel)
	p := em.wiz.res.Package
	if gotProv != "brew" || gotKey != "jq" || p.Description != "Fetched desc" ||
		p.Docs != "https://fetched.example" {
		t.Fatalf("expected autofill from brew/jq, got prov=%q key=%q pkg=%+v", gotProv, gotKey, p)
	}
	if !strings.Contains(em.View(), "auto-filled description and docs from brew") {
		t.Fatalf("expected autofill note in view, got:\n%s", em.View())
	}

	// An existing value is kept; only the empty field is filled.
	em = newEditModel(cfg, packages.Package{Name: "jq", Provider: "brew", Description: "Mine"})
	nm, _ = em.Update(em.fetchMissingMetadataCmd()())
	p = nm.(editModel).wiz.res.Package
	if p.Description != "Mine" || p.Docs != "https://fetched.example" {
		t.Fatalf("expected existing description kept and docs filled, got %+v", p)
	}

	// Nothing missing, or no metadata source: no fetch.
	full := packages.Package{Name: "jq", Provider: "brew", Description: "d", Docs: "https://x"}
	if newEditModel(cfg, full).fetchMissingMetadataCmd() != nil {
		t.Fatal("expected no fetch when both values are set")
	}
	if newEditModel(
		cfg,
		packages.Package{Name: "tool", Provider: "curl"},
	).fetchMissingMetadataCmd() !=
		nil {
		t.Fatal("expected no fetch when the package has no lookup identifier")
	}
}

func TestMetadataLookupKeyAndGitHubRepo(t *testing.T) {
	keys := []struct {
		pkg  packages.Package
		want string
	}{
		{packages.Package{Name: "jq", Provider: "brew"}, "jq"},
		{packages.Package{Name: "ts", Provider: "npm", Package: "typescript"}, "typescript"},
		{packages.Package{Name: "ruff", Provider: "uvx", Package: "ruff"}, "ruff"},
		{
			packages.Package{Name: "x", Provider: "pip", URL: "git+https://github.com/o/r"},
			"git+https://github.com/o/r",
		},
		{
			packages.Package{Name: "air", Provider: "go", URL: "github.com/air-verse/air"},
			"github.com/air-verse/air",
		},
		{packages.Package{Name: "htop", Provider: "macports"}, "htop"},
		{packages.Package{Name: "tool", Provider: "curl"}, ""},
	}
	for _, tc := range keys {
		if got, _ := metadataLookupKey(tc.pkg); got != tc.want {
			t.Errorf("metadataLookupKey(%s %s) = %q, want %q", tc.pkg.Provider, tc.pkg.Name, got, tc.want)
		}
	}
	repos := map[string]string{
		"https://github.com/o/r":                              "o/r",
		"git@github.com:o/r.git":                              "o/r",
		"git+https://github.com/o/r@v1.2.0":                   "o/r",
		"github.com/o/r/cmd/tool":                             "o/r",
		"https://raw.githubusercontent.com/o/r/main/i.sh":     "o/r",
		"https://github.com/o/r/releases/download/v1/tool.gz": "o/r",
		"https://www.github.com/o/r":                          "o/r",
		"https://notgithub.com/o/r":                           "",
		"https://example.com/install.sh":                      "",
		"golang.org/x/tools/gopls":                            "",
		"ruff":                                                "",
	}
	for raw, want := range repos {
		if got := gitHubRepoFromURL(raw); got != want {
			t.Errorf("gitHubRepoFromURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestImportScansAllProvidersByDefault(t *testing.T) {
	origSearcher := helmGitHubSearcher
	t.Cleanup(func() { helmGitHubSearcher = origSearcher })
	helmGitHubSearcher = func(_ context.Context, name string) (string, error) {
		return "https://github.com/example/helm-" + name, nil
	}

	existing := []packages.Package{{Name: "jq", Provider: "brew"}}
	runner := stubRunner{
		outputs: map[string]string{
			"brew leaves":         "jq\nripgrep\n",
			"brew list --cask -1": "ghostty\n",
			"asdf plugin list":    "nodejs\nripgrep\n",
		},
		errs: map[string]error{
			"uv tool list":                  errors.New("uv not found"),
			"npm list -g --depth=0 --json":  errors.New("npm not found"),
			"pnpm list -g --depth=0 --json": errors.New("pnpm not found"),
			"helm plugin list":              errors.New("helm not found"),
			"port echo requested":           errors.New("port not found"),
			"go env GOBIN":                  errors.New("go not found"),
		},
	}
	found, skipped := discoverAllImportCandidates(context.Background(), runner, existing)
	var got []string
	for _, p := range found {
		got = append(got, p.Label()+":"+p.Provider)
	}
	// jq is already in the manifest; ripgrep is offered once (brew scans first).
	want := "ghostty:brew nodejs:asdf ripgrep:brew"
	if strings.Join(got, " ") != want {
		t.Fatalf("candidates = %q, want %q", strings.Join(got, " "), want)
	}
	if len(skipped) != 6 || !strings.Contains(skipped[0].Error(), "uvx") {
		t.Fatalf("expected 6 skipped providers starting with uvx, got %v", skipped)
	}
	view := newImportPickerModel("all", found).View()
	if !strings.Contains(view, "brew") || !strings.Contains(view, "asdf") {
		t.Fatalf("expected provider shown per row, got:\n%s", view)
	}
}

func TestImportDiscoveryNpmPnpmHelmMacportsGo(t *testing.T) {
	origSearcher := helmGitHubSearcher
	t.Cleanup(func() { helmGitHubSearcher = origSearcher })
	helmGitHubSearcher = func(_ context.Context, name string) (string, error) {
		return "https://github.com/databus23/helm-" + name, nil
	}

	tmp := t.TempDir()
	// npm package.json with custom bin name
	npmRoot := filepath.Join(tmp, "npm-root")
	if err := os.MkdirAll(filepath.Join(npmRoot, "@opencode", "cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(npmRoot, "@opencode", "cli", "package.json"),
		[]byte(`{"bin":{"opencode":"bin/opencode.js"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// pnpm package.json with custom bin name
	pnpmPkgDir := filepath.Join(tmp, "pnpm-mdclean")
	if err := os.MkdirAll(pnpmPkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pnpmPkgDir, "package.json"),
		[]byte(`{"bin":{"mdclean":"cli.js"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// helm local plugin dir with .git/config for "secrets"; "diff" falls back to GitHub search.
	helmDir := filepath.Join(tmp, "helm-plugins")
	if err := os.MkdirAll(filepath.Join(helmDir, "helm-secrets", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(helmDir, "helm-secrets", ".git", "config"),
		[]byte(
			"[remote \"origin\"]\n\turl = git@github.com:jkroepke/helm-secrets.git\n",
		),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	// go bin dir with one `go install` binary (h1 sum) and two local builds ((devel) / +dirty).
	goBin := filepath.Join(tmp, "gobin")
	if err := os.MkdirAll(goBin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{"dlv", "localdev", "dirtybin"} {
		if err := os.WriteFile(filepath.Join(goBin, b), []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	runner := stubRunner{
		outputs: map[string]string{
			"npm list -g --depth=0 --json": `{
				"dependencies": {
					"npm": {"version": "10.0.0"},
					"corepack": {"version": "0.28.0"},
					"@opencode/cli": {"version": "2.6.7"},
					"local-link": {"version": "1.0.0", "resolved": "file:../local-link"},
					"typescript": {"version": "5.8.0"}
				}
			}`,
			"npm root -g": npmRoot,
			"pnpm list -g --depth=0 --json": fmt.Sprintf(`[{
				"dependencies": {
					"pnpm": {"version": "12.0.0"},
					"markdown-cleaner-cli": {"version": "0.1.5", "path": %q},
					"linked": {"version": "link:../linked"}
				}
			}]`, pnpmPkgDir),
			"helm plugin list":    "NAME\tVERSION\tDESCRIPTION\ndiff\t3.15.6\tdiff plugin\nsecrets\t4.6.0\tsecrets plugin\n",
			"helm env":            fmt.Sprintf("HELM_PLUGINS=%q\n", helmDir),
			"port echo requested": "htop\nffmpeg +gpl2 +nonfree\n",
			"go env GOBIN":        goBin,
			"go version -m " + filepath.Join(goBin, "dlv"):      "dlv: go1.27\n\tpath\tgithub.com/go-delve/delve/cmd/dlv\n\tmod\tgithub.com/go-delve/delve\tv1.28.0\th1:abc123=\n",
			"go version -m " + filepath.Join(goBin, "localdev"): "localdev: go1.27\n\tpath\tgithub.com/me/app/cmd/localdev\n\tmod\tgithub.com/me/app\t(devel)\n",
			"go version -m " + filepath.Join(goBin, "dirtybin"): "dirtybin: go1.27\n\tpath\tgithub.com/me/app/cmd/dirtybin\n\tmod\tgithub.com/me/app\tv0.0.0-2026+dirty\n",
		},
	}

	npmCands, err := discoverImportCandidates(context.Background(), runner, "npm", nil)
	if err != nil || len(npmCands) != 2 {
		t.Fatalf("npm = %+v err=%v, want 2 candidates", npmCands, err)
	}
	if npmCands[0].Name != "@opencode/cli" || npmCands[0].Executable != "opencode" ||
		npmCands[1].Name != "typescript" {
		t.Fatalf("unexpected npm candidates: %+v", npmCands)
	}

	pnpmCands, err := discoverImportCandidates(context.Background(), runner, "pnpm", nil)
	if err != nil || len(pnpmCands) != 1 || pnpmCands[0].Executable != "mdclean" {
		t.Fatalf("pnpm = %+v err=%v, want [markdown-cleaner-cli -> mdclean]", pnpmCands, err)
	}

	helmCands, err := discoverImportCandidates(context.Background(), runner, "helm", nil)
	if err != nil || len(helmCands) != 2 {
		t.Fatalf("helm = %+v err=%v, want 2 candidates", helmCands, err)
	}
	if helmCands[0].Name != "diff" || helmCands[0].URL != "https://github.com/databus23/helm-diff" ||
		helmCands[1].Name != "secrets" || helmCands[1].URL != "https://github.com/jkroepke/helm-secrets" {
		t.Fatalf("unexpected helm candidates: %+v", helmCands)
	}

	mpCands, err := discoverImportCandidates(context.Background(), runner, "macports", nil)
	if err != nil || len(mpCands) != 2 {
		t.Fatalf("macports = %+v err=%v, want 2 candidates", mpCands, err)
	}
	if mpCands[0].Name != "ffmpeg" || mpCands[0].Package != "ffmpeg +gpl2 +nonfree" ||
		mpCands[1].Name != "htop" {
		t.Fatalf("unexpected macports candidates: %+v", mpCands)
	}

	goCands, err := discoverImportCandidates(context.Background(), runner, "go", nil)
	if err != nil || len(goCands) != 1 || goCands[0].Name != "dlv" ||
		goCands[0].URL != "github.com/go-delve/delve/cmd/dlv" {
		t.Fatalf("go = %+v err=%v, want only dlv", goCands, err)
	}
}

func TestFitFlexColumnTruncatesOnlyDescription(t *testing.T) {
	headers := []string{"NAME", "DESCRIPTION", "STATUS"}
	rows := [][]string{
		{"terraform-graph-beautifier", strings.Repeat("long description ", 10), "installed"},
		{"jq", "short", "installed"},
	}
	got := fitFlexColumn(headers, rows, 1, 70)
	if got[0][0] != "terraform-graph-beautifier" || got[0][2] != "installed" || got[1][1] != "short" {
		t.Fatalf("only long description cells may change, got %q", got)
	}
	// 70 columns minus open border (1), name (26+3), status (9+3), description frame (3).
	if w := lipgloss.Width(got[0][1]); w != 25 || !strings.HasSuffix(got[0][1], "…") {
		t.Fatalf("description width = %d (%q), want 25 ending in ellipsis", w, got[0][1])
	}
	if rows[0][1] == got[0][1] {
		t.Fatal("input rows must not be modified")
	}
}

func TestSanitizeTableCellAlignsGraphemeAndWcwidth(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"☁️ Live reload for Go apps", "☁ Live reload for Go apps"},
		{"Render markdown on the CLI, with pizzazz! 💅🏻", "Render markdown on the CLI, with pizzazz! 💅"},
		{
			"Jump helps you navigate faster by learning your habits. ✌️",
			"Jump helps you navigate faster by learning your habits. ✌",
		},
		{"🐱 cat alternative written in Go.", "🐱 cat alternative written in Go."},
		{"dev 👨‍💻 tool", "dev 👨 tool"},
		{"line1\nline2\ttab", "line1 line2 tab"},
	}
	for _, tc := range cases {
		got := sanitizeTableCell(tc.in)
		if got != tc.want {
			t.Errorf("sanitizeTableCell(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Render a styled table with all tricky descriptions and verify every line
	// has identical width under both lipgloss (grapheme) and single-rune width.
	var buf bytes.Buffer
	rows := [][]string{
		{"air", "☁️ Live reload for Go apps", "installed"},
		{"gat", "🐱 cat alternative written in Go.", "installed"},
		{"glow", "Render markdown on the CLI, with pizzazz! 💅🏻", "installed"},
		{"jump", "Jump helps you navigate faster by learning your habits. ✌️", "installed"},
	}
	if err := writeStyledTable(
		&buf,
		[]string{"NAME", "DESCRIPTION", "STATUS"},
		rows,
		[]string{"go", "go", "github", "github"},
		1,
	); err != nil {
		t.Fatalf("writeStyledTable failed: %v", err)
	}
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	wantWidth := lipgloss.Width(lines[0])
	for i, line := range lines {
		if w := lipgloss.Width(line); w != wantWidth {
			t.Errorf("line %d lipgloss width = %d, want %d: %q", i, w, wantWidth, line)
		}
	}
}

func TestImportAutofillsDescriptionDocsAndAsdfURL(t *testing.T) {
	orig := metadataFetcher
	t.Cleanup(func() { metadataFetcher = orig })
	metadataFetcher = func(_ context.Context, provider, key, _ string) (packageMetadata, error) {
		if key == "broken" {
			return packageMetadata{}, errors.New("lookup failed")
		}
		return packageMetadata{Description: "desc of " + key, Docs: "https://docs.example/" + key}, nil
	}
	in := []packages.Package{
		{Name: "ripgrep", Provider: "brew"},
		{Name: "broken", Provider: "brew"},
		{Name: "nodejs", Provider: "asdf", URL: "https://github.com/asdf-vm/asdf-nodejs.git"},
	}
	got := enrichImportedPackages(context.Background(), in, 2)
	if got[0].Description != "desc of ripgrep" || got[0].Docs != "https://docs.example/ripgrep" {
		t.Fatalf("expected ripgrep enriched, got %+v", got[0])
	}
	if got[1].Description != "" || got[1].Docs != "" {
		t.Fatalf("failed lookup must leave package unchanged, got %+v", got[1])
	}
	if got[2].Description != "" || got[2].Docs != "" {
		t.Fatalf("asdf must not get plugin-repo text, got %+v", got[2])
	}
	if in[0].Description != "" {
		t.Fatal("input slice must not be modified")
	}

	// asdf discovery records the plugin repository as url.
	runner := stubRunner{outputs: map[string]string{
		"asdf plugin list --urls": "nodejs   https://github.com/asdf-vm/asdf-nodejs.git\nlocal\n",
	}}
	found, err := discoverImportCandidates(context.Background(), runner, "asdf", nil)
	if err != nil || len(found) != 2 {
		t.Fatalf("expected 2 asdf candidates, got %v err=%v", found, err)
	}
	if found[0].Label() != "local" || found[0].URL != "" ||
		found[1].URL != "https://github.com/asdf-vm/asdf-nodejs.git" {
		t.Fatalf("unexpected asdf candidates: %+v", found)
	}
}

func TestNpmRepositoryURL(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{map[string]any{"type": "git", "url": "git+https://github.com/o/r.git"}, "o/r"},
		{"github:o/r", "o/r"},
		{"o/r", "o/r"},
		{"https://gitlab.com/o/r", ""},
		{nil, ""},
	}
	for _, tc := range cases {
		if got := gitHubRepoFromURL(npmRepositoryURL(tc.in)); got != tc.want {
			t.Errorf("repository %v -> %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestProviderColorsAreNeverRed(t *testing.T) {
	// Red is reserved for errors and "not installed" markers.
	red := map[string]bool{"31": true, "91": true, "38;5;1": true, "38;5;9": true, "38;5;196": true}
	names := []string{"unknown"}
	for _, opt := range wizardProviders {
		names = append(names, opt.name)
	}
	for _, name := range names {
		if code := providerColor(name); red[code] {
			t.Errorf("provider %s uses red color code %s", name, code)
		}
	}
}

func TestBrowseUpgradeNoticesShowVersions(t *testing.T) {
	file := writeUXManifest(t)
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	bm := newBrowseModel(nil, &Options{File: file, Workers: 2}, cfg)
	helm := cfg.Packages[1]
	bm.statuses["helm"] = envkit.StatusResult{Package: helm, Installed: true}
	bm.versions["helm"] = "3.16.4"
	bm.cursor = 1

	nm, _ := bm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'u'}})
	bm = nm.(browseModel)
	if !strings.Contains(bm.busyMsg, "upgrading helm (current 3.16.4)") {
		t.Fatalf("expected current version while upgrading, got %q", bm.busyMsg)
	}

	bm.applyActionResult(browseActionDoneMsg{
		action: "upgrade", pkg: "helm", pkgObj: helm,
		outcome: envkit.StatusAlreadyLatest, fromVer: "3.16.4", toVer: "3.16.4",
	})
	if bm.notice != "helm is already at the latest version (3.16.4)" || bm.noticeIsErr {
		t.Fatalf("unexpected already-latest notice %q", bm.notice)
	}

	bm.applyActionResult(browseActionDoneMsg{
		action: "upgrade", pkg: "helm", pkgObj: helm,
		outcome: "upgraded", fromVer: "3.16.4", toVer: "3.17.0",
	})
	if bm.notice != "upgrade helm succeeded: 3.16.4 → 3.17.0" {
		t.Fatalf("unexpected upgraded notice %q", bm.notice)
	}

	// Version unknown: plain success, no invented versions.
	bm.applyActionResult(
		browseActionDoneMsg{action: "upgrade", pkg: "helm", pkgObj: helm, outcome: "upgraded"},
	)
	if bm.notice != "upgrade helm succeeded" {
		t.Fatalf("unexpected plain notice %q", bm.notice)
	}
}

func TestCtrlCCancelsRunningActions(t *testing.T) {
	ctrlC := tea.KeyMsg{Type: tea.KeyCtrlC}

	// Batch progress view: first Ctrl+C cancels, second force quits.
	cancelled := false
	pm := newBatchProgressModel(
		"upgrade",
		[]packages.Package{{Name: "a", Provider: "brew"}, {Name: "b", Provider: "brew"}},
	)
	pm.cancel = func() { cancelled = true }
	nm, cmd := pm.Update(ctrlC)
	pm = nm.(batchProgressModel)
	if !cancelled || !pm.cancelling || cmd != nil {
		t.Fatalf(
			"first Ctrl+C must cancel and keep waiting: cancelled=%v cancelling=%v",
			cancelled,
			pm.cancelling,
		)
	}
	if !strings.Contains(pm.View(), "interrupting") {
		t.Fatalf("expected interrupting note, got:\n%s", pm.View())
	}
	if _, cmd = pm.Update(ctrlC); cmd == nil {
		t.Fatal("second Ctrl+C must quit")
	}

	// Browse: Ctrl+C during an action cancels it and keeps the manifest.
	file := writeUXManifest(t)
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	bm := newBrowseModel(nil, &Options{File: file, Workers: 2}, cfg)
	bm.statuses["helm"] = envkit.StatusResult{Package: cfg.Packages[1], Installed: true}
	bm.cursor = 1
	m2, _ := bm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m2, _ = m2.(browseModel).Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	bm = m2.(browseModel)
	if !bm.busy || bm.actionCancel == nil {
		t.Fatal("expected uninstall to be running")
	}
	m2, cmd = bm.Update(ctrlC)
	bm = m2.(browseModel)
	if !bm.cancelling || cmd != nil || !strings.Contains(bm.busyMsg, "cancelling") {
		t.Fatalf(
			"first Ctrl+C must cancel, not quit: cancelling=%v busyMsg=%q",
			bm.cancelling,
			bm.busyMsg,
		)
	}
	m2, _ = bm.Update(
		browseActionDoneMsg{
			action: "uninstall",
			pkg:    "helm",
			pkgObj: cfg.Packages[1],
			err:    context.Canceled,
		},
	)
	bm = m2.(browseModel)
	if bm.busy || bm.notice != "uninstall helm cancelled" {
		t.Fatalf("expected cancelled notice, got busy=%v notice=%q", bm.busy, bm.notice)
	}
	after, err := envkit.Load(file)
	if err != nil || len(after.Packages) != len(cfg.Packages) {
		t.Fatalf("cancelled uninstall must keep the manifest entry (err=%v)", err)
	}
	// Idle Ctrl+C quits.
	if _, cmd = bm.Update(ctrlC); cmd == nil {
		t.Fatal("idle Ctrl+C must quit")
	}
}
