package journal

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spekGod/open-write/internal/ops"
)

func one(path string) []ops.Change {
	return []ops.Change{change(path, nil, s("x"), 0, 0o644)}
}

func begin(t *testing.T, root, id string, kind Kind, reverts string) *Entry {
	t.Helper()
	e, err := Begin(root, id, one("a.txt"), 1, Origin{Kind: kind, Reverts: reverts}, MaxStoredFile)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func ids(ms []Meta) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}

func TestBeginRecordsKindAndReverts(t *testing.T) {
	root := t.TempDir()
	begin(t, root, "20261217T160509-aaaa", "apply", "")
	begin(t, root, "20261217T160510-bbbb", "undo", "20261217T160509-aaaa")
	m, err := Load(root, "20261217T160510-bbbb")
	if err != nil {
		t.Fatal(err)
	}
	if m.Kind != "undo" || m.Reverts != "20261217T160509-aaaa" {
		t.Errorf("meta = %+v", m)
	}
}

// Ids written in the same second do not order reliably, so seq decides "newest".
func TestListOrdersBySeqNotByID(t *testing.T) {
	root := t.TempDir()
	begin(t, root, "20261217T160509-ffff", "apply", "")
	begin(t, root, "20261217T160509-0000", "apply", "")
	begin(t, root, "20261217T160509-8888", "apply", "")
	ms, err := List(root)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(ids(ms), " ")
	want := "20261217T160509-8888 20261217T160509-0000 20261217T160509-ffff"
	if got != want {
		t.Errorf("order = %s, want %s", got, want)
	}
	if ms[0].Seq != 3 || ms[2].Seq != 1 {
		t.Errorf("seqs = %d..%d, want 3..1", ms[0].Seq, ms[2].Seq)
	}
}

func TestListPutsEntriesWithoutSeqOldest(t *testing.T) {
	root := t.TempDir()
	begin(t, root, "20261217T160509-aaaa", "apply", "")
	begin(t, root, "20261217T160500-bbbb", "apply", "") // seq 2, but the older id
	// Strip seq from two entries to mimic a journal written before milestone 3.
	for _, id := range []string{"20261217T100000-0001", "20261217T100001-0002"} {
		begin(t, root, id, "apply", "")
		p := filepath.Join(root, ".open-write", "journal", id, "meta.json")
		var raw map[string]any
		b, _ := os.ReadFile(p)
		json.Unmarshal(b, &raw)
		delete(raw, "seq")
		b, _ = json.Marshal(raw)
		os.WriteFile(p, b, 0o600)
	}
	ms, err := List(root)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(ids(ms), " ")
	want := "20261217T160500-bbbb 20261217T160509-aaaa 20261217T100001-0002 20261217T100000-0001"
	if got != want {
		t.Errorf("order = %s, want %s", got, want)
	}
}

func TestListOfAWorkspaceWithoutAJournalIsEmpty(t *testing.T) {
	ms, err := List(t.TempDir())
	if err != nil || len(ms) != 0 {
		t.Errorf("List = %v, %v; want empty and no error", ms, err)
	}
}

func TestLoadUnknownIDIsNotFound(t *testing.T) {
	root := t.TempDir()
	begin(t, root, "20261217T160509-aaaa", "apply", "")
	for _, id := range []string{"20261217T160509-zzzz", "", "../journal", "a/b", ".."} {
		if _, err := Load(root, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Load(%q) err = %v, want ErrNotFound", id, err)
		}
	}
}

func TestStoredBeforeReturnsContentOrReportsNotStored(t *testing.T) {
	root := t.TempDir()
	big := strings.Repeat("y", MaxStoredFile+1)
	changes := []ops.Change{
		change("small.txt", s("hello"), s("bye"), 0o644, 0o644),
		change("big.txt", s(big), s("z"), 0o644, 0o644),
		change("new.txt", nil, s("n"), 0, 0o644),
	}
	if _, err := Begin(root, "20261217T160509-aaaa", changes, 3, Origin{Kind: KindApply}, MaxStoredFile); err != nil {
		t.Fatal(err)
	}
	m, err := Load(root, "20261217T160509-aaaa")
	if err != nil {
		t.Fatal(err)
	}
	data, ok, err := StoredBefore(root, m, m.Files[0])
	if err != nil || !ok || string(data) != "hello" {
		t.Errorf("small = %q %v %v", data, ok, err)
	}
	if _, ok, err := StoredBefore(root, m, m.Files[1]); err != nil || ok {
		t.Errorf("big: ok=%v err=%v, want not stored", ok, err)
	}
	if _, ok, err := StoredBefore(root, m, m.Files[2]); err != nil || ok {
		t.Errorf("created file: ok=%v err=%v, want not stored", ok, err)
	}
}

func state(t *testing.T, root, id string) (string, string) {
	t.Helper()
	m, err := Load(root, id)
	if err != nil {
		t.Fatal(err)
	}
	return string(m.State), m.RevertedBy
}

func applied(t *testing.T, root, id string, kind Kind, reverts string) {
	t.Helper()
	if err := begin(t, root, id, kind, reverts).SetState("applied"); err != nil {
		t.Fatal(err)
	}
}

// Spec section 12 state rules: reverting an entry flips the chain beneath it.
func TestMarkRevertedWalksTheChain(t *testing.T) {
	root := t.TempDir()
	const A, U1, U2, U3 = "20261217T160501-aaaa", "20261217T160502-0001", "20261217T160503-0002", "20261217T160504-0003"
	applied(t, root, A, "apply", "")
	check := func(step, a, u1, u2 string, aBy, u1By, u2By string) {
		t.Helper()
		for _, c := range []struct{ id, want, by string }{{A, a, aBy}, {U1, u1, u1By}, {U2, u2, u2By}} {
			if c.want == "" {
				continue
			}
			st, by := state(t, root, c.id)
			if st != c.want || by != c.by {
				t.Errorf("%s: %s = %s/%q, want %s/%q", step, c.id, st, by, c.want, c.by)
			}
		}
	}

	// undo: U1 reverts A
	applied(t, root, U1, "undo", A)
	if err := MarkReverted(root, A, U1); err != nil {
		t.Fatal(err)
	}
	check("undo", "reverted", "applied", "", U1, "", "")

	// redo: U2 reverts U1; A is applied again
	applied(t, root, U2, "undo", U1)
	if err := MarkReverted(root, U1, U2); err != nil {
		t.Fatal(err)
	}
	check("redo", "applied", "reverted", "applied", "", U2, "")

	// U3 reverts U2: U1 is applied again and A is reverted by U1 again
	applied(t, root, U3, "undo", U2)
	if err := MarkReverted(root, U2, U3); err != nil {
		t.Fatal(err)
	}
	check("undo again", "reverted", "applied", "reverted", U1, "", U3)
}

func TestMarkRevertedToleratesAPrunedTarget(t *testing.T) {
	root := t.TempDir()
	applied(t, root, "20261217T160502-0001", "undo", "20261217T160501-gone") // its target was pruned
	applied(t, root, "20261217T160503-0002", "undo", "20261217T160502-0001")
	if err := MarkReverted(root, "20261217T160502-0001", "20261217T160503-0002"); err != nil {
		t.Fatalf("a pruned target must not fail the revert: %v", err)
	}
	if st, by := state(t, root, "20261217T160502-0001"); st != "reverted" || by != "20261217T160503-0002" {
		t.Errorf("state = %s/%q", st, by)
	}
}

func TestMarkRevertedUnknownEntry(t *testing.T) {
	root := t.TempDir()
	if err := MarkReverted(root, "20261217T160501-none", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestListIgnoresStrayFilesAndEmptyDirectories(t *testing.T) {
	root := t.TempDir()
	begin(t, root, "20261217T160509-aaaa", "apply", "")
	jd := filepath.Join(root, ".open-write", "journal")
	os.WriteFile(filepath.Join(jd, ".DS_Store"), []byte("x"), 0o600)
	os.Mkdir(filepath.Join(jd, "empty"), 0o700)
	ms, err := List(root)
	if err != nil || len(ms) != 1 || ms[0].ID != "20261217T160509-aaaa" {
		t.Errorf("List = %v, %v; want only the real entry", ids(ms), err)
	}
}

func TestPruneKeepsTheNewestEntriesAndNeverAPendingOne(t *testing.T) {
	root := t.TempDir()
	// five entries, oldest first; the oldest stays pending (a crash nobody has healed yet)
	all := []string{"20261217T160501-0001", "20261217T160501-0002", "20261217T160501-0003", "20261217T160501-0004", "20261217T160501-0005"}
	for i, id := range all {
		e := begin(t, root, id, "apply", "")
		if i > 0 {
			e.SetState("applied")
		}
	}
	if err := Prune(root, 3); err != nil {
		t.Fatal(err)
	}
	ms, _ := List(root)
	// the newest three, plus the pending one that is older than the cut
	if got := strings.Join(ids(ms), " "); got != all[4]+" "+all[3]+" "+all[2]+" "+all[0] {
		t.Errorf("kept = %s", got)
	}
	if _, err := os.Stat(filepath.Join(root, ".open-write", "journal", all[1])); err == nil {
		t.Error("the pruned entry's directory must be gone")
	}
}

func TestPruneCountsUndoEntriesAndIsANoOpWhenUnderTheLimit(t *testing.T) {
	root := t.TempDir()
	applied(t, root, "20261217T160501-0001", "apply", "")
	applied(t, root, "20261217T160502-0002", "undo", "20261217T160501-0001")
	if err := Prune(root, 2); err != nil {
		t.Fatal(err)
	}
	if ms, _ := List(root); len(ms) != 2 {
		t.Errorf("%d entries, want both kept", len(ms))
	}
	if err := Prune(root, 1); err != nil {
		t.Fatal(err)
	}
	ms, _ := List(root)
	if len(ms) != 1 || ms[0].Kind != "undo" {
		t.Errorf("kept %v, want only the newest (the undo entry)", ids(ms))
	}
}

func TestPruneOfAWorkspaceWithoutAJournalIsFine(t *testing.T) {
	if err := Prune(t.TempDir(), 50); err != nil {
		t.Errorf("err = %v", err)
	}
}

func TestPruneRemovesADirectoryLeftWithoutMetaJSON(t *testing.T) {
	root := t.TempDir()
	applied(t, root, "20261217T160501-0001", "apply", "")
	junk := filepath.Join(root, ".open-write", "journal", "20261217T160500-junk")
	if err := os.MkdirAll(filepath.Join(junk, "before"), 0o755); err != nil { // a crash inside Begin
		t.Fatal(err)
	}
	if err := Prune(root, 50); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(junk); err == nil {
		t.Error("a journal directory without meta.json must be pruned")
	}
	if ms, _ := List(root); len(ms) != 1 {
		t.Errorf("%d entries, want the real one kept", len(ms))
	}
}
