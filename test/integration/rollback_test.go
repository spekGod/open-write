package integration

import (
	"os"
	"strings"
	"testing"
)

// Real I/O failures, produced with read-only directories (skipped when running as root, which ignores them).
func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
}

func (w *workspace) readOnlyDir(rel string) {
	w.t.Helper()
	if err := os.MkdirAll(w.abs(rel), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Chmod(w.abs(rel), 0o555); err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { os.Chmod(w.abs(rel), 0o755) })
}

// Spec 10: a write failure part-way rolls the whole batch back: contents, modes, created directories.
func TestRollbackRestoresEverything(t *testing.T) {
	skipIfRoot(t)
	w := newWorkspace(t, false)
	w.write("a.txt", "old a\n", 0o640)
	w.write("b.txt", "old b\n", 0o755)
	w.readOnlyDir("ro")
	before := w.snapshot()

	o := w.apply(
		overwrite("a.txt", "new a\n"),
		remove("b.txt"),
		create("fresh/deep/c.txt", "c\n"),
		create("ro/x.txt", "x\n"), // cannot be written
	)
	wantFail(t, o, 4, "io_error")
	if o.R.Rollback != "clean" {
		t.Errorf("rollback = %q, want clean: %s", o.R.Rollback, o.Raw)
	}
	sameSnapshot(t, before, w.snapshot())
	if w.mode("a.txt") != 0o640 || w.mode("b.txt") != 0o755 {
		t.Errorf("modes not restored: a=%v b=%v", w.mode("a.txt"), w.mode("b.txt"))
	}
	if w.exists("fresh") {
		t.Errorf("directories created by the batch must be removed")
	}
	if len(o.R.Errors) != 1 {
		t.Errorf("a clean rollback adds no further errors: %+v", o.R.Errors)
	}
}

func TestRollbackJournalState(t *testing.T) {
	skipIfRoot(t)
	w := newWorkspace(t, false)
	w.write("a.txt", "old\n", 0o644)
	w.readOnlyDir("ro")
	o := w.apply(overwrite("a.txt", "new\n"), create("ro/x.txt", "x\n"))
	wantFail(t, o, 4, "io_error")
	entries, err := os.ReadDir(w.abs(".open-write/journal"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("one entry expected: %v %v", entries, err)
	}
	if st := w.meta(entries[0].Name()).State; st != "rolled_back" {
		t.Errorf("state = %q, want rolled_back", st)
	}
}

func TestFailedOverwriteInReadOnlyDirectory(t *testing.T) {
	skipIfRoot(t)
	w := newWorkspace(t, false)
	w.write("ro/f.txt", "keep\n", 0o644)
	w.readOnlyDir("ro")
	o := w.apply(overwrite("ro/f.txt", "new\n"))
	wantFail(t, o, 4, "io_error")
	if w.mustRead("ro/f.txt") != "keep\n" {
		t.Errorf("the original must survive a failed write")
	}
	for _, e := range readDir(t, w.abs("ro")) {
		if strings.HasPrefix(e, ".ow-tmp") {
			t.Errorf("temp file left behind: %s", e)
		}
	}
}

func TestFailedRemoveInReadOnlyDirectory(t *testing.T) {
	skipIfRoot(t)
	w := newWorkspace(t, false)
	w.write("a.txt", "a\n", 0o644)
	w.write("ro/f.txt", "keep\n", 0o600)
	w.readOnlyDir("ro")
	o := w.apply(remove("a.txt"), remove("ro/f.txt"))
	wantFail(t, o, 4, "io_error")
	if w.mustRead("a.txt") != "a\n" || w.mustRead("ro/f.txt") != "keep\n" || w.mode("a.txt") != 0o644 {
		t.Errorf("a.txt must be restored after the second remove failed: %v", w.snapshot())
	}
	if o.R.Rollback != "clean" {
		t.Errorf("rollback = %q", o.R.Rollback)
	}
}

func readDir(t *testing.T, p string) []string {
	t.Helper()
	entries, err := os.ReadDir(p)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// A temp file never survives a successful batch either.
func TestNoTempFilesAfterSuccess(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("d/a.txt", "old\n", 0o644)
	wantOK(t, w.apply(overwrite("d/a.txt", "new\n"), create("d/b.txt", "b\n"), create("e/c.txt", "c\n")))
	for rel := range w.snapshot() {
		if strings.Contains(rel, ".ow-tmp") {
			t.Errorf("temp file left behind: %s", rel)
		}
	}
}

// Spec 10: if the journal cannot be written, nothing is changed.
func TestJournalFailureWritesNothing(t *testing.T) {
	cases := map[string]func(w *workspace){
		"journal root is a file": func(w *workspace) { w.write(".open-write", "not a directory\n", 0o644) },
		"journal root is a symlink": func(w *workspace) {
			w.symlink(t.TempDir(), ".open-write")
		},
	}
	for name, setup := range cases {
		w := newWorkspace(t, false)
		w.write("a.txt", "old\n", 0o644)
		setup(w)
		o := w.apply(overwrite("a.txt", "new\n"), create("n.txt", "x\n"))
		if o.Code != 4 || len(o.R.Errors) == 0 || o.R.Errors[0].Code != "journal_error" {
			t.Errorf("%s: want exit 4 journal_error, got exit %d %.200s", name, o.Code, o.Raw)
		}
		if w.mustRead("a.txt") != "old\n" || w.exists("n.txt") {
			t.Errorf("%s: nothing may change when the journal fails", name)
		}
	}
}

func TestJournalNotWrittenThroughSymlink(t *testing.T) {
	outside := t.TempDir()
	w := newWorkspace(t, false)
	w.symlink(outside, ".open-write")
	wantFail(t, w.apply(create("a.txt", "x\n")), 4, "journal_error")
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("the journal wrote outside the root: %v", entries)
	}
}

func TestUnwritableRoot(t *testing.T) {
	skipIfRoot(t)
	w := newWorkspace(t, false)
	os.Chmod(w.dir, 0o555)
	t.Cleanup(func() { os.Chmod(w.dir, 0o755) })
	o := w.apply(create("a.txt", "x\n"))
	if o.Code != 4 {
		t.Errorf("exit %d, want 4: %s", o.Code, o.Raw)
	}
	os.Chmod(w.dir, 0o755)
	if w.exists("a.txt") {
		t.Errorf("nothing may be written")
	}
}
