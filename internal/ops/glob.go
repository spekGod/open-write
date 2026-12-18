package ops

import (
	"io/fs"
	"path/filepath"

	"github.com/spekGod/open-write/internal/batch"
	"github.com/spekGod/open-write/internal/glob"
	"github.com/spekGod/open-write/internal/result"
)

// expandGlob turns a replace op with a glob into one replace op per file on disk that the pattern
// matches and whose text old matches. Files the deny list or a symlink rules out, and binary,
// oversize and unreadable files, are not matches. If no file qualifies the op fails with no_match.
func (p *planner) expandGlob(op batch.Op) []batch.Op {
	limit := p.jail.Limits.WithDefaults().MaxFile
	start := filepath.Join(p.jail.Root, filepath.FromSlash(glob.Root(op.Glob)))
	var out []batch.Op
	_ = filepath.WalkDir(start, func(abs string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entries are skipped
		}
		rel, rerr := filepath.Rel(p.jail.Root, abs)
		if rerr != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if !p.jail.Policy.Check(rel) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !glob.Match(op.Glob, rel) {
			return nil
		}
		if _, e := p.jail.Resolve(rel); e != nil {
			return nil
		}
		st, code, _ := load(abs, limit)
		if code != "" || !st.Exists || isBinary(st.Data) {
			return nil
		}
		one := op
		one.Path, one.Glob = rel, ""
		if _, _, e := resolveEdit(op.Index, one, st, nil); e != nil && e.Code == result.NoMatch {
			return nil
		}
		out = append(out, one)
		return nil
	})
	if len(out) == 0 {
		p.fail(op, result.NoMatch, "no file matched the glob and contained old")
		p.errs[len(p.errs)-1].Path = op.Glob
	}
	return out
}
