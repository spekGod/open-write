package cli

import (
	"os"
	"testing"

	"github.com/spekGod/open-write/internal/journal"
)

func undoOK(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, code := run(t, dir, "", append([]string{"undo"}, args...)...)
	if code != 0 {
		t.Fatalf("undo %v exit %d: %s", args, code, out)
	}
	return decode(t, out)["id"].(string)
}

func stateOfID(t *testing.T, dir, id string) (string, string) {
	t.Helper()
	m, err := journal.Load(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	return string(m.State), m.RevertedBy
}

func TestRedoReappliesTheUndoneBatchAndRestoresTheOriginalEntry(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "old\n", 0o640)
	id := applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n","mode":"0600"}]}`)
	u1 := undoOK(t, dir)

	out, code := run(t, dir, "", "redo")
	m := decode(t, out)
	if code != 0 || m["ok"] != true || m["reverts"] != u1 {
		t.Fatalf("exit %d: %s", code, out)
	}
	u2 := m["id"].(string)
	if got, _ := slurp(t, dir, "a.txt"); got != "new\n" {
		t.Errorf("a.txt = %q, want the batch back", got)
	}
	if info, _ := os.Stat(dir + "/a.txt"); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
	if st, by := stateOfID(t, dir, id); st != "applied" || by != "" {
		t.Errorf("original = %s/%q, want applied with reverted_by cleared", st, by)
	}
	if st, by := stateOfID(t, dir, u1); st != "reverted" || by != u2 {
		t.Errorf("undo entry = %s/%q, want reverted by %s", st, by, u2)
	}
	if u, _ := journal.Load(dir, u2); u.Kind != "undo" || u.Reverts != u1 || u.State != "applied" {
		t.Errorf("redo entry = %+v", u)
	}
}

func TestASecondRedoFindsNothingAndDoesNotUndoTheRedo(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "old\n", 0o644)
	applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n"}]}`)
	undoOK(t, dir)
	if _, code := run(t, dir, "", "redo"); code != 0 {
		t.Fatalf("first redo: exit %d", code)
	}
	out, code := run(t, dir, "", "redo")
	if code != 1 || firstCode(t, out) != "journal_not_found" {
		t.Errorf("second redo: exit %d: %s", code, out)
	}
	if got, _ := slurp(t, dir, "a.txt"); got != "new\n" {
		t.Errorf("a.txt = %q, the redo must stay in place", got)
	}
}

func TestUndoRedoUndoWalksBackAgain(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "old\n", 0o644)
	id := applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n"}]}`)
	undoOK(t, dir)
	run(t, dir, "", "redo")
	u3 := undoOK(t, dir) // no id: the original batch is applied again, so this undoes it
	if got, _ := slurp(t, dir, "a.txt"); got != "old\n" {
		t.Errorf("a.txt = %q, want old", got)
	}
	if st, by := stateOfID(t, dir, id); st != "reverted" || by != u3 {
		t.Errorf("original = %s/%q", st, by)
	}
	// and a redo now picks the newest undo of an apply entry, which is u3
	out, code := run(t, dir, "", "redo")
	if code != 0 || decode(t, out)["reverts"] != u3 {
		t.Errorf("redo: exit %d: %s", code, out)
	}
}

func TestUndoOfARedoEntryByIDIsARedoOfTheRedoChain(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "old\n", 0o644)
	id := applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n"}]}`)
	u1 := undoOK(t, dir)
	out, _ := run(t, dir, "", "redo")
	u2 := decode(t, out)["id"].(string)
	u3 := undoOK(t, dir, u2) // undo the redo by id: the file goes back to old
	if got, _ := slurp(t, dir, "a.txt"); got != "old\n" {
		t.Errorf("a.txt = %q, want old", got)
	}
	if st, by := stateOfID(t, dir, u2); st != "reverted" || by != u3 {
		t.Errorf("u2 = %s/%q", st, by)
	}
	if st, by := stateOfID(t, dir, u1); st != "applied" || by != "" {
		t.Errorf("u1 = %s/%q, want applied again", st, by)
	}
	if st, by := stateOfID(t, dir, id); st != "reverted" || by != u1 {
		t.Errorf("original = %s/%q, want reverted by u1", st, by)
	}
}

func TestRedoFailsModifiedSinceAfterALaterApplyTouchedTheFile(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "old\n", 0o644)
	applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n"}]}`)
	undoOK(t, dir)
	applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"later\n"}]}`)
	out, code := run(t, dir, "", "redo")
	if code != 1 || firstCode(t, out) != "modified_since" {
		t.Fatalf("exit %d: %s", code, out)
	}
	if got, _ := slurp(t, dir, "a.txt"); got != "later\n" {
		t.Errorf("a.txt = %q", got)
	}
	if _, code := run(t, dir, "", "redo", "--force"); code != 0 {
		t.Errorf("--force: exit %d", code)
	}
	if got, _ := slurp(t, dir, "a.txt"); got != "new\n" {
		t.Errorf("after --force a.txt = %q", got)
	}
}

func TestRedoByIDMustNameAnUndoEntry(t *testing.T) {
	dir := repo(t)
	id := applyOK(t, dir, lockedBatch)
	u1 := undoOK(t, dir)
	if out, code := run(t, dir, "", "redo", id); code != 2 || firstCode(t, out) != "invalid_field" {
		t.Errorf("apply id: exit %d: %s", code, out)
	}
	if out, code := run(t, dir, "", "redo", "20200101T000000-none"); code != 1 || firstCode(t, out) != "journal_not_found" {
		t.Errorf("unknown id: exit %d: %s", code, out)
	}
	if _, code := run(t, dir, "", "redo", u1); code != 0 {
		t.Fatalf("redo by id: exit %d", code)
	}
	if out, code := run(t, dir, "", "redo", u1); code != 1 || firstCode(t, out) != "already_reverted" {
		t.Errorf("again: exit %d: %s", code, out)
	}
}

func TestRedoByIDReappliesAnOlderUndoneBatch(t *testing.T) {
	dir := repo(t)
	applyOK(t, dir, `{"ops":[{"op":"create","path":"one.txt","content":"1"}]}`)
	applyOK(t, dir, `{"ops":[{"op":"create","path":"two.txt","content":"2"}]}`)
	uTwo := undoOK(t, dir)
	undoOK(t, dir)
	if _, code := run(t, dir, "", "redo", uTwo); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if _, ok := slurp(t, dir, "two.txt"); !ok {
		t.Error("two.txt should be back")
	}
	if _, ok := slurp(t, dir, "one.txt"); ok {
		t.Error("one.txt must stay undone")
	}
}

func TestRedoWithNothingToRedo(t *testing.T) {
	dir := repo(t)
	applyOK(t, dir, lockedBatch)
	if out, code := run(t, dir, "", "redo"); code != 1 || firstCode(t, out) != "journal_not_found" {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestRedoDryRunShowsDiffsAndWritesNothing(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "old\n", 0o644)
	applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n"}]}`)
	u1 := undoOK(t, dir)
	n := len(entries(t, dir))
	out, code := run(t, dir, "", "redo", "--dry-run")
	m := decode(t, out)
	if code != 0 || m["dry_run"] != true || m["id"] != nil || m["reverts"] != u1 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if d := m["files"].([]any)[0].(map[string]any)["diff"]; d != "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n+new\n" {
		t.Errorf("diff = %q", d)
	}
	if got, _ := slurp(t, dir, "a.txt"); got != "old\n" || len(entries(t, dir)) != n {
		t.Error("a dry run writes and journals nothing")
	}
}

func TestRedoWaitsForTheLock(t *testing.T) {
	dir := repo(t)
	applyOK(t, dir, lockedBatch)
	undoOK(t, dir)
	heldLock(t, dir)
	out, code := run(t, dir, "", "redo")
	if code != 4 || firstCode(t, out) != "locked" {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestRedoAndUndoTakeAtMostOneID(t *testing.T) {
	dir := repo(t)
	for _, cmd := range []string{"undo", "redo"} {
		out, code := run(t, dir, "", cmd, "a", "b")
		msg := decode(t, out)["errors"].([]any)[0].(map[string]any)["msg"].(string)
		if code != 2 || msg != cmd+" takes at most one entry id" {
			t.Errorf("%s: exit %d msg %q", cmd, code, msg)
		}
	}
}
