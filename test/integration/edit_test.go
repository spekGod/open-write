package integration

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func replaceJSON(path, old, new string, kv ...any) string {
	return jsonOp("replace", path, append([]any{"old", old, "new", new}, kv...)...)
}

func rangeJSON(kind, path string, a, b int, kv ...any) string {
	return jsonOp(kind, path, append([]any{"lines", []int{a, b}}, kv...)...)
}

func insertJSON(path string, line int, content string, kv ...any) string {
	return jsonOp("insert_after", path, append([]any{"line", line, "content", content}, kv...)...)
}

// Every edit op, through the real binary, with hashes from an independent sha256.
func TestEditEveryOp(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "l1\nl2\nl3\nl4\nl5\n", 0o644)
	o := w.apply(
		replaceJSON("a.txt", "l1", "ONE"),
		rangeJSON("replace_range", "a.txt", 3, 3, "range_hash", short("l3\n"), "content", "THREE\n"),
		rangeJSON("delete_range", "a.txt", 4, 4, "expect", "l4"),
		insertJSON("a.txt", 5, "tail\n", "expect", "l5"),
		insertJSON("a.txt", 0, "head\n"),
	)
	wantOK(t, o)
	want := "head\nONE\nl2\nTHREE\nl5\ntail\n"
	if got := w.mustRead("a.txt"); got != want {
		t.Fatalf("file = %q, want %q", got, want)
	}
	if len(o.R.Files) != 5 {
		t.Fatalf("want one entry per op, got %d", len(o.R.Files))
	}
	for i, f := range o.R.Files {
		if f.Hash == nil || *f.Hash != short(want) {
			t.Errorf("entry %d hash = %v, want %s", i, f.Hash, short(want))
		}
	}
	if o.R.ID == nil || !idRe.MatchString(*o.R.ID) || !w.exists(".open-write/journal/"+*o.R.ID) {
		t.Errorf("edit batches are journaled: %s", o.Raw)
	}
}

// The hash command feeds a guard directly; the result hash chains into the next edit.
func TestEditGuardsFromHashCommandAndChaining(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "keep\nold\nkeep\n", 0o640)
	h := w.run("", "hash", "a.txt", "--lines", "2-2")
	wantOK(t, h)
	o := w.apply(rangeJSON("replace_range", "a.txt", 2, 2, "range_hash", h.R.Files[0].RangeHash, "content", "new\n"))
	wantOK(t, o)
	if w.mustRead("a.txt") != "keep\nnew\nkeep\n" || w.mode("a.txt") != 0o640 {
		t.Fatalf("file %q mode %v", w.mustRead("a.txt"), w.mode("a.txt"))
	}
	next := w.apply(replaceJSON("a.txt", "new", "newer", "if_hash", *o.R.Files[0].Hash))
	wantOK(t, next)
	stale := w.apply(replaceJSON("a.txt", "newer", "x", "if_hash", *o.R.Files[0].Hash)) // hash of the file before the last edit
	wantFail(t, stale, 1, "stale_file")
	if stale.R.Errors[0].CurrentHash != short("keep\nnewer\nkeep\n") {
		t.Errorf("current_hash = %q", stale.R.Errors[0].CurrentHash)
	}
}

func TestEditMixedMultiFileBatchIsAtomic(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "a1\na2\n", 0o644)
	w.write("b.txt", "b1\nb2\n", 0o644)
	w.write("gone.txt", "bye\n", 0o644)
	good := []string{
		create("new/c.txt", "c\n"),
		replaceJSON("a.txt", "a1", "A1"),
		rangeJSON("delete_range", "b.txt", 1, 1, "expect", "b1"),
		remove("gone.txt"),
		overwrite("a.txt", "fresh\n"),
		replaceJSON("a.txt", "fresh", "FRESH"),
	}
	before := w.snapshot()
	bad := append(append([]string{}, good...), replaceJSON("b.txt", "NOPE", "x"))
	o := w.apply(bad...)
	wantFail(t, o, 1, "no_match")
	sameSnapshot(t, before, w.snapshot())
	if w.exists(".open-write") {
		t.Error("a failed validation must not journal")
	}
	wantOK(t, w.apply(good...))
	if w.mustRead("a.txt") != "FRESH\n" || w.mustRead("b.txt") != "b2\n" || w.mustRead("new/c.txt") != "c\n" || w.exists("gone.txt") {
		t.Errorf("snapshot after success: %v", w.snapshot())
	}
}

func TestEditRollbackRestoresEditedFiles(t *testing.T) {
	skipIfRoot(t)
	w := newWorkspace(t, false)
	w.write("a.txt", "one\ntwo\n", 0o750)
	w.readOnlyDir("ro")
	before := w.snapshot()
	o := w.apply(
		replaceJSON("a.txt", "one", "1"),
		rangeJSON("delete_range", "a.txt", 2, 2, "expect", "two"),
		create("ro/x.txt", "x\n"),
	)
	wantFail(t, o, 4, "io_error")
	if o.R.Rollback != "clean" {
		t.Errorf("rollback = %q: %s", o.R.Rollback, o.Raw)
	}
	sameSnapshot(t, before, w.snapshot())
	if w.mode("a.txt") != 0o750 {
		t.Errorf("mode = %v", w.mode("a.txt"))
	}
}

func TestEditErrorDetail(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.go", "one\nfoo()\nthree\nfour\nfoo()\n", 0o644)
	w.write("c.yaml", "name: demo\nport: 8080\n", 0o644)

	amb := w.apply(replaceJSON("a.go", "foo()", "bar()"))
	wantFail(t, amb, 1, "ambiguous_match")
	m := amb.R.Errors[0].Matches
	if len(m) != 2 || m[0].Line != 2 || m[0].Ctx != "one\nfoo()\nthree" || m[1].Line != 5 || m[1].Ctx != "four\nfoo()" {
		t.Errorf("matches = %+v", m)
	}

	nm := w.apply(replaceJSON("c.yaml", "port:  8080", "port: 9090"))
	wantFail(t, nm, 1, "no_match")
	if c := nm.R.Errors[0].Candidates; len(c) == 0 || c[0].Line != 2 || c[0].Text != "port: 8080" {
		t.Errorf("candidates = %+v", c)
	}

	st := w.apply(rangeJSON("delete_range", "a.go", 2, 3, "expect", "WRONG"))
	wantFail(t, st, 1, "stale_range")
	if e := st.R.Errors[0]; e.CurrentHash != short("foo()\nthree\n") || len(e.CurrentLines) != 2 || e.CurrentLines[0] != "foo()" {
		t.Errorf("stale detail = %+v", e)
	}

	wantFail(t, w.apply(rangeJSON("delete_range", "a.go", 4, 9, "expect", "x")), 1, "range_out_of_bounds")
	wantFail(t, w.apply(replaceJSON("nope.go", "a", "b")), 1, "not_found")
	if err := os.Mkdir(w.abs("dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	wantFail(t, w.apply(replaceJSON("dir", "a", "b")), 1, "not_a_file")
	w.writeBytes("bin.dat", []byte("ab\x00cd"), 0o644)
	wantFail(t, w.apply(replaceJSON("bin.dat", "ab", "x")), 1, "binary_file")
	wantFail(t, w.apply(replaceJSON("a.go", "one", "1"), replaceJSON("a.go", "one\nfoo", "x")), 1, "overlapping_ops")
}

func TestEditBadInputIsExit2(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "x\n", 0o644)
	for name, op := range map[string]string{
		"ws_tolerant with occurrence": replaceJSON("a.txt", "x", "y", "ws_tolerant", true, "occurrence", "all"),
		"empty old":                   replaceJSON("a.txt", "", "y"),
		"occurrence 0":                replaceJSON("a.txt", "x", "y", "occurrence", 0),
		"range without guard":         rangeJSON("delete_range", "a.txt", 1, 1),
		"both guards":                 rangeJSON("delete_range", "a.txt", 1, 1, "expect", "x", "range_hash", short("x\n")),
		"reversed lines":              rangeJSON("delete_range", "a.txt", 2, 1, "expect", "x"),
		"insert line 3 no guard":      insertJSON("a.txt", 3, "z\n"),
	} {
		o := w.apply(op)
		if o.Code != 2 {
			t.Errorf("%s: exit %d: %s", name, o.Code, o.Raw)
		}
	}
	if w.mustRead("a.txt") != "x\n" {
		t.Error("a bad batch changed the file")
	}
}

func TestEditPolicyStillApplies(t *testing.T) {
	w := newWorkspace(t, true)
	w.write(".env", "SECRET=1\n", 0o600)
	w.write("real.txt", "x\n", 0o644)
	w.symlink("real.txt", "link.txt")
	wantFail(t, w.apply(replaceJSON(".env", "1", "2")), 3, "denied_path")
	wantFail(t, w.apply(replaceJSON(".git/config", "a", "b")), 3, "denied_path")
	wantFail(t, w.apply(replaceJSON("link.txt", "x", "y")), 3, "symlink")
	wantFail(t, w.apply(replaceJSON("../out.txt", "x", "y")), 3, "outside_root")
	// A policy refusal and an op failure in one batch: policy (3) wins over validation (1).
	wantFail(t, w.apply(replaceJSON("real.txt", "NOPE", "y"), replaceJSON(".env", "1", "2")), 3, "no_match", "denied_path")
	if w.mustRead(".env") != "SECRET=1\n" || w.mustRead("real.txt") != "x\n" {
		t.Error("a refused batch changed a file")
	}
}

func TestEditCRLFAndUnicodeAndMode(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("w.txt", "café \U0001F600\r\nline two\r\nline three\r\n", 0o755)
	wantOK(t, w.apply(
		replaceJSON("w.txt", "\U0001F600\nline two", "ok\nLINE TWO"),
		rangeJSON("delete_range", "w.txt", 3, 3, "expect", "line three"),
	))
	if got := w.mustRead("w.txt"); got != "café ok\r\nLINE TWO\r\n" {
		t.Errorf("file = %q", got)
	}
	if w.mode("w.txt") != 0o755 {
		t.Errorf("mode = %v", w.mode("w.txt"))
	}
}

func TestEditDryRunReturnsDiffsAndTouchesNothing(t *testing.T) {
	w := newWorkspace(t, true)
	w.write("a.txt", "one\ntwo\nthree\n", 0o644)
	before := w.snapshot()
	o := w.run(batch(replaceJSON("a.txt", "two", "TWO"), create("n.txt", "x\n")), "apply", "--dry-run")
	wantOK(t, o)
	if !o.R.DryRun || o.R.ID != nil {
		t.Errorf("dry-run result = %s", o.Raw)
	}
	if want := "--- a/a.txt\n+++ b/a.txt\n@@ -1,3 +1,3 @@\n one\n-two\n+TWO\n three\n"; o.R.Files[0].Diff != want {
		t.Errorf("diff = %q", o.R.Files[0].Diff)
	}
	if want := "--- /dev/null\n+++ b/n.txt\n@@ -0,0 +1 @@\n+x\n"; o.R.Files[1].Diff != want {
		t.Errorf("create diff = %q", o.R.Files[1].Diff)
	}
	sameSnapshot(t, before, w.snapshot())
	if w.exists(".open-write") || w.exists(".gitignore") {
		t.Error("a dry run must not journal or touch .gitignore")
	}
}

func TestShortcutsEndToEnd(t *testing.T) {
	w := newWorkspace(t, false)
	wantOK(t, w.run("one\ntwo\nthree\n", "create", "f.txt"))
	wantOK(t, w.run(`{"old":"two","new":"2"}`, "replace", "f.txt"))
	wantOK(t, w.run(`{"line":0,"content":"top\n"}`, "insert", "f.txt"))
	wantOK(t, w.run("", "delete-lines", "f.txt", "--lines", "4-4", "--range-hash", short("three\n")))
	wantOK(t, w.run("mid\n", "replace-lines", "f.txt", "--lines", "3-3", "--range-hash", short("2\n")))
	if got := w.mustRead("f.txt"); got != "top\none\nmid\n" {
		t.Fatalf("file = %q", got)
	}
	wantOK(t, w.run("fresh\n", "overwrite", "f.txt", "--if-hash", short("top\none\nmid\n")))
	d := w.run("", "remove", "f.txt", "--dry-run")
	wantOK(t, d)
	if !w.exists("f.txt") || !strings.Contains(d.R.Files[0].Diff, "-fresh\n") {
		t.Errorf("dry-run remove: %s", d.Raw)
	}
	wantOK(t, w.run("", "remove", "f.txt"))
	if w.exists("f.txt") {
		t.Error("f.txt should be gone")
	}
	wantFail(t, w.run("x", "create"), 2, "invalid_field")
}

// A 5,000-line file edited several ways must stay fast (guards against quadratic behaviour).
func TestEditLargeFileIsFast(t *testing.T) {
	w := newWorkspace(t, false)
	var b strings.Builder
	for i := 1; i <= 5000; i++ {
		fmt.Fprintf(&b, "line %d: some text here\n", i)
	}
	w.write("big.txt", b.String(), 0o644)
	batchJSON := batch(
		replaceJSON("big.txt", "line 2500:", "LINE 2500:"),
		rangeJSON("delete_range", "big.txt", 10, 12, "expect", "line 10: some text here\nline 11: some text here\nline 12: some text here"),
		insertJSON("big.txt", 4000, "inserted\n", "expect", "line 4000: some text here"),
	)
	start := time.Now()
	o, timedOut := w.runWithin(5*time.Second, batchJSON, "apply")
	if timedOut {
		t.Fatal("timed out")
	}
	wantOK(t, o)
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v, want under 1s", d)
	}
	got := w.mustRead("big.txt")
	if strings.Count(got, "\n") != 5000-3+1 || !strings.Contains(got, "LINE 2500:") || !strings.Contains(got, "line 4000: some text here\ninserted\nline 4001") {
		t.Errorf("unexpected content (%d bytes)", len(got))
	}
}

func TestEditReplaceAllOnManyMatchesIsFast(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("many.txt", strings.Repeat("ab ab ab ab\n", 20000), 0o644)
	o, timedOut := w.runWithin(10*time.Second, batch(replaceJSON("many.txt", "ab", "XYZ", "occurrence", "all")), "apply")
	if timedOut {
		t.Fatal("timed out")
	}
	wantOK(t, o)
	if got := w.mustRead("many.txt"); strings.Count(got, "XYZ") != 80000 || strings.Contains(got, "ab") {
		t.Errorf("replace all wrong: %d XYZ", strings.Count(got, "XYZ"))
	}
}

// Spec 7.1: replace_range and insert_after also accept content_file; the other edit ops do not.
func TestEditContentFile(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("r.txt", "a\nb\nc\n", 0o644)
	w.writeBytes("cf.txt", []byte("FROM FILE\n"), 0o644)
	wantOK(t, w.apply(
		rangeJSON("replace_range", "r.txt", 1, 1, "expect", "a", "content_file", "cf.txt"),
		jsonOp("insert_after", "r.txt", "line", 3, "expect", "c", "content_file", "cf.txt"),
	))
	if got := w.mustRead("r.txt"); got != "FROM FILE\nb\nc\nFROM FILE\n" {
		t.Errorf("file = %q", got)
	}
	wantFail(t, w.apply(replaceJSON("r.txt", "b", "x", "content_file", "cf.txt")), 2, "invalid_field")
	wantFail(t, w.apply(rangeJSON("delete_range", "r.txt", 2, 2, "expect", "b", "content_file", "cf.txt")), 2, "invalid_field")
	wantFail(t, w.apply(insertJSON("r.txt", 1, "x\n", "expect", "FROM FILE", "content_file", "cf.txt")), 2, "invalid_field") // both content and content_file
}

func TestEditResultOverTheFileLimitIsTooLargeEndToEnd(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("huge.txt", strings.Repeat("abcdefgh\n", 40*1024*1024/9), 0o644)
	before, _ := w.read("huge.txt")
	o := w.apply(replaceJSON("huge.txt", "abcdefgh", "abcdefghabcdefghabcdefgh", "occurrence", "all"))
	wantFail(t, o, 1, "too_large")
	if after, _ := w.read("huge.txt"); after != before {
		t.Error("a refused edit changed the file")
	}
}
