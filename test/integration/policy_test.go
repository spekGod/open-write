package integration

import (
	"os"
	"path/filepath"
	"testing"
)

// Spec 11: built-in denies can never be written, in any spelling, at any depth.
func TestBuiltInDeniedPaths(t *testing.T) {
	paths := []string{
		".git/config", ".git/hooks/pre-commit", "sub/.git/config", "sub/deep/.git/HEAD", ".git",
		".GIT/evil", ".Git/config", "sub/.GIT/x",
		".open-write/journal/x", ".open-write", ".OPEN-WRITE/x", ".open-write.json", ".Open-Write.json",
		".env", ".env.local", ".env.production", "sub/.env", "sub/dir/.env.test",
	}
	for _, p := range paths {
		w := newWorkspace(t, true)
		w.write("a.txt", "keep\n", 0o644)
		before := w.snapshot()
		for _, op := range []string{create(p, "x"), overwrite(p, "x"), remove(p)} {
			o := w.apply(op)
			if o.Code != 3 || len(o.R.Errors) != 1 || o.R.Errors[0].Code != "denied_path" {
				t.Errorf("%s via %.30s: want exit 3 denied_path, got exit %d %.200s", p, op, o.Code, o.Raw)
			}
		}
		sameSnapshot(t, before, w.snapshot())
		if w.exists(".open-write") {
			t.Errorf("%s: a policy refusal must not create a journal", p)
		}
	}
}

// Names that merely resemble denied ones are fine.
func TestLookalikeNamesAreAllowed(t *testing.T) {
	w := newWorkspace(t, false)
	names := []string{".gitignore", ".github/workflows/ci.yml", ".gitattributes", "environment.txt", "my.env", "env", ".envrc", "git/config", "open-write.json", ".open-writer", "notes.git"}
	var ops []string
	for _, n := range names {
		ops = append(ops, create(n, "x\n"))
	}
	o := w.apply(ops...)
	wantOK(t, o)
	for _, n := range names {
		if !w.exists(n) {
			t.Errorf("%s should have been written", n)
		}
	}
}

func TestDeniedContentFile(t *testing.T) {
	w := newWorkspace(t, true)
	w.write(".env", "SECRET=1\n", 0o600)
	w.write(".git/config", "[core]\n", 0o644)
	for _, src := range []string{".env", ".git/config"} {
		o := w.apply(jsonOp("create", "leak.txt", "content_file", src))
		wantFail(t, o, 3, "denied_path")
		if w.exists("leak.txt") {
			t.Errorf("secret copied via content_file %s", src)
		}
	}
}

// Spec 6: relative paths cannot climb out of the root.
func TestOutsideRoot(t *testing.T) {
	outer := t.TempDir()
	root := filepath.Join(outer, "proj")
	os.MkdirAll(filepath.Join(root, ".git"), 0o755)
	w := &workspace{t: t, dir: mustResolve(t, root)}
	for _, p := range []string{"../escape.txt", "a/../../escape.txt", "../../../../etc/passwd", "sub/../../x", "./../x", "..", "../proj/../escape.txt"} {
		o := w.apply(create(p, "x"))
		if o.Code != 3 || len(o.R.Errors) == 0 || o.R.Errors[0].Code != "outside_root" {
			t.Errorf("%s: want exit 3 outside_root, got exit %d %.200s", p, o.Code, o.Raw)
		}
	}
	if _, err := os.Stat(filepath.Join(outer, "escape.txt")); err == nil {
		t.Errorf("a file escaped the root")
	}
}

func TestAbsolutePathOutsideRoot(t *testing.T) {
	w := newWorkspace(t, true)
	elsewhere := t.TempDir()
	for _, p := range []string{filepath.Join(elsewhere, "x.txt"), "/etc/open-write-test", "/tmp/open-write-test"} {
		o := w.apply(create(p, "x"))
		if o.Code != 3 || len(o.R.Errors) == 0 || o.R.Errors[0].Code != "outside_root" {
			t.Errorf("%s: want exit 3 outside_root, got exit %d %.200s", p, o.Code, o.Raw)
		}
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "x.txt")); err == nil {
		t.Errorf("a file was written outside the root")
	}
}

// A sibling directory whose name starts with the root's name is still outside it.
func TestSiblingWithSamePrefixIsOutside(t *testing.T) {
	outer := t.TempDir()
	root := filepath.Join(outer, "proj")
	sibling := filepath.Join(outer, "proj-evil")
	os.MkdirAll(filepath.Join(root, ".git"), 0o755)
	os.MkdirAll(sibling, 0o755)
	w := &workspace{t: t, dir: mustResolve(t, root)}
	o := w.apply(create(filepath.Join(mustResolve(t, sibling), "x.txt"), "x"))
	wantFail(t, o, 3, "outside_root")
	o = w.apply(create("../proj-evil/x.txt", "x"))
	wantFail(t, o, 3, "outside_root")
}

func mustResolve(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Spec 6: open-write never follows a symlink below the root, for any op.
func TestSymlinksAreRefused(t *testing.T) {
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside\n"), 0o644)
	w := newWorkspace(t, true)
	w.write("real.txt", "real\n", 0o644)
	w.write("realdir/inner.txt", "inner\n", 0o644)
	w.symlink("real.txt", "link-file")
	w.symlink("realdir", "link-dir")
	w.symlink(outside, "link-out")
	w.symlink(filepath.Join(outside, "secret.txt"), "link-secret")
	w.symlink("does-not-exist", "dangling")
	w.symlink("link-file", "link-chain")
	before := w.snapshot()

	paths := []string{"link-file", "link-dir/inner.txt", "link-dir/new.txt", "link-out/new.txt", "link-out/secret.txt", "link-secret", "dangling", "link-chain", "link-out/sub/deep.txt"}
	for _, p := range paths {
		for _, op := range []string{create(p, "x"), overwrite(p, "x"), remove(p)} {
			o := w.apply(op)
			if o.Code != 3 || len(o.R.Errors) != 1 || o.R.Errors[0].Code != "symlink" {
				t.Errorf("%s via %.25s: want exit 3 symlink, got exit %d %.200s", p, op, o.Code, o.Raw)
			}
		}
	}
	sameSnapshot(t, before, w.snapshot())
	if b, _ := os.ReadFile(filepath.Join(outside, "secret.txt")); string(b) != "outside\n" {
		t.Errorf("the file behind the link changed: %q", b)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Errorf("something was created behind a link: %v", entries)
	}
}

func TestSymlinkedContentFileRefused(t *testing.T) {
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("top secret\n"), 0o644)
	w := newWorkspace(t, true)
	w.symlink(filepath.Join(outside, "secret.txt"), "innocent.txt")
	w.symlink(outside, "linkdir")
	for _, src := range []string{"innocent.txt", "linkdir/secret.txt"} {
		o := w.apply(jsonOp("create", "copy.txt", "content_file", src))
		wantFail(t, o, 3, "symlink")
		if w.exists("copy.txt") {
			t.Errorf("secret copied through %s", src)
		}
	}
}

func TestContentFileOutsideRoot(t *testing.T) {
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("top secret\n"), 0o644)
	w := newWorkspace(t, true)
	for _, src := range []string{filepath.Join(outside, "secret.txt"), "../secret.txt", "/etc/hosts"} {
		wantFail(t, w.apply(jsonOp("create", "copy.txt", "content_file", src)), 3, "outside_root")
	}
}

// The root itself may be reached through a symlink: only symlinks below the root are refused.
func TestRootReachedThroughSymlink(t *testing.T) {
	real := t.TempDir()
	os.Mkdir(filepath.Join(real, ".git"), 0o755)
	linkParent := t.TempDir()
	link := filepath.Join(linkParent, "via-link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	o := execute(t, link, stringsReader(batch(create("a.txt", "x\n"), create(filepath.Join(link, "b.txt"), "y\n"))), "apply")
	wantOK(t, o)
	for _, f := range []string{"a.txt", "b.txt"} {
		if _, err := os.Stat(filepath.Join(real, f)); err != nil {
			t.Errorf("%s not written: %v", f, err)
		}
	}
	if o.R.Root != mustResolve(t, real) {
		t.Errorf("root = %q, want the resolved path", o.R.Root)
	}
}

// Review Focus 1: absolute paths written with the unresolved root spelling (/var vs /private/var) are inside the root.
func TestUnresolvedRootSpellingAccepted(t *testing.T) {
	raw := t.TempDir()
	os.Mkdir(filepath.Join(raw, ".git"), 0o755)
	resolved := mustResolve(t, raw)
	o := execute(t, raw, stringsReader(batch(create(filepath.Join(raw, "a.txt"), "x"), create(filepath.Join(resolved, "b.txt"), "y"))), "apply")
	wantOK(t, o)
	if _, err := os.Stat(filepath.Join(resolved, "a.txt")); err != nil {
		t.Errorf("a.txt: %v", err)
	}
	if _, err := os.Stat(filepath.Join(resolved, "b.txt")); err != nil {
		t.Errorf("b.txt: %v", err)
	}
	if o.R.Files[0].Path != "a.txt" {
		t.Errorf("the reported path is root-relative: %q", o.R.Files[0].Path)
	}
}

// Spec 5: the root is found from the working directory, not the working directory itself.
func TestRootDiscovery(t *testing.T) {
	t.Run("walks up to .git", func(t *testing.T) {
		w := newWorkspace(t, true)
		os.MkdirAll(w.abs("src/deep"), 0o755)
		o := w.runIn("src/deep", batch(create("a.txt", "x\n")), "apply")
		wantOK(t, o)
		if o.R.Root != w.dir || !w.exists("a.txt") || w.exists("src/deep/a.txt") {
			t.Errorf("paths are relative to the root (%s), got root %s: %v", w.dir, o.R.Root, w.snapshot())
		}
	})
	t.Run(".git may be a file (worktree)", func(t *testing.T) {
		w := newWorkspace(t, false)
		w.write(".git", "gitdir: /elsewhere\n", 0o644)
		os.MkdirAll(w.abs("sub"), 0o755)
		o := w.runIn("sub", batch(create("a.txt", "x\n")), "apply")
		wantOK(t, o)
		if o.R.Root != w.dir {
			t.Errorf("root = %q", o.R.Root)
		}
	})
	t.Run("walks up to .open-write.json", func(t *testing.T) {
		w := newWorkspace(t, false)
		w.write(".open-write.json", "{}\n", 0o644)
		os.MkdirAll(w.abs("a/b"), 0o755)
		o := w.runIn("a/b", batch(create("x.txt", "x\n")), "apply")
		wantOK(t, o)
		if o.R.Root != w.dir || !w.exists("x.txt") {
			t.Errorf("root = %q", o.R.Root)
		}
	})
	t.Run("no marker means the working directory", func(t *testing.T) {
		w := newWorkspace(t, false)
		os.MkdirAll(w.abs("sub"), 0o755)
		o := w.runIn("sub", batch(create("x.txt", "x\n")), "apply")
		wantOK(t, o)
		if o.R.Root != w.abs("sub") || !w.exists("sub/x.txt") {
			t.Errorf("root = %q", o.R.Root)
		}
	})
	t.Run("nearest marker wins", func(t *testing.T) {
		w := newWorkspace(t, true)
		os.MkdirAll(w.abs("inner/.git"), 0o755)
		o := w.runIn("inner", batch(create("x.txt", "x\n")), "apply")
		wantOK(t, o)
		if o.R.Root != w.abs("inner") {
			t.Errorf("root = %q, want the inner repository", o.R.Root)
		}
	})
}

// Spec 5: --root beats the batch root, which beats discovery.
func TestRootFlagAndBatchRoot(t *testing.T) {
	w := newWorkspace(t, true)
	other := newWorkspace(t, false)
	third := newWorkspace(t, false)

	o := w.run(batch(create("a.txt", "x\n")), "apply", "--root", other.dir)
	wantOK(t, o)
	if !other.exists("a.txt") || w.exists("a.txt") || o.R.Root != other.dir {
		t.Errorf("--root should win: %s", o.Raw)
	}

	o = w.run(`{"root":"`+third.dir+`","ops":[`+create("b.txt", "x\n")+`]}`, "apply")
	wantOK(t, o)
	if !third.exists("b.txt") || w.exists("b.txt") {
		t.Errorf("batch root should win over discovery: %s", o.Raw)
	}

	o = w.run(`{"root":"`+third.dir+`","ops":[`+create("c.txt", "x\n")+`]}`, "apply", "--root", other.dir)
	wantOK(t, o)
	if !other.exists("c.txt") || third.exists("c.txt") {
		t.Errorf("--root should win over the batch root: %s", o.Raw)
	}

	// a relative --root is taken from the working directory
	os.MkdirAll(w.abs("rel/proj"), 0o755)
	o = w.run(batch(create("d.txt", "x\n")), "apply", "--root", "rel/proj")
	wantOK(t, o)
	if !w.exists("rel/proj/d.txt") {
		t.Errorf("relative --root: %s", o.Raw)
	}
}

func TestBadRoot(t *testing.T) {
	w := newWorkspace(t, true)
	w.write("file.txt", "x\n", 0o644)
	for _, root := range []string{w.abs("nope"), w.abs("file.txt")} {
		o := w.run(batch(create("a.txt", "x\n")), "apply", "--root", root)
		wantFail(t, o, 2, "invalid_field")
	}
	if w.exists("a.txt") {
		t.Errorf("nothing may be written with a bad root")
	}
}
