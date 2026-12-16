package utils

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ValidateRelativePath validates a path that must stay relative to a root directory.
func ValidateRelativePath(rel string) error {
	if rel == "" {
		return fmt.Errorf("path is empty")
	}
	if filepath.IsAbs(rel) {
		return fmt.Errorf("path must be relative: %q", rel)
	}
	if strings.ContainsRune(rel, '\\') {
		return fmt.Errorf("path contains invalid separator: %q", rel)
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == ".." {
			return fmt.Errorf("path must not contain '..': %q", rel)
		}
	}
	cleaned := filepath.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return fmt.Errorf("invalid relative path: %q", rel)
	}
	return nil
}

// SafeJoin joins rel to root and guarantees the result remains inside root.
func SafeJoin(root, rel string) (string, error) {
	if err := ValidateRelativePath(rel); err != nil {
		return "", err
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	joined := filepath.Join(rootAbs, filepath.Clean(rel))
	check, err := filepath.Rel(rootAbs, joined)
	if err != nil {
		return "", err
	}
	if check == ".." || strings.HasPrefix(check, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes root %q: %q", root, rel)
	}
	return joined, nil
}

// EnsureNoSymlinks verifies that no existing path component from root to target is a symlink.
func EnsureNoSymlinks(root, target string) error {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(rootAbs, targetAbs)
	if err != nil {
		return err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path escapes root %q: %q", root, target)
	}

	cur := rootAbs
	check := func(path string) error {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("path contains symlink: %s", path)
		}
		return nil
	}
	if err := check(cur); err != nil {
		return err
	}
	if rel == "." {
		return nil
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		if err := check(cur); err != nil {
			return err
		}
	}
	return nil
}

func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// CopyDir recursively copies a directory from src to dst.
// Symlinks are allowed only when their resolved target remains inside src
// (for example Kubernetes ConfigMap projected files), and directory cycles are rejected.
func CopyDir(src, dst string) error {
	srcAbs, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	dstAbs, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	info, err := os.Lstat(srcAbs)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("template directory must not be a symlink: %s", srcAbs)
	}
	if !info.IsDir() {
		return fmt.Errorf("template path is not a directory: %s", srcAbs)
	}
	rootReal, err := filepath.EvalSymlinks(srcAbs)
	if err != nil {
		return err
	}
	return copyDirTree(rootReal, rootReal, dstAbs, make(map[string]bool))
}

func copyDirTree(root, src, dst string, ancestors map[string]bool) error {
	srcReal, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	if !pathWithin(root, srcReal) {
		return fmt.Errorf("symbolic links must stay within template directory: %s", src)
	}
	if ancestors[srcReal] {
		return fmt.Errorf("symbolic link cycle detected in template directory: %s", src)
	}
	ancestors[srcReal] = true
	defer delete(ancestors, srcReal)

	info, err := os.Stat(srcReal)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("template path is not a directory: %s", srcReal)
	}
	// Ensure the owner can always write/enter copied directories (e.g. read-only ConfigMap mounts).
	if err := os.MkdirAll(dst, info.Mode().Perm()|0o700); err != nil {
		return err
	}

	entries, err := os.ReadDir(srcReal)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		entryPath := filepath.Join(srcReal, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())
		entryInfo, err := os.Lstat(entryPath)
		if err != nil {
			return err
		}
		if entryInfo.Mode()&os.ModeSymlink != 0 {
			resolved, err := filepath.EvalSymlinks(entryPath)
			if err != nil {
				return err
			}
			if !pathWithin(root, resolved) {
				return fmt.Errorf("symbolic link escapes template directory: %s", entryPath)
			}
			targetInfo, err := os.Stat(resolved)
			if err != nil {
				return err
			}
			if targetInfo.IsDir() {
				if err := copyDirTree(root, resolved, dstPath, ancestors); err != nil {
					return err
				}
				continue
			}
			if !targetInfo.Mode().IsRegular() {
				return fmt.Errorf("unsupported file type in template directory: %s", entryPath)
			}
			if err := CopyFile(resolved, dstPath); err != nil {
				return err
			}
			continue
		}
		if entryInfo.IsDir() {
			if err := copyDirTree(root, entryPath, dstPath, ancestors); err != nil {
				return err
			}
			continue
		}
		if !entryInfo.Mode().IsRegular() {
			return fmt.Errorf("unsupported file type in template directory: %s", entryPath)
		}
		if err := CopyFile(entryPath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

// CopyFile copies a single file from src to dst
func CopyFile(src, dst string) (retErr error) {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := srcFile.Close(); retErr == nil && closeErr != nil {
			retErr = closeErr
		}
	}()

	srcInfo, err := srcFile.Stat()
	if err != nil {
		return err
	}
	if !srcInfo.Mode().IsRegular() {
		return fmt.Errorf("source is not a regular file: %s", src)
	}

	// Ensure destination directory exists
	dstDir := filepath.Dir(dst)
	if err := os.MkdirAll(dstDir, 0o750); err != nil {
		return err
	}

	// Copied templates live in a writable workspace (terraform writes tfvars,
	// lock files, etc. next to them), so owner write is always added even for
	// read-only sources such as ConfigMap mounts.
	perm := srcInfo.Mode().Perm() | 0o600
	dstFile, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := dstFile.Close(); retErr == nil && closeErr != nil {
			retErr = closeErr
		}
		if retErr != nil {
			_ = os.Remove(dst)
		}
	}()

	if _, err := io.Copy(dstFile, srcFile); err != nil {
		return err
	}

	return os.Chmod(dst, perm)
}

// ReadFilesInDir reads all regular files recursively and returns a map of relative path to content.
func ReadFilesInDir(dir string, excludeDirs []string) (map[string][]byte, error) {
	files := make(map[string][]byte)

	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		// Skip symlinks and special files: they may be created by provisioners or
		// manifests, but must never prevent critical artifacts such as state from being saved.
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}

		// Skip directories
		if info.IsDir() {
			// Check if this directory should be excluded
			for _, exclude := range excludeDirs {
				if info.Name() == exclude {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}

		// Read file content
		content, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("failed to read file %s: %w", path, err)
		}

		// Store relative path as key
		relPath, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if err := ValidateRelativePath(relPath); err != nil {
			return err
		}

		files[filepath.ToSlash(relPath)] = content
		return nil
	})

	return files, err
}

// EnsureDir ensures a directory exists, creating it if necessary
func EnsureDir(dir string) error {
	return os.MkdirAll(dir, 0o750)
}

// RemoveDir removes a directory and all its contents
func RemoveDir(dir string) error {
	return os.RemoveAll(dir)
}
