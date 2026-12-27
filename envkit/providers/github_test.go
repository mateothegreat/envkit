package providers

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"

	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/mateothegreat/envkit/envkit/packages"
)

func TestGitHubCheckURL(t *testing.T) {
	valid := []packages.Package{
		{Name: "fzf", URL: "https://github.com/junegunn/fzf"},
		{Name: "fzf", URL: "https://github.com/junegunn/fzf.git"},
		{Name: "fzf", URL: "github.com/junegunn/fzf"},
		{Name: "fzf", URL: "junegunn/fzf"},
		{Name: "fzf", Package: "junegunn/fzf"},
	}
	for _, p := range valid {
		if err := (GitHubProvider{}).CheckURL(p); err != nil {
			t.Errorf("CheckURL(%+v) unexpected error: %v", p, err)
		}
	}
	invalid := []packages.Package{
		{Name: "fzf"},
		{Name: "fzf", URL: "onlyonepart"},
	}
	for _, p := range invalid {
		if err := (GitHubProvider{}).CheckURL(p); err == nil {
			t.Errorf("CheckURL(%+v) expected error", p)
		}
	}
}

func TestSelectGitHubRelease(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	releases := []githubRelease{
		{TagName: "v2.0.0-draft", Draft: true, PublishedAt: t0.Add(4 * time.Hour)},
		{TagName: "v2.0.0-rc1", Prerelease: true, PublishedAt: t0.Add(3 * time.Hour)},
		{TagName: "v1.0.0", PublishedAt: t0.Add(1 * time.Hour)},
		{TagName: "v1.2.0", PublishedAt: t0.Add(2 * time.Hour)},
	}

	for _, ver := range []string{"", "latest"} {
		got, err := selectGitHubRelease(releases, ver)
		if err != nil {
			t.Fatalf("version=%q: %v", ver, err)
		}
		if got.TagName != "v1.2.0" {
			t.Fatalf("version=%q got %q, want v1.2.0", ver, got.TagName)
		}
	}

	got, err := selectGitHubRelease(releases, "1.0.0")
	if err != nil {
		t.Fatalf("pinned version: %v", err)
	}
	if got.TagName != "v1.0.0" {
		t.Fatalf("pinned got %q, want v1.0.0", got.TagName)
	}

	// Falls back to newest non-draft prerelease when no stable release exists.
	onlyPre := []githubRelease{
		{TagName: "v0.1.0-beta.1", Prerelease: true, PublishedAt: t0},
		{TagName: "v0.1.0-beta.2", Prerelease: true, PublishedAt: t0.Add(time.Hour)},
	}
	got, err = selectGitHubRelease(onlyPre, "latest")
	if err != nil || got.TagName != "v0.1.0-beta.2" {
		t.Fatalf("prerelease fallback got (%q, %v), want v0.1.0-beta.2", got.TagName, err)
	}
}

func TestGitHubInstallStatusUninstall(t *testing.T) {
	payload := []byte("#!/bin/sh\necho hi\n")
	archive := makeTarGz(t, "fzf", payload)
	assetName := fmt.Sprintf("fzf-0.60.0-%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/junegunn/fzf/releases":
			rels := []githubRelease{
				{
					TagName:     "v0.59.0",
					PublishedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
					Assets: []githubAsset{
						{
							Name: fmt.Sprintf(
								"fzf-0.59.0-%s_%s.tar.gz",
								runtime.GOOS,
								runtime.GOARCH,
							),
							BrowserDownloadURL: srv.URL + "/dl/old",
						},
					},
				},
				{
					TagName:     "v0.60.0",
					Name:        "Release 0.60.0",
					HTMLURL:     "https://github.com/junegunn/fzf/releases/tag/v0.60.0",
					PublishedAt: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC),
					Assets: []githubAsset{
						{Name: "fzf_0.60.0_checksums.txt", BrowserDownloadURL: srv.URL + "/dl/sums"},
						{Name: assetName, Size: 1887437, BrowserDownloadURL: srv.URL + "/dl/latest"},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(rels)
		case "/dl/latest":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origBase, origClient := githubAPIBase, githubHTTPClient
	githubAPIBase, githubHTTPClient = srv.URL, srv.Client()
	t.Cleanup(func() {
		githubAPIBase, githubHTTPClient = origBase, origClient
	})

	target := t.TempDir()
	p := packages.Package{
		Name:       "fzf",
		Executable: "fzf",
		Provider:   "github",
		URL:        "https://github.com/junegunn/fzf",
		Version:    "latest",
		Target:     target,
	}
	var progress bytes.Buffer
	m := &envkit.Manager{Progress: &progress}
	prov := GitHubProvider{}

	if ok, err := prov.Status(context.Background(), m, p); err != nil || ok {
		t.Fatalf("before install: status=(%v, %v), want (false, nil)", ok, err)
	}
	if err := prov.Install(context.Background(), m, p); err != nil {
		t.Fatalf("install: %v", err)
	}
	gotInfo := progress.String()
	for _, want := range []string{
		"github release junegunn/fzf v0.60.0 (Release 0.60.0)",
		"published: 2026-02-01",
		"url:       https://github.com/junegunn/fzf/releases/tag/v0.60.0",
		assetName + " (1.8 MB)",
	} {
		if !bytes.Contains([]byte(gotInfo), []byte(want)) {
			t.Errorf("release info missing %q:\n%s", want, gotInfo)
		}
	}
	if ok, err := prov.Status(context.Background(), m, p); err != nil || !ok {
		t.Fatalf("after install: status=(%v, %v), want (true, nil)", ok, err)
	}
	bin := filepath.Join(target, "fzf")
	got, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("binary content = %q, want %q", got, payload)
	}
	info, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("binary not executable: %v", info.Mode())
	}

	if err := prov.Uninstall(context.Background(), m, p); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if err := prov.Uninstall(context.Background(), m, p); err == nil {
		t.Fatal("second uninstall should error when binary is missing")
	}
	if ok, err := prov.Status(context.Background(), m, p); err != nil || ok {
		t.Fatalf("after uninstall: status=(%v, %v), want (false, nil)", ok, err)
	}
}

func TestExtractBinaryZipAndRaw(t *testing.T) {
	want := []byte("binary-bytes")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create("sub/mytool")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write(want)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	got, err := extractBinary("mytool-linux-amd64.zip", buf.Bytes(), "mytool")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("zip extract = (%q, %v), want %q", got, err, want)
	}

	raw, err := extractBinary("mytool-darwin-arm64", want, "mytool")
	if err != nil || !bytes.Equal(raw, want) {
		t.Fatalf("raw extract = (%q, %v), want %q", raw, err, want)
	}
}

func makeTarGz(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	if err := tw.WriteHeader(&tar.Header{
		Name: name,
		Mode: 0o755,
		Size: int64(len(content)),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
