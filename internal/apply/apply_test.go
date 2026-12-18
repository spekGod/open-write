package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spekGod/open-write/internal/batch"
	"github.com/spekGod/open-write/internal/config"
	"github.com/spekGod/open-write/internal/fsx"
	"github.com/spekGod/open-write/internal/journal"
	"github.com/spekGod/open-write/internal/ops"
	"github.com/spekGod/open-write/internal/result"
)

var testNow = time.Date(2026, 12, 17, 16, 5, 9, 0, time.UTC)

type workspace struct {
	t    *testing.T
	root string
	jail fsx.Jail
}

func newWorkspace(t *testing.T) *workspace {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &workspace{t: t, root: root, jail: fsx.Jail{Root: root, Policy: config.Default()}}
}

func (w *workspace) write(rel, content string, mode os.FileMode) {
	w.t.Helper()
	p := filepath.Join(w.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		w.t.Fatal(err)
	}
}

func (w *workspace) read(rel string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(w.root, rel))
	if err != nil {
		return "", false
	}
	return string(b), true
}

func (w *workspace) mode(rel string) os.FileMode {
	w.t.Helper()
	info, err := os.Stat(filepath.Join(w.root, rel))
	if err != nil {
		w.t.Fatal(err)
	}
	return info.Mode().Perm()
}

func (w *workspace) meta(id string) journal.Meta {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.root, ".open-write", "journal", id, "meta.json"))
	if err != nil {
		w.t.Fatal(err)
	}
	var m journal.Meta
	if err := json.Unmarshal(b, &m); err != nil {
		w.t.Fatal(err)
	}
	return m
}

// plan builds a ChangeSet the way apply does, through batch types and ops.Plan.
func (w *workspace) plan(opsList ...batch.Op) ops.ChangeSet {
	w.t.Helper()
	for i := range opsList {
		opsList[i].Index = i
	}
	cs, errs := ops.Plan(batch.Batch{Ops: opsList}, w.jail)
	if len(errs) != 0 {
		w.t.Fatalf("Plan: %+v", errs)
	}
	return cs
}

func create(path, content string) batch.Op {
	return batch.Op{Op: "create", Path: path, Content: &content}
}

func overwrite(path, content string) batch.Op {
	return batch.Op{Op: "overwrite", Path: path, Content: &content}
}

func remove(path string) batch.Op { return batch.Op{Op: "remove", Path: path} }

// Plan Task 10: files are written, parents created and journaled, state ends "applied".
func TestExecuteAppliesAndJournals(t *testing.T) {
	w := newWorkspace(t)
	w.write("x.txt", "old\n", 0o600)
	w.write("y.txt", "bye\n", 0o644)
	cs := w.plan(create("a/b/c.txt", "new\n"), overwrite("x.txt", "newer\n"), remove("y.txt"))

	id, errs, rollback := Execute(w.jail, cs, 3, testNow)
	if len(errs) != 0 || rollback != "" {
		t.Fatalf("errs = %+v, rollback = %q", errs, rollback)
	}
	if got, ok := w.read("a/b/c.txt"); !ok || got != "new\n" {
		t.Errorf("a/b/c.txt = %q, %v", got, ok)
	}
	if got, _ := w.read("x.txt"); got != "newer\n" || w.mode("x.txt") != 0o600 {
		t.Errorf("x.txt = %q mode %v", got, w.mode("x.txt"))
	}
	if _, ok := w.read("y.txt"); ok {
		t.Errorf("y.txt should be removed")
	}
	m := w.meta(id)
	if m.State != "applied" || m.ID != id || m.Ops != 3 {
		t.Errorf("meta = %+v", m)
	}
	if got := m.Files[0].CreatedDirs; len(got) != 2 || got[0] != "a" || got[1] != "a/b" {
		t.Errorf("created dirs = %v", got)
	}
	if id[:15] != "20261217T160509" {
		t.Errorf("id %q should start with the UTC timestamp of now", id)
	}
}

// failAt makes the test seam return an I/O error before step n, for the duration of the test.
func failAt(t *testing.T, n int) {
	t.Helper()
	hook = func(step int) error {
		if step == n {
			return os.ErrDeadlineExceeded
		}
		return nil
	}
	t.Cleanup(func() { hook = nil })
}

// Plan Task 10: a failure part-way restores every file (content and mode), removes the
// directories the batch created, and journals the entry as rolled_back.
func TestExecuteRollsBackOnFailure(t *testing.T) {
	w := newWorkspace(t)
	w.write("x.txt", "old\n", 0o600)
	w.write("y.txt", "bye\n", 0o644)
	cs := w.plan(create("a/b/c.txt", "new\n"), overwrite("x.txt", "newer\n"), remove("y.txt"))
	failAt(t, 2)

	id, errs, rollback := Execute(w.jail, cs, 3, testNow)
	if len(errs) != 1 || errs[0].Code != result.IOError || rollback != "clean" {
		t.Fatalf("errs = %+v, rollback = %q", errs, rollback)
	}
	if _, err := os.Lstat(filepath.Join(w.root, "a")); !os.IsNotExist(err) {
		t.Errorf("directory a created by the batch must be removed: %v", err)
	}
	if got, _ := w.read("x.txt"); got != "old\n" || w.mode("x.txt") != 0o600 {
		t.Errorf("x.txt = %q mode %v, want original", got, w.mode("x.txt"))
	}
	if got, ok := w.read("y.txt"); !ok || got != "bye\n" {
		t.Errorf("y.txt = %q, %v", got, ok)
	}
	if m := w.meta(id); m.State != "rolled_back" {
		t.Errorf("journal state = %q, want rolled_back", m.State)
	}
}

// Plan Review Focus 3: create then remove of one path in a batch leaves no file and no directory.
func TestExecuteCreateThenRemoveLeavesNothing(t *testing.T) {
	w := newWorkspace(t)
	cs := w.plan(create("d/n.txt", "x\n"), remove("d/n.txt"))
	if len(cs.Files) != 2 {
		t.Fatalf("both ops should be reported: %+v", cs.Files)
	}

	id, errs, rollback := Execute(w.jail, cs, 2, testNow)
	if len(errs) != 0 || rollback != "" {
		t.Fatalf("errs = %+v, rollback = %q", errs, rollback)
	}
	if _, err := os.Lstat(filepath.Join(w.root, "d")); !os.IsNotExist(err) {
		t.Errorf("no directory should be left behind: %v", err)
	}
	if m := w.meta(id); m.State != "applied" {
		t.Errorf("state = %q", m.State)
	}
}

// Spec 6: the symlink check is repeated immediately before each write. A link swapped in after
// validation is refused (class 3, after writing began), nothing is written through it, and the
// batch is rolled back.
func TestExecuteRefusesSymlinkSwappedIn(t *testing.T) {
	w := newWorkspace(t)
	w.write("keep.txt", "old\n", 0o644)
	cs := w.plan(overwrite("keep.txt", "new\n"), create("sub/f.txt", "x\n"))
	outside := t.TempDir()
	hook = func(step int) error {
		if step == 1 {
			return os.Symlink(outside, filepath.Join(w.root, "sub"))
		}
		return nil
	}
	t.Cleanup(func() { hook = nil })

	id, errs, rollback := Execute(w.jail, cs, 2, testNow)
	if len(errs) != 1 || errs[0].Code != result.Symlink || rollback != "clean" {
		t.Fatalf("errs = %+v, rollback = %q", errs, rollback)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("nothing may be written through the link: %v", entries)
	}
	if got, _ := w.read("keep.txt"); got != "old\n" {
		t.Errorf("keep.txt = %q, want the original restored", got)
	}
	if m := w.meta(id); m.State != "rolled_back" {
		t.Errorf("state = %q", m.State)
	}
	if got := result.ExitCode(errs); got != 3 {
		t.Errorf("exit code = %d, want 3", got)
	}
}

// User decision (Task 10): when rollback fails, each unrestored file gets its own rollback_failed
// error with its path, after the error that triggered the rollback; the journal records it.
func TestExecuteReportsRollbackFailure(t *testing.T) {
	w := newWorkspace(t)
	w.write("x.txt", "old\n", 0o644)
	w.write("y.txt", "old\n", 0o644)
	cs := w.plan(overwrite("x.txt", "new\n"), overwrite("y.txt", "new\n"))
	hook = func(step int) error {
		if step == 1 {
			os.Chmod(w.root, 0o500) // the rollback of x.txt cannot create its temp file
			return os.ErrDeadlineExceeded
		}
		return nil
	}
	t.Cleanup(func() { hook = nil; os.Chmod(w.root, 0o755) })

	id, errs, rollback := Execute(w.jail, cs, 2, testNow)
	if rollback != "failed" || len(errs) != 2 {
		t.Fatalf("errs = %+v, rollback = %q", errs, rollback)
	}
	if errs[0].Code != result.IOError || errs[1].Code != result.RollbackFailed || errs[1].Path != "x.txt" {
		t.Errorf("errs = %+v", errs)
	}
	os.Chmod(w.root, 0o755)
	if m := w.meta(id); m.State != "rollback_failed" {
		t.Errorf("state = %q, want rollback_failed", m.State)
	}
}

// User decision (Task 10): if the files were written but the final journal update fails, the batch
// is rolled back and reported as journal_error.
func TestExecuteRollsBackWhenFinalStateWriteFails(t *testing.T) {
	w := newWorkspace(t)
	w.write("x.txt", "old\n", 0o644)
	cs := w.plan(overwrite("x.txt", "new\n"))
	var journalDir string
	hook = func(step int) error {
		// Before the only step: make the journal directory read-only so meta.json cannot be rewritten.
		matches, _ := filepath.Glob(filepath.Join(w.root, ".open-write", "journal", "*"))
		journalDir = matches[0]
		return os.Chmod(journalDir, 0o500)
	}
	t.Cleanup(func() { hook = nil; os.Chmod(journalDir, 0o700) })

	_, errs, rollback := Execute(w.jail, cs, 1, testNow)
	if len(errs) == 0 || errs[0].Code != result.JournalError || rollback != "clean" {
		t.Fatalf("errs = %+v, rollback = %q", errs, rollback)
	}
	if got, _ := w.read("x.txt"); got != "old\n" {
		t.Errorf("x.txt = %q, want the original restored", got)
	}
	if got := result.ExitCode(errs); got != 4 {
		t.Errorf("exit code = %d, want 4", got)
	}
}

// Spec 6 (review finding): the symlink check also guards journal restores. A link swapped into the
// parent of an already-written file during the batch is not followed by the rollback; that file is
// reported as rollback_failed instead.
func TestExecuteRollbackRefusesSymlinkSwappedIn(t *testing.T) {
	w := newWorkspace(t)
	w.write("a/f.txt", "old\n", 0o644)
	cs := w.plan(overwrite("a/f.txt", "new\n"), create("y.txt", "y\n"))
	outside := t.TempDir()
	hook = func(step int) error {
		if step != 1 {
			return nil
		}
		if err := os.Rename(filepath.Join(w.root, "a"), filepath.Join(w.root, "a.real")); err != nil {
			return err
		}
		if err := os.Symlink(outside, filepath.Join(w.root, "a")); err != nil {
			return err
		}
		return os.ErrDeadlineExceeded
	}
	t.Cleanup(func() { hook = nil })

	id, errs, rollback := Execute(w.jail, cs, 2, testNow)
	if rollback != "failed" || len(errs) != 2 || errs[1].Code != result.RollbackFailed || errs[1].Path != "a/f.txt" {
		t.Fatalf("errs = %+v, rollback = %q", errs, rollback)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("rollback wrote through the link: %v", entries)
	}
	if m := w.meta(id); m.State != "rollback_failed" {
		t.Errorf("state = %q", m.State)
	}
}
