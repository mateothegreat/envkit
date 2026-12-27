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
	watcher          *fsnotify.Watcher
	debounce         time.Duration
	onChange         chan struct{}
	done             chan struct{}
	lastEvent        time.Time
	ignoreUntil      time.Time
	ignoreLock       chan struct{} // signal to hold off events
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
		ignoreLock: make(chan struct{}, 1),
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
		fw.ignoreLock <- struct{}{} // Initial permit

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

				// Check if we're in ignore window (after install completed)
				select {
				case <-fw.ignoreLock:
					// Permit available; process event
					fw.ignoreLock <- struct{}{} // Return permit
					debounceTimer.Stop()
					debounceTimer = time.AfterFunc(fw.debounce, func() {
						select {
						case fw.onChange <- struct{}{}:
						default:
							// Channel full; skip
						}
					})
				default:
					// No permit; event ignored (we're in grace period)
				}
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

// IgnoreFor pauses event notifications for the specified duration.
// Used after install completes to avoid retriggering on the files we just changed.
func (fw *FileWatcher) IgnoreFor(d time.Duration) {
	go func() {
		// Drain the permit
		select {
		case <-fw.ignoreLock:
		default:
		}
		// Wait, then restore permit
		time.Sleep(d)
		select {
		case fw.ignoreLock <- struct{}{}:
		default:
		}
	}()
}
