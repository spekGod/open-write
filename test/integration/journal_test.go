package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fileRecord struct {
	Path        string   `json:"path"`
	Op          string   `json:"op"`
	Existed     bool     `json:"existed"`
	PrevMode    uint32   `json:"prev_mode"`
	PrevHash    string   `json:"prev_hash"`
	NewHash     string   `json:"new_hash"`
	Before      string   `json:"before"`
	CreatedDirs []string `json:"created_dirs"`
}

type meta struct {
	ID    string       `json:"id"`
	Kind  string       `json:"kind"`
	State string       `json:"state"`
	Ops   int          `json:"ops"`
	Files []fileRecord `json:"files"`
}

func (w *workspace) journalDir(id string) string {
	return w.abs(filepath.Join(".open-write", "journal", id))
}

func (w *workspace) meta(id string) meta {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.journalDir(id), "meta.json"))
	if err != nil {
		w.t.Fatalf("journal entry %s: %v", id, err)
	}
	var m meta
	if err := json.Unmarshal(b, &m); err != nil {
		w.t.Fatal(err)
	}
	return m
}

// Spec 12: every successful apply writes an entry named by the id the result reports.
func TestJournalEntryForApply(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("x.txt", "old\n", 0o640)
	w.write("y.txt", "bye\n", 0o644)
	o := w.apply(create("a/b/c.txt", "new\n"), overwrite("x.txt", "newer\n"), remove("y.txt"))
	wantOK(t, o)
	id := *o.R.ID
	m := w.meta(id)
	if m.ID != id || m.Kind != "apply" || m.State != "applied" || m.Ops != 3 || len(m.Files) != 3 {
		t.Fatalf("meta = %+v", m)
	}
	byPath := map[string]fileRecord{}
	for _, f := range m.Files {
		byPath[f.Path] = f
	}
	c := byPath["a/b/c.txt"]
	if c.Op != "create" || c.Existed || c.NewHash != sha("new\n") || len(c.CreatedDirs) != 2 || c.CreatedDirs[0] != "a" || c.CreatedDirs[1] != "a/b" {
		t.Errorf("create record = %+v", c)
	}
	x := byPath["x.txt"]
	if x.Op != "overwrite" || !x.Existed || x.PrevMode != 0o640 || x.PrevHash != sha("old\n") || x.NewHash != sha("newer\n") {
		t.Errorf("overwrite record = %+v", x)
	}
	y := byPath["y.txt"]
	if y.Op != "remove" || !y.Existed || y.PrevHash != sha("bye\n") || y.NewHash != "" {
		t.Errorf("remove record = %+v", y)
	}
	// previous contents are stored so a later undo can restore them
	for _, f := range []fileRecord{x, y} {
		b, err := os.ReadFile(filepath.Join(w.journalDir(id), f.Before))
		if err != nil {
			t.Errorf("%s: before copy: %v", f.Path, err)
			continue
		}
		want := map[string]string{"x.txt": "old\n", "y.txt": "bye\n"}[f.Path]
		if string(b) != want {
			t.Errorf("%s: before copy = %q, want %q", f.Path, b, want)
		}
	}
	if c.Before != "" {
		t.Errorf("a created file has no before copy: %q", c.Before)
	}
}

// The journal holds file copies, so it is owner-only (user decision).
func TestJournalPermissions(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("x.txt", "secret-ish\n", 0o644)
	o := w.apply(overwrite("x.txt", "n\n"))
	wantOK(t, o)
	dir := w.journalDir(*o.R.ID)
	for _, d := range []string{".open-write", ".open-write/journal", filepath.Join(".open-write/journal", *o.R.ID), filepath.Join(".open-write/journal", *o.R.ID, "before")} {
		if m := w.mode(d); m != 0o700 {
			t.Errorf("%s mode = %v, want 0700", d, m)
		}
	}
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, want 0600", p, info.Mode().Perm())
		}
		return nil
	})
}

func TestJournalIDsAreUniquePerApply(t *testing.T) {
	w := newWorkspace(t, false)
	seen := map[string]bool{}
	for i := 0; i < 15; i++ {
		o := w.apply(create("f"+strings.Repeat("x", i)+".txt", "x\n"))
		wantOK(t, o)
		if seen[*o.R.ID] {
			t.Fatalf("id %s repeated", *o.R.ID)
		}
		seen[*o.R.ID] = true
		if w.meta(*o.R.ID).State != "applied" {
			t.Errorf("entry %s not applied", *o.R.ID)
		}
	}
	entries, _ := os.ReadDir(w.abs(".open-write/journal"))
	if len(entries) != 15 {
		t.Errorf("journal has %d entries, want 15", len(entries))
	}
}

// A batch with no net change (here: created, then removed) writes no journal entry (milestone 4).
func TestJournalNetNoChangeWritesNoEntry(t *testing.T) {
	w := newWorkspace(t, false)
	o := w.apply(create("t/x.txt", "x\n"), remove("t/x.txt"))
	wantOK(t, o)
	if o.R.ID != nil || len(o.R.Files) != 2 {
		t.Errorf("want no id and a file entry per op: %s", o.Raw)
	}
	if w.exists("t/x.txt") || w.exists(".open-write/journal") {
		t.Errorf("nothing should be written or journaled")
	}
}

// Spec 12: files over 5 MiB record only their hash.
func TestJournalLargeFileStoresOnlyHash(t *testing.T) {
	w := newWorkspace(t, false)
	big := strings.Repeat("x", 5*1024*1024+1)
	w.write("big.txt", big, 0o644)
	o := w.apply(overwrite("big.txt", "small\n"))
	wantOK(t, o)
	f := w.meta(*o.R.ID).Files[0]
	if f.Before != "" || f.PrevHash != sha(big) {
		t.Errorf("record = %+v", f)
	}
	// exactly 5 MiB is still stored
	w.write("edge.txt", strings.Repeat("y", 5*1024*1024), 0o644)
	o = w.apply(overwrite("edge.txt", "small\n"))
	wantOK(t, o)
	if f := w.meta(*o.R.ID).Files[0]; f.Before == "" {
		t.Errorf("a 5 MiB file is stored in full: %+v", f)
	}
}

// Spec 12: .open-write/ is added to .gitignore in a git repository, once.
func TestGitignoreInGitRepo(t *testing.T) {
	w := newWorkspace(t, true)
	for i := 0; i < 3; i++ {
		wantOK(t, w.apply(create("f"+string(rune('a'+i))+".txt", "x\n")))
	}
	if got := w.mustRead(".gitignore"); got != ".open-write/\n" {
		t.Errorf(".gitignore = %q, want one entry", got)
	}
}

func TestGitignoreAppendsToExistingFile(t *testing.T) {
	w := newWorkspace(t, true)
	w.write(".gitignore", "node_modules/\n*.log", 0o600) // no trailing newline, custom mode
	wantOK(t, w.apply(create("a.txt", "x\n")))
	if got := w.mustRead(".gitignore"); got != "node_modules/\n*.log\n.open-write/\n" {
		t.Errorf(".gitignore = %q", got)
	}
	if w.mode(".gitignore") != 0o600 {
		t.Errorf(".gitignore mode = %v, want kept", w.mode(".gitignore"))
	}
	wantOK(t, w.apply(create("b.txt", "x\n")))
	if strings.Count(w.mustRead(".gitignore"), ".open-write") != 1 {
		t.Errorf("entry added twice: %q", w.mustRead(".gitignore"))
	}
}

func TestGitignoreAlreadyListed(t *testing.T) {
	for _, existing := range []string{".open-write/\n", ".open-write\n", "a\n.open-write/\nb\n"} {
		w := newWorkspace(t, true)
		w.write(".gitignore", existing, 0o644)
		wantOK(t, w.apply(create("a.txt", "x\n")))
		if got := w.mustRead(".gitignore"); got != existing {
			t.Errorf("%q was changed to %q", existing, got)
		}
	}
}

// Review Focus 5: outside a git repository no .gitignore appears.
func TestNoGitignoreOutsideGit(t *testing.T) {
	w := newWorkspace(t, false)
	wantOK(t, w.apply(create("a.txt", "x\n")))
	if w.exists(".gitignore") {
		t.Errorf(".gitignore must not be created outside a git repository")
	}
	if !w.exists(".open-write/journal") {
		t.Errorf("the journal is always on, git or not")
	}
}

func TestGitignoreWithGitFile(t *testing.T) {
	w := newWorkspace(t, false)
	w.write(".git", "gitdir: /elsewhere\n", 0o644)
	wantOK(t, w.apply(create("a.txt", "x\n")))
	if w.mustRead(".gitignore") != ".open-write/\n" {
		t.Errorf(".gitignore = %q", w.mustRead(".gitignore"))
	}
}

// Nothing is journaled for a failed validation or a policy refusal.
func TestFailuresLeaveNoJournal(t *testing.T) {
	w := newWorkspace(t, true)
	wantFail(t, w.apply(remove("missing.txt")), 1, "not_found")
	wantFail(t, w.apply(create(".env", "x")), 3, "denied_path")
	if o := w.run("junk", "apply"); o.Code != 2 {
		t.Fatalf("exit %d", o.Code)
	}
	if w.exists(".open-write") || w.exists(".gitignore") {
		t.Errorf("failed batches leave no trace: %v", w.snapshot())
	}
}

// The journal's own directory is never touched by an apply, even by a batch that lists it.
func TestJournalNotWritableThroughApply(t *testing.T) {
	w := newWorkspace(t, false)
	o := w.apply(create("ok.txt", "x\n"))
	wantOK(t, o)
	id := *o.R.ID
	before := w.mustRead(".open-write/journal/" + id + "/meta.json")
	wantFail(t, w.apply(overwrite(".open-write/journal/"+id+"/meta.json", "{}")), 3, "denied_path")
	if w.mustRead(".open-write/journal/"+id+"/meta.json") != before {
		t.Errorf("journal entry was modified")
	}
}
