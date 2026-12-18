package fsx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func noTempFiles(t *testing.T, dir string) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(dir, ".ow-tmp-*"))
	if len(matches) != 0 {
		t.Errorf("temp files left behind: %v", matches)
	}
}

func TestRemoveFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "gone.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RemoveFile(f); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(f); !os.IsNotExist(err) {
		t.Fatalf("file still present: %v", err)
	}
}

// Spec 12: directories the batch created are removed on rollback only if empty, innermost first.
func TestRemoveEmptyDirsKeepsNonEmpty(t *testing.T) {
	root := t.TempDir()
	b, c := filepath.Join(root, "b"), filepath.Join(root, "b", "c")
	if err := os.MkdirAll(c, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b, "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	RemoveEmptyDirs([]string{b, c}) // outermost first, as MkdirParents reports them
	if _, err := os.Lstat(c); !os.IsNotExist(err) {
		t.Errorf("empty inner dir should be removed: %v", err)
	}
	if _, err := os.Lstat(b); err != nil {
		t.Errorf("non-empty dir must stay: %v", err)
	}
	RemoveEmptyDirs([]string{filepath.Join(root, "never-existed")}) // must not panic
}

// Spec 6: create makes missing parents; the ones it created are reported, outermost first.
func TestMkdirParentsReportsOnlyNew(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "a", "b", "c", "f.txt")
	created, err := MkdirParents(root, file)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(root, "a", "b"), filepath.Join(root, "a", "b", "c")}
	if len(created) != 2 || created[0] != want[0] || created[1] != want[1] {
		t.Fatalf("created %v, want %v", created, want)
	}
	if info, err := os.Stat(want[1]); err != nil || !info.IsDir() {
		t.Fatalf("directory not created: %v", err)
	}
	again, err := MkdirParents(root, file)
	if err != nil || len(again) != 0 {
		t.Fatalf("second call: created %v, err %v", again, err)
	}
}

// Spec 10: a failed write leaves the original in place and removes its temp file.
func TestWriteAtomicFailureCleansUp(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "occupied")
	if err := os.MkdirAll(filepath.Join(target, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(target, []byte("x"), 0o644); err == nil {
		t.Fatal("expected an error renaming a file over a non-empty directory")
	}
	if _, err := os.Stat(filepath.Join(target, "child")); err != nil {
		t.Fatalf("original directory damaged: %v", err)
	}
	noTempFiles(t, dir)
}

// Spec 10: write via a temp file in the same directory, then rename; the requested mode is applied.
func TestWriteAtomicCreatesAndReplaces(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "f.txt")

	if err := WriteAtomic(target, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, target); got != "a" {
		t.Fatalf("content %q", got)
	}

	if err := WriteAtomic(target, []byte("bb"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, target); got != "bb" {
		t.Fatalf("content %q", got)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", info.Mode().Perm())
	}
	noTempFiles(t, dir)
}

// Spec 6 (review finding): when a later directory cannot be created, the ones already created are
// still reported with the error, so the caller's rollback removes them.
func TestMkdirParentsReportsCreatedOnFailure(t *testing.T) {
	root := t.TempDir()
	tooLong := strings.Repeat("x", 300) // exceeds NAME_MAX, so this Mkdir fails after "a" succeeded
	created, err := MkdirParents(root, filepath.Join(root, "a", tooLong, "f.txt"))
	if err == nil {
		t.Fatal("want an error for an over-long name")
	}
	if len(created) != 1 || created[0] != filepath.Join(root, "a") {
		t.Fatalf("created = %v, want [root/a]", created)
	}
}
