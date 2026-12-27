// Package util provides utility functions for envkit.
package util

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
)

// FileWatcher watches directories for file changes with debouncing.
type FileWatcher struct {
	watcher   *fsnotify.Watcher
	debounce  time.Duration
	onChange  chan struct{}
	done      chan struct{}
	lastEvent time.Time
}

// NewFileWatcher creates a watcher for the given paths with debounce delay.
// Returns error if fsnotify watcher cannot be created.
func NewFileWatcher(debounce time.Duration) (*FileWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("create fsnotify watcher: %w", err)
	}

	return &FileWatcher{
		watcher:  w,
		debounce: debounce,
		onChange: make(chan struct{}, 1),
		done:     make(chan struct{}),
	}, nil
}

// Add adds a path (file or directory) to the watch list.
// Directories are watched for modifications to contained files.
func (fw *FileWatcher) Add(path string) error {
	expanded := ExpandTilde(path)
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return fmt.Errorf("resolve path %q: %w", path, err)
	}

	// Check if path exists
	if _, err := os.Stat(abs); err != nil {
		return fmt.Errorf("stat path %q: %w", abs, err)
	}

	if err := fw.watcher.Add(abs); err != nil {
		return fmt.Errorf("watch path %q: %w", abs, err)
	}

	return nil
}

// Close closes the watcher and releases resources.
func (fw *FileWatcher) Close() error {
	close(fw.done)
	return fw.watcher.Close()
}

// Watch starts monitoring for changes and sends notifications on the returned channel.
// The channel receives a struct when a debounced change is detected.
// Close the FileWatcher to stop watching.
func (fw *FileWatcher) Watch(ctx context.Context) <-chan struct{} {
	go func() {
		debounceTimer := time.NewTimer(0)
		debounceTimer.Stop() // Don't fire immediately

		for {
			select {
			case <-ctx.Done():
				debounceTimer.Stop()
				return
			case <-fw.done:
				debounceTimer.Stop()
				return
			case _, ok := <-fw.watcher.Events:
				if !ok {
					return
				}
				// Ignore events on the watched path itself; we care about its contents
				// Trigger debounce timer
				debounceTimer.Stop()
				debounceTimer = time.AfterFunc(fw.debounce, func() {
					select {
					case fw.onChange <- struct{}{}:
					default:
						// Channel full; skip
					}
				})
			case err, ok := <-fw.watcher.Errors:
				if !ok {
					return
				}
				// Log error but continue watching
				fmt.Fprintf(os.Stderr, "watch error: %v\n", err)
			}
		}
	}()

	return fw.onChange
}
