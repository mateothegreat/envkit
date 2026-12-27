// File watch.go provides a debounced file watcher built on fsnotify.
package util

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// FileWatcher reports changes to a set of files and directory trees.
//
// A file is watched through its parent directory, so the watch survives
// editors that save by writing a new file and renaming it over the original.
// A directory is watched recursively, including subdirectories created later.
//
// Changes are debounced: the paths that changed are collected until no event
// has arrived for the debounce duration, then delivered as one batch. No
// change is ever dropped; changes that arrive while the consumer is busy are
// merged into the next batch.
type FileWatcher struct {
	watcher  *fsnotify.Watcher
	debounce time.Duration

	mu    sync.Mutex
	files map[string]struct{} // exact file paths to report
	roots []string            // directory trees to report
	dirs  map[string]struct{} // directories registered with fsnotify

	done      chan struct{}
	closeOnce sync.Once
}

// NewFileWatcher creates a watcher that delivers a batch once no change has
// arrived for debounce.
func NewFileWatcher(debounce time.Duration) (*FileWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("create fsnotify watcher: %w", err)
	}

	return &FileWatcher{
		watcher:  w,
		debounce: debounce,
		files:    make(map[string]struct{}),
		dirs:     make(map[string]struct{}),
		done:     make(chan struct{}),
	}, nil
}

// Add watches path, which must exist. A leading "~" is expanded and a relative
// path is resolved against the working directory. A file is reported when it
// is written, replaced, or removed. A directory is reported for any change
// beneath it, except in ignored entries (see ignoredName).
func (fw *FileWatcher) Add(path string) error {
	abs, err := filepath.Abs(ExpandTilde(path))
	if err != nil {
		return fmt.Errorf("resolve path %q: %w", path, err)
	}

	info, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("stat path %q: %w", abs, err)
	}

	fw.mu.Lock()
	defer fw.mu.Unlock()

	if info.IsDir() {
		if err := fw.addTreeLocked(abs); err != nil {
			return err
		}
		fw.roots = append(fw.roots, abs)
		return nil
	}

	if err := fw.addDirLocked(filepath.Dir(abs)); err != nil {
		return err
	}
	fw.files[abs] = struct{}{}
	return nil
}

// addDirLocked registers one directory with fsnotify, once.
func (fw *FileWatcher) addDirLocked(dir string) error {
	if _, ok := fw.dirs[dir]; ok {
		return nil
	}
	if err := fw.watcher.Add(dir); err != nil {
		return fmt.Errorf("watch path %q: %w", dir, err)
	}
	fw.dirs[dir] = struct{}{}
	return nil
}

// addTreeLocked registers root and every directory beneath it.
func (fw *FileWatcher) addTreeLocked(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if p != root && ignoredName(d.Name()) {
			return filepath.SkipDir
		}
		return fw.addDirLocked(p)
	})
}

// ignoredName reports whether a file or directory name is editor or VCS noise
// that must not trigger a change: the .git directory, Vim swap and backup
// files, Vim's "4913" write probe, and .DS_Store.
func ignoredName(name string) bool {
	switch name {
	case ".git", ".DS_Store", "4913":
		return true
	}
	if strings.HasSuffix(name, "~") {
		return true
	}
	switch filepath.Ext(name) {
	case ".swp", ".swo", ".swx":
		return true
	}
	return false
}

// relevant reports whether a change to path belongs to a watched file or
// directory tree.
func (fw *FileWatcher) relevant(path string) bool {
	fw.mu.Lock()
	defer fw.mu.Unlock()

	if _, ok := fw.files[path]; ok {
		return true
	}
	for _, root := range fw.roots {
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		ignored := false
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			if ignoredName(part) {
				ignored = true
				break
			}
		}
		if !ignored {
			return true
		}
	}
	return false
}

// Close stops the watcher and releases its resources. It is safe to call more
// than once.
func (fw *FileWatcher) Close() error {
	var err error
	fw.closeOnce.Do(func() {
		close(fw.done)
		err = fw.watcher.Close()
	})
	return err
}

// Watch starts monitoring and returns a channel of debounced batches. Each
// batch holds the sorted, de-duplicated paths that changed. The channel is
// closed when ctx is cancelled or the watcher is closed. Call Watch once.
func (fw *FileWatcher) Watch(ctx context.Context) <-chan []string {
	changes := make(chan []string)

	go func() {
		defer close(changes)

		pending := make(map[string]struct{}) // changed, still inside the debounce window
		ready := make(map[string]struct{})   // debounced, waiting for the consumer
		var timer *time.Timer
		var timerC <-chan time.Time
		defer func() {
			if timer != nil {
				timer.Stop()
			}
		}()

		for {
			// Offer a batch only when one is ready; a nil channel never sends.
			var out chan<- []string
			var batch []string
			if len(ready) > 0 {
				out = changes
				batch = sortedKeys(ready)
			}

			select {
			case <-ctx.Done():
				return
			case <-fw.done:
				return
			case event, ok := <-fw.watcher.Events:
				if !ok {
					return
				}
				if !fw.handle(event) {
					continue
				}
				pending[filepath.Clean(event.Name)] = struct{}{}
				if timer != nil {
					timer.Stop()
				}
				timer = time.NewTimer(fw.debounce)
				timerC = timer.C
			case <-timerC:
				timerC = nil
				for p := range pending {
					ready[p] = struct{}{}
				}
				pending = make(map[string]struct{})
			case out <- batch:
				ready = make(map[string]struct{})
			case err, ok := <-fw.watcher.Errors:
				if !ok {
					return
				}
				// Report the error but keep watching.
				fmt.Fprintf(os.Stderr, "watch error: %v\n", err)
			}
		}
	}()

	return changes
}

// handle reports whether event is a content change to a watched path. A
// directory created inside a watched tree is registered so its files are
// watched too.
func (fw *FileWatcher) handle(event fsnotify.Event) bool {
	// Permission-only changes are not content changes.
	if !event.Has(fsnotify.Write) && !event.Has(fsnotify.Create) &&
		!event.Has(fsnotify.Remove) && !event.Has(fsnotify.Rename) {
		return false
	}

	path := filepath.Clean(event.Name)
	if !fw.relevant(path) {
		return false
	}

	if event.Has(fsnotify.Create) {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			fw.mu.Lock()
			err := fw.addTreeLocked(path)
			fw.mu.Unlock()
			if err != nil {
				fmt.Fprintf(os.Stderr, "watch error: %v\n", err)
			}
		}
	}
	return true
}

// sortedKeys returns the keys of set in ascending order.
func sortedKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
