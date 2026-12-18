package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spekGod/open-write/internal/fsx"
	"github.com/spekGod/open-write/internal/journal"
	"github.com/spekGod/open-write/internal/ops"
)

func entryDirExists(dir, id string) bool {
	_, err := os.Stat(filepath.Join(dir, ".open-write", "journal", id))
	return err == nil
}

func TestFiftyOneAppliesLeaveFiftyAndTheOldestIsGone(t *testing.T) {
	dir := repo(t)
	var first string
	for i := 0; i < 51; i++ {
		id := applyOK(t, dir, `{"ops":[{"op":"create","path":"f`+string(rune('a'+i%26))+string(rune('a'+i/26))+`.txt","content":"x"}]}`)
		if i == 0 {
			first = id
		}
	}
	if n := len(entries(t, dir)); n != 50 {
		t.Fatalf("%d entries, want 50", n)
	}
	if entryDirExists(dir, first) {
		t.Error("the oldest entry's directory must be pruned")
	}
	out, code := run(t, dir, "", "undo", first)
	if code != 1 || firstCode(t, out) != "journal_not_found" {
		t.Errorf("undo of a pruned entry: exit %d: %s", code, out)
	}
	if _, code := run(t, dir, "", "undo"); code != 0 {
		t.Errorf("undo of the newest still works, got exit %d", code)
	}
}

func TestUndoAndRedoPruneToo(t *testing.T) {
	dir := repo(t)
	var first string
	for i := 0; i < 50; i++ {
		id := applyOK(t, dir, `{"ops":[{"op":"create","path":"f`+string(rune('a'+i%26))+string(rune('a'+i/26))+`.txt","content":"x"}]}`)
		if i == 0 {
			first = id
		}
	}
	undoOK(t, dir) // the 51st entry
	if n := len(entries(t, dir)); n != 50 || entryDirExists(dir, first) {
		t.Errorf("after undo: %d entries, oldest present=%v", n, entryDirExists(dir, first))
	}
	second := entries(t, dir)[49].ID
	if out, code := run(t, dir, "", "redo"); code != 0 {
		t.Fatalf("redo exit %d: %s", code, out)
	}
	if n := len(entries(t, dir)); n != 50 || entryDirExists(dir, second) {
		t.Errorf("after redo: %d entries, oldest present=%v", n, entryDirExists(dir, second))
	}
}

func TestAFailedBatchDoesNotPrune(t *testing.T) {
	dir := repo(t)
	for i := 0; i < 55; i++ { // an oversized journal, as an older version might have left it
		id := journal.NewID(timeAt(i))
		ch := []ops.Change{{Path: fsx.Path{Rel: "x"}, After: ops.State{Exists: true, Data: []byte("x"), Mode: 0o644}}}
		e, err := journal.Begin(dir, id, ch, 1, journal.Origin{Kind: journal.KindApply}, journal.MaxStoredFile)
		if err != nil {
			t.Fatal(err)
		}
		e.SetState("applied")
	}
	if _, code := run(t, dir, `{"ops":[{"op":"remove","path":"missing.txt"}]}`, "apply"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if n := len(entries(t, dir)); n != 55 {
		t.Errorf("%d entries after a validation failure, want 55 untouched", n)
	}
	applyOK(t, dir, lockedBatch)
	if n := len(entries(t, dir)); n != 50 {
		t.Errorf("%d entries after a successful apply, want 50", n)
	}
}

func timeAt(i int) time.Time { return time.Date(2026, 12, 1, 0, 0, i, 0, time.UTC) }

func TestAFailedPruneIsReportedAsAWarningAndTheBatchStillSucceeds(t *testing.T) {
	dir := repo(t)
	if err := os.WriteFile(filepath.Join(dir, ".open-write.json"), []byte(`{"journal":{"keep":1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	first := applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"two\n"}]}`)
	// Make the first entry impossible to delete: its stored copy sits in a read-only directory.
	before := filepath.Join(dir, ".open-write", "journal", first, "before")
	if err := os.Chmod(before, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(before, 0o755) })

	out, code := run(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"three\n"}]}`, "apply")
	m := decode(t, out)
	if code != 0 || m["ok"] != true {
		t.Fatalf("exit %d: %s; a prune failure must not fail an applied batch", code, out)
	}
	w, _ := m["warnings"].([]any)
	if len(w) != 1 || !strings.Contains(w[0].(string), "prune") {
		t.Errorf("warnings = %v, want one message naming the failed prune", m["warnings"])
	}
}
