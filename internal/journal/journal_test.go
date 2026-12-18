package journal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/spekGod/open-write/internal/fsx"
	"github.com/spekGod/open-write/internal/hash"
	"github.com/spekGod/open-write/internal/ops"
)

func change(rel string, before, after *string, beforeMode, afterMode os.FileMode) ops.Change {
	c := ops.Change{Path: fsx.Path{Rel: rel}}
	if before != nil {
		c.Before = ops.State{Exists: true, Data: []byte(*before), Mode: beforeMode}
	}
	if after != nil {
		c.After = ops.State{Exists: true, Data: []byte(*after), Mode: afterMode}
	}
	return c
}

func s(v string) *string { return &v }

func readMeta(t *testing.T, root, id string) Meta {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, ".open-write", "journal", id, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m Meta
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func perm(t *testing.T, p string) os.FileMode {
	t.Helper()
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// Spec 12 / plan Task 9: Begin writes a pending entry with each touched file's previous content,
// mode and hashes. Journal directories are 0700 and files 0600 (user decision).
func TestBeginWritesPendingEntry(t *testing.T) {
	root := t.TempDir()
	id := "20261217T160509-abcd"
	changes := []ops.Change{
		change("old.txt", s("old"), s("newer"), 0o644, 0o644),
		change("new.txt", nil, s("x"), 0, 0o600),
		change("gone.txt", s("bye"), nil, 0o640, 0),
	}
	e, err := Begin(root, id, changes, 3, Origin{Kind: KindApply}, MaxStoredFile)
	if err != nil {
		t.Fatal(err)
	}
	m := readMeta(t, root, id)
	if m.ID != id || m.Kind != "apply" || m.State != "pending" || m.Ops != 3 {
		t.Errorf("meta = %+v", m)
	}
	if _, err := time.Parse(time.RFC3339, m.Created); err != nil {
		t.Errorf("created %q: %v", m.Created, err)
	}
	if len(m.Files) != 3 {
		t.Fatalf("files = %+v", m.Files)
	}
	f0, f1, f2 := m.Files[0], m.Files[1], m.Files[2]
	if f0.Path != "old.txt" || !f0.Existed || f0.PrevMode != 0o644 || f0.PrevHash != hash.Full([]byte("old")) ||
		f0.NewHash != hash.Full([]byte("newer")) || f0.Before != "before/0" {
		t.Errorf("file 0 = %+v", f0)
	}
	if f1.Existed || f1.PrevHash != "" || f1.NewHash != hash.Full([]byte("x")) || f1.Before != "" {
		t.Errorf("file 1 = %+v", f1)
	}
	if !f2.Existed || f2.NewHash != "" || f2.PrevMode != 0o640 || f2.Before != "before/2" {
		t.Errorf("file 2 = %+v", f2)
	}
	dir := filepath.Join(root, ".open-write", "journal", id)
	for rel, want := range map[string]string{"before/0": "old", "before/2": "bye"} {
		got, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", rel, got, err, want)
		}
	}
	for p, want := range map[string]os.FileMode{
		filepath.Join(root, ".open-write"): 0o700, dir: 0o700, filepath.Join(dir, "before"): 0o700,
		filepath.Join(dir, "meta.json"): 0o600, filepath.Join(dir, "before", "0"): 0o600,
	} {
		if got := perm(t, p); got != want {
			t.Errorf("%s mode = %v, want %v", p, got, want)
		}
	}
	if e.Meta().State != "pending" {
		t.Errorf("Entry.Meta() = %+v", e.Meta())
	}
}

// State changes and created directories are persisted. Directories arrive absolute (as
// fsx.MkdirParents returns them) and are stored root-relative with "/" separators.
func TestSetStateAndCreatedDirsPersist(t *testing.T) {
	root := t.TempDir()
	id := "20261217T160509-0002"
	e, err := Begin(root, id, []ops.Change{change("a/b/new.txt", nil, s("x"), 0, 0o644)}, 1, Origin{Kind: KindApply}, MaxStoredFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetCreatedDirs(0, []string{filepath.Join(root, "a"), filepath.Join(root, "a", "b")}); err != nil {
		t.Fatal(err)
	}
	if err := e.SetState("applied"); err != nil {
		t.Fatal(err)
	}
	m := readMeta(t, root, id)
	if m.State != "applied" {
		t.Errorf("state = %q", m.State)
	}
	if got := m.Files[0].CreatedDirs; len(got) != 2 || got[0] != "a" || got[1] != "a/b" {
		t.Errorf("created dirs = %v", got)
	}
	if e.Meta().State != "applied" {
		t.Errorf("in-memory meta = %+v", e.Meta())
	}
	if got := perm(t, filepath.Join(root, ".open-write", "journal", id, "meta.json")); got != 0o600 {
		t.Errorf("meta.json mode after rewrite = %v", got)
	}
}

// Plan Review Focus 5: outside a git repository no .gitignore is created.
func TestGitignoreNotCreatedOutsideGitRepo(t *testing.T) {
	root := t.TempDir()
	if _, err := Begin(root, "20261217T160509-0003", []ops.Change{change("a.txt", nil, s("x"), 0, 0o644)}, 1, Origin{Kind: KindApply}, MaxStoredFile); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, ".gitignore")); !os.IsNotExist(err) {
		t.Fatalf(".gitignore must not be created outside a git repo: %v", err)
	}
	if err := EnsureGitignore(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, ".gitignore")); !os.IsNotExist(err) {
		t.Fatalf(".gitignore must not be created by EnsureGitignore either: %v", err)
	}
}

// Spec 12: in a git repository `.open-write/` is added to .gitignore, once.
func TestGitignoreAddedOnceInGitRepo(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"20261217T160509-0004", "20261217T160509-0005"} {
		if _, err := Begin(root, id, []ops.Change{change("a.txt", nil, s("x"), 0, 0o644)}, 1, Origin{Kind: KindApply}, MaxStoredFile); err != nil {
			t.Fatalf("Begin %d: %v", i, err)
		}
	}
	got, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil || string(got) != ".open-write/\n" {
		t.Fatalf(".gitignore = %q, %v", got, err)
	}
	if mode := perm(t, filepath.Join(root, ".gitignore")); mode != 0o644 {
		t.Errorf("new .gitignore mode = %v, want 0644", mode)
	}
}

// An existing .gitignore keeps its content and mode; a missing final newline is added before the
// new line; an existing .open-write entry (with or without slash) means no change; a .git file
// (worktree or submodule) counts as a repository.
func TestGitignoreExistingFile(t *testing.T) {
	cases := []struct {
		name, existing, want string
	}{
		{"no trailing newline", "bin", "bin\n.open-write/\n"},
		{"trailing newline", "bin\n", "bin\n.open-write/\n"},
		{"already ignored with slash", "bin\n.open-write/\n", "bin\n.open-write/\n"},
		{"already ignored without slash", ".open-write\nbin\n", ".open-write\nbin\n"},
		{"empty file", "", ".open-write/\n"},
	}
	for _, c := range cases {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: elsewhere"), 0o644); err != nil {
			t.Fatal(err)
		}
		gi := filepath.Join(root, ".gitignore")
		if err := os.WriteFile(gi, []byte(c.existing), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := EnsureGitignore(root); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got, _ := os.ReadFile(gi)
		if string(got) != c.want {
			t.Errorf("%s: .gitignore = %q, want %q", c.name, got, c.want)
		}
		if mode := perm(t, gi); mode != 0o600 {
			t.Errorf("%s: mode changed to %v", c.name, mode)
		}
	}
}

// Spec 12: files over 5 MiB store only their hash.
func TestBeginSkipsLargeBefore(t *testing.T) {
	if MaxStoredFile != 5242880 {
		t.Fatalf("MaxStoredFile = %d, want 5242880", MaxStoredFile)
	}
	root := t.TempDir()
	big, atLimit := strings.Repeat("a", MaxStoredFile+1), strings.Repeat("b", MaxStoredFile)
	changes := []ops.Change{
		change("big.txt", &big, s("small"), 0o644, 0o644),
		change("limit.txt", &atLimit, s("small"), 0o644, 0o644),
	}
	if _, err := Begin(root, "20261217T160509-0001", changes, 2, Origin{Kind: KindApply}, MaxStoredFile); err != nil {
		t.Fatal(err)
	}
	m := readMeta(t, root, "20261217T160509-0001")
	if m.Files[0].Before != "" || m.Files[0].PrevHash != hash.Full([]byte(big)) || !m.Files[0].Existed {
		t.Errorf("big file record = %+v, want hash only", m.Files[0])
	}
	if m.Files[1].Before != "before/1" {
		t.Errorf("file of exactly the cap must be stored: %+v", m.Files[1])
	}
	dir := filepath.Join(root, ".open-write", "journal", "20261217T160509-0001", "before")
	if _, err := os.Stat(filepath.Join(dir, "0")); !os.IsNotExist(err) {
		t.Errorf("no copy of the big file should exist: %v", err)
	}
}

// Spec 12: id format YYYYMMDDTHHMMSS-xxxx, UTC, four lowercase hex characters.
func TestNewIDFormat(t *testing.T) {
	now := time.Date(2026, 12, 17, 21, 5, 9, 0, time.FixedZone("x", 5*3600)) // 16:05:09 UTC
	id := NewID(now)
	if !regexp.MustCompile(`^20261217T160509-[0-9a-f]{4}$`).MatchString(id) {
		t.Fatalf("id = %q", id)
	}
	if NewID(now) == id && NewID(now) == id && NewID(now) == id {
		t.Errorf("the random suffix looks constant")
	}
}

// Spec 6 (review finding): the journal is never written through a symlink. A .open-write link (or a
// link in journal/) is refused and nothing lands outside the root.
func TestBeginRefusesSymlinkedJournalDir(t *testing.T) {
	for _, link := range []string{".open-write", ".open-write/journal"} {
		root := t.TempDir()
		outside := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(link)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
		if _, err := Begin(root, "20261217T000000-aaaa", []ops.Change{change("a.txt", nil, s("x"), 0, 0o644)}, 1, Origin{Kind: KindApply}, MaxStoredFile); err == nil {
			t.Errorf("%s: Begin through a symlink must fail", link)
		}
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Errorf("%s: wrote outside the root: %v", link, entries)
		}
	}
}

// Spec 10 (review finding): a Begin that fails leaves no entry behind, so a later crash-recovery pass
// can never roll back an entry for a batch that wrote nothing.
func TestBeginFailureLeavesNoEntry(t *testing.T) {
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, ".git"), 0o755)
	// A directory where .gitignore should be makes EnsureGitignore fail after meta.json is written.
	if err := os.Mkdir(filepath.Join(root, ".gitignore"), 0o755); err != nil {
		t.Fatal(err)
	}
	id := "20261217T000000-bbbb"
	if _, err := Begin(root, id, []ops.Change{change("a.txt", nil, s("x"), 0, 0o644)}, 1, Origin{Kind: KindApply}, MaxStoredFile); err == nil {
		t.Fatal("Begin should fail")
	}
	if _, err := os.Lstat(filepath.Join(root, ".open-write", "journal", id)); !os.IsNotExist(err) {
		t.Errorf("entry directory must be removed after a failed Begin: %v", err)
	}
}

// Spec 12 (review finding): each file record carries its net op (user decision): create, overwrite,
// remove, or none when the batch created and removed the path.
func TestBeginRecordsNetOp(t *testing.T) {
	root := t.TempDir()
	id := "20261217T000000-cccc"
	changes := []ops.Change{
		change("c.txt", nil, s("x"), 0, 0o644),
		change("o.txt", s("a"), s("b"), 0o644, 0o644),
		change("r.txt", s("a"), nil, 0o644, 0),
		change("n.txt", nil, nil, 0, 0),
	}
	if _, err := Begin(root, id, changes, 4, Origin{Kind: KindApply}, MaxStoredFile); err != nil {
		t.Fatal(err)
	}
	m := readMeta(t, root, id)
	for i, want := range []string{"create", "overwrite", "remove", "none"} {
		if m.Files[i].Op != want {
			t.Errorf("files[%d].Op = %q, want %q", i, m.Files[i].Op, want)
		}
	}
}
