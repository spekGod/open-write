package ops

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/spekGod/open-write/internal/edit"
	"github.com/spekGod/open-write/internal/result"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/spekGod/open-write/internal/batch"
)

// short is an independent oracle for the 12-character hash.
func short(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}

func replaceOp(index int, path, old, new string) batch.Op {
	return batch.Op{Index: index, Op: "replace", Path: path, Old: old, New: new}
}

func TestPlanReplaceChangesOnlyTheMatchedText(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "alpha\nbeta\ngamma\n", 0o640)

	cs, errs := Plan(batch.Batch{Ops: []batch.Op{replaceOp(0, "a.txt", "beta", "BETA")}}, w.jail)
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	ch := cs.Changes[0]
	if got := string(ch.After.Data); got != "alpha\nBETA\ngamma\n" {
		t.Errorf("after = %q", got)
	}
	if ch.After.Mode != os.FileMode(0o640) || !ch.After.Exists {
		t.Errorf("after state = %+v, want mode 0640 and existing", ch.After)
	}
	f := cs.Files[0]
	if f.Path != "a.txt" || f.Op != "replace" || f.Added != 1 || f.Removed != 1 ||
		f.Hash == nil || *f.Hash != short("alpha\nBETA\ngamma\n") {
		t.Errorf("file result = %+v", f)
	}
	if w.read("a.txt") != "alpha\nbeta\ngamma\n" {
		t.Error("Plan must not write")
	}
}

func TestPlanReplaceFailures(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "alpha\nbeta\n", 0o644)
	w.write("bin.dat", "ab\x00cd beta", 0o644)
	if err := os.Mkdir(w.root+"/dir", 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		op   batch.Op
		want result.Code
	}{
		{"missing file", replaceOp(0, "nope.txt", "x", "y"), result.NotFound},
		{"directory", replaceOp(0, "dir", "x", "y"), result.NotAFile},
		{"binary file", replaceOp(0, "bin.dat", "beta", "y"), result.BinaryFile},
		{"text not found", replaceOp(0, "a.txt", "zzz", "y"), result.NoMatch},
		{"stale hash", func() batch.Op { o := replaceOp(0, "a.txt", "beta", "y"); o.IfHash = "000000000000"; return o }(), result.StaleFile},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cs, errs := Plan(batch.Batch{Ops: []batch.Op{c.op}}, w.jail)
			expectErrors(t, cs, errs, nil, c.want)
		})
	}
}

func TestPlanReplaceStaleCarriesCurrentHashAndLines(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "alpha\nbeta\n", 0o644)
	o := replaceOp(0, "a.txt", "beta", "y")
	o.IfHash = "000000000000"
	_, errs := Plan(batch.Batch{Ops: []batch.Op{o}}, w.jail)
	if len(errs) != 1 || errs[0].CurrentHash != short("alpha\nbeta\n") ||
		len(errs[0].CurrentLines) != 2 || errs[0].CurrentLines[1] != "beta" {
		t.Fatalf("errs = %+v", errs)
	}
}

func TestPlanReplaceMatchesWhenIfHashIsCurrent(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "alpha\nbeta\n", 0o644)
	o := replaceOp(0, "a.txt", "beta", "gamma")
	o.IfHash = short("alpha\nbeta\n")
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{o}}, w.jail)
	if len(errs) != 0 || string(cs.Changes[0].After.Data) != "alpha\ngamma\n" {
		t.Fatalf("errs=%+v cs=%+v", errs, cs)
	}
}

func TestPlanReplaceWithIdenticalTextKeepsContent(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "alpha\nbeta\n", 0o644)
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{replaceOp(0, "a.txt", "beta", "beta")}}, w.jail)
	f := cs.Files[0]
	if len(errs) != 0 || string(cs.Changes[0].After.Data) != "alpha\nbeta\n" || f.Added != 0 || f.Removed != 0 {
		t.Fatalf("errs=%+v cs=%+v", errs, cs)
	}
}

func TestPlanReplaceDoesNotMutateTheFileState(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "ab ab ab", 0o644)
	o := replaceOp(0, "a.txt", "ab", "XYZ")
	o.Occurrence = edit.Occurrence{Kind: edit.OccAll}
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{o}}, w.jail)
	if len(errs) != 0 || string(cs.Changes[0].After.Data) != "XYZ XYZ XYZ" || string(cs.Changes[0].Before.Data) != "ab ab ab" {
		t.Fatalf("errs=%+v cs=%+v", errs, cs)
	}
}

func TestPlanReplaceOnlyChecksTheFirst8KiBForBinary(t *testing.T) {
	w := newWorkspace(t)
	w.write("late.txt", strings.Repeat("a", 8192)+"\x00 beta", 0o644)
	w.write("early.txt", strings.Repeat("a", 8191)+"\x00beta", 0o644)
	if _, errs := Plan(batch.Batch{Ops: []batch.Op{replaceOp(0, "late.txt", "beta", "y")}}, w.jail); len(errs) != 0 {
		t.Errorf("NUL after 8 KiB must be allowed: %+v", errs)
	}
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{replaceOp(0, "early.txt", "beta", "y")}}, w.jail)
	expectErrors(t, cs, errs, nil, result.BinaryFile)
}

func TestPlanAmbiguousReplaceListsEveryMatchWithContext(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.go", "one\nfoo()\nthree\nfour\nfoo()\n", 0o644)
	_, errs := Plan(batch.Batch{Ops: []batch.Op{replaceOp(0, "a.go", "foo()", "bar()")}}, w.jail)
	if len(errs) != 1 || errs[0].Code != result.AmbiguousMatch {
		t.Fatalf("errs = %+v", errs)
	}
	want := []result.Match{{Line: 2, Ctx: "one\nfoo()\nthree"}, {Line: 5, Ctx: "four\nfoo()"}}
	if !reflect.DeepEqual(errs[0].Matches, want) {
		t.Errorf("matches = %+v, want %+v", errs[0].Matches, want)
	}
}

func TestPlanNoMatchListsTheNearestLine(t *testing.T) {
	w := newWorkspace(t)
	w.write("c.yaml", "name: demo\nport: 8080\ndebug: true\n", 0o644)
	_, errs := Plan(batch.Batch{Ops: []batch.Op{replaceOp(0, "c.yaml", "port:  8080", "port: 9090")}}, w.jail)
	if len(errs) != 1 || errs[0].Code != result.NoMatch || len(errs[0].Candidates) == 0 ||
		errs[0].Candidates[0] != (result.Candidate{Line: 2, Text: "port: 8080"}) {
		t.Fatalf("errs = %+v", errs)
	}
}

func TestPlanReportsEveryFailingEditInOneBatch(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "x\nx\n", 0o644)
	w.write("b.txt", "hello\n", 0o644)
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{
		replaceOp(0, "a.txt", "x", "y"),     // ambiguous
		replaceOp(1, "b.txt", "hello", "o"), // fine
		replaceOp(2, "b.txt", "zzz", "o"),   // no match
	}}, w.jail)
	expectErrors(t, cs, errs, nil, result.AmbiguousMatch, result.NoMatch)
	if *errs[0].Op != 0 || *errs[1].Op != 2 {
		t.Errorf("op indexes = %d, %d, want 0, 2", *errs[0].Op, *errs[1].Op)
	}
}

func TestPlanReplaceNthOccurrence(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "ab ab ab\n", 0o644)
	o := replaceOp(0, "a.txt", "ab", "X")
	o.Occurrence = edit.Occurrence{Kind: edit.OccNth, N: 2}
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{o}}, w.jail)
	if len(errs) != 0 || string(cs.Changes[0].After.Data) != "ab X ab\n" {
		t.Fatalf("errs=%+v cs=%+v", errs, cs)
	}
}

// Spec section 6: the 64 MiB limit applies to the result of an edit, not only to the file read.
func TestEditResultOverTheFileLimitIsTooLarge(t *testing.T) {
	big := strings.Repeat("abcdefgh\n", 40*1024*1024/9)
	_, errs, _ := planBatch(t, map[string]string{"huge.txt": big},
		withOcc(replaceOp(7, "huge.txt", "abcdefgh", "abcdefghabcdefghabcdefgh"), edit.Occurrence{Kind: edit.OccAll}))
	if len(errs) != 1 || errs[0].Code != result.TooLarge || errs[0].Op == nil || *errs[0].Op != 7 || errs[0].Path != "huge.txt" {
		t.Fatalf("errs = %+v", errs)
	}
}

func TestEditResultAtTheLimitIsAllowed(t *testing.T) {
	data := strings.Repeat("x", MaxFile-1) + "\n"
	cs, errs, _ := planBatch(t, map[string]string{"edge.txt": data},
		withOcc(replaceOp(0, "edge.txt", "x", "y"), edit.Occurrence{Kind: edit.OccNth, N: 1}))
	if len(errs) != 0 || len(cs.Changes[0].After.Data) != MaxFile {
		t.Fatalf("errs = %+v", errs)
	}
}

func withOcc(o batch.Op, occ edit.Occurrence) batch.Op { o.Occurrence = occ; return o }

func TestAmbiguousMatchCapReachesTheResult(t *testing.T) {
	_, errs, _ := planBatch(t, map[string]string{"a.txt": strings.Repeat("x\n", 30)}, replaceOp(0, "a.txt", "x", "y"))
	if len(errs) != 1 || len(errs[0].Matches) != 20 || errs[0].MatchesTotal != 30 {
		t.Fatalf("errs = %+v", errs)
	}
}

// Terminators are never part of what a result reports, so a CRLF file reads like an LF one.
func TestCurrentLinesCarryNoCarriageReturns(t *testing.T) {
	op := batch.Op{Index: 0, Op: "delete_range", Path: "c.txt", Lines: [2]int{1, 2}, Guard: edit.Guard{Expect: "zz", HasExpect: true}}
	_, errs, _ := planBatch(t, map[string]string{"c.txt": "one\r\ntwo\r\n"}, op)
	if len(errs) != 1 || !reflect.DeepEqual(errs[0].CurrentLines, []string{"one", "two"}) {
		t.Fatalf("stale_range: %+v", errs)
	}
	stale := replaceOp(0, "c.txt", "one", "1")
	stale.IfHash = "000000000000"
	_, errs, _ = planBatch(t, map[string]string{"c.txt": "one\r\ntwo\r\n"}, stale)
	if len(errs) != 1 || !reflect.DeepEqual(errs[0].CurrentLines, []string{"one", "two"}) {
		t.Fatalf("stale_file: %+v", errs)
	}
}

// errors[] is in op order, including overlaps, which are only found once the batch has been read.
func TestErrorsAreReportedInOpOrder(t *testing.T) {
	_, errs, _ := planBatch(t, map[string]string{"a.txt": "one\ntwo\n"},
		replaceOp(0, "a.txt", "one", "1"),
		replaceOp(1, "a.txt", "one", "uno"),
		replaceOp(2, "a.txt", "nope", "x"))
	var got []int
	for _, e := range errs {
		got = append(got, *e.Op)
	}
	if !reflect.DeepEqual(got, []int{1, 2}) || errs[0].Code != result.OverlappingOps || errs[1].Code != result.NoMatch {
		t.Fatalf("errs = %+v", errs)
	}
}

func TestEditResultOneByteOverTheFileLimitIsTooLarge(t *testing.T) {
	data := strings.Repeat("x", MaxFile-1) + "\n"
	_, errs, _ := planBatch(t, map[string]string{"edge.txt": data},
		withOcc(replaceOp(0, "edge.txt", "x", "yy"), edit.Occurrence{Kind: edit.OccNth, N: 1}))
	if len(errs) != 1 || errs[0].Code != result.TooLarge {
		t.Fatalf("errs = %+v", errs)
	}
}

func tolerantOp(index int, path, old, new string) batch.Op {
	op := replaceOp(index, path, old, new)
	op.WSTolerant = true
	return op
}

func TestPlanTolerantReplaceReindentsAndReportsTheRealLines(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.go", "func f() {\n\tif x {\n\t\tdo(  a,  b)\n\t}\n}\n", 0o644)

	cs, errs := Plan(batch.Batch{Ops: []batch.Op{tolerantOp(0, "a.go", "do( a, b)", "do(a)\nmore()")}}, w.jail)
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	if got, want := string(cs.Changes[0].After.Data), "func f() {\n\tif x {\n\t\tdo(a)\n\t\tmore()\n\t}\n}\n"; got != want {
		t.Errorf("after = %q, want %q", got, want)
	}
	f := cs.Files[0]
	if !f.Fuzzy || f.MatchedLines == nil || *f.MatchedLines != [2]int{3, 3} {
		t.Errorf("file = %+v, want fuzzy with lines 3-3", f)
	}
}

func TestPlanTolerantReplaceStaysExactWhenTheTextIsThere(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "alpha\n  beta\n", 0o644)
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{tolerantOp(0, "a.txt", "beta", "BETA")}}, w.jail)
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	if got := string(cs.Changes[0].After.Data); got != "alpha\n  BETA\n" || cs.Files[0].Fuzzy || cs.Files[0].MatchedLines != nil {
		t.Errorf("after %q file %+v, want the plain exact edit", got, cs.Files[0])
	}
}

func TestPlanTolerantReplaceFailuresAreTheUsualCodes(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "\tx  = 1\nmid\n  x   = 1\n", 0o644)
	_, errs := Plan(batch.Batch{Ops: []batch.Op{tolerantOp(0, "a.txt", "x = 1", "y")}}, w.jail)
	if len(errs) != 1 || errs[0].Code != result.AmbiguousMatch || errs[0].Op == nil || *errs[0].Op != 0 || errs[0].Path != "a.txt" {
		t.Errorf("ambiguous: %+v", errs)
	}
	_, errs = Plan(batch.Batch{Ops: []batch.Op{tolerantOp(0, "a.txt", "nothing like it", "y")}}, w.jail)
	if len(errs) != 1 || errs[0].Code != result.NoMatch {
		t.Errorf("none: %+v", errs)
	}
}

func contentOp(index int, name, path, content string) batch.Op {
	return batch.Op{Index: index, Op: name, Path: path, Content: &content}
}

func TestPlanAppendAndPrependWriteExactlyWhatTheRulesSay(t *testing.T) {
	cases := []struct {
		name, op, file, content, want string
	}{
		{"append to a terminated file", "append", "a\nb\n", "c\n", "a\nb\nc\n"},
		{"append ends an unterminated last line first", "append", "a\nb", "c", "a\nb\nc"},
		{"append to an empty file", "append", "", "x", "x"},
		{"append to a CRLF file converts and joins", "append", "a\r\nb\r\n", "c\nd", "a\r\nb\r\nc\r\nd"},
		{"append ends an unterminated CRLF line with CRLF", "append", "a\r\nb", "c", "a\r\nb\r\nc"},
		{"append of nothing changes nothing", "append", "a", "", "a"},
		{"prepend to a terminated file", "prepend", "a\n", "x\n", "x\na\n"},
		{"prepend terminates the content", "prepend", "a\n", "x", "x\na\n"},
		{"prepend to an empty file", "prepend", "", "x", "x\n"},
		{"prepend to a CRLF file", "prepend", "a\r\n", "x", "x\r\na\r\n"},
		{"prepend to a file with no newline", "prepend", "a", "x", "x\na"},
		{"prepend of nothing changes nothing", "prepend", "a\n", "", "a\n"},
	}
	for _, c := range cases {
		w := newWorkspace(t)
		w.write("a.txt", c.file, 0o644)
		cs, errs := Plan(batch.Batch{Ops: []batch.Op{contentOp(0, c.op, "a.txt", c.content)}}, w.jail)
		if len(errs) != 0 {
			t.Errorf("%s: errors %+v", c.name, errs)
			continue
		}
		if got := string(cs.Changes[0].After.Data); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
		if f := cs.Files[0]; f.Op != c.op || f.Hash == nil || *f.Hash != short(c.want) {
			t.Errorf("%s: file result %+v", c.name, f)
		}
	}
}

func TestPlanAppendAndPrependFailures(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "a\n", 0o644)
	w.write("bin.dat", "a\x00b", 0o644)
	stale := contentOp(0, "append", "a.txt", "x")
	stale.IfHash = "000000000000"
	cases := map[string]struct {
		op   batch.Op
		code result.Code
	}{
		"append to a missing file":  {contentOp(0, "append", "none.txt", "x"), result.NotFound},
		"prepend to a missing file": {contentOp(0, "prepend", "none.txt", "x"), result.NotFound},
		"stale if_hash":             {stale, result.StaleFile},
		"binary file":               {contentOp(0, "append", "bin.dat", "x"), result.BinaryFile},
	}
	for name, c := range cases {
		_, errs := Plan(batch.Batch{Ops: []batch.Op{c.op}}, w.jail)
		if len(errs) != 1 || errs[0].Code != c.code {
			t.Errorf("%s: %+v, want %s", name, errs, c.code)
		}
	}
	if w.read("a.txt") != "a\n" {
		t.Error("Plan must not write")
	}
}

func TestPlanAppendAndPrependCompose(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "m\n", 0o644)
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{contentOp(0, "prepend", "a.txt", "p"), contentOp(1, "append", "a.txt", "z")}}, w.jail)
	if len(errs) != 0 || string(cs.Changes[0].After.Data) != "p\nm\nz" {
		t.Errorf("errs %+v after %q", errs, cs.Changes[0].After.Data)
	}
	// one prepend, a whole-file overwrite, then an append: the append applies to the new file
	cs, errs = Plan(batch.Batch{Ops: []batch.Op{
		{Index: 0, Op: "overwrite", Path: "a.txt", Content: ptr("n\n")},
		contentOp(1, "append", "a.txt", "o\n"),
	}}, w.jail)
	if len(errs) != 0 || string(cs.Changes[0].After.Data) != "n\no\n" {
		t.Errorf("errs %+v after %q", errs, cs.Changes[0].After.Data)
	}
	// after a remove there is nothing to append to
	_, errs = Plan(batch.Batch{Ops: []batch.Op{{Index: 0, Op: "remove", Path: "a.txt"}, contentOp(1, "append", "a.txt", "x")}}, w.jail)
	if len(errs) != 1 || errs[0].Code != result.NotFound || *errs[0].Op != 1 {
		t.Errorf("append after remove: %+v", errs)
	}
}

func TestPlanTwoAppendsToOnePathInOneBatchOverlap(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "m\n", 0o644)
	_, errs := Plan(batch.Batch{Ops: []batch.Op{contentOp(0, "append", "a.txt", "x\n"), contentOp(1, "append", "a.txt", "y\n")}}, w.jail)
	if len(errs) != 1 || errs[0].Code != result.OverlappingOps {
		t.Errorf("errs = %+v, want overlapping_ops (give one append the whole text)", errs)
	}
}

func ptr(s string) *string { return &s }

func TestPlanAppendAfterEditingTheLastLineComposes(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "a\nb\n", 0o644)
	rr := batch.Op{Index: 0, Op: "replace_range", Path: "a.txt", Lines: [2]int{2, 2}, Content: ptr("B\n"), Guard: edit.Guard{Expect: "b", HasExpect: true}}
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{rr, contentOp(1, "append", "a.txt", "z\n")}}, w.jail)
	if len(errs) != 0 || string(cs.Changes[0].After.Data) != "a\nB\nz\n" {
		t.Errorf("errs %+v after %q, want the edited last line followed by the appended text", errs, cs.Changes[0].After.Data)
	}
}

func TestPlanTolerantReplaceInACRLFFileKeepsEveryCRLF(t *testing.T) {
	w := newWorkspace(t)
	w.write("t.txt", "a\r\n  foo(  a)\r\nb\r\n", 0o644)
	op := batch.Op{Index: 0, Op: "replace", Path: "t.txt", Old: "foo( a)", New: "foo(z)", WSTolerant: true}
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{op}}, w.jail)
	if len(errs) != 0 || string(cs.Changes[0].After.Data) != "a\r\n  foo(z)\r\nb\r\n" {
		t.Errorf("errs %+v after %q", errs, cs.Changes[0].After.Data)
	}
}

// append ends an unterminated last line only if the file still has one after the batch's other
// edits (review finding): deleting or emptying the last line leaves nothing to end.
func TestPlanAppendJudgesTheEndOfTheEditedFile(t *testing.T) {
	cases := map[string]batch.Op{
		"delete_range": {Index: 0, Op: "delete_range", Path: "a.txt", Lines: [2]int{2, 2}, Guard: edit.Guard{Expect: "b", HasExpect: true}},
		"replace":      {Index: 0, Op: "replace", Path: "a.txt", Old: "b", New: ""},
	}
	for name, first := range cases {
		w := newWorkspace(t)
		w.write("a.txt", "a\nb", 0o644)
		cs, errs := Plan(batch.Batch{Ops: []batch.Op{first, contentOp(1, "append", "a.txt", "z")}}, w.jail)
		if len(errs) != 0 || string(cs.Changes[0].After.Data) != "a\nz" {
			t.Errorf("%s: errs %+v after %q, want %q", name, errs, cs.Changes[0].After.Data, "a\nz")
		}
	}
	// still joined when the last line stays unterminated
	w := newWorkspace(t)
	w.write("a.txt", "a\nb", 0o644)
	rep := batch.Op{Index: 0, Op: "replace", Path: "a.txt", Old: "b", New: "B"}
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{rep, contentOp(1, "append", "a.txt", "z")}}, w.jail)
	if len(errs) != 0 || string(cs.Changes[0].After.Data) != "a\nB\nz" {
		t.Errorf("errs %+v after %q", errs, cs.Changes[0].After.Data)
	}
}
