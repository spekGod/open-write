package fsx

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spekGod/open-write/internal/config"
	"github.com/spekGod/open-write/internal/result"
)

// newJail returns a Jail over a fresh temp root. raw is the unresolved spelling of the root
// (on macOS t.TempDir() sits under the symlinked /var).
func newJail(t *testing.T) (j Jail, raw, real string) {
	t.Helper()
	raw = t.TempDir()
	real = realPath(t, raw)
	return Jail{Root: real, RawRoots: []string{raw}, Policy: config.Default()}, raw, real
}

func expectCodes(t *testing.T, j Jail, want map[string]result.Code) {
	t.Helper()
	for in, code := range want {
		_, e := j.Resolve(in)
		if e == nil {
			t.Errorf("Resolve(%q): no error, want %s", in, code)
			continue
		}
		if e.Code != code {
			t.Errorf("Resolve(%q): code %s, want %s", in, e.Code, code)
		}
		if e.Path != in {
			t.Errorf("Resolve(%q): error Path = %q, want the path as given", in, e.Path)
		}
	}
}

// Spec 6: a path that leaves the root fails with outside_root.
func TestResolveOutsideRoot(t *testing.T) {
	j, _, _ := newJail(t)
	expectCodes(t, j, map[string]result.Code{
		"../x":        result.OutsideRoot,
		"a/../../x":   result.OutsideRoot,
		"..":          result.OutsideRoot,
		"/etc/passwd": result.OutsideRoot,
	})
}

// Spec 11: paths blocked by the policy fail with denied_path, including when written absolutely.
func TestResolveDenied(t *testing.T) {
	j, raw, _ := newJail(t)
	expectCodes(t, j, map[string]result.Code{
		".git/config":                     result.DeniedPath,
		"sub/.git/config":                 result.DeniedPath,
		".env":                            result.DeniedPath,
		".open-write/journal/x/meta.json": result.DeniedPath,
		filepath.Join(raw, ".env"):        result.DeniedPath,
	})
	if _, e := j.Resolve("main.go"); e != nil {
		t.Errorf("main.go should be allowed: %+v", e)
	}
}

// Spec 6: symlinks below the root are refused, as the target or as a directory component;
// missing components are fine.
func TestResolveRefusesSymlinks(t *testing.T) {
	j, _, real := newJail(t)
	mkdirs(t, filepath.Join(real, "real"))
	if err := os.WriteFile(filepath.Join(real, "real", "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(real, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real/f.txt", filepath.Join(real, "flink")); err != nil {
		t.Fatal(err)
	}
	expectCodes(t, j, map[string]result.Code{
		"link/f.txt": result.Symlink,
		"flink":      result.Symlink,
	})
	for _, ok := range []string{"real/new.txt", "real/f.txt", "newdir/deeper/x.txt"} {
		if _, e := j.Resolve(ok); e != nil {
			t.Errorf("Resolve(%q): unexpected error %+v", ok, e)
		}
	}
}

// Spec 6: the symlink check is repeated right before a write, to catch a link swapped in
// after validation.
func TestCheckNoSymlinkCatchesLateSwap(t *testing.T) {
	j, _, real := newJail(t)
	p, e := j.Resolve("d/f.txt")
	if e != nil {
		t.Fatal(e)
	}
	if e := j.CheckNoSymlink(p); e != nil {
		t.Fatalf("before swap: %+v", e)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(real, "d")); err != nil {
		t.Fatal(err)
	}
	if e := j.CheckNoSymlink(p); e == nil || e.Code != result.Symlink {
		t.Fatalf("after swap: got %+v, want symlink", e)
	}
}

// Plan Review Focus 2: empty, ".", trailing slash and NUL are invalid_field, never a write target.
func TestResolveRejectsMalformedPaths(t *testing.T) {
	j, _, _ := newJail(t)
	expectCodes(t, j, map[string]result.Code{
		"":       result.InvalidField,
		".":      result.InvalidField,
		"dir/":   result.InvalidField,
		"a\x00b": result.InvalidField,
	})
}

// Spec 6: absolute paths inside the root are accepted, spelled with the resolved root or
// the unresolved one (macOS /var vs /private/var).
func TestResolveAbsoluteInsideRoot(t *testing.T) {
	j, raw, real := newJail(t)
	for _, in := range []string{filepath.Join(raw, "a.txt"), filepath.Join(real, "a.txt")} {
		p, e := j.Resolve(in)
		if e != nil {
			t.Errorf("Resolve(%q): unexpected error %+v", in, e)
			continue
		}
		if p.Rel != "a.txt" || p.Abs != filepath.Join(real, "a.txt") {
			t.Errorf("Resolve(%q) = %+v", in, p)
		}
	}
}

// Spec 6: relative paths are relative to the root and cleaned.
func TestResolveRelative(t *testing.T) {
	j, _, real := newJail(t)
	for in, wantRel := range map[string]string{
		"a.txt":         "a.txt",
		"./d/../a.txt":  "a.txt",
		"x/y.go":        "x/y.go",
		"x/./y/../z.go": "x/z.go",
	} {
		p, e := j.Resolve(in)
		if e != nil {
			t.Errorf("Resolve(%q): unexpected error %+v", in, e)
			continue
		}
		if p.Rel != wantRel || p.Abs != filepath.Join(real, filepath.FromSlash(wantRel)) {
			t.Errorf("Resolve(%q) = %+v, want Rel %q under %s", in, p, wantRel, real)
		}
	}
}
