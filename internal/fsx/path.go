package fsx

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/spekGod/open-write/internal/config"
	"github.com/spekGod/open-write/internal/result"
)

// Path is a validated path inside the root. Rel uses "/" separators.
type Path struct {
	Rel string
	Abs string
}

// Jail confines paths to Root. RawRoots are unresolved spellings of the root
// that absolute paths may use.
type Jail struct {
	Root     string
	RawRoots []string
	Policy   config.Policy
	Limits   config.Limits
}

// escapes reports whether a cleaned relative path leaves its base.
func escapes(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func outside(p string) *result.Error {
	return &result.Error{Path: p, Code: result.OutsideRoot, Msg: "path resolves outside the root"}
}

// Resolve validates p and returns it as a Path inside the root.
func (j Jail) Resolve(p string) (Path, *result.Error) {
	if p == "" || p == "." || strings.HasSuffix(p, "/") || strings.ContainsRune(p, 0) {
		return Path{}, &result.Error{Path: p, Code: result.InvalidField, Msg: "path must name a file inside the root"}
	}
	clean := filepath.Clean(p)
	if filepath.IsAbs(clean) {
		inside := false
		for _, root := range append([]string{j.Root}, j.RawRoots...) {
			if r, err := filepath.Rel(root, clean); err == nil && !escapes(r) {
				clean, inside = r, true
				break
			}
		}
		if !inside {
			return Path{}, outside(p)
		}
	}
	if escapes(clean) {
		return Path{}, outside(p)
	}
	rel := filepath.ToSlash(clean)
	if !j.Policy.Check(rel) {
		return Path{}, &result.Error{Path: p, Code: result.DeniedPath, Msg: "path is blocked by the deny list"}
	}
	path := Path{Rel: rel, Abs: filepath.Join(j.Root, clean)}
	if e := j.CheckNoSymlink(path); e != nil {
		e.Path = p
		return Path{}, e
	}
	return path, nil
}

// CheckNoSymlink fails with symlink if any component of p below the root is a symlink.
// A component that does not exist ends the walk without error.
func (j Jail) CheckNoSymlink(p Path) *result.Error {
	cur := j.Root
	for _, seg := range strings.Split(p.Rel, "/") {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if err != nil {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return &result.Error{Path: p.Rel, Code: result.Symlink, Msg: "path passes through a symlink"}
		}
	}
	return nil
}
