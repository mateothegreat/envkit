package packages

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mateothegreat/envkit/envkit"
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
plugins:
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
	if !strings.Contains(joined, "helm\tbrew: Helm charts") || !strings.Contains(joined, "ruff\tuvx: Python linter") {
		t.Fatalf("expected helm and ruff with descriptions, got: %v", items)
	}

	// Provider completion lists all 12 providers and supports comma-separated values.
	pfn := completeProviders()
	allProvs, _ := pfn(nil, nil, "")
	if len(allProvs) != 12 {
		t.Fatalf("expected 12 providers, got %d: %v", len(allProvs), allProvs)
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
	if m.res.Package.Description != "Fast fuzzy finder" || m.res.Package.Docs != "https://github.com/junegunn/fzf" {
		t.Fatalf("expected github metadata auto-filled, got desc=%q docs=%q", m.res.Package.Description, m.res.Package.Docs)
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
	if m2.res.Package.Description != "Desktop terminal" || m2.res.Package.Docs != "https://ghostty.org" {
		t.Fatalf("expected brew metadata auto-filled, got desc=%q docs=%q", m2.res.Package.Description, m2.res.Package.Docs)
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
	if strings.Contains(out.String(), "helm") || !strings.Contains(out.String(), "kubectl") || !strings.Contains(out.String(), "ruff") {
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
	if !strings.Contains(out.String(), "kubectl") || strings.Contains(out.String(), "helm") || strings.Contains(out.String(), "ruff") {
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
	up := newUninstallPickerModel(cfg.Plugins)
	m, _ := up.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	up = m.(uninstallPickerModel)
	m, _ = up.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	up = m.(uninstallPickerModel)
	m, _ = up.Update(tea.KeyMsg{Type: tea.KeyEnter}) // -> confirm stage
	up = m.(uninstallPickerModel)
	if up.stage != 1 || !up.removeYAML || len(up.chosenPackages()) != 1 {
		t.Fatalf("unexpected uninstall picker state: stage=%d remove=%v chosen=%d", up.stage, up.removeYAML, len(up.chosenPackages()))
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
	em := newEditModel(cfg, cfg.Plugins[0]) // kubectl (brew)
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
	existing := []envkit.Package{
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
			"kubectl": {Package: cfg.Plugins[0], Installed: false},
			"helm":    {Package: cfg.Plugins[1], Installed: true},
			"ruff":    {Package: cfg.Plugins[2], Installed: false},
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
	if !strings.Contains(view, "envkit packages browse") || !strings.Contains(view, "tags: k8s, ops") {
		t.Fatalf("expected browse title and tags in View(), got:\n%s", view)
	}
}

func TestBatchProgressModelEventsAndView(t *testing.T) {
	pkgs := []envkit.Package{
		{Name: "kubectl", Provider: "brew"},
		{Name: "helm", Provider: "brew"},
		{Name: "ruff", Provider: "uvx"},
	}
	pm := newBatchProgressModel("install", pkgs)
	nm, _ := pm.Update(batchProgressMsg(envkit.ProgressEvent{Package: pkgs[0], Phase: "start"}))
	pm = nm.(batchProgressModel)
	nm, _ = pm.Update(batchProgressMsg(envkit.ProgressEvent{Package: pkgs[0], Phase: "done", Status: "installed"}))
	pm = nm.(batchProgressModel)
	nm, _ = pm.Update(batchProgressMsg(envkit.ProgressEvent{Package: pkgs[2], Phase: "done", Status: "failed"}))
	pm = nm.(batchProgressModel)

	if pm.done != 2 || pm.failed != 1 {
		t.Fatalf("expected done=2 failed=1, got done=%d failed=%d", pm.done, pm.failed)
	}
	view := pm.View()
	if !strings.Contains(view, "Progress:") || !strings.Contains(view, "2/3") || strings.Contains(view, "brew") || strings.Contains(view, "uvx") {
		t.Fatalf("unexpected progress view:\n%s", view)
	}
}

func TestBrowseCurrentVersionAndSudoPrompt(t *testing.T) {
	file := writeUXManifest(t)
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Plugins[0].Version = "1.32.0"
	cfg.Plugins[0].Sudo = true

	bm := newBrowseModel(nil, &Options{File: file, Workers: 2}, cfg)
	nm, _ := bm.Update(browseStatusLoadedMsg{
		statuses: map[string]envkit.StatusResult{
			"kubectl": {Package: cfg.Plugins[0], Installed: true},
			"helm":    {Package: cfg.Plugins[1], Installed: true},
		},
		versions: map[string]string{
			"kubectl": "1.31.0",
			"helm":    "3.16.4",
		},
	})
	bm = nm.(browseModel)
	view := bm.View()
	if !strings.Contains(view, "provider: brew (1.31.0, pinned: 1.32.0) — installed") {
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
	if !anyNeedsSudo([]envkit.Package{cfg.Plugins[0]}) {
		t.Fatal("expected anyNeedsSudo=true for sudo:true package")
	}
	if cmd := bm.triggerPkgAction("install", cfg.Plugins[0]); cmd == nil {
		t.Fatal("expected sudo ExecProcess tea.Cmd for sudo:true package")
	}
}
