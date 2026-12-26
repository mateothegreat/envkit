package envkit_test

import (
	"context"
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
	pkgs := []envkit.Package{{Name: "jq", Executable: "jq", Provider: "asdf", URL: "https://example/asdf-jq.git"}}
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
	pkgs := []envkit.Package{{Name: "ffmpeg", Provider: "brew", Executable: "ffmpeg"}}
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
	pkgs := []envkit.Package{
		{Name: "kube-capacity", Provider: "brew", Package: "robscott/tap/kube-capacity", Tap: "robscott/tap"},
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
	cfg := &envkit.Config{Plugins: []envkit.Package{{Name: "jq"}}}
	if _, err := cfg.Select([]string{"nope"}); err == nil {
		t.Fatal("want error for unknown package")
	}
}
