// Package revert turns a journal entry into the change set that undoes it (spec section 12).
package revert

import (
	"bytes"
	"errors"
	"os"

	"github.com/spekGod/open-write/internal/diff"
	"github.com/spekGod/open-write/internal/fsx"
	"github.com/spekGod/open-write/internal/hash"
	"github.com/spekGod/open-write/internal/journal"
	"github.com/spekGod/open-write/internal/ops"
	"github.com/spekGod/open-write/internal/result"
)

// Select picks the entry to revert. With no id it is the newest apply entry that is applied;
// with an id, that entry, which must be applied or reverted.
func Select(root, id string) (journal.Meta, *result.Error) {
	if id == "" {
		all, err := journal.List(root)
		if err != nil {
			return journal.Meta{}, journalFailure(err)
		}
		for _, m := range all {
			if m.Kind == journal.KindApply && m.State == journal.StateApplied {
				return m, nil
			}
		}
		return journal.Meta{}, &result.Error{Code: result.JournalNotFound, Msg: "there is nothing to undo"}
	}
	return loadRevertable(root, id, "")
}

// SelectRedo picks the undo entry a redo reverts. With no id it is the newest undo entry that
// is applied and did not itself revert an undo entry, so a second redo does not undo the first.
// With an id it must name an undo entry that is applied or reverted.
func SelectRedo(root, id string) (journal.Meta, *result.Error) {
	if id != "" {
		return loadRevertable(root, id, journal.KindUndo)
	}
	all, err := journal.List(root)
	if err != nil {
		return journal.Meta{}, journalFailure(err)
	}
	for _, m := range all {
		if m.Kind != journal.KindUndo || m.State != journal.StateApplied {
			continue
		}
		target, err := journal.Load(root, m.Reverts)
		if err != nil && !errors.Is(err, journal.ErrNotFound) {
			return journal.Meta{}, journalFailure(err) // a pruned target is fine; an unreadable one is not
		}
		if err == nil && target.Kind == journal.KindUndo {
			continue // this entry is itself a redo
		}
		return m, nil
	}
	return journal.Meta{}, &result.Error{Code: result.JournalNotFound, Msg: "there is nothing to redo"}
}

// journalFailure is a journal_error for err.
func journalFailure(err error) *result.Error {
	e := result.JournalErr(err)
	return &e
}

// loadRevertable loads entry id and checks it can be reverted; kind, when set, is the kind it must have.
func loadRevertable(root, id string, kind journal.Kind) (journal.Meta, *result.Error) {
	m, err := journal.Load(root, id)
	switch {
	case errors.Is(err, journal.ErrNotFound):
		return journal.Meta{}, &result.Error{Code: result.JournalNotFound, Msg: "no journal entry " + id}
	case err != nil:
		return journal.Meta{}, journalFailure(err)
	case kind != "" && m.Kind != kind:
		return journal.Meta{}, &result.Error{Code: result.InvalidField, Msg: "entry " + id + " is an " + string(m.Kind) + " entry; redo needs an undo entry"}
	case m.State == journal.StateReverted:
		return journal.Meta{}, &result.Error{Code: result.AlreadyReverted, Msg: "entry " + id + " was already reverted by " + m.RevertedBy}
	case m.State != journal.StateApplied:
		return journal.Meta{}, &result.Error{Code: result.InvalidField, Msg: "entry " + id + " is " + string(m.State) + "; only an applied entry can be reverted"}
	}
	return m, nil
}

// Plan builds the change set that reverts m: each file goes from what is on disk now to what it
// was before the batch. Every path is resolved through the jail again. Unless force is set, a
// file that no longer matches what the batch wrote is modified_since. A file whose previous
// content was not stored is not_restorable, and force does not override that. All problems are
// returned together, one per file, and the change set is then empty.
func Plan(j fsx.Jail, m journal.Meta, force bool) (ops.ChangeSet, []result.Error) {
	var cs ops.ChangeSet
	var errs []result.Error
	for _, f := range m.Files {
		if !f.Existed && f.NewHash == "" {
			continue // the batch changed nothing here
		}
		p, e := j.Resolve(f.Path)
		if e != nil {
			errs = append(errs, *e)
			continue
		}
		cur, e := readCurrent(p)
		if e != nil {
			errs = append(errs, *e)
			continue
		}
		if !f.Restorable() {
			errs = append(errs, result.Error{Path: f.Path, Code: result.NotRestorable, Msg: "the previous content was too large to store"})
			continue
		}
		if !force && !f.AtNew(cur.Exists, hash.Full(cur.Data)) {
			errs = append(errs, result.Error{Path: f.Path, Code: result.ModifiedSince, Msg: "the file changed after the batch; use --force to revert it anyway"})
			continue
		}
		target := ops.State{}
		if f.Existed {
			data, _, err := journal.StoredBefore(j.Root, m, f)
			if err != nil {
				errs = append(errs, result.Error{Path: f.Path, Code: result.JournalError, Msg: err.Error()})
				continue
			}
			target = ops.State{Exists: true, Data: data, Mode: os.FileMode(f.PrevMode)}
		}
		if sameState(cur, target) {
			continue
		}
		cs.Changes = append(cs.Changes, ops.Change{Path: p, Before: cur, After: target})
		cs.Files = append(cs.Files, resultFile(p.Rel, cur, target))
	}
	if len(errs) > 0 {
		return ops.ChangeSet{}, errs
	}
	return cs, nil
}

// readCurrent reads the state of p on disk.
func readCurrent(p fsx.Path) (ops.State, *result.Error) {
	info, err := os.Lstat(p.Abs)
	if os.IsNotExist(err) {
		return ops.State{}, nil
	}
	if err != nil {
		return ops.State{}, &result.Error{Path: p.Rel, Code: result.IOError, Msg: err.Error()}
	}
	if !info.Mode().IsRegular() {
		return ops.State{}, &result.Error{Path: p.Rel, Code: result.NotAFile, Msg: "path is not a regular file"}
	}
	data, err := os.ReadFile(p.Abs)
	if err != nil {
		return ops.State{}, &result.Error{Path: p.Rel, Code: result.IOError, Msg: err.Error()}
	}
	return ops.State{Exists: true, Data: data, Mode: info.Mode().Perm()}, nil
}

func sameState(a, b ops.State) bool {
	if a.Exists != b.Exists {
		return false
	}
	return !a.Exists || (bytes.Equal(a.Data, b.Data) && a.Mode == b.Mode)
}

// resultFile describes the revert of one path in the shape of an apply result.
func resultFile(rel string, from, to ops.State) result.File {
	f := result.File{Path: rel, Op: "overwrite"}
	switch {
	case !to.Exists:
		f.Op = "remove"
	case !from.Exists:
		f.Op = "create"
	}
	f.Added, f.Removed = diff.Counts(from.Data, to.Data)
	if to.Exists {
		h := hash.Short(to.Data)
		f.Hash = &h
	}
	return f
}
