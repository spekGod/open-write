package journal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spekGod/open-write/internal/config"
	"github.com/spekGod/open-write/internal/fsx"
	"github.com/spekGod/open-write/internal/ops"
	"github.com/spekGod/open-write/internal/result"
)

// crashed writes a pending entry (as a batch killed mid-write leaves it) for changes.
func crashed(t *testing.T, root, id string, changes ...changeSpec) *Entry {
	t.Helper()
	cs := make([]ops.Change, 0, len(changes))
	for _, c := range changes {
		cs = append(cs, change(c.path, c.before, c.after, c.beforeMode, c.afterMode))
	}
	e, err := Begin(root, id, cs, len(cs), Origin{Kind: KindApply}, MaxStoredFile)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func disk(t *testing.T, root, rel, content string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func onDisk(t *testing.T, root, rel string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b), true
}

func recoverIn(root string) ([]string, []result.Error) {
	return Recover(fsx.Jail{Root: root})
}

func stateOf(t *testing.T, root, id string) string {
	t.Helper()
	m, err := Load(root, id)
	if err != nil {
		t.Fatal(err)
	}
	return string(m.State)
}

type changeSpec struct {
	path                  string
	before, after         *string
	beforeMode, afterMode os.FileMode
}

const id1, id2 = "20261217T160501-aaaa", "20261217T160502-bbbb"

func TestRecoverRestoresABatchInterruptedAfterTheFirstFile(t *testing.T) {
	root := t.TempDir()
	crashed(t, root, id1,
		changeSpec{path: "a.txt", before: s("olda"), after: s("newa"), beforeMode: 0o640, afterMode: 0o640},
		changeSpec{path: "b.txt", before: s("oldb"), after: s("newb"), beforeMode: 0o644, afterMode: 0o644},
		changeSpec{path: "c.txt", after: s("newc"), afterMode: 0o644},
	)
	disk(t, root, "a.txt", "newa", 0o600) // written before the crash
	disk(t, root, "b.txt", "oldb", 0o644) // never reached
	recovered, errs := recoverIn(root)
	if len(errs) != 0 || len(recovered) != 1 || recovered[0] != id1 {
		t.Fatalf("recovered=%v errs=%+v", recovered, errs)
	}
	if got, _ := onDisk(t, root, "a.txt"); got != "olda" {
		t.Errorf("a.txt = %q, want olda", got)
	}
	if info, _ := os.Stat(filepath.Join(root, "a.txt")); info.Mode().Perm() != 0o640 {
		t.Errorf("a.txt mode = %v, want the previous 0640", info.Mode().Perm())
	}
	if got, _ := onDisk(t, root, "b.txt"); got != "oldb" {
		t.Errorf("b.txt = %q", got)
	}
	if _, ok := onDisk(t, root, "c.txt"); ok {
		t.Error("c.txt never existed before the batch")
	}
	if st := stateOf(t, root, id1); st != "rolled_back" {
		t.Errorf("state = %s, want rolled_back", st)
	}
}

func TestRecoverRemovesCreatedFilesAndTheDirectoriesTheBatchMade(t *testing.T) {
	root := t.TempDir()
	e := crashed(t, root, id1, changeSpec{path: "d1/d2/n.txt", after: s("x"), afterMode: 0o644})
	disk(t, root, "d1/d2/n.txt", "x", 0o644)
	if err := e.SetCreatedDirs(0, []string{filepath.Join(root, "d1"), filepath.Join(root, "d1", "d2")}); err != nil {
		t.Fatal(err)
	}
	if _, errs := recoverIn(root); len(errs) != 0 {
		t.Fatalf("errs = %+v", errs)
	}
	if _, err := os.Lstat(filepath.Join(root, "d1")); err == nil {
		t.Error("the directories the batch created must be removed")
	}
	if _, err := os.Lstat(root); err != nil {
		t.Error("the root must stay")
	}
}

func TestRecoverKeepsCreatedDirectoriesThatAreNotEmpty(t *testing.T) {
	root := t.TempDir()
	e := crashed(t, root, id1, changeSpec{path: "d1/n.txt", after: s("x"), afterMode: 0o644})
	disk(t, root, "d1/n.txt", "x", 0o644)
	disk(t, root, "d1/other.txt", "keep", 0o644)
	e.SetCreatedDirs(0, []string{filepath.Join(root, "d1")})
	if _, errs := recoverIn(root); len(errs) != 0 {
		t.Fatalf("errs = %+v", errs)
	}
	if got, _ := onDisk(t, root, "d1/other.txt"); got != "keep" {
		t.Errorf("other.txt = %q, a non-empty directory must stay", got)
	}
}

func TestRecoverRestoresARemovedFile(t *testing.T) {
	root := t.TempDir()
	crashed(t, root, id1, changeSpec{path: "gone.txt", before: s("bye"), beforeMode: 0o640})
	// the file is already gone: the crash came after the unlink
	if _, errs := recoverIn(root); len(errs) != 0 {
		t.Fatalf("errs = %+v", errs)
	}
	if got, ok := onDisk(t, root, "gone.txt"); !ok || got != "bye" {
		t.Errorf("gone.txt = %q %v, want restored", got, ok)
	}
	if info, _ := os.Stat(filepath.Join(root, "gone.txt")); info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640", info.Mode().Perm())
	}
}

func TestRecoverNeverOverwritesNewerWork(t *testing.T) {
	root := t.TempDir()
	crashed(t, root, id1,
		changeSpec{path: "x.txt", before: s("oldx"), after: s("newx"), beforeMode: 0o644, afterMode: 0o644},
		changeSpec{path: "y.txt", before: s("oldy"), after: s("newy"), beforeMode: 0o644, afterMode: 0o644},
	)
	disk(t, root, "x.txt", "newx", 0o644)           // the batch's own write: restorable
	disk(t, root, "y.txt", "edited by hand", 0o644) // someone's later work
	recovered, errs := recoverIn(root)
	if len(recovered) != 0 {
		t.Errorf("recovered = %v, a conflicting entry is not recovered", recovered)
	}
	if len(errs) != 1 || errs[0].Code != result.RollbackFailed || errs[0].Path != "y.txt" {
		t.Fatalf("errs = %+v, want one rollback_failed for y.txt", errs)
	}
	if got, _ := onDisk(t, root, "y.txt"); got != "edited by hand" {
		t.Errorf("y.txt = %q, must be left alone", got)
	}
	if got, _ := onDisk(t, root, "x.txt"); got != "oldx" {
		t.Errorf("x.txt = %q, the clean file is still restored", got)
	}
	if st := stateOf(t, root, id1); st != "rollback_failed" {
		t.Errorf("state = %s, want rollback_failed", st)
	}
	// it is not pending any more, so the next call is not blocked
	if again, errs := recoverIn(root); len(again) != 0 || len(errs) != 0 {
		t.Errorf("second recover = %v %+v, want nothing to do", again, errs)
	}
}

func TestRecoverCannotRestoreAFileWhosePreviousContentWasNotStored(t *testing.T) {
	root := t.TempDir()
	big := strings.Repeat("b", MaxStoredFile+1)
	crashed(t, root, id1, changeSpec{path: "big.txt", before: s(big), after: s("small"), beforeMode: 0o644, afterMode: 0o644})
	disk(t, root, "big.txt", "small", 0o644)
	_, errs := recoverIn(root)
	if len(errs) != 1 || errs[0].Code != result.RollbackFailed || errs[0].Path != "big.txt" {
		t.Fatalf("errs = %+v", errs)
	}
	if got, _ := onDisk(t, root, "big.txt"); got != "small" {
		t.Errorf("big.txt = %q, must be left as is", got)
	}
	if st := stateOf(t, root, id1); st != "rollback_failed" {
		t.Errorf("state = %s", st)
	}
}

func TestRecoverHealsOldestFirstAndLeavesAppliedEntriesAlone(t *testing.T) {
	root := t.TempDir()
	crashed(t, root, id1, changeSpec{path: "p.txt", before: s("p0"), after: s("p1"), beforeMode: 0o644, afterMode: 0o644})
	crashed(t, root, id2, changeSpec{path: "q.txt", before: s("q0"), after: s("q1"), beforeMode: 0o644, afterMode: 0o644})
	done := crashed(t, root, "20261217T160503-cccc", changeSpec{path: "r.txt", before: s("r0"), after: s("r1"), beforeMode: 0o644, afterMode: 0o644})
	done.SetState("applied")
	disk(t, root, "p.txt", "p1", 0o644)
	disk(t, root, "q.txt", "q1", 0o644)
	disk(t, root, "r.txt", "r1", 0o644)
	recovered, errs := recoverIn(root)
	if len(errs) != 0 || strings.Join(recovered, " ") != id1+" "+id2 {
		t.Fatalf("recovered=%v errs=%+v, want %s then %s", recovered, errs, id1, id2)
	}
	if got, _ := onDisk(t, root, "r.txt"); got != "r1" {
		t.Errorf("r.txt = %q, an applied entry is never touched", got)
	}
	if st := stateOf(t, root, "20261217T160503-cccc"); st != "applied" {
		t.Errorf("applied entry state = %s", st)
	}
}

func TestRecoverNeverRestoresThroughASwappedInSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	crashed(t, root, id1, changeSpec{path: "sub/a.txt", before: s("old"), after: s("new"), beforeMode: 0o644, afterMode: 0o644})
	disk(t, outside, "a.txt", "new", 0o644)
	if err := os.Symlink(outside, filepath.Join(root, "sub")); err != nil {
		t.Fatal(err)
	}
	_, errs := recoverIn(root)
	if len(errs) != 1 || errs[0].Code != result.RollbackFailed {
		t.Fatalf("errs = %+v", errs)
	}
	if got, _ := onDisk(t, outside, "a.txt"); got != "new" {
		t.Errorf("the file behind the symlink was modified: %q", got)
	}
}

func TestRecoverRefusesARecordedPathOutsideTheRoot(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "ws")
	os.Mkdir(root, 0o755)
	disk(t, parent, "victim.txt", "new", 0o644)
	crashed(t, root, id1, changeSpec{path: "../victim.txt", before: s("old"), after: s("new"), beforeMode: 0o644, afterMode: 0o644})
	_, errs := recoverIn(root)
	if len(errs) != 1 || errs[0].Code != result.RollbackFailed {
		t.Fatalf("errs = %+v", errs)
	}
	if got, _ := onDisk(t, parent, "victim.txt"); got != "new" {
		t.Errorf("a file outside the root was modified: %q", got)
	}
}

func TestRecoverWithNoJournalDoesNothing(t *testing.T) {
	recovered, errs := recoverIn(t.TempDir())
	if len(recovered) != 0 || len(errs) != 0 {
		t.Errorf("got %v %+v", recovered, errs)
	}
}

func TestPendingListsOnlyPendingEntriesOldestFirst(t *testing.T) {
	root := t.TempDir()
	crashed(t, root, id1, changeSpec{path: "a", after: s("x"), afterMode: 0o644})
	crashed(t, root, id2, changeSpec{path: "b", after: s("x"), afterMode: 0o644})
	d := crashed(t, root, "20261217T160503-cccc", changeSpec{path: "c", after: s("x"), afterMode: 0o644})
	d.SetState("applied")
	ms, err := Pending(root)
	if err != nil || strings.Join(ids(ms), " ") != id1+" "+id2 {
		t.Errorf("Pending = %v, %v", ids(ms), err)
	}
}

// A path the deny list blocks today must still be healed: the batch wrote it when it was allowed.
func TestRecoverIgnoresTheDenyListForRecordedPaths(t *testing.T) {
	root := t.TempDir()
	crashed(t, root, id1, changeSpec{path: ".env", before: s("old"), after: s("new"), beforeMode: 0o600, afterMode: 0o600})
	disk(t, root, ".env", "new", 0o600)
	_, errs := Recover(fsx.Jail{Root: root, Policy: config.Default()})
	if len(errs) != 0 {
		t.Fatalf("errs = %+v", errs)
	}
	if got, _ := onDisk(t, root, ".env"); got != "old" {
		t.Errorf(".env = %q, want restored", got)
	}
}

func TestMetaRemoveCreatedDirsSkipsAnUnsafeRecordAndKeepsGoing(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(filepath.Dir(root), "outside-"+filepath.Base(root))
	for _, d := range []string{filepath.Join(root, "made"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { os.Remove(outside) })
	m := Meta{Files: []FileRecord{{Path: "made/x", Existed: false, CreatedDirs: []string{"../" + filepath.Base(outside), "made"}}}}

	m.RemoveCreatedDirs(root)

	if _, err := os.Stat(outside); err != nil {
		t.Error("a record pointing outside the root must never be touched")
	}
	if _, err := os.Stat(filepath.Join(root, "made")); err == nil {
		t.Error("the valid directory after the bad record must still be removed")
	}
}
