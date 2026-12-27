package test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
)

type failRunner struct{}

func (failRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	return "", errors.New("boom")
}

func TestProgressReportsFailureAndCollectsErrors(t *testing.T) {
	var progress bytes.Buffer
	m := &envkit.Manager{
		Runner:    failRunner{},
		Providers: providers.All(),
		Log:       io.Discard,
		Progress:  &progress,
		Color:     true,
	}
	pkgs := []packages.Package{
		{Name: "opencode", Provider: "npm"},
		{Name: "kubens", Provider: "brew"},
	}
	err := m.Uninstall(context.Background(), pkgs)
	if err == nil {
		t.Fatal("want joined errors")
	}
	if n := strings.Count(err.Error(), "boom"); n != 2 {
		t.Fatalf("want 2 collected errors, got %d: %v", n, err)
	}
	out := progress.String()
	if !strings.Contains(out, "\x1b[31muninstall failed\x1b[0m") {
		t.Fatalf("progress not red:\n%s", out)
	}
	if strings.Contains(out, "boom") {
		t.Fatalf("progress line should not include error text:\n%s", out)
	}
}

func TestInstallReportsAlreadyInstalledVsInstalled(t *testing.T) {
	r := &FakeRunner{}
	var progress bytes.Buffer
	m := &envkit.Manager{
		Runner:    r,
		Providers: providers.All(),
		Progress:  &progress,
		LookPath: func(file string) (string, error) {
			if file == "existing" {
				return "/usr/local/bin/existing", nil
			}
			return "", errors.New("not found")
		},
	}
	pkgs := []packages.Package{
		{Name: "existing", Executable: "existing", Provider: "brew"},
		{Name: "fresh", Executable: "fresh", Provider: "brew"},
	}
	if err := m.Install(context.Background(), pkgs); err != nil {
		t.Fatal(err)
	}
	out := progress.String()
	if !strings.Contains(out, "[existing:brew] 1/2 already installed") {
		t.Fatalf("want already installed for existing:\n%s", out)
	}
	if !strings.Contains(out, "[fresh:brew] 2/2 installed") {
		t.Fatalf("want installed for fresh:\n%s", out)
	}
	if !strings.Contains(out, "summary (2 total,") ||
		!strings.Contains(out, "1 installed, 1 already installed, 0 failed") {
		t.Fatalf("missing summary stats:\n%s", out)
	}
	for _, call := range r.Calls {
		if strings.Contains(call, "existing") {
			t.Fatalf("should not install already-installed package, got calls %v", r.Calls)
		}
	}
}
