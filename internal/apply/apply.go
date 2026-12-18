// Package apply executes a validated change set: journal first, then atomic writes.
package apply

import (
	"errors"
	"os"
	"time"

	"github.com/spekGod/open-write/internal/fsx"
	"github.com/spekGod/open-write/internal/journal"
	"github.com/spekGod/open-write/internal/ops"
	"github.com/spekGod/open-write/internal/result"
)

// hook is a test-only seam: when set, it is called before each file step with a 0-based
// counter, and a non-nil return is treated as an I/O failure at that step.
var hook func(step int) error

// Execute writes cs under j.Root as an apply entry and returns the journal id. rollback is "",
// "clean" or "failed".
func Execute(j fsx.Jail, cs ops.ChangeSet, nOps int, now time.Time) (id string, errs []result.Error, rollback string) {
	return ExecuteKind(j, cs, nOps, now, journal.Origin{Kind: journal.KindApply})
}

// ExecuteKind is Execute for an entry of the given origin; an undo entry
// records the id it reverts.
func ExecuteKind(j fsx.Jail, cs ops.ChangeSet, nOps int, now time.Time, origin journal.Origin) (id string, errs []result.Error, rollback string) {
	id = journal.NewID(now)
	entry, err := journal.Begin(j.Root, id, cs.Changes, nOps, origin, j.Limits.WithDefaults().MaxStoredFile)
	if err != nil {
		return "", []result.Error{result.JournalErr(err)}, ""
	}

	var started []int
	createdDirs := map[int][]string{}
	step := func(i int, c ops.Change) *result.Error {
		if hook != nil {
			if err := hook(i); err != nil {
				return &result.Error{Path: c.Path.Rel, Code: result.IOError, Msg: err.Error()}
			}
		}
		if e := j.CheckNoSymlink(c.Path); e != nil {
			return e
		}
		if c.After.Exists {
			dirs, err := fsx.MkdirParents(j.Root, c.Path.Abs)
			createdDirs[i] = dirs
			if err != nil {
				return &result.Error{Path: c.Path.Rel, Code: result.IOError, Msg: err.Error()}
			}
			if len(dirs) > 0 {
				if err := entry.SetCreatedDirs(i, dirs); err != nil {
					return &result.Error{Path: c.Path.Rel, Code: result.JournalError, Msg: err.Error()}
				}
			}
			if err := fsx.WriteAtomic(c.Path.Abs, c.After.Data, c.After.Mode); err != nil {
				return &result.Error{Path: c.Path.Rel, Code: result.IOError, Msg: err.Error()}
			}
		} else if c.Before.Exists {
			if err := fsx.RemoveFile(c.Path.Abs); err != nil {
				return &result.Error{Path: c.Path.Rel, Code: result.IOError, Msg: err.Error()}
			}
		}
		started = append(started, i) // only a completed step has anything to restore
		return nil
	}

	for i, c := range cs.Changes {
		if e := step(i, c); e != nil {
			errs, rollback = rollBack(j, entry, cs, started, createdDirs, e)
			return id, errs, rollback
		}
	}
	if err := entry.SetState(journal.StateApplied); err != nil {
		cause := &result.Error{Code: result.JournalError, Msg: err.Error()}
		errs, rollback = rollBack(j, entry, cs, started, createdDirs, cause)
		return id, errs, rollback
	}
	return id, nil, ""
}

// rollBack undoes the started changes in reverse from their in-memory Before state, removes
// directories the batch created, records the outcome in the journal, and builds the error list.
func rollBack(j fsx.Jail, entry *journal.Entry, cs ops.ChangeSet, started []int, createdDirs map[int][]string, cause *result.Error) ([]result.Error, string) {
	errs := []result.Error{*cause}
	for k := len(started) - 1; k >= 0; k-- {
		i := started[k]
		c := cs.Changes[i]
		var err error
		if e := j.CheckNoSymlink(c.Path); e != nil {
			err = errors.New(e.Msg) // a link swapped in since the write: never restore through it
		} else if c.Before.Exists {
			err = fsx.WriteAtomic(c.Path.Abs, c.Before.Data, c.Before.Mode)
		} else if _, statErr := os.Lstat(c.Path.Abs); statErr == nil {
			err = fsx.RemoveFile(c.Path.Abs)
		}
		if err != nil {
			errs = append(errs, result.Error{Path: c.Path.Rel, Code: result.RollbackFailed, Msg: err.Error()})
		}
		fsx.RemoveEmptyDirs(createdDirs[i])
	}
	// A step that failed part-way changed no file (writes are atomic) but may have created directories.
	for _, dirs := range createdDirs {
		fsx.RemoveEmptyDirs(dirs)
	}
	if len(errs) > 1 {
		entry.SetState(journal.StateRollbackFailed)
		return errs, "failed"
	}
	entry.SetState(journal.StateRolledBack)
	return errs, "clean"
}
