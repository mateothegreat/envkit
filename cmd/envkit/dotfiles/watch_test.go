package dotfiles

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
)

// syncBuffer is a bytes.Buffer that is safe to write from the watch goroutine
// while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// eventually polls cond until it holds or the timeout expires.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func appendTo(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// devFixture mirrors the reported setup: a repo with a copy rule, a link rule
// into an existing directory, and a template rule. Only the first rule sets
// watch: true.
type devFixture struct {
	repo     string
	demo     string
	marker   string
	dotfile  *dfpkg.Dotfile
	testSh   string
	hello    string
	helloTpl string
}

func newDevFixture(t *testing.T) devFixture {
	t.Helper()
	repo := t.TempDir()
	demo := filepath.Join(t.TempDir(), "demo", "dev")
	if err := os.MkdirAll(demo, 0755); err != nil {
		t.Fatal(err)
	}
	f := devFixture{
		repo:     repo,
		demo:     demo,
		marker:   filepath.Join(t.TempDir(), "marker"),
		testSh:   filepath.Join(repo, "dev", "scripts", "test.sh"),
		hello:    filepath.Join(repo, "dev", "scripts", "hello"),
		helloTpl: filepath.Join(repo, "dev", "scripts", "hello.tmpl"),
	}
	write(t, f.testSh, "echo test\n")
	write(t, f.hello, "echo hello\n")
	write(t, f.helloTpl, "hello {{.name}}\n")

	f.dotfile = &dfpkg.Dotfile{
		Name:   "my-dotfiles",
		Source: repo,
		Target: repo,
		Profiles: map[string]*dfpkg.Profile{
			"dev": {Rules: []*dfpkg.Rule{
				{
					Source: "dev/scripts/test.sh",
					Target: filepath.Join(demo, "test.sh"),
					Type:   "copy",
					Mode:   0755,
					Watch:  true,
				},
				{
					Source:   "dev/scripts/hello",
					Target:   demo,
					Type:     "link",
					Commands: []string{"echo hello >> " + f.marker},
				},
				{
					Source:   "dev/scripts/hello.tmpl",
					Target:   filepath.Join(demo, "hello.tmpl"),
					Type:     "copy",
					Template: true,
					Vars:     map[string]any{"name": "dev"},
				},
			}},
			"prod": {Rules: []*dfpkg.Rule{
				{Source: "prod/scripts/test.sh", Target: filepath.Join(demo, "prod.sh")},
			}},
		},
	}
	return f
}

func sources(watched []watchedRule) []string {
	var out []string
	for _, w := range watched {
		out = append(out, w.source)
	}
	return out
}

// Regression: with the top-level `watch: true`, only the rule that also set
// watch: true was monitored, so edits to the other rules' sources were never
// seen.
func TestProfileWatchRulesGlobalWatchCoversEveryRule(t *testing.T) {
	f := newDevFixture(t)
	got := sources(profileWatchRules([]*dfpkg.Dotfile{f.dotfile}, "dev", nil, true))
	want := []string{f.testSh, f.hello, f.helloTpl}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("watched sources:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestProfileWatchRulesSelection(t *testing.T) {
	f := newDevFixture(t)
	other := &dfpkg.Dotfile{
		Name:   "other",
		Source: t.TempDir(),
		Target: "/unused",
		Profiles: map[string]*dfpkg.Profile{
			"dev": {Rules: []*dfpkg.Rule{{Source: "a", Target: "/unused/a"}}},
		},
	}
	noProfile := &dfpkg.Dotfile{Name: "plain", Source: t.TempDir(), Target: "/unused"}
	all := []*dfpkg.Dotfile{f.dotfile, other, noProfile}
	otherSource := filepath.Join(other.Source, "a")

	t.Run("rule-level watch selects only that rule", func(t *testing.T) {
		got := sources(profileWatchRules(all, "dev", nil, false))
		if len(got) != 1 || got[0] != f.testSh {
			t.Fatalf("watched = %v, want only %s", got, f.testSh)
		}
	})

	t.Run("dotfile-level watch selects all its rules", func(t *testing.T) {
		other.Watch = true
		defer func() { other.Watch = false }()
		got := sources(profileWatchRules(all, "dev", nil, false))
		if len(got) != 2 || got[0] != f.testSh || got[1] != otherSource {
			t.Fatalf("watched = %v, want %s and %s", got, f.testSh, otherSource)
		}
	})

	t.Run("names restrict the dotfiles", func(t *testing.T) {
		got := sources(profileWatchRules(all, "dev", []string{"other"}, true))
		if len(got) != 1 || got[0] != otherSource {
			t.Fatalf("watched = %v, want only %s", got, otherSource)
		}
	})

	t.Run("named dotfile without the profile is ignored", func(t *testing.T) {
		if got := profileWatchRules(all, "dev", []string{"plain"}, true); len(got) != 0 {
			t.Fatalf("watched = %v, want none", sources(got))
		}
	})

	t.Run("other profile is not mixed in", func(t *testing.T) {
		got := sources(profileWatchRules(all, "prod", nil, true))
		want := filepath.Join(f.repo, "prod", "scripts", "test.sh")
		if len(got) != 1 || got[0] != want {
			t.Fatalf("watched = %v, want only %s", got, want)
		}
	})

	t.Run("nothing asks for watch", func(t *testing.T) {
		f.dotfile.Profiles["dev"].Rules[0].Watch = false
		defer func() { f.dotfile.Profiles["dev"].Rules[0].Watch = true }()
		if got := profileWatchRules(all, "dev", nil, false); len(got) != 0 {
			t.Fatalf("watched = %v, want none", sources(got))
		}
	})
}

// Regression: a relative rule source was resolved against the working
// directory instead of the dotfile's repository.
func TestProfileWatchRulesResolvesSources(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	abs := filepath.Join(t.TempDir(), "abs.sh")

	d := &dfpkg.Dotfile{
		Name:   "repo",
		Target: "~/.dotfiles", // no source: the repository lives at the target
		Profiles: map[string]*dfpkg.Profile{
			"dev": {Rules: []*dfpkg.Rule{
				{Source: "dev/scripts/hello", Target: "/unused/1"},
				{Source: "~/elsewhere/file", Target: "/unused/2"},
				{Source: abs, Target: "/unused/3"},
			}},
		},
	}
	got := sources(profileWatchRules([]*dfpkg.Dotfile{d}, "dev", nil, true))
	want := []string{
		filepath.Join(home, ".dotfiles", "dev", "scripts", "hello"),
		filepath.Join(home, "elsewhere", "file"),
		abs,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sources:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestChangedUnder(t *testing.T) {
	sep := string(filepath.Separator)
	source := sep + filepath.Join("repo", "dev", "scripts")
	cases := []struct {
		name    string
		changed []string
		want    bool
	}{
		{"the source itself", []string{source}, true},
		{"a file beneath the source", []string{filepath.Join(source, "sub", "hello")}, true},
		{"a sibling with the same prefix", []string{source + "-old" + sep + "hello"}, false},
		{"the parent", []string{filepath.Dir(source)}, false},
		{"second path matches", []string{sep + "other", filepath.Join(source, "hello")}, true},
		{"no paths", nil, false},
	}
	for _, c := range cases {
		if _, got := changedUnder(source, c.changed); got != c.want {
			t.Errorf("%s: changedUnder = %v, want %v", c.name, got, c.want)
		}
	}
}

// Only the rule whose source changed is re-applied.
func TestSyncChangedAppliesOnlyAffectedRule(t *testing.T) {
	f := newDevFixture(t)
	ctx := context.Background()
	mgr := dfpkg.NewManager(false, false)
	var buf bytes.Buffer
	out := newPrinter(&buf)

	if err := installProfile(ctx, out, mgr, []*dfpkg.Dotfile{f.dotfile}, "dev", nil); err != nil {
		t.Fatalf("installProfile: %v", err)
	}
	watched := profileWatchRules([]*dfpkg.Dotfile{f.dotfile}, "dev", nil, true)

	write(t, f.testSh, "echo changed\n")
	write(t, f.helloTpl, "goodbye {{.name}}\n")
	buf.Reset()

	if n := syncChanged(ctx, out, mgr, "dev", watched, []string{f.testSh}); n != 1 {
		t.Fatalf("synced %d rules, want 1\n%s", n, buf.String())
	}
	if got := read(t, filepath.Join(f.demo, "test.sh")); got != "echo changed\n" {
		t.Fatalf("test.sh target = %q, want the new content", got)
	}
	if got := read(t, filepath.Join(f.demo, "hello.tmpl")); got != "hello dev\n" {
		t.Fatalf("hello.tmpl target = %q, want it untouched", got)
	}
	if got := read(t, f.marker); got != "hello\n" {
		t.Fatalf("link rule commands ran %q, want only the initial install", got)
	}
	if !strings.Contains(buf.String(), "re-installed") {
		t.Fatalf("output does not report the re-install:\n%s", buf.String())
	}

	buf.Reset()
	unrelated := filepath.Join(f.repo, "dev", "watch")
	if n := syncChanged(ctx, out, mgr, "dev", watched, []string{unrelated}); n != 0 {
		t.Fatalf("synced %d rules for an unrelated path, want 0", n)
	}
	if buf.Len() != 0 {
		t.Fatalf("unrelated path produced output:\n%s", buf.String())
	}
}

func TestSyncChangedReportsFailure(t *testing.T) {
	f := newDevFixture(t)
	var buf bytes.Buffer
	out := newPrinter(&buf)
	watched := profileWatchRules([]*dfpkg.Dotfile{f.dotfile}, "dev", nil, true)

	if err := os.Remove(f.testSh); err != nil {
		t.Fatal(err)
	}
	n := syncChanged(
		context.Background(),
		out,
		dfpkg.NewManager(false, false),
		"dev",
		watched,
		[]string{f.testSh},
	)
	if n != 0 {
		t.Fatalf("synced %d rules, want 0", n)
	}
	if !strings.Contains(buf.String(), "source not found") {
		t.Fatalf("output does not report the failure:\n%s", buf.String())
	}
}

// startWatch runs the initial install and then watchProfile in the background,
// as `envkit dotfiles install --profile dev` does. It returns the output and a
// stop function that ends watch mode and returns watchProfile's error.
func startWatch(t *testing.T, f devFixture, all bool) (*syncBuffer, func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	mgr := dfpkg.NewManager(false, false)
	buf := &syncBuffer{}
	out := newPrinter(buf)
	dotfiles := []*dfpkg.Dotfile{f.dotfile}

	if err := installProfile(ctx, out, mgr, dotfiles, "dev", nil); err != nil {
		cancel()
		t.Fatalf("installProfile: %v", err)
	}
	watched := profileWatchRules(dotfiles, "dev", nil, all)

	done := make(chan error, 1)
	go func() { done <- watchProfile(ctx, out, mgr, "dev", watched, 50*time.Millisecond) }()

	stopped := false
	stop := func() error {
		if stopped {
			return nil
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("watchProfile did not return after cancel")
			return nil
		}
	}
	t.Cleanup(func() { stop() })

	eventually(t, "watch mode to start", func() bool {
		return strings.Contains(buf.String(), "watch mode enabled")
	})
	return buf, stop
}

// End to end: the exact scenario that was reported. Watch mode is on through
// the top-level setting, the targets already exist, and a source is edited
// with `echo 1 >> scripts/hello`.
func TestWatchProfileReinstallsOnSourceChange(t *testing.T) {
	f := newDevFixture(t)
	buf, stop := startWatch(t, f, true)

	for _, src := range []string{f.testSh, f.hello, f.helloTpl} {
		if !strings.Contains(buf.String(), "watching "+src) {
			t.Fatalf("output does not list %s as watched:\n%s", src, buf.String())
		}
	}

	// Link rule: the symlink already shows the content, the commands re-run.
	appendTo(t, f.hello, "echo 1\n")
	eventually(t, "the link rule's commands to re-run", func() bool {
		data, _ := os.ReadFile(f.marker)
		return string(data) == "hello\nhello\n"
	})
	if got := read(t, filepath.Join(f.demo, "hello")); got != "echo hello\necho 1\n" {
		t.Fatalf("linked target = %q", got)
	}

	// Copy rule: the existing target is overwritten.
	appendTo(t, f.testSh, "echo 2\n")
	eventually(t, "the copy target to be updated", func() bool {
		data, _ := os.ReadFile(filepath.Join(f.demo, "test.sh"))
		return string(data) == "echo test\necho 2\n"
	})

	// Template rule: the target is rendered again.
	write(t, f.helloTpl, "goodbye {{.name}}\n")
	eventually(t, "the template target to be re-rendered", func() bool {
		data, _ := os.ReadFile(filepath.Join(f.demo, "hello.tmpl"))
		return string(data) == "goodbye dev\n"
	})

	// A second change to the same file, right after a re-install, is not lost.
	appendTo(t, f.testSh, "echo 3\n")
	eventually(t, "the second change to be applied", func() bool {
		data, _ := os.ReadFile(filepath.Join(f.demo, "test.sh"))
		return string(data) == "echo test\necho 2\necho 3\n"
	})

	// An editor-style save replaces the file instead of writing in place.
	tmp := f.testSh + ".tmp"
	write(t, tmp, "echo replaced\n")
	if err := os.Rename(tmp, f.testSh); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the replaced source to be applied", func() bool {
		data, _ := os.ReadFile(filepath.Join(f.demo, "test.sh"))
		return string(data) == "echo replaced\n"
	})

	if err := stop(); err != nil {
		t.Fatalf("watchProfile: %v", err)
	}
	if !strings.Contains(buf.String(), "watch mode exited") {
		t.Fatalf("output does not report the exit:\n%s", buf.String())
	}
}

// A file that belongs to no rule (`touch watch` in the repo) changes nothing.
func TestWatchProfileIgnoresFilesOutsideRules(t *testing.T) {
	f := newDevFixture(t)
	buf, _ := startWatch(t, f, true)

	write(t, filepath.Join(f.repo, "dev", "watch"), "1\n")
	write(t, filepath.Join(f.repo, "dev", "scripts", "unrelated"), "1\n")
	time.Sleep(400 * time.Millisecond)

	if strings.Contains(buf.String(), "change detected") {
		t.Fatalf("a file outside every rule triggered a re-install:\n%s", buf.String())
	}
}

// Without the global setting only rules that ask for it are watched.
func TestWatchProfileRuleLevelWatchOnly(t *testing.T) {
	f := newDevFixture(t)
	buf, _ := startWatch(t, f, false)

	if strings.Contains(buf.String(), "watching "+f.hello) {
		t.Fatalf("rule without watch: true is watched:\n%s", buf.String())
	}

	appendTo(t, f.hello, "echo 1\n")
	appendTo(t, f.testSh, "echo 2\n")
	eventually(t, "the watched copy target to be updated", func() bool {
		data, _ := os.ReadFile(filepath.Join(f.demo, "test.sh"))
		return string(data) == "echo test\necho 2\n"
	})
	if got := read(t, f.marker); got != "hello\n" {
		t.Fatalf("unwatched link rule re-ran its commands: %q", got)
	}
}

func TestWatchProfileFailsWhenNothingCanBeWatched(t *testing.T) {
	d := &dfpkg.Dotfile{
		Name:   "repo",
		Source: t.TempDir(),
		Target: "/unused",
		Profiles: map[string]*dfpkg.Profile{
			"dev": {Rules: []*dfpkg.Rule{{Source: "missing", Target: "/unused/x"}}},
		},
	}
	var buf bytes.Buffer
	watched := profileWatchRules([]*dfpkg.Dotfile{d}, "dev", nil, true)
	err := watchProfile(
		context.Background(),
		newPrinter(&buf),
		dfpkg.NewManager(false, false),
		"dev",
		watched,
		time.Millisecond,
	)
	if err == nil {
		t.Fatal("watchProfile returned no error although no source exists")
	}
	if !strings.Contains(buf.String(), "cannot watch") {
		t.Fatalf("output does not warn about the unwatchable source:\n%s", buf.String())
	}
}
