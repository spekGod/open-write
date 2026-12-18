// Package fsx resolves the workspace root, enforces the path jail and performs atomic file writes.
package fsx

import (
	"fmt"
	"os"
	"path/filepath"
)

// FindRoot picks the workspace root (spec section 4) and returns it with symlinks resolved.
func FindRoot(flagRoot, batchRoot, cwd string) (string, error) {
	for _, explicit := range []string{flagRoot, batchRoot} {
		if explicit != "" {
			if !filepath.IsAbs(explicit) {
				explicit = filepath.Join(cwd, explicit)
			}
			return resolveDir(explicit)
		}
	}
	dir := cwd
	for {
		if exists(filepath.Join(dir, ".git")) || exists(filepath.Join(dir, ".open-write.json")) {
			return filepath.EvalSymlinks(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return filepath.EvalSymlinks(cwd)
}

// resolveDir returns p with symlinks resolved, or an error if it is not a directory.
func resolveDir(p string) (string, error) {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(r)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("root %q is not a directory", p)
	}
	return r, nil
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
