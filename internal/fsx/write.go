package fsx

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
)

// WriteAtomic writes data to abs through a temp file in the same directory:
// write, fsync, chmod, rename, then fsync of the directory.
func WriteAtomic(abs string, data []byte, mode os.FileMode) (err error) {
	dir := filepath.Dir(abs)
	var suffix [4]byte
	if _, err = rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".ow-tmp-"+hex.EncodeToString(suffix[:]))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp, abs); err != nil {
		return err
	}
	return syncDir(dir)
}

// MkdirParents creates the missing directories between root and the parent of abs
// (mode 0755) and returns the ones it created, outermost first, as absolute paths.
func MkdirParents(root, abs string) ([]string, error) {
	var missing []string
	for dir := filepath.Dir(abs); dir != root; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(dir); err == nil {
			break
		}
		missing = append([]string{dir}, missing...)
	}
	for i, dir := range missing {
		if err := os.Mkdir(dir, 0o755); err != nil {
			return missing[:i], err
		}
	}
	return missing, nil
}

// RemoveFile deletes abs and syncs its directory.
func RemoveFile(abs string) error {
	if err := os.Remove(abs); err != nil {
		return err
	}
	return syncDir(filepath.Dir(abs))
}

// RemoveEmptyDirs removes dirs (listed outermost first, as MkdirParents returns them)
// from the innermost out. Directories that are not empty or do not exist are left alone.
func RemoveEmptyDirs(dirs []string) {
	for i := len(dirs) - 1; i >= 0; i-- {
		os.Remove(dirs[i])
	}
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
