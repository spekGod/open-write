package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spekGod/open-write/internal/journal"
)

func write(t *testing.T, dir, rel, content string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	os.Chmod(p, mode)
}

func slurp(t *testing.T, dir, rel string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, rel))
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b), true
}

// applyOK runs a batch and returns its journal id.
func applyOK(t *testing.T, dir, batchJSON string) string {
	t.Helper()
	out, code := run(t, dir, batchJSON, "apply")
	if code != 0 {
		t.Fatalf("apply exit %d: %s", code, out)
	}
	return decode(t, out)["id"].(string)
}

func firstCode(t *testing.T, out string) string {
	t.Helper()
	errs := decode(t, out)["errors"].([]any)
	return errs[0].(map[string]any)["code"].(string)
}

func entries(t *testing.T, dir string) []journal.Meta {
	t.Helper()
	ms, err := journal.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

func TestUndoRestoresAnOverwriteAndIsItselfJournaled(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "old\n", 0o640)
	id := applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n","mode":"0600"}]}`)

	out, code := run(t, dir, "", "undo")
	m := decode(t, out)
	if code != 0 || m["ok"] != true || m["reverts"] != id || m["dry_run"] != false {
		t.Fatalf("exit %d: %s", code, out)
	}
	undoID, _ := m["id"].(string)
	if undoID == "" || undoID == id {
		t.Errorf("id = %v, want a new entry id", m["id"])
	}
	f := m["files"].([]any)[0].(map[string]any)
	if f["path"] != "a.txt" || f["op"] != "overwrite" || f["added"] != float64(1) || f["removed"] != float64(1) {
		t.Errorf("file = %v", f)
	}
	if got, _ := slurp(t, dir, "a.txt"); got != "old\n" {
		t.Errorf("a.txt = %q", got)
	}
	if info, _ := os.Stat(filepath.Join(dir, "a.txt")); info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640", info.Mode().Perm())
	}
	u, err := journal.Load(dir, undoID)
	if err != nil || u.Kind != "undo" || u.Reverts != id || u.State != "applied" {
		t.Errorf("undo entry = %+v %v", u, err)
	}
	o, _ := journal.Load(dir, id)
	if o.State != "reverted" || o.RevertedBy != undoID {
		t.Errorf("original entry = %s by %q", o.State, o.RevertedBy)
	}
}

func TestUndoOfACreateRemovesTheFileAndOnlyTheDirectoriesTheBatchMade(t *testing.T) {
	dir := repo(t)
	write(t, dir, "keep/existing.txt", "e\n", 0o644)
	applyOK(t, dir, `{"ops":[
	  {"op":"create","path":"keep/new/deep/n.txt","content":"x\n"},
	  {"op":"create","path":"made/n2.txt","content":"y\n"}]}`)
	if _, code := run(t, dir, "", "undo"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, gone := range []string{"keep/new", "made"} {
		if _, err := os.Lstat(filepath.Join(dir, gone)); err == nil {
			t.Errorf("%s must be removed with its file", gone)
		}
	}
	if got, _ := slurp(t, dir, "keep/existing.txt"); got != "e\n" {
		t.Errorf("a directory that existed before must stay with its files: %q", got)
	}
}

func TestUndoOfARemoveBringsTheFileBack(t *testing.T) {
	dir := repo(t)
	write(t, dir, "gone.txt", "bye\n", 0o640)
	applyOK(t, dir, `{"ops":[{"op":"remove","path":"gone.txt"}]}`)
	out, code := run(t, dir, "", "undo")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if got, ok := slurp(t, dir, "gone.txt"); !ok || got != "bye\n" {
		t.Errorf("gone.txt = %q %v", got, ok)
	}
	if info, _ := os.Stat(filepath.Join(dir, "gone.txt")); info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v", info.Mode().Perm())
	}
	if op := decode(t, out)["files"].([]any)[0].(map[string]any)["op"]; op != "create" {
		t.Errorf("op = %v, want create", op)
	}
}

func TestUndoIsAllOrNothing(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "a0\n", 0o644)
	write(t, dir, "sub/b.txt", "b0\n", 0o644)
	applyOK(t, dir, `{"ops":[
	  {"op":"overwrite","path":"a.txt","content":"a1\n"},
	  {"op":"overwrite","path":"sub/b.txt","content":"b1\n"}]}`)
	if err := os.Chmod(filepath.Join(dir, "sub"), 0o500); err != nil { // writes into sub fail
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(dir, "sub"), 0o755) })
	out, code := run(t, dir, "", "undo")
	if code != 4 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if got, _ := slurp(t, dir, "a.txt"); got != "a1\n" {
		t.Errorf("a.txt = %q, the half-done undo must be rolled back", got)
	}
	if m := decode(t, out); m["rollback"] != "clean" {
		t.Errorf("rollback = %v", m["rollback"])
	}
	os.Chmod(filepath.Join(dir, "sub"), 0o755)
	ms := entries(t, dir)
	if ms[0].State != "rolled_back" || ms[1].State != "applied" {
		t.Errorf("states = %s / %s, the original must stay applied", ms[0].State, ms[1].State)
	}
}

func TestUndoRefusesAChangedFileAndForceOverrides(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "a0\n", 0o644)
	write(t, dir, "b.txt", "b0\n", 0o644)
	write(t, dir, "c.txt", "c0\n", 0o644)
	applyOK(t, dir, `{"ops":[
	  {"op":"overwrite","path":"a.txt","content":"a1\n"},
	  {"op":"overwrite","path":"b.txt","content":"b1\n"},
	  {"op":"overwrite","path":"c.txt","content":"c1\n"}]}`)
	write(t, dir, "a.txt", "hand a\n", 0o644)
	write(t, dir, "c.txt", "hand c\n", 0o644)

	out, code := run(t, dir, "", "undo")
	if code != 1 {
		t.Fatalf("exit %d: %s", code, out)
	}
	errs := decode(t, out)["errors"].([]any)
	if len(errs) != 2 || errs[0].(map[string]any)["path"] != "a.txt" || errs[1].(map[string]any)["path"] != "c.txt" {
		t.Errorf("errors = %v", errs)
	}
	if got, _ := slurp(t, dir, "b.txt"); got != "b1\n" {
		t.Errorf("b.txt = %q, nothing may be written on a refusal", got)
	}
	if n := len(entries(t, dir)); n != 1 {
		t.Errorf("%d journal entries, a refused undo writes none", n)
	}

	if out, code := run(t, dir, "", "undo", "--force"); code != 0 {
		t.Fatalf("--force: exit %d: %s", code, out)
	}
	for f, want := range map[string]string{"a.txt": "a0\n", "b.txt": "b0\n", "c.txt": "c0\n"} {
		if got, _ := slurp(t, dir, f); got != want {
			t.Errorf("%s = %q, want %q", f, got, want)
		}
	}
}

func TestUndoNotRestorableIsNeverForced(t *testing.T) {
	dir := repo(t)
	write(t, dir, "big.txt", strings.Repeat("b", journal.MaxStoredFile+1), 0o644)
	applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"big.txt","content":"tiny\n"}]}`)
	for _, args := range [][]string{{"undo"}, {"undo", "--force"}} {
		out, code := run(t, dir, "", args...)
		if code != 1 || firstCode(t, out) != "not_restorable" {
			t.Errorf("%v: exit %d: %s", args, code, out)
		}
	}
	if got, _ := slurp(t, dir, "big.txt"); got != "tiny\n" {
		t.Errorf("big.txt = %q", got)
	}
}

func TestUndoEntryErrors(t *testing.T) {
	dir := repo(t)
	if out, code := run(t, dir, "", "undo"); code != 1 || firstCode(t, out) != "journal_not_found" {
		t.Errorf("nothing to undo: exit %d: %s", code, out)
	}
	id := applyOK(t, dir, lockedBatch)
	if out, code := run(t, dir, "", "undo", "20200101T000000-none"); code != 1 || firstCode(t, out) != "journal_not_found" {
		t.Errorf("unknown id: exit %d: %s", code, out)
	}
	if _, code := run(t, dir, "", "undo", id); code != 0 {
		t.Fatalf("undo by id: exit %d", code)
	}
	if out, code := run(t, dir, "", "undo", id); code != 1 || firstCode(t, out) != "already_reverted" {
		t.Errorf("again: exit %d: %s", code, out)
	}
	if out, code := run(t, dir, "", "undo", "a", "b"); code != 2 || firstCode(t, out) != "invalid_field" {
		t.Errorf("two ids: exit %d: %s", code, out)
	}
}

func TestUndoRefusesAnEntryThatTookNoLastingEffect(t *testing.T) {
	dir := crashedRepo(t) // a pending entry
	out, code := run(t, dir, "", "undo", crashID)
	// the undo heals first, which makes the entry rolled_back, which cannot be undone
	if code != 2 || firstCode(t, out) != "invalid_field" {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestRepeatedUndoWalksBackThroughSameSecondBatches(t *testing.T) {
	dir := repo(t)
	applyOK(t, dir, `{"ops":[{"op":"create","path":"one.txt","content":"1"}]}`)
	applyOK(t, dir, `{"ops":[{"op":"create","path":"two.txt","content":"2"}]}`)
	applyOK(t, dir, `{"ops":[{"op":"create","path":"three.txt","content":"3"}]}`)
	for _, f := range []string{"three.txt", "two.txt", "one.txt"} {
		if _, code := run(t, dir, "", "undo"); code != 0 {
			t.Fatalf("undo before %s: exit %d", f, code)
		}
		if _, ok := slurp(t, dir, f); ok {
			t.Errorf("%s should be gone, newest first", f)
		}
	}
	if out, code := run(t, dir, "", "undo"); code != 1 || firstCode(t, out) != "journal_not_found" {
		t.Errorf("past the start: exit %d: %s", code, out)
	}
}

func TestUndoByIDRevertsAnOlderBatch(t *testing.T) {
	dir := repo(t)
	first := applyOK(t, dir, `{"ops":[{"op":"create","path":"one.txt","content":"1"}]}`)
	applyOK(t, dir, `{"ops":[{"op":"create","path":"two.txt","content":"2"}]}`)
	if _, code := run(t, dir, "", "undo", first); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if _, ok := slurp(t, dir, "one.txt"); ok {
		t.Error("one.txt should be gone")
	}
	if _, ok := slurp(t, dir, "two.txt"); !ok {
		t.Error("two.txt must stay")
	}
}

func TestUndoDryRunShowsDiffsAndWritesNothing(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "old\n", 0o644)
	id := applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n"}]}`)
	before := len(entries(t, dir))
	out, code := run(t, dir, "", "undo", "--dry-run")
	m := decode(t, out)
	if code != 0 || m["dry_run"] != true || m["id"] != nil || m["reverts"] != id {
		t.Fatalf("exit %d: %s", code, out)
	}
	if d := m["files"].([]any)[0].(map[string]any)["diff"]; d != "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-new\n+old\n" {
		t.Errorf("diff = %q", d)
	}
	if got, _ := slurp(t, dir, "a.txt"); got != "new\n" {
		t.Errorf("a.txt = %q, a dry run writes nothing", got)
	}
	if len(entries(t, dir)) != before {
		t.Error("a dry run must not journal")
	}
	write(t, dir, "a.txt", "hand\n", 0o644)
	if out, code := run(t, dir, "", "undo", "--dry-run"); code != 1 || firstCode(t, out) != "modified_since" {
		t.Errorf("dry run still checks modified_since: exit %d: %s", code, out)
	}
}

func TestUndoFlagsMayFollowTheID(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "old\n", 0o644)
	id := applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n"}]}`)
	write(t, dir, "a.txt", "hand\n", 0o644)
	if out, code := run(t, dir, "", "undo", id, "--force", "--dry-run"); code != 0 || decode(t, out)["dry_run"] != true {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestUndoWaitsForTheLock(t *testing.T) {
	dir := repo(t)
	applyOK(t, dir, lockedBatch)
	heldLock(t, dir)
	out, code := run(t, dir, "", "undo")
	if code != 4 || firstCode(t, out) != "locked" {
		t.Fatalf("exit %d: %s", code, out)
	}
	if _, ok := slurp(t, dir, "new.txt"); !ok {
		t.Error("nothing may be undone while another writer holds the lock")
	}
}

func TestUndoDryRunNeitherWaitsForTheLockNorHeals(t *testing.T) {
	dir := crashedRepo(t)
	heldLock(t, dir)
	out, code := run(t, dir, "", "undo", "--dry-run")
	// there is nothing applied to undo, but it must answer at once, not exit 4 locked
	if code == 4 {
		t.Fatalf("dry run waited for the lock: %s", out)
	}
	if st := entryState(t, dir); st != "pending" {
		t.Errorf("state = %s, a dry run never heals", st)
	}
}

func TestFailedUndoWritesNothing(t *testing.T) {
	dir := repo(t)
	out, code := run(t, dir, "", "undo")
	if code != 1 || firstCode(t, out) != "journal_not_found" {
		t.Fatalf("exit %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".open-write")); err == nil {
		t.Error("a failed undo must not create .open-write")
	}
}

func TestFailedUndoDoesNotWaitForTheLock(t *testing.T) {
	dir := repo(t)
	heldLock(t, dir)
	out, code := run(t, dir, "", "undo", "nope")
	if code != 1 || firstCode(t, out) != "journal_not_found" {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestFailedRedoWritesNothing(t *testing.T) {
	dir := repo(t)
	out, code := run(t, dir, "", "redo")
	if code != 1 || firstCode(t, out) != "journal_not_found" {
		t.Fatalf("exit %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".open-write")); err == nil {
		t.Error("a failed redo must not create .open-write")
	}
}

func TestUndoThatChangesNothingWritesNoEntry(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "old\n", 0o644)
	id := applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n"}]}`)
	write(t, dir, "a.txt", "old\n", 0o644) // restored by hand

	for _, args := range [][]string{{"undo", "--force"}, {"undo", "--force", "--dry-run"}} {
		out, code := run(t, dir, "", args...)
		m := decode(t, out)
		files, isList := m["files"].([]any)
		if code != 0 || m["ok"] != true || m["id"] != nil || m["reverts"] != id || !isList || len(files) != 0 {
			t.Errorf("%v: exit %d: %s", args, code, out)
		}
	}
	es := entries(t, dir)
	if len(es) != 1 || es[0].State != "applied" {
		t.Errorf("journal = %+v, want only the original, still applied", es)
	}
}

func TestAfterTheDoubleDashEverythingIsAnId(t *testing.T) {
	dir := repo(t)
	id := applyOK(t, dir, lockedBatch)
	for _, cmd := range []string{"undo", "redo", "journal"} {
		out, code := run(t, dir, "", cmd, "--", id, "--force")
		if code != 2 || firstCode(t, out) != "invalid_field" {
			t.Errorf("%s -- ID --force: exit %d, want 2 invalid_field (two ids): %s", cmd, code, out)
		}
	}
	if es := entries(t, dir); len(es) != 1 || es[0].State != "applied" {
		t.Errorf("nothing may have been reverted: %+v", es)
	}
}
