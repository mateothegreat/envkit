package providers

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
)

type macportsStubRunner struct {
	calls   [][]string
	queries map[string]string
}

func (r *macportsStubRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	cmd := append([]string{name}, args...)
	r.calls = append(r.calls, cmd)
	if out, ok := r.queries[strings.Join(cmd, " ")]; ok {
		return out, nil
	}
	return "", nil
}

func TestMacPortsProviderCheckURLAndSerial(t *testing.T) {
	p := MacPortsProvider{}
	if !p.Serial() {
		t.Fatalf("expected MacPortsProvider.Serial() == true")
	}
	if err := p.CheckURL(packages.Package{Name: "ripgrep", Provider: "macports"}); err != nil {
		t.Fatalf("unexpected error for empty url: %v", err)
	}
	if err := p.CheckURL(
		packages.Package{Name: "ripgrep", Provider: "macports", URL: "https://example.com"},
	); err == nil {
		t.Fatalf("expected error for non-empty macports url")
	}
}

func TestMacPortsProviderInstallUpgradeUninstallAndStatus(t *testing.T) {
	r := &macportsStubRunner{
		queries: map[string]string{
			"port installed": strings.Join([]string{
				"The following ports are currently installed:",
				"  curl @8.11.0_0+ssl (active)",
				"  ffmpeg @7.1_0+gpl2+nonfree (active)",
				"  zlib @1.3.1_0",
			}, "\n"),
		},
	}
	m := &envkit.Manager{Runner: r, Providers: All()}
	ctx := context.Background()
	mp := MacPortsProvider{}

	plain := packages.Package{Name: "curl", Provider: "macports"}
	withVariants := packages.Package{
		Name:     "ffmpeg",
		Provider: "macports",
		Package:  "ffmpeg +gpl2 +nonfree",
	}

	if err := mp.Install(ctx, m, plain); err != nil {
		t.Fatalf("Install plain: %v", err)
	}
	if err := mp.Install(ctx, m, withVariants); err != nil {
		t.Fatalf("Install with variants: %v", err)
	}
	if err := mp.Upgrade(ctx, m, withVariants); err != nil {
		t.Fatalf("Upgrade: %v", err)
	}
	if err := mp.Uninstall(ctx, m, withVariants); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}

	want := [][]string{
		{"sudo", "port", "install", "curl"},
		{"sudo", "port", "install", "ffmpeg", "+gpl2", "+nonfree"},
		{"sudo", "port", "upgrade", "ffmpeg", "+gpl2", "+nonfree"},
		{"sudo", "port", "uninstall", "ffmpeg"},
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("macports calls mismatch:\ngot:  %#v\nwant: %#v", r.calls, want)
	}

	// Status checks active vs inactive vs missing and memoizes `port installed`.
	cases := []struct {
		pkg  packages.Package
		want bool
	}{
		{plain, true},
		{withVariants, true},
		{packages.Package{Name: "CURL", Provider: "macports"}, true},
		{packages.Package{Name: "zlib", Provider: "macports"}, false},    // inactive
		{packages.Package{Name: "missing", Provider: "macports"}, false}, // not installed
	}
	for _, tc := range cases {
		got, err := mp.Status(ctx, m, tc.pkg)
		if err != nil || got != tc.want {
			t.Errorf("Status(%q) = (%v, %v), want (%v, nil)", tc.pkg.Name, got, err, tc.want)
		}
	}

	statusCalls := 0
	for _, c := range r.calls {
		if strings.Join(c, " ") == "port installed" {
			statusCalls++
		}
	}
	if statusCalls != 1 {
		t.Fatalf("expected 1 memoized `port installed` call, got %d", statusCalls)
	}
}
