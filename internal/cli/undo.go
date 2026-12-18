package cli

import (
	"io"
	"time"

	"github.com/spekGod/open-write/internal/apply"
	"github.com/spekGod/open-write/internal/journal"
	"github.com/spekGod/open-write/internal/ops"
	"github.com/spekGod/open-write/internal/result"
	"github.com/spekGod/open-write/internal/revert"
)

// runUndo implements `open-write undo [ID] [--force] [--dry-run] [--root P]`.
func runUndo(args []string, stdout io.Writer, getwd func() (string, error)) int {
	return runRevert("undo", revert.Select, args, stdout, getwd)
}

// runRedo implements `open-write redo [ID] [--force] [--dry-run] [--root P]`: an undo of an undo entry.
func runRedo(args []string, stdout io.Writer, getwd func() (string, error)) int {
	return runRevert("redo", revert.SelectRedo, args, stdout, getwd)
}

// runRevert is the shared body of undo and redo: they differ only in which entry they select.
func runRevert(name string, selectEntry func(root, id string) (journal.Meta, *result.Error), args []string, stdout io.Writer, getwd func() (string, error)) int {
	fs := newFlagSet(name)
	rootFlag := fs.String("root", "", "")
	force := fs.Bool("force", false, "")
	dry := fs.Bool("dry-run", false, "")
	ids, err := parseIntermixed(fs, args)
	if err != nil {
		return fail(stdout, result.InvalidField, err.Error())
	}
	if len(ids) > 1 {
		return fail(stdout, result.InvalidField, name+" takes at most one entry id")
	}
	id := ""
	if len(ids) == 1 {
		id = ids[0]
	}

	jail, jerr := openJail(*rootFlag, "", getwd)
	if jerr != nil {
		return failWith(stdout, "", []result.Error{*jerr}, "")
	}
	root := jail.Root

	// Like apply, a command that fails writes nothing, so select and plan run unlocked first.
	// Only once they pass is the lock taken and the choice made again: another writer may have
	// changed the files, or the journal, while this one waited.
	var release func()
	var recovered []string
	defer func() {
		if release != nil {
			release()
		}
	}()
	if !*dry {
		var errs []result.Error
		if release, recovered, errs = healIfPending(jail); len(errs) > 0 {
			return failRecovered(stdout, root, errs, "", recovered)
		}
	}
	plan := func() (journal.Meta, ops.ChangeSet, []result.Error) {
		target, serr := selectEntry(root, id)
		if serr != nil {
			return journal.Meta{}, ops.ChangeSet{}, []result.Error{*serr}
		}
		cs, errs := revert.Plan(jail, target, *force)
		return target, cs, errs
	}
	target, cs, errs := plan()
	if len(errs) > 0 {
		return failRecovered(stdout, root, errs, "", recovered)
	}
	if *dry {
		result.Write(stdout, result.Success{OK: true, Root: root, DryRun: true, Reverts: target.ID, Files: listed(cs.WithDiffs())})
		return 0
	}
	if release == nil {
		var herr []result.Error
		if release, recovered, herr = lockAndHeal(jail); len(herr) > 0 {
			return failRecovered(stdout, root, herr, "", recovered)
		}
	}
	if target, cs, errs = plan(); len(errs) > 0 {
		return failRecovered(stdout, root, errs, "", recovered)
	}

	if len(cs.Changes) == 0 { // nothing to restore: no entry, and the target stays as it was
		result.Write(stdout, result.Success{OK: true, Root: root, Recovered: recovered, Reverts: target.ID, Files: []result.File{}})
		return 0
	}
	undoID, errs, rollback := apply.ExecuteKind(jail, cs, len(cs.Changes), time.Now(), journal.Origin{Kind: journal.KindUndo, Reverts: target.ID})
	if len(errs) > 0 {
		return failRecovered(stdout, root, errs, rollback, recovered)
	}
	if err := journal.MarkReverted(root, target.ID, undoID); err != nil {
		return failWith(stdout, root, []result.Error{result.JournalErr(err)}, "")
	}
	target.RemoveCreatedDirs(root)
	warnings := pruneWarnings(root, jail)
	result.Write(stdout, result.Success{OK: true, ID: &undoID, Root: root, Recovered: recovered, Reverts: target.ID, Warnings: warnings, Files: cs.Files})
	return 0
}

// listed makes an empty file list print as [] rather than null.
func listed(files []result.File) []result.File {
	if files == nil {
		return []result.File{}
	}
	return files
}
