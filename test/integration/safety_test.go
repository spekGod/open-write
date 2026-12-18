package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type journalOut struct {
	OK      bool `json:"ok"`
	Entries []struct {
		ID         string `json:"id"`
		Kind       string `json:"kind"`
		State      string `json:"state"`
		Reverts    string `json:"reverts"`
		RevertedBy string `json:"reverted_by"`
		Files      int    `json:"files"`
	} `json:"entries"`
	Entry struct {
		ID    string `json:"id"`
		Files []struct {
			Path       string `json:"path"`
			Op         string `json:"op"`
			PrevHash   string `json:"prev_hash"`
			NewHash    string `json:"new_hash"`
			Restorable bool   `json:"restorable"`
		} `json:"files"`
	} `json:"entry"`
}

func (w *workspace) journal(args ...string) journalOut {
	w.t.Helper()
	o := w.run("", append([]string{"journal"}, args...)...)
	wantOK(w.t, o)
	var j journalOut
	if err := json.Unmarshal([]byte(o.Raw), &j); err != nil {
		w.t.Fatal(err)
	}
	return j
}

// modes lists the permission bits of every regular file outside .open-write and .git.
func (w *workspace) modes() map[string]os.FileMode {
	w.t.Helper()
	out := map[string]os.FileMode{}
	filepath.Walk(w.dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(w.dir, p)
		if info.IsDir() && (rel == ".open-write" || rel == ".git") {
			return filepath.SkipDir
		}
		if info.Mode().IsRegular() {
			out[filepath.ToSlash(rel)] = info.Mode().Perm()
		}
		return nil
	})
	return out
}

func sameModes(t *testing.T, a, b map[string]os.FileMode) {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("different files: %v vs %v", a, b)
	}
	for k, m := range a {
		if b[k] != m {
			t.Errorf("%s mode %v, want %v", k, b[k], m)
		}
	}
}

const mixedBatch = `{"ops":[
 {"op":"create","path":"new/deep/created.txt","content":"fresh\n"},
 {"op":"replace","path":"src/app.conf","old":"debug=false","new":"debug=true"},
 {"op":"overwrite","path":"src/keep.sh","content":"#!/bin/sh\necho changed\n","mode":"0644"},
 {"op":"remove","path":"old/gone.txt"}]}`

func mixedWorkspace(t *testing.T) *workspace {
	w := newWorkspace(t, true)
	w.write("src/app.conf", "name=app\ndebug=false\nport=80\n", 0o640)
	w.write("src/keep.sh", "#!/bin/sh\necho hi\n", 0o755)
	w.write("old/gone.txt", "bye\n", 0o600)
	w.write("untouched.txt", "same\n", 0o644)
	w.write(".gitignore", ".open-write/\n", 0o644) // open-write adds this line itself; undo keeps it
	return w
}

func TestUndoPutsEveryByteAndModeBackAndRedoReappliesIt(t *testing.T) {
	w := mixedWorkspace(t)
	start, startModes := w.snapshot(), w.modes()
	wantOK(t, w.run(mixedBatch, "apply"))
	after, afterModes := w.snapshot(), w.modes()
	if after["src/app.conf"] != "name=app\ndebug=true\nport=80\n" || w.exists("old/gone.txt") || !w.exists("new/deep/created.txt") {
		t.Fatalf("the batch did not apply as expected: %v", keys(after))
	}

	o := w.run("", "undo")
	wantOK(t, o)
	sameSnapshot(t, start, w.snapshot())
	sameModes(t, startModes, w.modes())
	if w.exists("new") {
		t.Error("the directories the batch created must be removed")
	}

	wantOK(t, w.run("", "redo"))
	sameSnapshot(t, after, w.snapshot())
	sameModes(t, afterModes, w.modes())

	wantOK(t, w.run("", "undo"))
	sameSnapshot(t, start, w.snapshot())
	sameModes(t, startModes, w.modes())
}

func TestRepeatedUndoWalksBackThroughBatchesWrittenInTheSameSecond(t *testing.T) {
	w := newWorkspace(t, true)
	w.write(".gitignore", ".open-write/\n", 0o644)
	snaps := []map[string]string{w.snapshot()}
	for i := 1; i <= 3; i++ {
		wantOK(t, w.apply(create(fmt.Sprintf("f%d.txt", i), fmt.Sprintf("v%d\n", i))))
		snaps = append(snaps, w.snapshot())
	}
	for i := 2; i >= 0; i-- {
		wantOK(t, w.run("", "undo"))
		sameSnapshot(t, snaps[i], w.snapshot())
	}
	wantFail(t, w.run("", "undo"), 1, "journal_not_found")
}

func TestUndoRefusesAFileEditedAfterTheBatchUnlessForced(t *testing.T) {
	w := mixedWorkspace(t)
	wantOK(t, w.run(mixedBatch, "apply"))
	w.write("src/app.conf", "edited by someone\n", 0o640)
	frozen := w.snapshot()
	wantFail(t, w.run("", "undo"), 1, "modified_since")
	sameSnapshot(t, frozen, w.snapshot())
	wantOK(t, w.run("", "undo", "--force"))
	if got := w.mustRead("src/app.conf"); got != "name=app\ndebug=false\nport=80\n" {
		t.Errorf("app.conf = %q", got)
	}
}

func TestUndoDryRunPreviewsTheRestoreWithoutWritingIt(t *testing.T) {
	w := newWorkspace(t, true)
	w.write("a.txt", "old\n", 0o644)
	wantOK(t, w.apply(overwrite("a.txt", "new\n")))
	frozen := w.snapshot()
	n := len(w.journal().Entries)
	o := w.run("", "undo", "--dry-run")
	wantOK(t, o)
	if !o.R.DryRun || o.R.ID != nil || len(o.R.Files) != 1 || !strings.Contains(o.R.Files[0].Diff, "-new\n+old\n") {
		t.Errorf("dry run result: %s", o.Raw)
	}
	sameSnapshot(t, frozen, w.snapshot())
	if len(w.journal().Entries) != n {
		t.Error("a dry run must not journal")
	}
}

// A hand-made pending entry stands for a batch killed after writing a.txt and creating d/b.txt.
func TestACrashedBatchIsHealedByTheNextApply(t *testing.T) {
	w := newWorkspace(t, true)
	const id = "20261217T120000-dead"
	w.write("a.txt", "new\n", 0o644) // the batch's own write
	w.write("d/b.txt", "made\n", 0o644)
	w.write("c.txt", "untouched by the crash\n", 0o644)
	w.write(".open-write/journal/"+id+"/before/0", "old\n", 0o600)
	meta := fmt.Sprintf(`{"id":%q,"kind":"apply","state":"pending","created":"2026-12-17T12:00:00Z","ops":3,"seq":1,"files":[
	 {"path":"a.txt","op":"overwrite","existed":true,"prev_mode":420,"prev_hash":%q,"new_hash":%q,"before":"before/0"},
	 {"path":"d/b.txt","op":"create","existed":false,"prev_mode":0,"new_hash":%q,"created_dirs":["d"]}]}`,
		id, sha("old\n"), sha("new\n"), sha("made\n"))
	w.write(".open-write/journal/"+id+"/meta.json", meta, 0o600)

	// readers leave it pending
	wantOK(t, w.run("", "hash", "a.txt"))
	wantOK(t, w.run(batch(create("x.txt", "x")), "apply", "--dry-run"))
	if got := w.journal().Entries[0].State; got != "pending" {
		t.Fatalf("state = %s, readers must not heal", got)
	}

	var res struct {
		Recovered []string `json:"recovered"`
	}
	o := w.run(batch(create("n.txt", "n\n")), "apply")
	wantOK(t, o)
	json.Unmarshal([]byte(o.Raw), &res)
	if len(res.Recovered) != 1 || res.Recovered[0] != id {
		t.Errorf("recovered = %v", res.Recovered)
	}
	if w.mustRead("a.txt") != "old\n" || w.exists("d") || w.mustRead("c.txt") != "untouched by the crash\n" || w.mustRead("n.txt") != "n\n" {
		t.Errorf("tree after healing: %v", keys(w.snapshot()))
	}
	if got := w.journal("--full").Entries; got[len(got)-1].State != "rolled_back" {
		t.Errorf("crashed entry state = %s", got[len(got)-1].State)
	}
}

func TestACrashedBatchWithNewerWorkBlocksOneApplyAndKeepsTheWork(t *testing.T) {
	w := newWorkspace(t, true)
	const id = "20261217T120000-beef"
	w.write("a.txt", "someone edited this later\n", 0o644)
	w.write(".open-write/journal/"+id+"/before/0", "old\n", 0o600)
	meta := fmt.Sprintf(`{"id":%q,"kind":"apply","state":"pending","created":"2026-12-17T12:00:00Z","ops":1,"seq":1,"files":[
	 {"path":"a.txt","op":"overwrite","existed":true,"prev_mode":420,"prev_hash":%q,"new_hash":%q,"before":"before/0"}]}`,
		id, sha("old\n"), sha("new\n"))
	w.write(".open-write/journal/"+id+"/meta.json", meta, 0o600)

	o := w.run(batch(create("n.txt", "n\n")), "apply")
	wantFail(t, o, 4, "rollback_failed")
	if w.exists("n.txt") || w.mustRead("a.txt") != "someone edited this later\n" {
		t.Error("the batch must not run, and newer work must survive")
	}
	wantOK(t, w.run(batch(create("n.txt", "n\n")), "apply"))
}

func TestJournalReflectsUndoAndRedoHistory(t *testing.T) {
	w := newWorkspace(t, true)
	wantOK(t, w.apply(create("one.txt", "1")))
	wantOK(t, w.apply(create("two.txt", "2")))
	wantOK(t, w.run("", "undo"))
	wantOK(t, w.run("", "redo"))
	es := w.journal().Entries
	if len(es) != 4 {
		t.Fatalf("%d entries", len(es))
	}
	// newest first: redo, undo, second apply, first apply
	want := []struct{ kind, state string }{{"undo", "applied"}, {"undo", "reverted"}, {"apply", "applied"}, {"apply", "applied"}}
	for i, e := range es {
		if e.Kind != want[i].kind || e.State != want[i].state {
			t.Errorf("entry %d = %s/%s, want %s/%s", i, e.Kind, e.State, want[i].kind, want[i].state)
		}
	}
	if es[0].Reverts != es[1].ID || es[1].RevertedBy != es[0].ID || es[1].Reverts != es[2].ID {
		t.Errorf("links wrong: %+v", es)
	}
	d := w.journal(es[3].ID).Entry
	if d.ID != es[3].ID || len(d.Files) != 1 || d.Files[0].Op != "create" || d.Files[0].NewHash != short("1") || d.Files[0].PrevHash != "" {
		t.Errorf("detail = %+v", d)
	}
}

func TestSixtyAppliesLeaveFiftyEntriesAndUndoStillWorks(t *testing.T) {
	w := newWorkspace(t, true)
	for i := 0; i < 60; i++ {
		wantOK(t, w.apply(create(fmt.Sprintf("f%02d.txt", i), "x")))
	}
	es := w.journal().Entries
	if len(es) != 50 {
		t.Fatalf("%d entries, want 50", len(es))
	}
	dirs, _ := os.ReadDir(w.abs(".open-write/journal"))
	if len(dirs) != 50 {
		t.Errorf("%d journal directories on disk, want 50", len(dirs))
	}
	wantOK(t, w.run("", "undo"))
	if w.exists("f59.txt") || !w.exists("f58.txt") {
		t.Error("undo should remove only the newest batch's file")
	}
}

func TestConcurrentWritersLeaveAJournalThatUndoesCleanly(t *testing.T) {
	w := newWorkspace(t, true)
	const n = 5
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			wantOK(t, w.run(batch(create(fmt.Sprintf("c%d.txt", i), "x")), "apply"))
		}(i)
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, e := range w.journal().Entries {
		seen[e.ID] = true
	}
	if len(seen) != n {
		t.Fatalf("%d distinct entries, want %d", len(seen), n)
	}
	for i := 0; i < n; i++ {
		wantOK(t, w.run("", "undo"))
	}
	for i := 0; i < n; i++ {
		if w.exists(fmt.Sprintf("c%d.txt", i)) {
			t.Errorf("c%d.txt survived its undo", i)
		}
	}
}
