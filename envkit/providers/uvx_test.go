package providers_test

import (
	"context"
	"strings"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
)

type uvxStubRunner struct {
	calls []string
	out   string
}

func (r *uvxStubRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	return r.out, nil
}

func TestUvxCheckURL(t *testing.T) {
	p := providers.UvxProvider{}
	for _, good := range []string{
		"",
		"git+https://github.com/httpie/cli",
		"https://example.com/pkg.whl",
	} {
		if err := p.CheckURL(packages.Package{Name: "http", Provider: "uvx", URL: good}); err != nil {
			t.Errorf("CheckURL(%q) unexpected error: %v", good, err)
		}
	}
	if err := p.CheckURL(
		packages.Package{Name: "http", Provider: "uvx", URL: "github.com/httpie/cli"},
	); err == nil {
		t.Fatalf("expected CheckURL error for bare URL without scheme")
	}
}

func TestUvxInstallUpgradeUninstallStatus(t *testing.T) {
	r := &uvxStubRunner{
		out: "httpie v3.2.4\n- http\n- https\n- httpie\nmypy v1.13.0\n- mypy\n",
	}
	m := &envkit.Manager{Runner: r}
	prov := providers.UvxProvider{}
	ctx := context.Background()

	// 1. Latest install with separate package name.
	httpPkg := packages.Package{
		Name:       "http",
		Executable: "http",
		Package:    "httpie",
		Provider:   "uvx",
		Version:    "latest",
	}
	if err := prov.Install(ctx, m, httpPkg); err != nil {
		t.Fatal(err)
	}
	// 2. Pinned install with extras.
	mypyPkg := packages.Package{
		Name:       "mypy",
		Executable: "mypy",
		Package:    "mypy[faster-cache,reports]",
		Provider:   "uvx",
		Version:    "1.13.0",
	}
	if err := prov.Install(ctx, m, mypyPkg); err != nil {
		t.Fatal(err)
	}
	// 3. Version constraint range.
	rangePkg := packages.Package{
		Name:       "ruff",
		Executable: "ruff",
		Package:    "ruff",
		Provider:   "uvx",
		Version:    ">=0.3,<0.4",
	}
	if err := prov.Install(ctx, m, rangePkg); err != nil {
		t.Fatal(err)
	}
	// 4. Git URL with tag.
	gitPkg := packages.Package{
		Name:       "httpie-git",
		Executable: "http",
		Package:    "httpie",
		Provider:   "uvx",
		URL:        "git+https://github.com/httpie/cli",
		Version:    "3.2.2",
	}
	if err := prov.Install(ctx, m, gitPkg); err != nil {
		t.Fatal(err)
	}
	// 5. Upgrade latest vs pinned.
	if err := prov.Upgrade(ctx, m, httpPkg); err != nil {
		t.Fatal(err)
	}
	if err := prov.Upgrade(ctx, m, mypyPkg); err != nil {
		t.Fatal(err)
	}
	// 6. Uninstall strips extras.
	if err := prov.Uninstall(ctx, m, mypyPkg); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"uv tool install httpie",
		"uv tool install mypy[faster-cache,reports]==1.13.0",
		"uv tool install ruff>=0.3,<0.4",
		"uv tool install git+https://github.com/httpie/cli@3.2.2",
		"uv tool upgrade httpie",
		"uv tool install --force mypy[faster-cache,reports]==1.13.0",
		"uv tool uninstall mypy",
	}
	if len(r.calls) != len(want) {
		t.Fatalf("calls = %v, want %v", r.calls, want)
	}
	for i := range want {
		if r.calls[i] != want[i] {
			t.Errorf("call[%d] = %q, want %q", i, r.calls[i], want[i])
		}
	}

	// 7. Status memoizes `uv tool list` and matches normalized package names.
	ok, err := prov.Status(ctx, m, httpPkg)
	if err != nil || !ok {
		t.Fatalf("Status(httpie) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = prov.Status(ctx, m, mypyPkg)
	if err != nil || !ok {
		t.Fatalf("Status(mypy[...]) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = prov.Status(
		ctx,
		m,
		packages.Package{Name: "missing", Package: "not_installed", Provider: "uvx"},
	)
	if err != nil || ok {
		t.Fatalf("Status(not_installed) = (%v, %v), want (false, nil)", ok, err)
	}
	// Only one `uv tool list` call due to memoization.
	listCalls := 0
	for _, c := range r.calls {
		if c == "uv tool list" {
			listCalls++
		}
	}
	if listCalls != 1 {
		t.Fatalf("expected 1 memoized uv tool list call, got %d", listCalls)
	}
}
