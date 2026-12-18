package cli

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/spekGod/open-write/internal/apply"
	"github.com/spekGod/open-write/internal/batch"
	"github.com/spekGod/open-write/internal/config"
	"github.com/spekGod/open-write/internal/fsx"
	"github.com/spekGod/open-write/internal/journal"
	"github.com/spekGod/open-write/internal/lock"
	"github.com/spekGod/open-write/internal/ops"
	"github.com/spekGod/open-write/internal/result"
)

// runApply implements `open-write apply [--root P] [--file F] [--dry-run]`.
func runApply(args []string, stdin io.Reader, stdout io.Writer, getwd func() (string, error)) int {
	fs := newFlagSet("apply")
	rootFlag := fs.String("root", "", "")
	file := fs.String("file", "", "")
	dryRun := fs.Bool("dry-run", false, "")
	if err := fs.Parse(args); err != nil {
		return fail(stdout, result.InvalidField, err.Error())
	}
	in := stdin
	if *file != "" {
		f, err := os.Open(*file)
		if err != nil {
			return fail(stdout, result.InvalidField, "cannot read --file: "+err.Error())
		}
		defer f.Close()
		in = f
	}
	b, errs := batch.Parse(in)
	if len(errs) > 0 {
		return failWith(stdout, "", errs, "")
	}

	dry := b.DryRun // a --dry-run flag, given either way, overrides the batch
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "dry-run" {
			dry = *dryRun
		}
	})

	return runBatch(b, *rootFlag, dry, stdout, getwd)
}

// runBatch validates b against the workspace and, unless dry, applies it. It is the one path
// every command that changes files goes through. A real run holds the workspace lock from after validation through the write; an interrupted batch is healed first.
func runBatch(b batch.Batch, rootFlag string, dry bool, stdout io.Writer, getwd func() (string, error)) int {
	jail, jerr := openJail(rootFlag, b.Root, getwd)
	if jerr != nil {
		return failWith(stdout, "", []result.Error{*jerr}, "")
	}
	root := jail.Root

	var release func()
	var recovered []string
	defer func() {
		if release != nil {
			release()
		}
	}()
	if !dry {
		var errs []result.Error
		if release, recovered, errs = healIfPending(jail); len(errs) > 0 {
			return failRecovered(stdout, root, errs, "", recovered)
		}
	}

	cs, errs := ops.Plan(b, jail)
	if len(errs) > 0 {
		return failRecovered(stdout, root, errs, "", recovered)
	}
	if dry {
		result.Write(stdout, result.Success{OK: true, Root: root, DryRun: true, Files: cs.WithDiffs()})
		return 0
	}

	// A batch that fails validation writes nothing, not even .open-write, so the first Plan runs
	// unlocked. Once it passes, take the lock and Plan again: another writer may have changed
	// the files while this one waited, and a guarded edit must never clobber that.
	if release == nil {
		var herr []result.Error
		if release, recovered, herr = lockAndHeal(jail); len(herr) > 0 {
			return failRecovered(stdout, root, herr, "", recovered)
		}
	}
	if cs, errs = ops.Plan(b, jail); len(errs) > 0 {
		return failRecovered(stdout, root, errs, "", recovered)
	}
	if cs.Unchanged() { // nothing to write, so nothing to journal: the next undo must not hit a no-op entry
		result.Write(stdout, result.Success{OK: true, Root: root, Recovered: recovered, Files: cs.Files})
		return 0
	}
	id, errs, rollback := apply.Execute(jail, cs, len(b.Ops), time.Now())
	if len(errs) > 0 {
		return failRecovered(stdout, root, errs, rollback, recovered)
	}
	warnings := pruneWarnings(root, jail) // the batch is applied, so a failed prune is a warning, not a failure
	result.Write(stdout, result.Success{OK: true, ID: &id, Root: root, Recovered: recovered, Warnings: warnings, Files: cs.Files})
	return 0
}

// pruneWarnings prunes the journal to its retention and returns a warning when that fails.
func pruneWarnings(root string, jail fsx.Jail) []string {
	if err := journal.Prune(root, jail.Limits.WithDefaults().Keep); err != nil {
		return []string{"could not prune old journal entries: " + err.Error()}
	}
	return nil
}

// openJail resolves the workspace root from --root, the batch root or the working directory.
func openJail(rootFlag, batchRoot string, getwd func() (string, error)) (fsx.Jail, *result.Error) {
	cwd, err := getwd()
	if err != nil {
		return fsx.Jail{}, &result.Error{Code: result.IOError, Msg: err.Error()}
	}
	root, err := fsx.FindRoot(rootFlag, batchRoot, cwd)
	if err != nil {
		return fsx.Jail{}, &result.Error{Code: result.InvalidField, Msg: err.Error()}
	}
	settings, cerr := config.Load(root)
	if cerr != nil {
		return fsx.Jail{}, cerr
	}
	return fsx.Jail{Root: root, RawRoots: rawRoots(rootFlag, batchRoot, cwd, root), Policy: settings.Policy, Limits: settings.Limits}, nil
}

// healIfPending is for a real run, before it validates. A crashed batch leaves files
// half-written, which would make a valid batch fail validation for the wrong reason, so when an
// interrupted batch is waiting it takes the lock and heals it first. With none waiting it takes
// nothing and returns a nil release.
func healIfPending(jail fsx.Jail) (release func(), recovered []string, errs []result.Error) {
	pending, err := journal.Pending(jail.Root)
	if err != nil {
		return nil, nil, []result.Error{result.JournalErr(err)}
	}
	if len(pending) == 0 {
		return nil, nil, nil
	}
	return lockAndHeal(jail)
}

// lockAndHeal takes the workspace lock and rolls back any interrupted batch. On errors the lock
// is already released.
func lockAndHeal(jail fsx.Jail) (release func(), recovered []string, errs []result.Error) {
	release, lerr := lock.Acquire(jail.Root)
	if lerr != nil {
		return nil, nil, []result.Error{*lerr}
	}
	if recovered, errs = journal.Recover(jail); len(errs) > 0 {
		release()
		return nil, recovered, errs
	}
	return release, recovered, nil
}

// rawRoots returns the unresolved spellings of root an agent may use in absolute paths: the
// --root and batch root values as given (made absolute against cwd), and the ancestor of cwd
// that resolves to root.
func rawRoots(flagRoot, batchRoot, cwd, root string) []string {
	var raw []string
	for _, r := range []string{flagRoot, batchRoot} {
		if r == "" {
			continue
		}
		if !filepath.IsAbs(r) {
			r = filepath.Join(cwd, r)
		}
		raw = append(raw, filepath.Clean(r))
	}
	for dir := cwd; ; dir = filepath.Dir(dir) {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil && resolved == root {
			raw = append(raw, dir)
			break
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return raw
}
