package journal

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/spekGod/open-write/internal/fsx"
	"github.com/spekGod/open-write/internal/hash"
	"github.com/spekGod/open-write/internal/result"
)

// Pending returns the entries still in state pending, oldest first.
func Pending(root string) ([]Meta, error) {
	all, err := List(root)
	if err != nil {
		return nil, err
	}
	var out []Meta
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].State == StatePending {
			out = append(out, all[i])
		}
	}
	return out, nil
}

// Recover rolls back every pending entry, oldest first (spec section 10). The caller holds the
// workspace lock. Each file is checked against the hashes the entry recorded, so newer work is
// never overwritten: a file at the batch's new content is restored, a file already at its
// previous content is left, and anything else is a conflict. An entry with no conflict becomes
// rolled_back and is listed in recovered; otherwise it becomes rollback_failed and errs has one
// rollback_failed per file left.
func Recover(jail fsx.Jail) (recovered []string, errs []result.Error) {
	pending, err := Pending(jail.Root)
	if err != nil {
		return nil, []result.Error{result.JournalErr(err)}
	}
	recorded := fsx.Jail{Root: jail.Root} // recorded paths were vetted when they were written
	for _, m := range pending {
		failed := false
		for _, f := range m.Files {
			if e := healFile(recorded, m, f); e != nil {
				errs = append(errs, *e)
				failed = true
			}
		}
		state := StateRolledBack
		if failed {
			state = StateRollbackFailed
		}
		if _, err := setState(jail.Root, m.ID, state, ""); err != nil {
			return recovered, append(errs, result.JournalErr(err))
		}
		if !failed {
			recovered = append(recovered, m.ID)
		}
	}
	return recovered, errs
}

func healFile(j fsx.Jail, m Meta, f FileRecord) *result.Error {
	fail := func(msg string) *result.Error {
		return &result.Error{Path: f.Path, Code: result.RollbackFailed, Msg: msg}
	}
	p, e := j.Resolve(f.Path)
	if e != nil {
		return fail("recorded path is not safe to restore: " + e.Msg)
	}
	cur, err := os.ReadFile(p.Abs)
	exists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return fail("cannot read the file: " + err.Error())
	}
	curHash := ""
	if exists {
		curHash = hash.Full(cur)
	}
	atPrevious := (f.Existed && exists && curHash == f.PrevHash) || (!f.Existed && !exists)
	atNew := f.AtNew(exists, curHash)
	switch {
	case atPrevious:
		// The batch never reached this file, or an earlier recovery already restored it.
	case !atNew:
		return fail("the file changed since the interrupted batch; left alone")
	case !f.Existed:
		if err := fsx.RemoveFile(p.Abs); err != nil {
			return fail(err.Error())
		}
	default:
		data, ok, err := StoredBefore(j.Root, m, f)
		if err != nil {
			return fail(err.Error())
		}
		if !ok {
			return fail("previous content was too large to store; cannot restore it")
		}
		if err := fsx.WriteAtomic(p.Abs, data, os.FileMode(f.PrevMode)); err != nil {
			return fail(err.Error())
		}
	}
	if !f.Existed {
		removeCreatedDirs(j.Root, f.CreatedDirs)
	}
	return nil
}

// removeCreatedDirs removes the directories a batch created (as recorded, root-relative),
// innermost first, if they are empty. A record that points outside the root is ignored.
func removeCreatedDirs(root string, rel []string) {
	abs := make([]string, 0, len(rel))
	for _, d := range rel {
		clean := filepath.Clean(filepath.FromSlash(d))
		if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			continue // a corrupt record must never reach outside the root
		}
		abs = append(abs, filepath.Join(root, clean))
	}
	fsx.RemoveEmptyDirs(abs)
}

// setState persists a state change, and who reverted the entry, on the entry with the given id
// and returns it as written.
func setState(root, id string, state State, revertedBy string) (Meta, error) {
	m, err := Load(root, id)
	if err != nil {
		return Meta{}, err
	}
	m.State, m.RevertedBy = state, revertedBy
	return m, writeMeta(filepath.Join(journalDir(root), id), m)
}
