package providers_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
)

type pipStubRunner struct {
	calls        []string
	out          string
	pep668OnCall map[string]bool
}

func (r *pipStubRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	line := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, line)
	if r.pep668OnCall[line] {
		return "", errors.New("error: externally-managed-environment")
	}
	return r.out, nil
}

func TestPipCheckURLAndSerial(t *testing.T) {
	p := providers.PipProvider{}
	if !p.Serial() {
		t.Fatalf("expected PipProvider.Serial() == true")
	}
	for _, good := range []string{
		"",
		"git+https://github.com/httpie/cli",
		"https://example.com/pkg.whl",
	} {
		if err := p.CheckURL(packages.Package{Name: "http", Provider: "pip", URL: good}); err != nil {
			t.Errorf("CheckURL(%q) unexpected error: %v", good, err)
		}
	}
	if err := p.CheckURL(
		packages.Package{Name: "http", Provider: "pip", URL: "github.com/httpie/cli"},
	); err == nil {
		t.Fatalf("expected CheckURL error for bare URL without scheme")
	}
}

func TestPipInstallUpgradeUninstallStatus(t *testing.T) {
	r := &pipStubRunner{
		out: "httpie==3.2.4\nMy_Pkg==1.2.3\nlocalpkg @ https://example.com/localpkg.whl\n",
		pep668OnCall: map[string]bool{
			"pip3 install httpie": true,
		},
	}
	m := &envkit.Manager{Runner: r}
	prov := providers.PipProvider{}
	ctx := context.Background()

	httpPkg := packages.Package{
		Name:       "http",
		Executable: "http",
		Package:    "httpie",
		Provider:   "pip",
		Version:    "latest",
	}
	if err := prov.Install(ctx, m, httpPkg); err != nil {
		t.Fatal(err)
	}
	mypyPkg := packages.Package{
		Name:       "mypy",
		Executable: "mypy",
		Package:    "mypy[reports]",
		Provider:   "pip",
		Version:    "1.13.0",
	}
	if err := prov.Install(ctx, m, mypyPkg); err != nil {
		t.Fatal(err)
	}
	if err := prov.Upgrade(ctx, m, httpPkg); err != nil {
		t.Fatal(err)
	}
	if err := prov.Uninstall(ctx, m, mypyPkg); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"pip3 install httpie",
		"pip3 install --break-system-packages httpie",
		"pip3 install mypy[reports]==1.13.0",
		"pip3 install --upgrade httpie",
		"pip3 uninstall -y mypy",
	}
	if len(r.calls) != len(want) {
		t.Fatalf("calls = %v, want %v", r.calls, want)
	}
	for i := range want {
		if r.calls[i] != want[i] {
			t.Errorf("call[%d] = %q, want %q", i, r.calls[i], want[i])
		}
	}

	// Status memoizes `pip3 list --format=freeze` and normalizes PEP 503 names.
	for _, tc := range []struct {
		pkg  string
		want bool
	}{
		{"httpie", true},
		{"my-pkg", true},
		{"localpkg", true},
		{"missing", false},
	} {
		ok, err := prov.Status(ctx, m, packages.Package{Name: tc.pkg, Package: tc.pkg, Provider: "pip"})
		if err != nil || ok != tc.want {
			t.Errorf("Status(%q) = (%v, %v), want (%v, nil)", tc.pkg, ok, err, tc.want)
		}
	}
	listCalls := 0
	for _, c := range r.calls {
		if c == "pip3 list --format=freeze" {
			listCalls++
		}
	}
	if listCalls != 1 {
		t.Fatalf("expected 1 memoized pip3 list call, got %d", listCalls)
	}
}
