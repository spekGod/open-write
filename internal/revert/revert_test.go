package revert

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spekGod/open-write/internal/apply"
	"github.com/spekGod/open-write/internal/batch"
	"github.com/spekGod/open-write/internal/config"
	"github.com/spekGod/open-write/internal/fsx"
	"github.com/spekGod/open-write/internal/hash"
	"github.com/spekGod/open-write/internal/journal"
	"github.com/spekGod/open-write/internal/ops"
	"github.com/spekGod/open-write/internal/result"
)

func jailOf(t *testing.T) fsx.Jail {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return fsx.Jail{Root: root, Policy: config.Default()}
}

func put(t *testing.T, j fsx.Jail, rel, content string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(j.Root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	os.Chmod(p, mode)
}

func read(t *testing.T, j fsx.Jail, rel string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(j.Root, rel))
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b), true
}

// applied runs a real batch through the real apply path and returns its journal id.
func applied(t *testing.T, j fsx.Jail, batchJSON string) string {
	t.Helper()
	b, errs := batch.Parse(strings.NewReader(batchJSON))
	if len(errs) > 0 {
		t.Fatalf("parse: %+v", errs)
	}
	cs, perrs := ops.Plan(b, j)
	if len(perrs) > 0 {
		t.Fatalf("plan: %+v", perrs)
	}
	id, eerrs, _ := apply.Execute(j, cs, len(b.Ops), time.Now())
	if len(eerrs) > 0 {
		t.Fatalf("execute: %+v", eerrs)
	}
	return id
}

func meta(t *testing.T, j fsx.Jail, id string) journal.Meta {
	t.Helper()
	m, err := journal.Load(j.Root, id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func codes(errs []result.Error) string {
	var c []string
	for _, e := range errs {
		c = append(c, string(e.Code)+":"+e.Path)
	}
	return strings.Join(c, " ")
}

func TestPlanOfAnOverwriteGoesBackToThePreviousContentAndMode(t *testing.T) {
	j := jailOf(t)
	put(t, j, "a.txt", "old\n", 0o640)
	id := applied(t, j, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n","mode":"0600"}]}`)
	cs, errs := Plan(j, meta(t, j, id), false)
	if len(errs) != 0 || len(cs.Changes) != 1 {
		t.Fatalf("errs=%+v changes=%d", errs, len(cs.Changes))
	}
	c := cs.Changes[0]
	if c.Path.Rel != "a.txt" || string(c.Before.Data) != "new\n" || !c.After.Exists || string(c.After.Data) != "old\n" || c.After.Mode != 0o640 {
		t.Errorf("change = %+v", c)
	}
	f := cs.Files[0]
	if f.Op != "overwrite" || f.Path != "a.txt" || f.Hash == nil || *f.Hash != hash.Short([]byte("old\n")) || f.Added != 1 || f.Removed != 1 {
		t.Errorf("file = %+v", f)
	}
}

func TestPlanOfACreateRemovesTheFile(t *testing.T) {
	j := jailOf(t)
	id := applied(t, j, `{"ops":[{"op":"create","path":"d/n.txt","content":"x\ny\n"}]}`)
	cs, errs := Plan(j, meta(t, j, id), false)
	if len(errs) != 0 || len(cs.Changes) != 1 || cs.Changes[0].After.Exists {
		t.Fatalf("errs=%+v cs=%+v", errs, cs)
	}
	if f := cs.Files[0]; f.Op != "remove" || f.Hash != nil || f.Removed != 2 || f.Added != 0 {
		t.Errorf("file = %+v", f)
	}
}

func TestPlanOfARemoveRestoresTheFileWithItsMode(t *testing.T) {
	j := jailOf(t)
	put(t, j, "gone.txt", "bye\n", 0o640)
	id := applied(t, j, `{"ops":[{"op":"remove","path":"gone.txt"}]}`)
	cs, errs := Plan(j, meta(t, j, id), false)
	if len(errs) != 0 || len(cs.Changes) != 1 {
		t.Fatalf("errs=%+v", errs)
	}
	c := cs.Changes[0]
	if c.Before.Exists || !c.After.Exists || string(c.After.Data) != "bye\n" || c.After.Mode != 0o640 {
		t.Errorf("change = %+v", c)
	}
	if f := cs.Files[0]; f.Op != "create" || f.Hash == nil || f.Added != 1 {
		t.Errorf("file = %+v", f)
	}
}

func TestModifiedSinceListsEveryChangedFileAndForceOverridesIt(t *testing.T) {
	j := jailOf(t)
	put(t, j, "a.txt", "a0\n", 0o644)
	put(t, j, "b.txt", "b0\n", 0o644)
	put(t, j, "c.txt", "c0\n", 0o644)
	id := applied(t, j, `{"ops":[
	  {"op":"overwrite","path":"a.txt","content":"a1\n"},
	  {"op":"overwrite","path":"b.txt","content":"b1\n"},
	  {"op":"overwrite","path":"c.txt","content":"c1\n"}]}`)
	put(t, j, "a.txt", "hand\n", 0o644)
	os.Remove(filepath.Join(j.Root, "c.txt"))
	_, errs := Plan(j, meta(t, j, id), false)
	if got := codes(errs); got != "modified_since:a.txt modified_since:c.txt" {
		t.Errorf("errs = %s", got)
	}
	cs, errs := Plan(j, meta(t, j, id), true)
	if len(errs) != 0 {
		t.Fatalf("force: %+v", errs)
	}
	if len(cs.Changes) != 3 {
		t.Errorf("force should plan all three files, got %d", len(cs.Changes))
	}
}

func TestNotRestorableIsReportedAndForceDoesNotOverrideIt(t *testing.T) {
	j := jailOf(t)
	put(t, j, "big.txt", strings.Repeat("b", journal.MaxStoredFile+1), 0o644)
	put(t, j, "small.txt", "s0\n", 0o644)
	id := applied(t, j, `{"ops":[
	  {"op":"overwrite","path":"small.txt","content":"s1\n"},
	  {"op":"overwrite","path":"big.txt","content":"tiny\n"}]}`)
	for _, force := range []bool{false, true} {
		_, errs := Plan(j, meta(t, j, id), force)
		if got := codes(errs); got != "not_restorable:big.txt" {
			t.Errorf("force=%v errs = %s", force, got)
		}
	}
}

func TestAFileAlreadyBackAtItsPreviousContentNeedsNoChangeUnderForce(t *testing.T) {
	j := jailOf(t)
	put(t, j, "a.txt", "old\n", 0o644)
	put(t, j, "b.txt", "b0\n", 0o644)
	id := applied(t, j, `{"ops":[
	  {"op":"overwrite","path":"a.txt","content":"new\n"},
	  {"op":"overwrite","path":"b.txt","content":"b1\n"}]}`)
	put(t, j, "a.txt", "old\n", 0o644) // restored by hand
	cs, errs := Plan(j, meta(t, j, id), true)
	if len(errs) != 0 || len(cs.Changes) != 1 || cs.Changes[0].Path.Rel != "b.txt" {
		t.Errorf("errs=%+v changes=%+v, want only b.txt", errs, cs.Changes)
	}
}

func TestAFileBackAtItsContentButWithAnotherModeStillGetsItsModeBack(t *testing.T) {
	j := jailOf(t)
	put(t, j, "a.txt", "old\n", 0o640)
	id := applied(t, j, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n"}]}`)
	put(t, j, "a.txt", "old\n", 0o600)
	cs, errs := Plan(j, meta(t, j, id), true)
	if len(errs) != 0 || len(cs.Changes) != 1 || cs.Changes[0].After.Mode != 0o640 {
		t.Errorf("errs=%+v cs=%+v", errs, cs.Changes)
	}
}

func TestPlanRefusesAPathThatNowPassesThroughASymlink(t *testing.T) {
	j := jailOf(t)
	outside := t.TempDir()
	put(t, j, "sub/a.txt", "old\n", 0o644)
	id := applied(t, j, `{"ops":[{"op":"overwrite","path":"sub/a.txt","content":"new\n"}]}`)
	os.RemoveAll(filepath.Join(j.Root, "sub"))
	os.WriteFile(filepath.Join(outside, "a.txt"), []byte("new\n"), 0o644)
	if err := os.Symlink(outside, filepath.Join(j.Root, "sub")); err != nil {
		t.Fatal(err)
	}
	_, errs := Plan(j, meta(t, j, id), true)
	if len(errs) != 1 || errs[0].Code != result.Symlink {
		t.Errorf("errs = %+v, want symlink", errs)
	}
}

func TestSelectWithNoIDPicksTheNewestAppliedApplyEntry(t *testing.T) {
	j := jailOf(t)
	first := applied(t, j, `{"ops":[{"op":"create","path":"one.txt","content":"1"}]}`)
	second := applied(t, j, `{"ops":[{"op":"create","path":"two.txt","content":"2"}]}`)
	m, e := Select(j.Root, "")
	if e != nil || m.ID != second {
		t.Fatalf("Select = %v %+v, want %s", m.ID, e, second)
	}
	// once the newest is reverted, the next call walks back to the first
	if err := journal.MarkReverted(j.Root, second, "x"); err != nil {
		t.Fatal(err)
	}
	m, e = Select(j.Root, "")
	if e != nil || m.ID != first {
		t.Errorf("after reverting %s: Select = %v %+v, want %s", second, m.ID, e, first)
	}
}

func TestSelectErrors(t *testing.T) {
	j := jailOf(t)
	if _, e := Select(j.Root, ""); e == nil || e.Code != result.JournalNotFound {
		t.Errorf("empty journal: %+v", e)
	}
	id := applied(t, j, `{"ops":[{"op":"create","path":"one.txt","content":"1"}]}`)
	if _, e := Select(j.Root, "20200101T000000-none"); e == nil || e.Code != result.JournalNotFound {
		t.Errorf("unknown id: %+v", e)
	}
	journal.MarkReverted(j.Root, id, "x")
	if _, e := Select(j.Root, id); e == nil || e.Code != result.AlreadyReverted {
		t.Errorf("reverted: %+v", e)
	}
	if _, e := Select(j.Root, ""); e == nil || e.Code != result.JournalNotFound {
		t.Errorf("nothing left to undo: %+v", e)
	}
}

func TestSelectRefusesEntriesThatNeverTookEffect(t *testing.T) {
	j := jailOf(t)
	ch := []ops.Change{{Path: fsx.Path{Rel: "a"}, After: ops.State{Exists: true, Data: []byte("x"), Mode: 0o644}}}
	for state, id := range map[journal.State]string{"pending": "20261217T160501-0001", "rolled_back": "20261217T160502-0002", "rollback_failed": "20261217T160503-0003"} {
		e, err := journal.Begin(j.Root, id, ch, 1, journal.Origin{Kind: journal.KindApply}, journal.MaxStoredFile)
		if err != nil {
			t.Fatal(err)
		}
		e.SetState(state)
		if _, se := Select(j.Root, id); se == nil || se.Code != result.InvalidField {
			t.Errorf("%s: %+v, want invalid_field", state, se)
		} else if !strings.Contains(se.Msg, string(state)) || strings.Contains(se.Msg, "no lasting effect") {
			// a rollback_failed batch restored what it could, so it did have a lasting effect
			t.Errorf("%s: msg %q must name the state and not claim the entry had no effect", state, se.Msg)
		}
	}
	if _, se := Select(j.Root, ""); se == nil || se.Code != result.JournalNotFound {
		t.Errorf("no id with only unusable entries: %+v", se)
	}
}

func TestARecordThatChangedNothingNeedsNoRevertAndIsNotChecked(t *testing.T) {
	j := jailOf(t)
	id := applied(t, j, `{"ops":[
	  {"op":"create","path":"tmp.txt","content":"x\n"},
	  {"op":"remove","path":"tmp.txt"},
	  {"op":"create","path":"keep.txt","content":"k\n"}]}`)
	put(t, j, "tmp.txt", "made later by someone\n", 0o644)
	cs, errs := Plan(j, meta(t, j, id), false)
	if len(errs) != 0 || len(cs.Changes) != 1 || cs.Changes[0].Path.Rel != "keep.txt" {
		t.Errorf("errs=%+v changes=%+v, want only keep.txt", errs, cs.Changes)
	}
}

func TestPlanRefusesAPathThatIsNowADirectory(t *testing.T) {
	j := jailOf(t)
	put(t, j, "a.txt", "old\n", 0o644)
	id := applied(t, j, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n"}]}`)
	os.Remove(filepath.Join(j.Root, "a.txt"))
	os.Mkdir(filepath.Join(j.Root, "a.txt"), 0o755)
	_, errs := Plan(j, meta(t, j, id), true)
	if len(errs) != 1 || errs[0].Code != result.NotAFile {
		t.Errorf("errs = %+v, want not_a_file", errs)
	}
}

func TestPlanRefusesAPathTheDenyListBlocksToday(t *testing.T) {
	j := jailOf(t)
	open := fsx.Jail{Root: j.Root} // a policy-free jail, as if the deny list were added later
	put(t, j, ".env", "old\n", 0o600)
	id := applied(t, open, `{"ops":[{"op":"overwrite","path":".env","content":"new\n"}]}`)
	_, errs := Plan(j, meta(t, j, id), true)
	if len(errs) != 1 || errs[0].Code != result.DeniedPath {
		t.Errorf("errs = %+v, want denied_path", errs)
	}
}

func TestSelectRedoReportsAnUnreadableTargetInsteadOfSkippingTheEntry(t *testing.T) {
	j := jailOf(t)
	put(t, j, "a.txt", "one\n", 0o644)
	id := applied(t, j, `{"ops":[{"op":"overwrite","path":"a.txt","content":"two\n"}]}`)
	// An applied undo entry whose target "stray" cannot be read: a plain file stands where the
	// target's directory should be, so loading it fails with something other than not-found.
	m := meta(t, j, id)
	m.ID, m.Kind, m.State, m.Seq, m.Reverts = "20260101T000000-aaaa", journal.KindUndo, journal.StateApplied, m.Seq+1, "stray"
	dir := filepath.Join(j.Root, ".open-write", "journal")
	if err := os.MkdirAll(filepath.Join(dir, m.ID), 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, m.ID, "meta.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stray"), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, e := SelectRedo(j.Root, ""); e == nil || e.Code != result.JournalError {
		t.Fatalf("SelectRedo = %+v, want a journal_error: an entry that cannot be read must not be skipped as if it were not a redo", e)
	}
}
