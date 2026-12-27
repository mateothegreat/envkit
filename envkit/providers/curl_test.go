package providers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
)

type curlRecRunner struct {
	calls [][]string
}

func (r *curlRecRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	call := append([]string{name}, args...)
	r.calls = append(r.calls, call)
	return "", nil
}

func TestCurlInstallWithInterpreter(t *testing.T) {
	r := &curlRecRunner{}
	m := &envkit.Manager{
		Runner:    r,
		Providers: All(),
		LookPath:  func(string) (string, error) { return "", os.ErrNotExist },
	}
	pkg := packages.Package{
		Name:        "goku",
		Executable:  "goku",
		Provider:    "curl",
		URL:         "https://raw.githubusercontent.com/jcaromiq/goku/v3.0.0/scripts/install.sh",
		Interpreter: "sh",
	}
	if err := m.Install(context.Background(), []packages.Package{pkg}); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 2 {
		t.Fatalf("expected 2 commands (curl + sh), got %d: %v", len(r.calls), r.calls)
	}
	curlCall, interpCall := r.calls[0], r.calls[1]
	if curlCall[0] != "curl" || curlCall[1] != "-fsSL" || curlCall[2] != "-o" ||
		curlCall[4] != pkg.URL {
		t.Fatalf("unexpected curl call: %v", curlCall)
	}
	scriptPath := curlCall[3]
	if !strings.HasSuffix(scriptPath, "-install.sh") {
		t.Fatalf("expected temp script ending in -install.sh, got %q", scriptPath)
	}
	if len(interpCall) != 2 || interpCall[0] != "sh" || interpCall[1] != scriptPath {
		t.Fatalf("unexpected interpreter call: %v (want sh %s)", interpCall, scriptPath)
	}
	if _, err := os.Stat(scriptPath); !os.IsNotExist(err) {
		t.Fatalf("temp script %s should be cleaned up after install", scriptPath)
	}
}

func TestCurlInstallWithInterpreterArgs(t *testing.T) {
	r := &curlRecRunner{}
	m := &envkit.Manager{
		Runner:    r,
		Providers: All(),
		LookPath:  func(string) (string, error) { return "", os.ErrNotExist },
	}
	pkg := packages.Package{
		Name:        "tool",
		Executable:  "tool",
		Provider:    "curl",
		URL:         "https://example.com/install.sh",
		Interpreter: "bash -e",
		Args:        []string{"--yes"},
	}
	if err := m.Install(context.Background(), []packages.Package{pkg}); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 2 {
		t.Fatalf("expected 2 calls, got %v", r.calls)
	}
	interpCall := r.calls[1]
	scriptPath := r.calls[0][3]
	if len(interpCall) != 4 || interpCall[0] != "bash" || interpCall[1] != "-e" ||
		interpCall[2] != scriptPath ||
		interpCall[3] != "--yes" {
		t.Fatalf("unexpected interpreter call: %v", interpCall)
	}
}

func TestCurlInstallWithInterpreterMovesCwdBinaryToTarget(t *testing.T) {
	targetDir := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(
			[]byte("#!/bin/sh\nprintf '#!/bin/sh\\necho goku-ok\\n' > ./goku\nchmod +x ./goku\n"),
		)
	}))
	defer srv.Close()

	m := &envkit.Manager{
		Providers: All(),
		LookPath:  func(string) (string, error) { return "", os.ErrNotExist },
	}
	pkg := packages.Package{
		Name:        "goku",
		Executable:  "goku",
		Provider:    "curl",
		URL:         srv.URL + "/install.sh",
		Interpreter: "sh",
		Target:      targetDir,
	}
	if err := m.Install(context.Background(), []packages.Package{pkg}); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(targetDir, "goku")
	fi, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("expected binary moved to %s: %v", dst, err)
	}
	if fi.Mode()&0o111 == 0 {
		t.Fatalf("expected executable permissions on %s, got %v", dst, fi.Mode())
	}
}

func TestCurlInstallWithSudo(t *testing.T) {
	// With interpreter: curl as user, interpreter under sudo.
	r := &curlRecRunner{}
	m := &envkit.Manager{
		Runner:    r,
		Providers: All(),
		LookPath:  func(string) (string, error) { return "", os.ErrNotExist },
	}
	pkg := packages.Package{
		Name:        "goku",
		Executable:  "goku",
		Provider:    "curl",
		URL:         "https://example.com/install.sh",
		Interpreter: "sh",
		Sudo:        true,
	}
	if err := m.Install(context.Background(), []packages.Package{pkg}); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 2 || r.calls[0][0] != "curl" || r.calls[1][0] != "sudo" ||
		r.calls[1][1] != "sh" {
		t.Fatalf("unexpected sudo interpreter calls: %v", r.calls)
	}

	// Without interpreter: sudo mkdir, sudo curl, sudo chmod.
	r2 := &curlRecRunner{}
	m2 := &envkit.Manager{
		Runner:    r2,
		Providers: All(),
		LookPath:  func(string) (string, error) { return "", os.ErrNotExist },
	}
	pkg2 := packages.Package{
		Name:       "tool",
		Executable: "tool",
		Provider:   "curl",
		URL:        "https://example.com/tool",
		Target:     "/usr/local/bin",
		Sudo:       true,
	}
	if err := m2.Install(context.Background(), []packages.Package{pkg2}); err != nil {
		t.Fatal(err)
	}
	if len(r2.calls) != 3 || r2.calls[0][0] != "sudo" || r2.calls[1][0] != "sudo" ||
		r2.calls[2][0] != "sudo" {
		t.Fatalf("unexpected sudo binary curl calls: %v", r2.calls)
	}
}
