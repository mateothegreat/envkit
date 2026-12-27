package providers

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
)

type brewFakeRunner struct {
	calls     [][]string
	queries   map[string]string
	failOnce  map[string]error
	failedKey map[string]bool
}

func (f *brewFakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	cmd := append([]string{name}, args...)
	f.calls = append(f.calls, cmd)
	joined := strings.Join(cmd, " ")
	if f.failOnce != nil && !f.failedKey[joined] {
		if err, ok := f.failOnce[joined]; ok {
			if f.failedKey == nil {
				f.failedKey = make(map[string]bool)
			}
			f.failedKey[joined] = true
			return "", err
		}
	}
	if out, ok := f.queries[joined]; ok {
		return out, nil
	}
	return "", nil
}

func TestBrewProviderFormulaAndCask(t *testing.T) {
	fr := &brewFakeRunner{
		queries: map[string]string{
			"brew list --versions":        "procs 0.14.9\nripgrep 14.1.1\n",
			"brew list --cask --versions": "raycast 1.88.0\nfont-hack-nerd-font 3.4.0\n",
		},
	}
	m := &envkit.Manager{Runner: fr, Providers: All()}
	ctx := context.Background()
	bp := BrewProvider{}

	formula := packages.Package{Name: "procs", Provider: "brew"}
	cask := packages.Package{Name: "raycast", Provider: "brew", Cask: true}
	tapCask := packages.Package{
		Name:     "tabularis",
		Provider: "brew",
		Cask:     true,
		Tap:      "tabularisdb/tabularis",
	}

	if err := bp.Install(ctx, m, formula); err != nil {
		t.Fatalf("Install formula: %v", err)
	}
	if err := bp.Install(ctx, m, cask); err != nil {
		t.Fatalf("Install cask: %v", err)
	}
	if err := bp.Install(ctx, m, tapCask); err != nil {
		t.Fatalf("Install tap cask: %v", err)
	}
	if err := bp.Upgrade(ctx, m, cask); err != nil {
		t.Fatalf("Upgrade cask: %v", err)
	}
	if err := bp.Uninstall(ctx, m, cask); err != nil {
		t.Fatalf("Uninstall cask: %v", err)
	}

	want := [][]string{
		{"brew", "install", "procs"},
		{"brew", "install", "--cask", "raycast"},
		{"brew", "tap", "tabularisdb/tabularis"},
		{"brew", "install", "--cask", "tabularis"},
		{"brew", "upgrade", "--cask", "raycast"},
		{"brew", "uninstall", "--cask", "raycast"},
	}
	if !reflect.DeepEqual(fr.calls, want) {
		t.Fatalf("brew commands mismatch:\ngot:  %#v\nwant: %#v", fr.calls, want)
	}

	ok, err := bp.Status(ctx, m, formula)
	if err != nil || !ok {
		t.Fatalf("Status(formula) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = bp.Status(ctx, m, cask)
	if err != nil || !ok {
		t.Fatalf("Status(cask) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = bp.Status(ctx, m, packages.Package{Name: "procs", Provider: "brew", Cask: true})
	if err != nil || ok {
		t.Fatalf("Status(formula queried as cask) = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestBrewProviderCheckURLAndTapValidation(t *testing.T) {
	bp := BrewProvider{}
	if err := bp.CheckURL(packages.Package{Name: "procs", Provider: "brew"}); err != nil {
		t.Fatalf("valid formula failed: %v", err)
	}
	if err := bp.CheckURL(
		packages.Package{Name: "kube-capacity", Provider: "brew", Tap: "robscott/tap"},
	); err != nil {
		t.Fatalf("valid tap failed: %v", err)
	}
	for _, bad := range []string{"procs", "/tap", "owner/", "a/b/c", "owner/my tap"} {
		if err := bp.CheckURL(packages.Package{Name: "x", Provider: "brew", Tap: bad}); err == nil {
			t.Errorf("expected error for invalid tap %q, got nil", bad)
		}
	}
	if err := bp.CheckURL(
		packages.Package{Name: "x", Provider: "brew", URL: "https://example.com"},
	); err == nil {
		t.Errorf("expected error when brew package sets url")
	}
}

func TestBrewProviderUntrustedTapAutoTrustsAndRetries(t *testing.T) {
	fr := &brewFakeRunner{
		failOnce: map[string]error{
			"brew install --cask skillshare-app": errors.New(
				"Error: Refusing to load cask runkids/tap/skillshare-app from untrusted tap runkids/tap.",
			),
			"brew install kube-capacity": errors.New(
				"Error: Refusing to load formula robscott/tap/kube-capacity from untrusted tap robscott/tap.",
			),
		},
	}
	m := &envkit.Manager{Runner: fr, Providers: All()}
	ctx := context.Background()
	bp := BrewProvider{}

	if err := bp.Install(ctx, m, packages.Package{
		Name: "skillshare-app", Provider: "brew", Tap: "runkids/tap", Cask: true,
	}); err != nil {
		t.Fatalf("Install cask from untrusted tap failed: %v", err)
	}
	if err := bp.Install(ctx, m, packages.Package{
		Name: "kube-capacity", Provider: "brew", Tap: "robscott/tap",
	}); err != nil {
		t.Fatalf("Install formula from untrusted tap failed: %v", err)
	}

	want := [][]string{
		{"brew", "tap", "runkids/tap"},
		{"brew", "install", "--cask", "skillshare-app"},
		{"brew", "trust", "--cask", "runkids/tap/skillshare-app"},
		{"brew", "install", "--cask", "skillshare-app"},
		{"brew", "tap", "robscott/tap"},
		{"brew", "install", "kube-capacity"},
		{"brew", "trust", "--formula", "robscott/tap/kube-capacity"},
		{"brew", "install", "kube-capacity"},
	}
	if !reflect.DeepEqual(fr.calls, want) {
		t.Fatalf("brew trust retry calls mismatch:\ngot:  %#v\nwant: %#v", fr.calls, want)
	}
}
