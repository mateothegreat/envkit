package packages

import (
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
)

func sendKeys(m wizardModel, keys ...tea.KeyMsg) wizardModel {
	var tm tea.Model = m
	for _, k := range keys {
		tm, _ = tm.Update(k)
	}
	return tm.(wizardModel)
}

func typeString(m wizardModel, s string) wizardModel {
	var tm tea.Model = m
	for _, r := range s {
		tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return tm.(wizardModel)
}

func keyEnter() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyEnter} }
func keyDown() tea.KeyMsg  { return tea.KeyMsg{Type: tea.KeyDown} }
func keyEsc() tea.KeyMsg   { return tea.KeyMsg{Type: tea.KeyEsc} }
func keySpace() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}} }
func keyCtrlC() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyCtrlC} }

func stepKeys(steps []wizardStep) []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = s.key
	}
	return out
}

func TestWizardProviderSpecificSteps(t *testing.T) {
	cfg := &envkit.Config{Packages: []packages.Package{{Name: "uv", Provider: "asdf"}}}
	m := newWizardModel(wizardModeAdd, cfg, wizardResult{IsNewPackage: true})

	cases := []struct {
		provider string
		wantHas  []string
		wantNo   []string
	}{
		{
			"brew",
			[]string{"cask", "needs_tap", "tap", "package", "version"},
			[]string{"url", "interpreter", "save"},
		},
		{"go", []string{"url", "version"}, []string{"tap", "interpreter", "save"}},
		{"curl", []string{"url", "interpreter", "target", "sudo"}, []string{"tap", "save", "version"}},
		{"git", []string{"url", "version", "save", "target"}, []string{"tap", "interpreter"}},
		{"github", []string{"url", "version", "target"}, []string{"tap", "interpreter", "save"}},
		{"npm", []string{"package", "version"}, []string{"url", "tap", "interpreter", "save"}},
		{"pnpm", []string{"package", "version"}, []string{"url", "tap", "interpreter", "save"}},
		{"uvx", []string{"package", "url", "version"}, []string{"tap", "interpreter", "save"}},
		{"pip", []string{"package", "url", "version"}, []string{"tap", "interpreter", "save"}},
		{"helm", []string{"url", "version"}, []string{"tap", "interpreter", "save"}},
		{
			"macports",
			[]string{"package", "version"},
			[]string{"url", "tap", "cask", "interpreter", "save"},
		},
		{"asdf", []string{"url", "version"}, []string{"tap", "interpreter", "save"}},
	}

	for _, tc := range cases {
		keys := stepKeys(m.buildNewPackageSteps(tc.provider))
		keySet := make(map[string]bool, len(keys))
		for _, k := range keys {
			keySet[k] = true
		}
		for _, want := range tc.wantHas {
			if !keySet[want] {
				t.Errorf("provider %q missing step %q (got %v)", tc.provider, want, keys)
			}
		}
		for _, forbid := range tc.wantNo {
			if keySet[forbid] {
				t.Errorf("provider %q should not ask step %q (got %v)", tc.provider, forbid, keys)
			}
		}
	}
}

func TestWizardAddUvxFlowAndValidation(t *testing.T) {
	cfg := &envkit.Config{
		Packages: []packages.Package{
			{Name: "uv", Executable: "uv", Provider: "asdf"},
		},
	}
	m := newWizardModel(wizardModeAdd, cfg, wizardResult{IsNewPackage: true})

	// Navigate to "uvx" (last provider in wizardProviders).
	for i := 0; i < len(wizardProviders)-1; i++ {
		m = sendKeys(m, keyDown())
	}
	m = sendKeys(m, keyEnter())
	if m.res.Package.Provider != "uvx" || m.stage != stageForm {
		t.Fatalf("expected uvx form stage, got provider=%q stage=%v", m.res.Package.Provider, m.stage)
	}

	// Name: "httptap"
	m = typeString(m, "httptap")
	m = sendKeys(m, keyEnter())
	// Executable: leave blank (defaults to name)
	m = sendKeys(m, keyEnter())
	// Package: replace prefilled "httptap" with "httptap[completion]"
	m.input.SetValue("httptap[completion]")
	m = sendKeys(m, keyEnter())
	// URL: test invalid bare URL triggers inline error, then clear & skip.
	m = typeString(m, "invalid-url")
	m = sendKeys(m, keyEnter())
	if m.errMsg == "" {
		t.Fatalf("expected inline validation error for invalid uvx url")
	}
	m.input.SetValue("")
	m = sendKeys(m, keyEnter())
	// Version: keep default "latest"
	m = sendKeys(m, keyEnter())
	// Docs:
	m = typeString(m, "https://docs.httptap.dev")
	m = sendKeys(m, keyEnter())
	// Description:
	m = typeString(m, "HTTP waterfall inspector")
	m = sendKeys(m, keyEnter())
	// Tags:
	m = typeString(m, "http,testing")
	m = sendKeys(m, keyEnter())
	// Dependencies: test unknown dep error, then valid "uv"
	m = typeString(m, "nope")
	m = sendKeys(m, keyEnter())
	if !strings.Contains(m.errMsg, "unknown dependency") {
		t.Fatalf("expected unknown dependency error, got %q", m.errMsg)
	}
	m.input.SetValue("uv")
	m = sendKeys(m, keyEnter())
	// Commands: add one command, then Enter on empty to finish.
	m = typeString(m, "httptap --version")
	m = sendKeys(m, keyEnter())
	m = sendKeys(m, keyEnter())
	// Sudo step appears dynamically because a command was added: leave No, press Enter.
	if m.currentStep().key != "sudo" {
		t.Fatalf("expected dynamic sudo step after adding command, got %q", m.currentStep().key)
	}
	m = sendKeys(m, keyEnter())
	// Install now? defaults to Yes, so pressing Enter keeps Install=true.
	if m.currentStep().key != "install" || !m.boolVal {
		t.Fatalf(
			"expected install step defaulting to Yes, got step=%q boolVal=%v",
			m.currentStep().key,
			m.boolVal,
		)
	}
	m = sendKeys(m, keyEnter())

	if m.stage != stageConfirm {
		t.Fatalf(
			"expected stageConfirm, got %v (step=%q err=%q)",
			m.stage,
			m.currentStep().key,
			m.errMsg,
		)
	}
	if !strings.Contains(m.View(), "httptap[completion]") {
		t.Fatalf("confirm view should render YAML preview:\n%s", m.View())
	}

	// Confirm!
	m = sendKeys(m, keyEnter())
	if !m.done || m.cancelled {
		t.Fatalf("expected done=true cancelled=false, got done=%v cancelled=%v", m.done, m.cancelled)
	}
	p := m.res.Package
	if p.Name != "httptap" || p.Executable != "httptap" || p.Package != "httptap[completion]" ||
		p.Provider != "uvx" || p.Version != "latest" || p.Docs != "https://docs.httptap.dev" ||
		!reflect.DeepEqual(p.Tags, []string{"http", "testing"}) ||
		!reflect.DeepEqual(p.Commands, []string{"httptap --version"}) ||
		len(p.Dependencies) != 1 || p.Dependencies[0].Name != "uv" || !m.res.Install {
		t.Fatalf("unexpected wizard result: %+v", m.res)
	}
}

func TestWizardInstallExistingPackagesFlow(t *testing.T) {
	cfg := &envkit.Config{
		Packages: []packages.Package{
			{Name: "ripgrep", Executable: "rg", Provider: "brew"},
			{Name: "jq", Executable: "jq", Provider: "brew"},
		},
	}
	m := newWizardModel(wizardModeInstall, cfg, wizardResult{})

	// Choose "brew" (index 1: after asdf).
	m = sendKeys(m, keyDown(), keyEnter())
	if m.stage != stageInstallChoice {
		t.Fatalf("expected stageInstallChoice for brew, got %v", m.stage)
	}
	// Choose option 0 ("Install existing brew package(s)").
	m = sendKeys(m, keyEnter())
	if m.stage != stageSelectPackages {
		t.Fatalf("expected stageSelectPackages, got %v", m.stage)
	}
	// Pressing Enter with nothing selected shows error.
	m = sendKeys(m, keyEnter())
	if m.errMsg == "" {
		t.Fatalf("expected error when no package selected")
	}
	// Select ripgrep with Space and continue.
	m = sendKeys(m, keySpace(), keyEnter())
	if m.stage != stageForm || !reflect.DeepEqual(m.res.SelectedNames, []string{"ripgrep"}) {
		t.Fatalf(
			"expected form with SelectedNames=[ripgrep], got stage=%v names=%v",
			m.stage,
			m.res.SelectedNames,
		)
	}
	// Enter tags on existing install flow.
	if m.currentStep().key != "extra_tags" {
		t.Fatalf("expected extra_tags step first, got %q", m.currentStep().key)
	}
	m = typeString(m, "search,cli")
	m = sendKeys(m, keyEnter())
	// Skip extra deps.
	m = sendKeys(m, keyEnter())
	// Add extra command, then finish commands.
	m = typeString(m, "echo done")
	m = sendKeys(m, keyEnter(), keyEnter())
	// Sudo appears because extra command was added: select Yes.
	m = sendKeys(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}, keyEnter())
	if m.stage != stageConfirm {
		t.Fatalf("expected stageConfirm, got %v", m.stage)
	}
	if !strings.Contains(m.View(), "Tags: search, cli") {
		t.Fatalf("expected Tags summary in confirm view:\n%s", m.View())
	}
	// Back with Esc, then forward again, then confirm.
	m = sendKeys(m, keyEsc())
	if m.stage != stageForm {
		t.Fatalf("expected Esc from confirm to return to stageForm, got %v", m.stage)
	}
	m = sendKeys(m, keyEnter(), keyEnter())
	if !m.done || m.res.IsNewPackage || !m.res.ExtraSudo ||
		!reflect.DeepEqual(m.res.ExtraTags, []string{"search", "cli"}) ||
		!reflect.DeepEqual(m.res.ExtraCommands, []string{"echo done"}) {
		t.Fatalf("unexpected existing install result: %+v", m.res)
	}
}

func TestWizardInstallEmptyProviderGoesDirectlyToNewFormAndCancel(t *testing.T) {
	cfg := &envkit.Config{Packages: nil}
	m := newWizardModel(wizardModeInstall, cfg, wizardResult{})

	// Pick first provider (asdf) with 0 existing entries -> straight to stageForm.
	m = sendKeys(m, keyEnter())
	if m.stage != stageForm || !m.res.IsNewPackage || !m.res.Install {
		t.Fatalf(
			"expected direct new-package form with Install=true, got stage=%v res=%+v",
			m.stage,
			m.res,
		)
	}
	// Ctrl+C cancels cleanly.
	m = sendKeys(m, keyCtrlC())
	if !m.cancelled || m.done {
		t.Fatalf("expected cancelled=true done=false, got cancelled=%v done=%v", m.cancelled, m.done)
	}
}

func TestWizardBrewFormulaSkipsTapAndCaskWithTapValidates(t *testing.T) {
	cfg := &envkit.Config{Packages: nil}

	// Path 1: Default Formula + No custom tap skips the tap step completely.
	m := newWizardModel(wizardModeAdd, cfg, wizardResult{IsNewPackage: true})
	m = sendKeys(m, keyDown(), keyEnter()) // pick "brew"
	m = typeString(m, "procs")
	m = sendKeys(m, keyEnter()) // name
	m = sendKeys(m, keyEnter()) // executable -> defaults to procs
	if m.currentStep().key != "cask" {
		t.Fatalf("expected cask choice step, got %q", m.currentStep().key)
	}
	m = sendKeys(m, keyEnter()) // default Formula (Cask=false)
	if m.currentStep().key != "needs_tap" {
		t.Fatalf("expected needs_tap step, got %q", m.currentStep().key)
	}
	m = sendKeys(m, keyEnter()) // default No -> skips tap step
	if m.currentStep().key != "package" {
		t.Fatalf("expected tap step to be skipped and land on package, got %q", m.currentStep().key)
	}
	if m.res.Package.Cask || m.res.Package.Tap != "" {
		t.Fatalf("expected Cask=false and empty Tap, got %+v", m.res.Package)
	}

	// Path 2: Cask + Yes custom tap validates owner/repo format inline.
	m2 := newWizardModel(wizardModeAdd, cfg, wizardResult{IsNewPackage: true})
	m2 = sendKeys(m2, keyDown(), keyEnter()) // pick "brew"
	m2 = typeString(m2, "tabularis")
	m2 = sendKeys(m2, keyEnter(), keyEnter()) // name, executable
	// Press 'c' for Cask and Enter.
	m2 = sendKeys(m2, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}}, keyEnter())
	if !m2.res.Package.Cask {
		t.Fatalf("expected Cask=true after selecting Cask")
	}
	// Press 'y' for custom tap and Enter.
	m2 = sendKeys(m2, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}, keyEnter())
	if m2.currentStep().key != "tap" {
		t.Fatalf("expected tap step when needs_tap=Yes, got %q", m2.currentStep().key)
	}
	// Invalid tap without slash is rejected inline.
	m2 = typeString(m2, "procs")
	m2 = sendKeys(m2, keyEnter())
	if m2.errMsg == "" || !strings.Contains(m2.errMsg, "owner/repo") {
		t.Fatalf("expected owner/repo validation error, got %q", m2.errMsg)
	}
	m2.input.SetValue("tabularisdb/tabularis")
	m2 = sendKeys(m2, keyEnter())
	if m2.errMsg != "" || m2.res.Package.Tap != "tabularisdb/tabularis" {
		t.Fatalf("expected valid tap accepted, got err=%q tap=%q", m2.errMsg, m2.res.Package.Tap)
	}
}

func TestInstallCmdAllAndTagsFlagsAndNoWizardFlag(t *testing.T) {
	file := writeTempPackages(t, `---
install_path: ~/.local/bin
packages:
  - name: sh
    executable: sh
    provider: brew
    version: latest
    tags:
      - shell
`)
	// --wizard flag should no longer exist on add or install.
	for _, sub := range []string{"add", "install"} {
		cmd := NewCmd(&Options{File: file, Workers: 2})
		cmd.SetOut(&strings.Builder{})
		cmd.SetErr(&strings.Builder{})
		cmd.SetArgs([]string{sub, "--wizard"})
		if err := cmd.Execute(); err == nil ||
			!strings.Contains(err.Error(), "unknown flag: --wizard") {
			t.Fatalf("%s --wizard: want unknown flag error, got %v", sub, err)
		}
	}

	// --all cannot be combined with positional package names.
	cmd := NewCmd(&Options{File: file, DryRun: true, Workers: 2})
	cmd.SetOut(&strings.Builder{})
	cmd.SetErr(&strings.Builder{})
	cmd.SetArgs([]string{"install", "--all", "sh"})
	if err := cmd.Execute(); err == nil ||
		!strings.Contains(err.Error(), "--all cannot be combined") {
		t.Fatalf("want --all conflict error, got %v", err)
	}

	// --all installs all packages non-interactively in dry-run.
	var out strings.Builder
	cmd = NewCmd(&Options{File: file, DryRun: true, Workers: 2})
	cmd.SetOut(&out)
	cmd.SetErr(&strings.Builder{})
	cmd.SetArgs([]string{"install", "--all"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("install --all failed: %v", err)
	}
	if !strings.Contains(out.String(), "[sh:brew]") {
		t.Fatalf("expected sh in install --all output, got:\n%s", out.String())
	}

	// install sh --tags persists deduplicated tags to YAML.
	cmd = NewCmd(&Options{File: file, Workers: 2})
	cmd.SetOut(&strings.Builder{})
	cmd.SetErr(&strings.Builder{})
	cmd.SetArgs([]string{"install", "sh", "--tags", "SHELL,core,posix"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("install --tags failed: %v", err)
	}
	cfg, err := envkit.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	wantTags := []string{"shell", "core", "posix"}
	if !reflect.DeepEqual(cfg.Packages[0].Tags, wantTags) {
		t.Fatalf("persisted tags = %v, want %v", cfg.Packages[0].Tags, wantTags)
	}
}

func TestWizardAllProvidersAskOptionalTagsAndIgnorePastedEnter(t *testing.T) {
	cfg := &envkit.Config{Packages: nil}
	m := newWizardModel(wizardModeAdd, cfg, wizardResult{IsNewPackage: true})

	// Verify every registered provider (and every wizardProviders option) has an
	// unconditional optional "tags" step in new-package mode and "extra_tags" in
	// existing-install mode.
	allProvs := providers.All()
	if len(wizardProviders) != len(allProvs) {
		t.Fatalf(
			"wizardProviders count = %d, providers.All() = %d",
			len(wizardProviders),
			len(allProvs),
		)
	}
	for name := range allProvs {
		newSteps := m.buildNewPackageSteps(name)
		foundTags := false
		for _, s := range newSteps {
			if s.key == "tags" {
				foundTags = true
				if s.required {
					t.Errorf("provider %q: tags step should be optional", name)
				}
				if s.showIf != nil {
					t.Errorf("provider %q: tags step must not be conditionally hidden", name)
				}
			}
		}
		if !foundTags {
			t.Errorf("provider %q missing tags step in buildNewPackageSteps", name)
		}

		existingSteps := m.buildExistingInstallSteps(name)
		foundExtra := false
		for _, s := range existingSteps {
			if s.key == "extra_tags" {
				foundExtra = true
				if s.required || s.showIf != nil {
					t.Errorf("provider %q: extra_tags step should be optional and always shown", name)
				}
			}
		}
		if !foundExtra {
			t.Errorf("provider %q missing extra_tags step in buildExistingInstallSteps", name)
		}
	}

	// End-to-end github provider walkthrough including pasted description with
	// trailing newline + pasted Enter (must NOT skip the tags prompt).
	gm := newWizardModel(wizardModeAdd, cfg, wizardResult{IsNewPackage: true})
	githubIdx := -1
	for i, opt := range wizardProviders {
		if opt.name == "github" {
			githubIdx = i
			break
		}
	}
	if githubIdx < 0 {
		t.Fatalf("github missing from wizardProviders")
	}
	for i := 0; i < githubIdx; i++ {
		gm = sendKeys(gm, keyDown())
	}
	gm = sendKeys(gm, keyEnter()) // pick github
	gm = typeString(gm, "rsyncy")
	gm = sendKeys(gm, keyEnter()) // name
	gm = sendKeys(gm, keyEnter()) // executable
	gm = typeString(gm, "laktak/rsyncy")
	gm = sendKeys(gm, keyEnter()) // url
	gm = sendKeys(gm, keyEnter()) // version -> latest
	gm = sendKeys(gm, keyEnter()) // target -> blank
	gm = typeString(gm, "https://github.com/laktak/rsyncy")
	gm = sendKeys(gm, keyEnter()) // docs

	if gm.currentStep().key != "description" {
		t.Fatalf("expected description step, got %q", gm.currentStep().key)
	}
	// Simulate pasting a description with trailing newline + pasted Enter.
	gm = sendKeys(gm,
		tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("A status/progress bar for rsync\n"), Paste: true},
		tea.KeyMsg{Type: tea.KeyEnter, Paste: true},
	)
	if gm.currentStep().key != "description" {
		t.Fatalf(
			"pasted newline/Enter should not auto-submit description, landed on %q",
			gm.currentStep().key,
		)
	}
	// Real Enter advances to tags.
	gm = sendKeys(gm, keyEnter())
	if gm.currentStep().key != "tags" {
		t.Fatalf("expected tags step after description for github, got %q", gm.currentStep().key)
	}
	gm = typeString(gm, "rsync,sync,cli")
	gm = sendKeys(gm, keyEnter()) // tags
	gm = sendKeys(gm, keyEnter()) // dependencies
	gm = sendKeys(gm, keyEnter()) // commands
	gm = sendKeys(gm, keyEnter()) // install now? (No)
	gm = sendKeys(gm, keyEnter()) // confirm

	if !gm.done || !reflect.DeepEqual(gm.res.Package.Tags, []string{"rsync", "sync", "cli"}) {
		t.Fatalf("github wizard failed to capture tags: done=%v pkg=%+v", gm.done, gm.res.Package)
	}
	if gm.res.Package.Description != "A status/progress bar for rsync" {
		t.Fatalf("pasted description = %q, want clean trimmed description", gm.res.Package.Description)
	}

	// Simulate raw (non-bracketed) paste with trailing Enter when pasteGuard is enabled,
	// plus jumping straight to tags from Review & confirm via 't'.
	now := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)
	rm := newWizardModel(wizardModeAdd, cfg, wizardResult{IsNewPackage: true})
	rm.pasteGuard = true
	rm.nowFn = func() time.Time { return now }
	for i := 0; i < githubIdx; i++ {
		rm = sendKeys(rm, keyDown())
	}
	rm = sendKeys(rm, keyEnter()) // github
	rm = typeString(rm, "sd")
	now = now.Add(100 * time.Millisecond)
	rm = sendKeys(rm, keyEnter(), keyEnter()) // name, executable
	rm = typeString(rm, "chmln/sd")
	now = now.Add(100 * time.Millisecond)
	rm = sendKeys(rm, keyEnter(), keyEnter(), keyEnter(), keyEnter()) // url, version, target, docs

	if rm.currentStep().key != "description" {
		t.Fatalf("expected description step, got %q", rm.currentStep().key)
	}
	// Non-bracketed paste sends multi-rune KeyRunes (Paste: false) + KeyEnter (Paste: false) within 1ms.
	rm = sendKeys(rm,
		tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Intuitive")},
		tea.KeyMsg{Type: tea.KeySpace},
		tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("alternative)")},
		keyEnter(),
	)
	if rm.currentStep().key != "description" {
		t.Fatalf("raw-pasted trailing Enter should be ignored, landed on %q", rm.currentStep().key)
	}
	// After normal pause, user presses Enter -> lands cleanly on tags.
	now = now.Add(120 * time.Millisecond)
	rm = sendKeys(rm, keyEnter())
	if rm.currentStep().key != "tags" {
		t.Fatalf("expected tags step after description, got %q", rm.currentStep().key)
	}
	// Skip tags, deps, commands, install -> reach stageConfirm, then press 't' to jump back to tags!
	rm = sendKeys(rm, keyEnter(), keyEnter(), keyEnter(), keyEnter())
	if rm.stage != stageConfirm {
		t.Fatalf("expected stageConfirm, got %v", rm.stage)
	}
	if !strings.Contains(rm.View(), "press t to add tags") {
		t.Fatalf("expected missing-tags hint on confirm screen:\n%s", rm.View())
	}
	rm = sendKeys(rm, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	if rm.stage != stageForm || rm.currentStep().key != "tags" {
		t.Fatalf(
			"expected 't' on confirm screen to jump to tags, got stage=%v step=%q",
			rm.stage,
			rm.currentStep().key,
		)
	}
	rm = typeString(rm, "sed,replace")
	now = now.Add(120 * time.Millisecond)
	rm = sendKeys(rm, keyEnter(), keyEnter(), keyEnter(), keyEnter(), keyEnter())
	if !rm.done || !reflect.DeepEqual(rm.res.Package.Tags, []string{"sed", "replace"}) {
		t.Fatalf(
			"expected tags=[sed replace] after 't' edit, got done=%v tags=%v",
			rm.done,
			rm.res.Package.Tags,
		)
	}
}
