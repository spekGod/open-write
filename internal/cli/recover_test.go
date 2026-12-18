package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spekGod/open-write/internal/fsx"
	"github.com/spekGod/open-write/internal/journal"
	"github.com/spekGod/open-write/internal/ops"
)

const crashID = "20261217T160509-dead"

// crashedRepo leaves what a batch killed after writing a.txt and creating c.txt would:
// a pending journal entry, a.txt at its new content and c.txt present.
func crashedRepo(t *testing.T) string {
	t.Helper()
	dir := repo(t)
	changes := []ops.Change{
		{Path: fsx.Path{Rel: "a.txt"}, Before: ops.State{Exists: true, Data: []byte("old\n"), Mode: 0o644}, After: ops.State{Exists: true, Data: []byte("new\n"), Mode: 0o644}},
		{Path: fsx.Path{Rel: "c.txt"}, After: ops.State{Exists: true, Data: []byte("made\n"), Mode: 0o644}},
	}
	if _, err := journal.Begin(dir, crashID, changes, 2, journal.Origin{Kind: journal.KindApply}, journal.MaxStoredFile); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]string{"a.txt": "new\n", "c.txt": "made\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func entryState(t *testing.T, dir string) journal.State {
	t.Helper()
	m, err := journal.Load(dir, crashID)
	if err != nil {
		t.Fatal(err)
	}
	return m.State
}

func TestNextApplyHealsACrashedBatchFirstAndReportsIt(t *testing.T) {
	dir := crashedRepo(t)
	// This batch creates c.txt, which only works once the crash has been undone.
	out, code := run(t, dir, `{"ops":[{"op":"create","path":"c.txt","content":"fresh\n"}]}`, "apply")
	m := decode(t, out)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	rec, _ := m["recovered"].([]any)
	if len(rec) != 1 || rec[0] != crashID {
		t.Errorf("recovered = %v, want [%s]", m["recovered"], crashID)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "old\n" {
		t.Errorf("a.txt = %q, want the crashed batch rolled back", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "c.txt")); string(b) != "fresh\n" {
		t.Errorf("c.txt = %q", b)
	}
	if st := entryState(t, dir); st != "rolled_back" {
		t.Errorf("crashed entry state = %s", st)
	}
}

func TestACleanApplyHasNoRecoveredKey(t *testing.T) {
	dir := repo(t)
	out, _ := run(t, dir, lockedBatch, "apply")
	if _, has := decode(t, out)["recovered"]; has {
		t.Errorf("recovered must be absent when nothing was healed: %s", out)
	}
}

func TestReadersDoNotHeal(t *testing.T) {
	dir := crashedRepo(t)
	if _, code := run(t, dir, `{"ops":[{"op":"create","path":"n.txt","content":"x"}]}`, "apply", "--dry-run"); code != 0 {
		t.Fatalf("dry run exit %d", code)
	}
	if _, code := run(t, dir, "", "hash", "a.txt"); code != 0 {
		t.Fatalf("hash exit %d", code)
	}
	if st := entryState(t, dir); st != "pending" {
		t.Errorf("state = %s: only writers heal", st)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "new\n" {
		t.Errorf("a.txt = %q, a reader must not roll anything back", b)
	}
}

func TestAConflictBlocksOneApplyThenTheNextProceeds(t *testing.T) {
	dir := crashedRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hand edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := run(t, dir, lockedBatch, "apply")
	m := decode(t, out)
	if code != 4 {
		t.Fatalf("exit %d: %s", code, out)
	}
	errs := m["errors"].([]any)
	if len(errs) != 1 || errs[0].(map[string]any)["code"] != "rollback_failed" || errs[0].(map[string]any)["path"] != "a.txt" {
		t.Errorf("errors = %v", errs)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); err == nil {
		t.Error("the batch must not run after a failed recovery")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "hand edit\n" {
		t.Errorf("a.txt = %q, newer work must survive", b)
	}
	if st := entryState(t, dir); st != "rollback_failed" {
		t.Errorf("state = %s", st)
	}
	if _, code := run(t, dir, lockedBatch, "apply"); code != 0 {
		t.Errorf("the next apply must proceed, got exit %d", code)
	}
}

func TestAShortcutHealsToo(t *testing.T) {
	dir := crashedRepo(t)
	out, code := run(t, dir, "z\n", "create", "z.txt")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if st := entryState(t, dir); st != "rolled_back" {
		t.Errorf("state = %s, shortcuts are writers and must heal", st)
	}
}

func TestAFailedBatchStillReportsWhatItHealed(t *testing.T) {
	dir := crashedRepo(t)
	out, code := run(t, dir, `{"ops":[{"op":"remove","path":"nope.txt"}]}`, "apply")
	m := decode(t, out)
	rec, _ := m["recovered"].([]any)
	if code != 1 || firstCode(t, out) != "not_found" || len(rec) != 1 || rec[0] != crashID {
		t.Errorf("exit %d, want not_found with recovered [%s]: %s", code, crashID, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "old\n" {
		t.Errorf("a.txt = %q, want the heal to have happened", b)
	}
}

func TestAConflictStillReportsTheEntriesHealedBeforeIt(t *testing.T) {
	dir := crashedRepo(t)
	conflicting := []ops.Change{
		{Path: fsx.Path{Rel: "b.txt"}, Before: ops.State{Exists: true, Data: []byte("old\n"), Mode: 0o644}, After: ops.State{Exists: true, Data: []byte("new\n"), Mode: 0o644}},
	}
	if _, err := journal.Begin(dir, "20261217T160510-beef", conflicting, 1, journal.Origin{Kind: journal.KindApply}, journal.MaxStoredFile); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "b.txt", "edited by hand\n", 0o644)

	out, code := run(t, dir, lockedBatch, "apply")
	m := decode(t, out)
	rec, _ := m["recovered"].([]any)
	if code != 4 || firstCode(t, out) != "rollback_failed" || len(rec) != 1 || rec[0] != crashID {
		t.Errorf("exit %d, want rollback_failed with recovered [%s]: %s", code, crashID, out)
	}
}
