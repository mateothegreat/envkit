package packages_test

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/providers"
)

func noLookPath(string) (string, error) { return "", exec.ErrNotFound }

type fakeRunner struct {
	calls   []string
	outputs map[string]string
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	call := strings.TrimSpace(name + " " + strings.Join(args, " "))
	f.calls = append(f.calls, call)
	return f.outputs[call], nil
}

func TestInstallAsdfResolvesLatest(t *testing.T) {
	r := &fakeRunner{outputs: map[string]string{
		"asdf plugin list": "",
		"asdf latest jq":   "1.7.1\n",
	}}
	m := &envkit.Manager{Runner: r, Providers: providers.All(), Log: io.Discard, LookPath: noLookPath}
	pkgs := []packages.Package{
		{Name: "jq", Executable: "jq", Provider: "asdf", URL: "https://example/asdf-jq.git"},
	}
	if err := m.Install(context.Background(), pkgs); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"asdf list jq",
		"asdf plugin list",
		"asdf plugin add jq https://example/asdf-jq.git",
		"asdf latest jq",
		"asdf install jq 1.7.1",
		"asdf set -u jq 1.7.1",
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls:\n got %v\nwant %v", r.calls, want)
	}
}

func TestDryRunDoesNotMutate(t *testing.T) {
	r := &fakeRunner{}
	m := &envkit.Manager{Runner: r, Providers: providers.All(), DryRun: true, Log: io.Discard}
	pkgs := []packages.Package{{Name: "ffmpeg", Provider: "brew", Executable: "ffmpeg"}}
	if err := m.Uninstall(context.Background(), pkgs); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 0 {
		t.Fatalf("dry run executed %v", r.calls)
	}
}

func TestUninstallNpmAndBrewTap(t *testing.T) {
	r := &fakeRunner{}
	m := &envkit.Manager{Runner: r, Providers: providers.All(), Log: io.Discard}
	pkgs := []packages.Package{
		{
			Name:     "kube-capacity",
			Provider: "brew",
			Package:  "robscott/tap/kube-capacity",
			Tap:      "robscott/tap",
		},
		{Name: "opencode", Provider: "npm"},
	}
	if err := m.Uninstall(context.Background(), pkgs); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"brew uninstall robscott/tap/kube-capacity",
		"npm uninstall -g opencode",
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls:\n got %v\nwant %v", r.calls, want)
	}
}

func TestSelectUnknown(t *testing.T) {
	cfg := &envkit.Config{Packages: []packages.Package{{Name: "jq"}}}
	if _, err := cfg.Select([]string{"nope"}); err == nil {
		t.Fatal("want error for unknown package")
	}
}

// upgradeRunner fakes brew: `brew upgrade <name>` moves name to the version in
// latest, and `brew list --versions` reports the current versions.
type upgradeRunner struct {
	installed map[string]string
	latest    map[string]string
	// outdatedJSON makes `brew outdated --json=v2` answer; when false the
	// query returns nothing and the manager must run every upgrade.
	outdatedJSON bool
	// upgraded lists the packages `brew upgrade` was run for.
	upgraded []string
}

func (u *upgradeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	call := name + " " + strings.Join(args, " ")
	if rest, ok := strings.CutPrefix(call, "brew upgrade "); ok {
		u.upgraded = append(u.upgraded, rest)
		if v, found := u.latest[rest]; found {
			u.installed[rest] = v
		}
		return "", nil
	}
	if call == "brew outdated --json=v2" && u.outdatedJSON {
		var entries []string
		for n, v := range u.latest {
			if u.installed[n] != v {
				entries = append(entries, fmt.Sprintf(`{"name":%q,"current_version":%q}`, n, v))
			}
		}
		return `{"formulae":[` + strings.Join(entries, ",") + `],"casks":[]}`, nil
	}
	if call == "brew list --versions" {
		var b strings.Builder
		for n, v := range u.installed {
			b.WriteString(n + " " + v + "\n")
		}
		return b.String(), nil
	}
	return "", nil
}

func TestUpgradeReportsVersionsAndAlreadyLatest(t *testing.T) {
	r := &upgradeRunner{
		installed: map[string]string{"jq": "1.7.0", "fd": "10.2.0"},
		latest:    map[string]string{"jq": "1.7.1", "fd": "10.2.0"},
	}
	var out strings.Builder
	events := map[string]envkit.ProgressEvent{}
	m := &envkit.Manager{
		Runner:    r,
		Providers: providers.All(),
		Progress:  &out,
		LookPath: func(name string) (string, error) {
			if name == "missing" {
				return "", exec.ErrNotFound
			}
			return "/bin/" + name, nil
		},
		OnProgress: func(ev envkit.ProgressEvent) {
			if ev.Phase == "done" {
				events[ev.Package.Label()] = ev
			}
		},
	}
	pkgs := []packages.Package{
		{Name: "jq", Executable: "jq", Provider: "brew"},
		{Name: "fd", Executable: "fd", Provider: "brew"},
		{Name: "missing", Executable: "missing", Provider: "brew"},
	}
	if err := m.Upgrade(context.Background(), pkgs); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if ev := events["jq"]; ev.Status != "upgraded" || ev.FromVersion != "1.7.0" ||
		ev.ToVersion != "1.7.1" {
		t.Errorf("jq event = %+v, want upgraded 1.7.0 -> 1.7.1", ev)
	}
	if ev := events["fd"]; ev.Status != envkit.StatusAlreadyLatest || ev.ToVersion != "10.2.0" {
		t.Errorf("fd event = %+v, want already latest at 10.2.0", ev)
	}
	if ev := events["missing"]; ev.Status != "not installed" {
		t.Errorf("missing event = %+v, want not installed", ev)
	}
	for _, want := range []string{
		"upgraded 1.7.0 → 1.7.1",
		"already at the latest version (10.2.0)",
		"skipped: not installed",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("progress output missing %q:\n%s", want, out.String())
		}
	}
}

func TestUpgradeSkipsCommandForCurrentPackages(t *testing.T) {
	r := &upgradeRunner{
		installed:    map[string]string{"jq": "1.7.0", "fd": "10.2.0"},
		latest:       map[string]string{"jq": "1.7.1", "fd": "10.2.0"},
		outdatedJSON: true,
	}
	events := map[string]envkit.ProgressEvent{}
	m := &envkit.Manager{
		Runner:    r,
		Providers: providers.All(),
		LookPath:  func(name string) (string, error) { return "/bin/" + name, nil },
		OnProgress: func(ev envkit.ProgressEvent) {
			if ev.Phase == "done" {
				events[ev.Package.Label()] = ev
			}
		},
	}
	pkgs := []packages.Package{
		{Name: "jq", Executable: "jq", Provider: "brew"},
		{Name: "fd", Executable: "fd", Provider: "brew"},
	}
	if err := m.Upgrade(context.Background(), pkgs); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	// Only the outdated package runs `brew upgrade`.
	if !reflect.DeepEqual(r.upgraded, []string{"jq"}) {
		t.Fatalf("brew upgrade ran for %v, want only [jq]", r.upgraded)
	}
	if ev := events["jq"]; ev.Status != "upgraded" || ev.FromVersion != "1.7.0" ||
		ev.ToVersion != "1.7.1" {
		t.Errorf("jq event = %+v, want upgraded 1.7.0 -> 1.7.1", ev)
	}
	if ev := events["fd"]; ev.Status != envkit.StatusAlreadyLatest || ev.ToVersion != "10.2.0" {
		t.Errorf("fd event = %+v, want already latest at 10.2.0", ev)
	}
}

func TestUpgradeStopsStartingPackagesAfterCancel(t *testing.T) {
	r := &upgradeRunner{
		installed: map[string]string{"jq": "1.7.0", "fd": "10.2.0", "rg": "14.0.0"},
		latest:    map[string]string{"jq": "1.7.1", "fd": "10.3.0", "rg": "14.1.0"},
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &envkit.Manager{
		Runner:    r,
		Providers: providers.All(),
		LookPath:  func(name string) (string, error) { return "/bin/" + name, nil },
		OnProgress: func(ev envkit.ProgressEvent) {
			// Cancel as soon as the first package finishes.
			if ev.Phase == "done" {
				cancel()
			}
		},
	}
	pkgs := []packages.Package{
		{Name: "jq", Provider: "brew"},
		{Name: "fd", Provider: "brew"},
		{Name: "rg", Provider: "brew"},
	}
	_ = m.Upgrade(ctx, pkgs)
	if len(r.upgraded) != 1 {
		t.Fatalf("expected 1 upgrade before cancel, got %v", r.upgraded)
	}
}
