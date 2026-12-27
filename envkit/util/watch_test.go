package util

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const (
	testDebounce = 50 * time.Millisecond
	// waitChange is how long a test waits for an expected batch.
	waitChange = 5 * time.Second
	// waitQuiet is how long a test waits to prove that no batch arrives.
	waitQuiet = 400 * time.Millisecond
)

// startWatcher returns a running watcher for paths and its batch channel.
func startWatcher(t *testing.T, paths ...string) (*FileWatcher, <-chan []string) {
	t.Helper()
	fw, err := NewFileWatcher(testDebounce)
	if err != nil {
		t.Fatalf("NewFileWatcher: %v", err)
	}
	t.Cleanup(func() { fw.Close() })
	for _, p := range paths {
		if err := fw.Add(p); err != nil {
			t.Fatalf("Add(%s): %v", p, err)
		}
	}
	return fw, fw.Watch(context.Background())
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func appendFile(t *testing.T, path, content string) {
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

// expectChange waits for a batch that contains want.
func expectChange(t *testing.T, ch <-chan []string, want string) []string {
	t.Helper()
	deadline := time.After(waitChange)
	for {
		select {
		case batch, ok := <-ch:
			if !ok {
				t.Fatalf("channel closed while waiting for %s", want)
			}
			if slices.Contains(batch, want) {
				return batch
			}
		case <-deadline:
			t.Fatalf("no change reported for %s", want)
		}
	}
}

// expectQuiet fails when any batch arrives within waitQuiet.
func expectQuiet(t *testing.T, ch <-chan []string) {
	t.Helper()
	select {
	case batch, ok := <-ch:
		if ok {
			t.Fatalf("unexpected change reported: %v", batch)
		}
	case <-time.After(waitQuiet):
	}
}

// `echo 1 >> file` must be reported.
func TestFileWatcherReportsAppend(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hello")
	writeFile(t, file, "a\n")
	_, ch := startWatcher(t, file)

	appendFile(t, file, "b\n")
	expectChange(t, ch, file)
}

// Editors save by writing a temporary file and renaming it over the original.
// The watch must survive that, for the first save and for every later one.
func TestFileWatcherSurvivesAtomicSave(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "hello")
	writeFile(t, file, "a\n")
	_, ch := startWatcher(t, file)

	for _, content := range []string{"b\n", "c\n", "d\n"} {
		tmp := filepath.Join(dir, "hello.tmp")
		writeFile(t, tmp, content)
		if err := os.Rename(tmp, file); err != nil {
			t.Fatal(err)
		}
		expectChange(t, ch, file)
	}

	appendFile(t, file, "e\n")
	expectChange(t, ch, file)
}

// A file that is deleted and created again must still be watched.
func TestFileWatcherSurvivesRemoveAndRecreate(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hello")
	writeFile(t, file, "a\n")
	_, ch := startWatcher(t, file)

	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	expectChange(t, ch, file)

	writeFile(t, file, "b\n")
	expectChange(t, ch, file)

	appendFile(t, file, "c\n")
	expectChange(t, ch, file)
}

// Watching one file must not report its siblings: a new file next to a watched
// file belongs to no rule.
func TestFileWatcherIgnoresSiblingOfWatchedFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "hello")
	writeFile(t, file, "a\n")
	_, ch := startWatcher(t, file)

	writeFile(t, filepath.Join(dir, "other"), "x\n")
	expectQuiet(t, ch)

	appendFile(t, file, "b\n")
	batch := expectChange(t, ch, file)
	if len(batch) != 1 {
		t.Fatalf("batch = %v, want only %s", batch, file)
	}
}

func TestFileWatcherDirectoryReportsNewAndNestedFiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scripts")
	existing := filepath.Join(root, "a.sh")
	writeFile(t, existing, "a\n")
	_, ch := startWatcher(t, root)

	appendFile(t, existing, "b\n")
	expectChange(t, ch, existing)

	created := filepath.Join(root, "new.sh")
	writeFile(t, created, "n\n")
	expectChange(t, ch, created)

	// A directory created after the watch started is watched too.
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatal(err)
	}
	expectChange(t, ch, sub)
	nested := filepath.Join(sub, "deep.sh")
	writeFile(t, nested, "d\n")
	expectChange(t, ch, nested)
	appendFile(t, nested, "e\n")
	expectChange(t, ch, nested)
}

func TestFileWatcherDirectoryWatchesExistingSubdirectories(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "a", "b", "deep.sh")
	writeFile(t, nested, "d\n")
	_, ch := startWatcher(t, root)

	appendFile(t, nested, "e\n")
	expectChange(t, ch, nested)
}

func TestFileWatcherIgnoresEditorAndGitNoise(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".git", "HEAD"), "ref\n")
	_, ch := startWatcher(t, root)

	writeFile(t, filepath.Join(root, ".hello.swp"), "swap")
	writeFile(t, filepath.Join(root, "hello~"), "backup")
	writeFile(t, filepath.Join(root, "4913"), "")
	writeFile(t, filepath.Join(root, ".DS_Store"), "")
	writeFile(t, filepath.Join(root, ".git", "index"), "idx")
	expectQuiet(t, ch)
}

func TestFileWatcherIgnoresChmod(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hello")
	writeFile(t, file, "a\n")
	_, ch := startWatcher(t, file)

	if err := os.Chmod(file, 0755); err != nil {
		t.Fatal(err)
	}
	expectQuiet(t, ch)
}

// A burst of writes arrives as one batch, not one batch per write.
func TestFileWatcherDebouncesBurst(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hello")
	writeFile(t, file, "a\n")
	_, ch := startWatcher(t, file)

	for range 5 {
		appendFile(t, file, "x\n")
		time.Sleep(testDebounce / 5)
	}
	expectChange(t, ch, file)
	expectQuiet(t, ch)
}

// A change made while the consumer is busy (for example during a re-install)
// must be delivered afterwards, not dropped.
func TestFileWatcherKeepsChangesWhileConsumerBusy(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	writeFile(t, first, "a\n")
	writeFile(t, second, "a\n")
	_, ch := startWatcher(t, first, second)

	appendFile(t, first, "b\n")
	expectChange(t, ch, first)

	// The consumer does not read while these changes happen.
	appendFile(t, second, "b\n")
	time.Sleep(4 * testDebounce)
	appendFile(t, first, "c\n")
	time.Sleep(4 * testDebounce)

	batch := expectChange(t, ch, second)
	if !slices.Contains(batch, first) {
		expectChange(t, ch, first)
	}
}

func TestFileWatcherAddMissingPathFails(t *testing.T) {
	fw, err := NewFileWatcher(testDebounce)
	if err != nil {
		t.Fatal(err)
	}
	defer fw.Close()
	if err := fw.Add(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("Add of a missing path returned no error")
	}
}

func TestFileWatcherAddExpandsTilde(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	file := filepath.Join(home, "hello")
	writeFile(t, file, "a\n")
	_, ch := startWatcher(t, "~/hello")

	appendFile(t, file, "b\n")
	expectChange(t, ch, file)
}

func TestFileWatcherChannelClosesOnCancelAndClose(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hello")
	writeFile(t, file, "a\n")

	t.Run("context cancel", func(t *testing.T) {
		fw, err := NewFileWatcher(testDebounce)
		if err != nil {
			t.Fatal(err)
		}
		defer fw.Close()
		ctx, cancel := context.WithCancel(context.Background())
		ch := fw.Watch(ctx)
		cancel()
		expectClosed(t, ch)
	})

	t.Run("close", func(t *testing.T) {
		fw, err := NewFileWatcher(testDebounce)
		if err != nil {
			t.Fatal(err)
		}
		ch := fw.Watch(context.Background())
		if err := fw.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if err := fw.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}
		expectClosed(t, ch)
	})
}

func expectClosed(t *testing.T, ch <-chan []string) {
	t.Helper()
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("received a batch, want closed channel")
		}
	case <-time.After(waitChange):
		t.Fatal("channel not closed")
	}
}

func TestIgnoredName(t *testing.T) {
	for name, want := range map[string]bool{
		".git":       true,
		".DS_Store":  true,
		"4913":       true,
		".hello.swp": true,
		".hello.swo": true,
		"hello~":     true,
		"hello":      false,
		"hello.tmpl": false,
		".gitignore": false,
		"test.sh":    false,
	} {
		if got := ignoredName(name); got != want {
			t.Errorf("ignoredName(%q) = %v, want %v", name, got, want)
		}
	}
}
