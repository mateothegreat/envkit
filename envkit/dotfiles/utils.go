// Package dotfiles utility functions for path expansion, file operations, and drift detection.
package dotfiles

import (
	"crypto/md5"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ExpandPath expands ~ to home directory and converts to absolute path.
// Returns the expanded path or the original if expansion fails.
func ExpandPath(p string) string {
	if p == "" {
		return p
	}

	// Expand ~
	if strings.HasPrefix(p, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return p
		}
		if p == "~" {
			return home
		}
		if strings.HasPrefix(p, "~/") {
			return filepath.Join(home, p[2:])
		}
	}

	// Convert to absolute path
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

// FileHash returns MD5 hash of file content for drift detection.
// Returns empty string on error.
func FileHash(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}

	return fmt.Sprintf("%x", h.Sum(nil))
}

// IsSymlink reports whether path is a symbolic link.
func IsSymlink(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeSymlink) != 0
}

// SymlinkTarget returns the target of a symlink, or "" on error.
func SymlinkTarget(path string) string {
	target, err := os.Readlink(path)
	if err != nil {
		return ""
	}
	return target
}

// PathExists reports whether path exists.
func PathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// IsDirectory reports whether path is a directory.
func IsDirectory(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return info.IsDir()
}

// CopyPath recursively copies src to dst (file or directory).
// Preserves file permissions and directory structure.
func CopyPath(src, dst string) error {
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("stat source: %w", err)
	}

	if srcInfo.IsDir() {
		if err := os.MkdirAll(dst, srcInfo.Mode()); err != nil {
			return fmt.Errorf("mkdir: %w", err)
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return fmt.Errorf("readdir: %w", err)
		}
		for _, entry := range entries {
			srcPath := filepath.Join(src, entry.Name())
			dstPath := filepath.Join(dst, entry.Name())
			if err := CopyPath(srcPath, dstPath); err != nil {
				return err
			}
		}
		return nil
	}

	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}

	if err := os.WriteFile(dst, data, srcInfo.Mode()); err != nil {
		return fmt.Errorf("write: %w", err)
	}

	return nil
}

// RemovePath removes a file or directory (including contents).
func RemovePath(path string) error {
	if !PathExists(path) {
		return nil
	}
	if err := os.RemoveAll(path); err != nil {
		return fmt.Errorf("remove: %w", err)
	}
	return nil
}

// EnsureDir creates directory if it doesn't exist.
func EnsureDir(path string) error {
	if PathExists(path) {
		return nil
	}
	return os.MkdirAll(path, 0755)
}

// BackupFile renames path to path.bak if it exists.
// Returns the backup path or empty string if not backed up.
func BackupFile(path string) (string, error) {
	if !PathExists(path) {
		return "", nil
	}

	backupPath := path + ".bak"
	if err := os.Rename(path, backupPath); err != nil {
		return "", fmt.Errorf("backup: %w", err)
	}
	return backupPath, nil
}

// RestoreBackup renames path.bak back to path if backup exists.
func RestoreBackup(path string) error {
	backupPath := path + ".bak"
	if !PathExists(backupPath) {
		return nil
	}
	if err := os.Rename(backupPath, path); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	return nil
}

// ResolvePath resolves a symlink to its target, or returns the path unchanged.
func ResolvePath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path, nil
	}
	return resolved, nil
}

// PathsMatch checks if two paths refer to the same file/directory.
// Handles symlink resolution and returns true if resolved paths match.
func PathsMatch(a, b string) bool {
	a, errA := ResolvePath(a)
	b, errB := ResolvePath(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return a == b
}
