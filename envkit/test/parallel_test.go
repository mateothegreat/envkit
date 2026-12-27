package test

import (
	"bytes"
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
	"github.com/mateothegreat/envkit/envkit/providers"
)

type sleepRunner struct {
	d       time.Duration
	active  atomic.Int32
	maxSeen atomic.Int32
}

func (s *sleepRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	if len(args) > 0 && (args[0] == "env" || args[0] == "list") {
		return "", nil
	}
	cur := s.active.Add(1)
	for {
		prev := s.maxSeen.Load()
		if cur <= prev || s.maxSeen.CompareAndSwap(prev, cur) {
			break
		}
	}
	time.Sleep(s.d)
	s.active.Add(-1)
	return "", nil
}

func TestInstallRunsProvidersInParallel(t *testing.T) {
	r := &sleepRunner{d: 200 * time.Millisecond}
	m := &envkit.Manager{Runner: r, Providers: providers.All(), LookPath: NoLookPath}
	pkgs := []packages.Package{
		{Name: "a", Provider: "brew", Executable: "a"},
		{Name: "b", Provider: "npm", Executable: "b"},
		{Name: "c", Provider: "go", URL: "example.com/c", Executable: "c"},
		{Name: "d", Provider: "pnpm", Executable: "d"},
	}
	start := time.Now()
	if err := m.Install(context.Background(), pkgs); err != nil {
		t.Fatal(err)
	}
	if el := time.Since(start); el > 600*time.Millisecond {
		t.Fatalf("4 providers took %v; want about 200ms (parallel)", el)
	}
	if r.maxSeen.Load() < 2 {
		t.Fatalf("max concurrent = %d; want >= 2", r.maxSeen.Load())
	}
}

func TestInstallParallelizesNonSerialProvider(t *testing.T) {
	r := &sleepRunner{d: 200 * time.Millisecond}
	var progress bytes.Buffer
	m := &envkit.Manager{
		Runner:    r,
		Providers: providers.All(),
		Workers:   4,
		Progress:  &progress,
		LookPath:  NoLookPath,
	}
	pkgs := []packages.Package{
		{Name: "a", Provider: "go", URL: "example.com/a", Executable: "a"},
		{Name: "b", Provider: "go", URL: "example.com/b", Executable: "b"},
		{Name: "c", Provider: "go", URL: "example.com/c", Executable: "c"},
		{Name: "d", Provider: "go", URL: "example.com/d", Executable: "d"},
	}
	start := time.Now()
	if err := m.Install(context.Background(), pkgs); err != nil {
		t.Fatal(err)
	}
	if el := time.Since(start); el > 600*time.Millisecond {
		t.Fatalf("4 go packages took %v; want about 200ms (parallel)", el)
	}
	if r.maxSeen.Load() < 2 {
		t.Fatalf("max concurrent = %d; want >= 2", r.maxSeen.Load())
	}
}

func TestInstallSerializesBrewAndShowsPerProviderCounts(t *testing.T) {
	r := &sleepRunner{d: 80 * time.Millisecond}
	var progress bytes.Buffer
	m := &envkit.Manager{
		Runner:    r,
		Providers: providers.All(),
		Workers:   4,
		Progress:  &progress,
		LookPath:  NoLookPath,
	}
	pkgs := []packages.Package{
		{Name: "b1", Provider: "brew", Executable: "b1"},
		{Name: "b2", Provider: "brew", Executable: "b2"},
		{Name: "b3", Provider: "brew", Executable: "b3"},
	}
	if err := m.Install(context.Background(), pkgs); err != nil {
		t.Fatal(err)
	}
	if r.maxSeen.Load() != 1 {
		t.Fatalf("brew max concurrent = %d; want 1", r.maxSeen.Load())
	}

	// Verify per-provider + overall counts when multiple providers run.
	progress.Reset()
	mixed := []packages.Package{
		{Name: "b1", Provider: "brew", Executable: "b1"},
		{Name: "b2", Provider: "brew", Executable: "b2"},
		{Name: "g1", Provider: "go", URL: "example.com/g1", Executable: "g1"},
	}
	if err := m.Install(context.Background(), mixed); err != nil {
		t.Fatal(err)
	}
	out := progress.String()
	for _, want := range []string{"1/1 (", "1/2 (", "2/2 (", "/3)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in progress:\n%s", want, out)
		}
	}
}
