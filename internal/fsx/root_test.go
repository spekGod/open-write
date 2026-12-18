package fsx

import (
	"os"
	"path/filepath"
	"testing"
)

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func mkdirs(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// Spec 4: .open-write.json also marks a root; with no marker anywhere the root is cwd.
func TestFindRootConfigMarkerAndCwdFallback(t *testing.T) {
	base := t.TempDir()
	proj := filepath.Join(base, "proj")
	mkdirs(t, filepath.Join(proj, "sub"), filepath.Join(base, "bare", "deep"))
	if err := os.WriteFile(filepath.Join(proj, ".open-write.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := FindRoot("", "", filepath.Join(proj, "sub")); err != nil || got != realPath(t, proj) {
		t.Fatalf("config marker: got %q, %v", got, err)
	}
	deep := filepath.Join(base, "bare", "deep")
	if got, err := FindRoot("", "", deep); err != nil || got != realPath(t, deep) {
		t.Fatalf("cwd fallback: got %q, %v", got, err)
	}
}

// Plan Task 4: an explicit root that does not exist or is not a directory is an error.
func TestFindRootRejectsBadExplicitRoot(t *testing.T) {
	base := t.TempDir()
	file := filepath.Join(base, "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{filepath.Join(base, "missing"), file} {
		if got, err := FindRoot(bad, "", base); err == nil {
			t.Errorf("FindRoot(%q) = %q, want error", bad, got)
		}
		if got, err := FindRoot("", bad, base); err == nil {
			t.Errorf("FindRoot(batch %q) = %q, want error", bad, got)
		}
	}
}

// Spec 4 order: flag, then batch root, then discovery. Relative values are relative to cwd.
func TestFindRootPrecedence(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	flagDir := filepath.Join(base, "flagdir")
	batchDir := filepath.Join(repo, "batchdir")
	mkdirs(t, filepath.Join(repo, ".git"), flagDir, batchDir)

	got, err := FindRoot(flagDir, batchDir, repo)
	if err != nil || got != realPath(t, flagDir) {
		t.Fatalf("flag should win: got %q, %v", got, err)
	}
	got, err = FindRoot("", batchDir, repo)
	if err != nil || got != realPath(t, batchDir) {
		t.Fatalf("batch should beat discovery: got %q, %v", got, err)
	}
	got, err = FindRoot("", "batchdir", repo)
	if err != nil || got != realPath(t, batchDir) {
		t.Fatalf("relative batch root is relative to cwd: got %q, %v", got, err)
	}
}

// Spec 4: with no flag or batch root, walk up from cwd to the nearest ancestor containing .git.
func TestFindRootWalksUpToGit(t *testing.T) {
	root := t.TempDir()
	mkdirs(t, filepath.Join(root, ".git"), filepath.Join(root, "a", "b"))
	got, err := FindRoot("", "", filepath.Join(root, "a", "b"))
	if err != nil {
		t.Fatal(err)
	}
	if want := realPath(t, root); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
