package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spekGod/open-write/internal/hash"
	"github.com/spekGod/open-write/internal/journal"
)

func listEntries(t *testing.T, dir string, args ...string) []map[string]any {
	t.Helper()
	out, code := run(t, dir, "", append([]string{"journal"}, args...)...)
	m := decode(t, out)
	if code != 0 || m["ok"] != true || m["root"] != dir {
		t.Fatalf("exit %d: %s", code, out)
	}
	var es []map[string]any
	for _, e := range m["entries"].([]any) {
		es = append(es, e.(map[string]any))
	}
	return es
}

func TestJournalOfAFreshWorkspaceIsAnEmptyListAndWritesNothing(t *testing.T) {
	dir := repo(t)
	out, code := run(t, dir, "", "journal")
	if code != 0 || !strings.Contains(out, `"entries":[]`) {
		t.Fatalf("exit %d: %s", code, out)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".open-write")); err == nil {
		t.Error("journal is read-only: it must not create .open-write")
	}
}

func TestJournalListsNewestFirstWithKindStateAndLinks(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "a0\n", 0o644)
	first := applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"a1\n"},{"op":"create","path":"b.txt","content":"b\n"}]}`)
	second := applyOK(t, dir, `{"ops":[{"op":"create","path":"c.txt","content":"c\n"}]}`)
	u := undoOK(t, dir) // reverts second

	es := listEntries(t, dir)
	if len(es) != 3 || es[0]["id"] != u || es[1]["id"] != second || es[2]["id"] != first {
		t.Fatalf("order = %v", es)
	}
	if e := es[0]; e["kind"] != "undo" || e["state"] != "applied" || e["reverts"] != second || e["files"] != float64(1) || e["ops"] != float64(1) {
		t.Errorf("undo entry = %v", e)
	}
	if e := es[1]; e["kind"] != "apply" || e["state"] != "reverted" || e["reverted_by"] != u {
		t.Errorf("reverted entry = %v", e)
	}
	if e := es[2]; e["state"] != "applied" || e["ops"] != float64(2) || e["files"] != float64(2) {
		t.Errorf("first entry = %v", e)
	}
	if _, has := es[2]["reverts"]; has {
		t.Errorf("reverts must be absent when empty: %v", es[2])
	}
	if _, err := time.Parse(time.RFC3339, es[2]["created"].(string)); err != nil {
		t.Errorf("created = %v", es[2]["created"])
	}
}

func TestJournalDetailShowsEachFileWithItsHashes(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "old\n", 0o644)
	write(t, dir, "gone.txt", "bye\n", 0o644)
	id := applyOK(t, dir, `{"ops":[
	  {"op":"overwrite","path":"a.txt","content":"new\n"},
	  {"op":"create","path":"n.txt","content":"fresh\n"},
	  {"op":"remove","path":"gone.txt"}]}`)

	out, code := run(t, dir, "", "journal", id)
	m := decode(t, out)
	if code != 0 || m["ok"] != true {
		t.Fatalf("exit %d: %s", code, out)
	}
	e := m["entry"].(map[string]any)
	if e["id"] != id || e["kind"] != "apply" || e["state"] != "applied" || e["ops"] != float64(3) {
		t.Errorf("entry = %v", e)
	}
	files := map[string]map[string]any{}
	for _, f := range e["files"].([]any) {
		fm := f.(map[string]any)
		files[fm["path"].(string)] = fm
	}
	if len(files) != 3 {
		t.Fatalf("files = %v", e["files"])
	}
	a := files["a.txt"]
	if a["op"] != "overwrite" || a["prev_hash"] != hash.Short([]byte("old\n")) || a["new_hash"] != hash.Short([]byte("new\n")) || a["restorable"] != true {
		t.Errorf("a.txt = %v", a)
	}
	n := files["n.txt"]
	if n["op"] != "create" || n["new_hash"] != hash.Short([]byte("fresh\n")) || n["restorable"] != true {
		t.Errorf("n.txt = %v", n)
	}
	if _, has := n["prev_hash"]; has {
		t.Errorf("a created file has no prev_hash: %v", n)
	}
	g := files["gone.txt"]
	if g["op"] != "remove" || g["prev_hash"] != hash.Short([]byte("bye\n")) {
		t.Errorf("gone.txt = %v", g)
	}
	if _, has := g["new_hash"]; has {
		t.Errorf("a removed file has no new_hash: %v", g)
	}
}

func TestJournalFullGivesTheWholeHash(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "old\n", 0o644)
	id := applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new\n"}]}`)
	out, _ := run(t, dir, "", "journal", id, "--full")
	f := decode(t, out)["entry"].(map[string]any)["files"].([]any)[0].(map[string]any)
	if f["prev_hash"] != hash.Full([]byte("old\n")) || f["new_hash"] != hash.Full([]byte("new\n")) || len(f["new_hash"].(string)) != 64 {
		t.Errorf("file = %v", f)
	}
}

func TestJournalMarksAFileThatCannotBeRestored(t *testing.T) {
	dir := repo(t)
	write(t, dir, "big.txt", strings.Repeat("b", journal.MaxStoredFile+1), 0o644)
	id := applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"big.txt","content":"tiny\n"}]}`)
	out, _ := run(t, dir, "", "journal", id)
	f := decode(t, out)["entry"].(map[string]any)["files"].([]any)[0].(map[string]any)
	if f["restorable"] != false {
		t.Errorf("file = %v, a hash-only file is not restorable", f)
	}
}

func TestJournalUnknownIDAndTooManyIDs(t *testing.T) {
	dir := repo(t)
	if out, code := run(t, dir, "", "journal", "20200101T000000-none"); code != 1 || firstCode(t, out) != "journal_not_found" {
		t.Errorf("unknown: exit %d: %s", code, out)
	}
	if out, code := run(t, dir, "", "journal", "a", "b"); code != 2 || firstCode(t, out) != "invalid_field" {
		t.Errorf("two ids: exit %d: %s", code, out)
	}
}

func TestJournalShowsAPendingEntryAndNeverHealsOrLocks(t *testing.T) {
	dir := crashedRepo(t)
	heldLock(t, dir)
	start := time.Now()
	es := listEntries(t, dir)
	if len(es) != 1 || es[0]["id"] != crashID || es[0]["state"] != "pending" {
		t.Errorf("entries = %v", es)
	}
	out, code := run(t, dir, "", "journal", crashID)
	if code != 0 {
		t.Errorf("detail exit %d: %s", code, out)
	}
	if d := time.Since(start); d > 150*time.Millisecond {
		t.Errorf("took %v: journal must not wait for the lock", d)
	}
	if st := entryState(t, dir); st != "pending" {
		t.Errorf("state = %s: journal never heals", st)
	}
}

func TestACorruptEntryFailsWritersAndTheJournalCommandLoudly(t *testing.T) {
	dir := repo(t)
	id := applyOK(t, dir, lockedBatch)
	meta := filepath.Join(dir, ".open-write", "journal", id, "meta.json")
	if err := os.WriteFile(meta, []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		stdin string
		args  []string
	}{{lockedBatch, []string{"apply"}}, {"", []string{"undo"}}, {"", []string{"journal"}}} {
		out, code := run(t, dir, c.stdin, c.args...)
		if code != 4 || firstCode(t, out) != "journal_error" {
			t.Errorf("%v: exit %d, want 4 journal_error: %s", c.args, code, out)
		}
	}
}
