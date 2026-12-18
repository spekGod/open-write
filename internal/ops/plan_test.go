package ops

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spekGod/open-write/internal/batch"
	"github.com/spekGod/open-write/internal/config"
	"github.com/spekGod/open-write/internal/fsx"
	"github.com/spekGod/open-write/internal/hash"
	"github.com/spekGod/open-write/internal/result"
)

// workspace is a fresh jailed root.
type workspace struct {
	t    *testing.T
	root string
	jail fsx.Jail
}

func newWorkspace(t *testing.T) *workspace {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &workspace{t: t, root: root, jail: fsx.Jail{Root: root, Policy: config.Default()}}
}

func (w *workspace) write(rel, content string, mode os.FileMode) {
	w.t.Helper()
	p := filepath.Join(w.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		w.t.Fatal(err)
	}
}

func (w *workspace) read(rel string) string {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.root, rel))
	if err != nil {
		w.t.Fatal(err)
	}
	return string(b)
}

func str(s string) *string { return &s }

func op(index int, kind, path string) batch.Op {
	return batch.Op{Index: index, Op: kind, Path: path}
}

// expectErrors checks Plan failed with exactly the given codes, in order, with op indexes 0..n-1
// by default, and returned an empty change set.
func expectErrors(t *testing.T, cs ChangeSet, errs []result.Error, ops []batch.Op, want ...result.Code) {
	t.Helper()
	if len(errs) != len(want) {
		t.Fatalf("errors = %+v, want codes %v", errs, want)
	}
	for i, e := range errs {
		if e.Code != want[i] {
			t.Errorf("errs[%d].Code = %s, want %s (%s)", i, e.Code, want[i], e.Msg)
		}
		if e.Op == nil {
			t.Errorf("errs[%d] has no op index", i)
		}
	}
	if len(cs.Changes) != 0 || len(cs.Files) != 0 {
		t.Errorf("failed Plan must return an empty change set, got %+v", cs)
	}
}

// Plan Task 8: validation reports every failing op, with its index, and returns nothing to write.
func TestPlanReportsEveryError(t *testing.T) {
	w := newWorkspace(t)
	w.write("exists.txt", "x\n", 0o644)
	w.write(".env", "SECRET=1\n", 0o644)
	if err := os.Mkdir(filepath.Join(w.root, "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := op(0, "create", "exists.txt")
	c.Content = str("y\n")
	o := op(1, "overwrite", "missing.txt")
	o.Content = str("y\n")
	d := op(2, "remove", ".env")
	r := op(3, "remove", "adir")
	m := op(4, "remove", "nothing.txt")

	ops := []batch.Op{c, o, d, r, m}
	cs, errs := Plan(batch.Batch{Ops: ops}, w.jail)
	expectErrors(t, cs, errs, ops,
		result.AlreadyExists, result.NotFound, result.DeniedPath, result.NotAFile, result.NotFound)
	for i, e := range errs {
		if e.Op == nil || *e.Op != i {
			t.Errorf("errs[%d].Op = %v, want %d", i, e.Op, i)
		}
	}
	if got := w.read("exists.txt"); got != "x\n" {
		t.Errorf("Plan must not write; exists.txt = %q", got)
	}
}

// Plan decisions: ops on one path apply in order to an in-memory state; the change set holds one net
// change per path and the result has one entry per op, each with the hash after that op.
func TestPlanSequentialSamePath(t *testing.T) {
	w := newWorkspace(t)
	a := op(0, "create", "n.txt")
	a.Content = str("v1\n")
	b := op(1, "overwrite", "n.txt")
	b.Content = str("v2\nmore\n")
	c := op(2, "remove", "n.txt")

	cs, errs := Plan(batch.Batch{Ops: []batch.Op{a, b, c}}, w.jail)
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	if len(cs.Changes) != 1 || cs.Changes[0].Before.Exists || cs.Changes[0].After.Exists {
		t.Fatalf("changes = %+v, want one change from absent to absent", cs.Changes)
	}
	if len(cs.Files) != 3 {
		t.Fatalf("files = %+v", cs.Files)
	}
	if h := cs.Files[0].Hash; h == nil || *h != hash.Short([]byte("v1\n")) {
		t.Errorf("files[0].Hash = %v", h)
	}
	if h := cs.Files[1].Hash; h == nil || *h != hash.Short([]byte("v2\nmore\n")) {
		t.Errorf("files[1].Hash = %v", h)
	}
	if f := cs.Files[1]; f.Added != 2 || f.Removed != 1 {
		t.Errorf("files[1] counts = +%d -%d, want +2 -1 relative to v1", f.Added, f.Removed)
	}
	if f := cs.Files[2]; f.Hash != nil || f.Removed != 2 {
		t.Errorf("files[2] = %+v", f)
	}
}

// A failing op leaves the in-memory state unchanged; later ops still run so every error is reported.
func TestPlanFailingOpDoesNotChangeState(t *testing.T) {
	w := newWorkspace(t)
	a := op(0, "create", "n.txt")
	a.Content = str("v1\n")
	b := op(1, "create", "n.txt") // already exists after op 0
	b.Content = str("v2\n")
	c := op(2, "remove", "gone.txt") // missing
	ops := []batch.Op{a, b, c}
	cs, errs := Plan(batch.Batch{Ops: ops}, w.jail)
	expectErrors(t, cs, errs, ops, result.AlreadyExists, result.NotFound)
	if *errs[0].Op != 1 || *errs[1].Op != 2 {
		t.Errorf("op indexes = %d, %d; want 1, 2", *errs[0].Op, *errs[1].Op)
	}
}

// Plan Review Focus 4: content_file bytes (NUL, invalid UTF-8) are written byte-identical.
func TestPlanContentFileByteExact(t *testing.T) {
	w := newWorkspace(t)
	raw := []byte{0, 0xff, '\n', 0xfe, 0x00}
	w.write("src.bin", string(raw), 0o644)
	c := op(0, "create", "dst.bin")
	c.ContentFile = "src.bin"
	o := op(1, "create", "dst2.bin")
	o.ContentFile = "./src.bin"

	cs, errs := Plan(batch.Batch{Ops: []batch.Op{c, o}}, w.jail)
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	for i, ch := range cs.Changes {
		if string(ch.After.Data) != string(raw) {
			t.Errorf("change %d data = %v, want %v", i, ch.After.Data, raw)
		}
	}
}

// content_file obeys the jail, the deny list and existence rules, reported against the op.
func TestPlanContentFileErrors(t *testing.T) {
	w := newWorkspace(t)
	w.write(".env", "SECRET=1\n", 0o644)
	if err := os.Mkdir(filepath.Join(w.root, "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	var ops []batch.Op
	for i, f := range []string{".env", "missing.txt", "adir", "../outside.txt"} {
		o := op(i, "create", "dst"+string(rune('a'+i)))
		o.ContentFile = f
		ops = append(ops, o)
	}
	cs, errs := Plan(batch.Batch{Ops: ops}, w.jail)
	expectErrors(t, cs, errs, ops, result.DeniedPath, result.NotFound, result.NotAFile, result.OutsideRoot)
	for i, e := range errs {
		if *e.Op != i {
			t.Errorf("errs[%d].Op = %d", i, *e.Op)
		}
		if e.Path != ops[i].Path {
			t.Errorf("errs[%d].Path = %q, want the op's path %q", i, e.Path, ops[i].Path)
		}
	}
}

// Spec 6: any single file over 64 MiB fails with too_large, whether it is the target or a content_file.
// Sparse files keep this fast; size is checked before reading.
func TestPlanSizeLimit(t *testing.T) {
	if MaxFile != 67108864 {
		t.Fatalf("MaxFile = %d, want 67108864", MaxFile)
	}
	w := newWorkspace(t)
	for _, name := range []string{"big.bin", "atlimit.bin"} {
		w.write(name, "", 0o644)
	}
	if err := os.Truncate(filepath.Join(w.root, "big.bin"), MaxFile+1); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(filepath.Join(w.root, "atlimit.bin"), MaxFile); err != nil {
		t.Fatal(err)
	}

	rm := op(0, "remove", "big.bin")
	src := op(1, "create", "new.bin")
	src.ContentFile = "big.bin"
	ops := []batch.Op{rm, src}
	cs, errs := Plan(batch.Batch{Ops: ops}, w.jail)
	expectErrors(t, cs, errs, ops, result.TooLarge, result.TooLarge)

	ok := op(0, "create", "copy.bin")
	ok.ContentFile = "atlimit.bin"
	if _, errs := Plan(batch.Batch{Ops: []batch.Op{ok}}, w.jail); len(errs) != 0 {
		t.Errorf("a file of exactly MaxFile bytes is allowed: %+v", errs)
	}
}

// User decision (Task 8): a regular file used as a parent directory fails with not_a_file.
func TestPlanFileAsParent(t *testing.T) {
	w := newWorkspace(t)
	w.write("f.txt", "x\n", 0o644)
	c := op(0, "create", "f.txt/child.txt")
	c.Content = str("y\n")
	d := op(1, "create", "deep/../f.txt/a/b.txt")
	d.Content = str("y\n")
	r := op(2, "remove", "f.txt/child.txt")
	ops := []batch.Op{c, d, r}
	cs, errs := Plan(batch.Batch{Ops: ops}, w.jail)
	expectErrors(t, cs, errs, ops, result.NotAFile, result.NotAFile, result.NotAFile)
}

func TestPlanCreateWithMode(t *testing.T) {
	w := newWorkspace(t)
	c := op(0, "create", "run.sh")
	c.Content = str("#!/bin/sh\n")
	mode := os.FileMode(0o755)
	c.Mode = &mode
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{c}}, w.jail)
	if len(errs) != 0 || cs.Changes[0].After.Mode != 0o755 {
		t.Fatalf("errs = %+v, change = %+v", errs, cs.Changes)
	}
}

// Spec 6: policy errors from the jail are reported against the op that caused them.
func TestPlanSymlinkRefusedWithOpIndex(t *testing.T) {
	w := newWorkspace(t)
	if err := os.Mkdir(filepath.Join(w.root, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(w.root, "link")); err != nil {
		t.Fatal(err)
	}
	ok := op(0, "create", "fine.txt")
	ok.Content = str("x\n")
	bad := op(1, "create", "link/x.txt")
	bad.Content = str("x\n")
	ops := []batch.Op{ok, bad}
	cs, errs := Plan(batch.Batch{Ops: ops}, w.jail)
	expectErrors(t, cs, errs, ops, result.Symlink)
	if *errs[0].Op != 1 || errs[0].Path != "link/x.txt" {
		t.Errorf("error = %+v", errs[0])
	}
}

// Spec 7.3: a stale if_hash fails with stale_file and reports the current hash; a matching one passes.
func TestPlanIfHash(t *testing.T) {
	w := newWorkspace(t)
	w.write("g.txt", "guarded\n", 0o644)
	current := hash.Short([]byte("guarded\n"))
	bad := op(0, "overwrite", "g.txt")
	bad.Content = str("x\n")
	bad.IfHash = "000000000000"
	rm := op(1, "remove", "g.txt")
	rm.IfHash = "ffffffffffff"

	ops := []batch.Op{bad, rm}
	cs, errs := Plan(batch.Batch{Ops: ops}, w.jail)
	expectErrors(t, cs, errs, ops, result.StaleFile, result.StaleFile)
	for i, e := range errs {
		if e.CurrentHash != current {
			t.Errorf("errs[%d].CurrentHash = %q, want %q", i, e.CurrentHash, current)
		}
	}

	good := op(0, "overwrite", "g.txt")
	good.Content = str("x\n")
	good.IfHash = current
	if _, errs := Plan(batch.Batch{Ops: []batch.Op{good}}, w.jail); len(errs) != 0 {
		t.Errorf("matching if_hash should pass: %+v", errs)
	}
}

// Overwrite keeps the file's mode unless the op gives one; remove reports a null hash.
func TestPlanOverwriteAndRemove(t *testing.T) {
	w := newWorkspace(t)
	w.write("b.txt", "old\n", 0o600)
	w.write("c.txt", "1\n2\n", 0o644)
	w.write("d.txt", "same\n", 0o644)
	o := op(0, "overwrite", "b.txt")
	o.Content = str("new\n")
	r := op(1, "remove", "c.txt")
	m := op(2, "overwrite", "d.txt")
	m.Content = str("same\n")
	mode := os.FileMode(0o755)
	m.Mode = &mode

	cs, errs := Plan(batch.Batch{Ops: []batch.Op{o, r, m}}, w.jail)
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	b := cs.Changes[0]
	if !b.Before.Exists || string(b.Before.Data) != "old\n" || b.Before.Mode != 0o600 {
		t.Errorf("b.Before = %+v", b.Before)
	}
	if !b.After.Exists || string(b.After.Data) != "new\n" || b.After.Mode != 0o600 {
		t.Errorf("b.After = %+v (mode must be kept)", b.After)
	}
	if f := cs.Files[0]; f.Hash == nil || *f.Hash != hash.Short([]byte("new\n")) || f.Added != 1 || f.Removed != 1 {
		t.Errorf("overwrite file = %+v", f)
	}
	if c := cs.Changes[1]; c.After.Exists || !c.Before.Exists {
		t.Errorf("remove change = %+v", c)
	}
	if f := cs.Files[1]; f.Op != "remove" || f.Hash != nil || f.Added != 0 || f.Removed != 2 {
		t.Errorf("remove file = %+v", f)
	}
	if d := cs.Changes[2]; d.After.Mode != 0o755 {
		t.Errorf("op mode must win: %+v", d.After)
	}
	if got := w.read("c.txt"); got != "1\n2\n" {
		t.Errorf("Plan must not write; c.txt = %q", got)
	}
}

// Plan Task 8 / spec 9.1: a create becomes one change and one result entry; disk is untouched.
func TestPlanCreate(t *testing.T) {
	w := newWorkspace(t)
	c := op(0, "create", "a.txt")
	c.Content = str("x\n")

	cs, errs := Plan(batch.Batch{Ops: []batch.Op{c}}, w.jail)
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	if len(cs.Changes) != 1 {
		t.Fatalf("changes = %+v", cs.Changes)
	}
	ch := cs.Changes[0]
	if ch.Path.Rel != "a.txt" || ch.Before.Exists || !ch.After.Exists || string(ch.After.Data) != "x\n" || ch.After.Mode != 0o644 {
		t.Errorf("change = %+v", ch)
	}
	f := cs.Files[0]
	if f.Path != "a.txt" || f.Op != "create" || f.Hash == nil || *f.Hash != hash.Short([]byte("x\n")) || f.Added != 1 || f.Removed != 0 {
		t.Errorf("file = %+v", f)
	}
	if _, err := os.Lstat(filepath.Join(w.root, "a.txt")); !os.IsNotExist(err) {
		t.Errorf("Plan must not write: %v", err)
	}
}

// Spec 6 / 10 (review finding): a file and a directory cannot share a path inside one batch.
// This is a validation failure (not_a_file on the later op, user decision), not an execution failure.
func TestPlanFileDirectoryConflictInBatch(t *testing.T) {
	w := newWorkspace(t)
	mk := func(i int, p string) batch.Op {
		o := op(i, "create", p)
		o.Content = str("x\n")
		return o
	}
	cases := map[string][]batch.Op{
		"file then child": {mk(0, "p"), mk(1, "p/q")},
		"child then file": {mk(0, "p/q"), mk(1, "p")},
	}
	for name, ops := range cases {
		cs, errs := Plan(batch.Batch{Ops: ops}, w.jail)
		if len(errs) != 1 || errs[0].Code != result.NotAFile || errs[0].Op == nil || *errs[0].Op != 1 || len(cs.Changes) != 0 {
			t.Errorf("%s: errs = %+v", name, errs)
		}
	}
}

// Spec 7.3 / 9.2 (review finding): a stale failure carries current_lines, the first 20 lines of the file,
// each without its newline and cut to 200 characters, so the agent can retry in one call.
func TestPlanStaleReturnsCurrentLines(t *testing.T) {
	w := newWorkspace(t)
	content := strings.Repeat("é", 300) + "\n" // 300 characters, 600 bytes
	for i := 2; i <= 25; i++ {
		content += "line" + strconv.Itoa(i) + "\n"
	}
	w.write("g.txt", content, 0o644)
	w.write("short.txt", "a\nb", 0o644)

	o := op(0, "overwrite", "g.txt")
	o.Content = str("x\n")
	o.IfHash = "000000000000"
	rm := op(1, "remove", "short.txt")
	rm.IfHash = "000000000000"
	_, errs := Plan(batch.Batch{Ops: []batch.Op{o, rm}}, w.jail)
	if len(errs) != 2 {
		t.Fatalf("errs = %+v", errs)
	}
	got := errs[0].CurrentLines
	if len(got) != 20 || got[0] != strings.Repeat("é", 200) || got[1] != "line2" || got[19] != "line20" {
		t.Errorf("current_lines = %q", got)
	}
	if got := errs[1].CurrentLines; len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("short file current_lines = %q", got)
	}
}
