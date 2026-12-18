package ops

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/spekGod/open-write/internal/diff"
	"github.com/spekGod/open-write/internal/edit"

	"github.com/spekGod/open-write/internal/batch"
	"github.com/spekGod/open-write/internal/result"
)

func planBatch(t *testing.T, files map[string]string, ops ...batch.Op) (ChangeSet, []result.Error, *workspace) {
	t.Helper()
	w := newWorkspace(t)
	for p, c := range files {
		w.write(p, c, 0o644)
	}
	cs, errs := Plan(batch.Batch{Ops: ops}, w.jail)
	return cs, errs, w
}

func at(o batch.Op, path string) batch.Op { o.Path = path; return o }

func TestPlanTwoReplacesBothAddressTheOriginalText(t *testing.T) {
	// The second replace's old text only exists in the original, not after the first one runs.
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "one\ntwo\nthree\n"},
		replaceOp(0, "f.txt", "one", "two"), // would make "two" ambiguous if edits ran in sequence
		replaceOp(1, "f.txt", "three", "3"))
	if got := after(t, cs, errs); got != "two\ntwo\n3\n" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanLineOpsAllUseOriginalLineNumbers(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "l1\nl2\nl3\nl4\nl5\n"},
		withExpect(rangeOp(0, "delete_range", "f.txt", 2, 2), "l2"),
		withContent(withExpect(rangeOp(1, "replace_range", "f.txt", 4, 4), "l4"), "L4\n"),
		withExpect(insertOp(2, 5, "end\n"), "l5"),
		insertOp(3, 0, "top\n"))
	if got := after(t, cs, errs); got != "top\nl1\nl3\nL4\nl5\nend\n" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanEditsOfOneFileShareTheFinalHashAndKeepTheirOwnCounts(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "a\nb\nc\n"},
		withExpect(rangeOp(0, "delete_range", "f.txt", 1, 1), "a"),
		withContent(withExpect(rangeOp(1, "replace_range", "f.txt", 3, 3), "c"), "C1\nC2\n"))
	if got := after(t, cs, errs); got != "b\nC1\nC2\n" {
		t.Fatalf("after = %q", got)
	}
	f0, f1 := cs.Files[0], cs.Files[1]
	if *f0.Hash != short("b\nC1\nC2\n") || *f1.Hash != *f0.Hash {
		t.Errorf("hashes = %v %v, want both %s", *f0.Hash, *f1.Hash, short("b\nC1\nC2\n"))
	}
	if f0.Added != 0 || f0.Removed != 1 || f1.Added != 2 || f1.Removed != 1 {
		t.Errorf("counts = %+v %+v", f0, f1)
	}
}

func TestPlanOverlappingEditsAreReportedOnTheLaterOp(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "alpha beta\ngamma\n"},
		replaceOp(0, "f.txt", "alpha", "A"),
		replaceOp(1, "f.txt", "beta", "B")) // same line
	expectErrors(t, cs, errs, nil, result.OverlappingOps)
	if *errs[0].Op != 1 || errs[0].Path != "f.txt" {
		t.Errorf("error = %+v, want op 1 on f.txt", errs[0])
	}
	if result.OverlappingOps.Class() != 1 {
		t.Error("overlapping_ops must be class 1")
	}
}

func TestPlanRangeAndTextEditsOnTheSameLineOverlap(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "a\nb\nc\n"},
		withExpect(rangeOp(0, "delete_range", "f.txt", 2, 3), "b\nc"),
		replaceOp(1, "f.txt", "c", "C"))
	expectErrors(t, cs, errs, nil, result.OverlappingOps)
}

func TestPlanInsertNextToAReplacedLineIsFine(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "a\nb\nc\n"},
		withContent(withExpect(rangeOp(0, "replace_range", "f.txt", 2, 2), "b"), "B\n"),
		withExpect(insertOp(1, 2, "after\n"), "b"))
	if got := after(t, cs, errs); got != "a\nB\nafter\nc\n" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanManyMatchesOfOneReplaceMayShareALine(t *testing.T) {
	o := replaceOp(0, "f.txt", "ab", "X")
	o.Occurrence = edit.Occurrence{Kind: edit.OccAll}
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "ab ab ab\n"}, o)
	if got := after(t, cs, errs); got != "X X X\n" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanEditsAfterCreateAndOverwriteAddressTheNewContent(t *testing.T) {
	created := withContent(op(0, "create", "n.txt"), "x\ny\n")
	cs, errs, _ := planBatch(t, nil, created, replaceOp(1, "n.txt", "y", "Y"))
	if got := after(t, cs, errs); got != "x\nY\n" {
		t.Errorf("create then replace: after = %q", got)
	}
	over := withContent(op(0, "overwrite", "f.txt"), "fresh\n")
	cs, errs, _ = planBatch(t, map[string]string{"f.txt": "old\n"}, over, replaceOp(1, "f.txt", "fresh", "FRESH"))
	if got := after(t, cs, errs); got != "FRESH\n" {
		t.Errorf("overwrite then replace: after = %q", got)
	}
}

func TestPlanAnEditBeforeAWholeFileOpStartsANewSegment(t *testing.T) {
	over := withContent(op(2, "overwrite", "f.txt"), "new\nlines\n")
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "a\nb\n"},
		replaceOp(0, "f.txt", "a", "A"),
		replaceOp(1, "f.txt", "b", "B"),
		over,
		replaceOp(3, "f.txt", "lines", "LINES"))
	if got := after(t, cs, errs); got != "new\nLINES\n" {
		t.Errorf("after = %q", got)
	}
	if *cs.Files[0].Hash != short("A\nB\n") || *cs.Files[3].Hash != short("new\nLINES\n") {
		t.Errorf("each segment reports its own hash: %q %q", *cs.Files[0].Hash, *cs.Files[3].Hash)
	}
}

func TestPlanEditAfterRemoveIsNotFound(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "a\n"},
		op(0, "remove", "f.txt"), replaceOp(1, "f.txt", "a", "b"))
	expectErrors(t, cs, errs, nil, result.NotFound)
}

func TestPlanIfHashOnAnEditChecksTheSegmentStart(t *testing.T) {
	o1 := replaceOp(0, "f.txt", "a", "A")
	o2 := replaceOp(1, "f.txt", "c", "C")
	o2.IfHash = short("a\nb\nc\n") // the content before op 0's edit; both ops address the original
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "a\nb\nc\n"}, o1, o2)
	if got := after(t, cs, errs); got != "A\nb\nC\n" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanEditsToDifferentFilesAreIndependent(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"a.txt": "x\n", "b.txt": "x\n"},
		replaceOp(0, "a.txt", "x", "1"), replaceOp(1, "b.txt", "x", "2"), replaceOp(2, "a.txt", "1", "3"))
	// op 2 addresses a.txt's original text, where "1" does not exist.
	expectErrors(t, cs, errs, nil, result.NoMatch)
}

// Per-op line counts must not re-process the whole file for every op.
func TestPlanManyEditsToABigFileIsLinear(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 100000; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	var ops []batch.Op
	for i := 0; i < 2000; i++ {
		ops = append(ops, replaceOp(i, "big.txt", fmt.Sprintf("line %d\n", i*50), fmt.Sprintf("LINE %d\n", i*50)))
	}
	start := time.Now()
	cs, errs, _ := planBatch(t, map[string]string{"big.txt": b.String()}, ops...)
	if len(errs) != 0 {
		t.Fatalf("errs = %+v", errs[0])
	}
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Errorf("planning took %v, want well under 1.5s", d)
	}
	for _, f := range cs.Files {
		if f.Added != 1 || f.Removed != 1 {
			t.Fatalf("each op changes one line: %+v", f)
		}
	}
}

// A single op's counts equal the counts of diffing the whole file before and after it. The files
// have distinct lines: with many repeated lines a whole-file diff may find an alignment a line or
// two cheaper than the changed windows diffed separately, and that is accepted.
func TestPerOpCountsMatchAWholeFileDiff(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	repls := []string{"", "\n", "X", "X\n", "\nX", "\r\n", "Y\nZ\n"}
	for trial := 0; trial < 3000; trial++ {
		var b strings.Builder
		n := 1 + rng.Intn(30)
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "word%d", i*7)
			if i < n-1 || rng.Intn(2) == 0 {
				b.WriteString("\n")
			}
		}
		src := b.String()
		// a piece of one line, optionally with its newline: unique in the file
		w := rng.Intn(n)
		old := fmt.Sprintf("ord%d", w*7)
		if rng.Intn(2) == 0 {
			old += "\n"
		}
		repl := repls[rng.Intn(len(repls))]
		op := withOcc(replaceOp(0, "f.txt", old, repl), edit.Occurrence{Kind: edit.OccAll})
		cs, errs, _ := planBatch(t, map[string]string{"f.txt": src}, op)
		if len(errs) != 0 {
			continue // the last word has no newline to match
		}
		wantA, wantR := diff.Counts([]byte(src), cs.Changes[0].After.Data)
		if f := cs.Files[0]; f.Added != wantA || f.Removed != wantR {
			t.Fatalf("src %q old %q repl %q: counts %d/%d, whole-file diff %d/%d", src, old, repl, f.Added, f.Removed, wantA, wantR)
		}
	}
}

// Edits on neighbouring lines are counted together: with repeated lines, separate windows can
// pair lines differently from the whole file and over-count.
func TestPerOpCountsOfEditsOnNeighbouringLines(t *testing.T) {
	src := "ab\r\n\nabbb\n\nab\r\nabbb\n\nab\r\n\r\n\na\r\nab\n\r\ncaab\nc\r\n\ncc\r\nc\n\n\n"
	op := withOcc(replaceOp(0, "f.txt", "\nc", "\n\n"), edit.Occurrence{Kind: edit.OccAll})
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": src}, op)
	if len(errs) != 0 {
		t.Fatalf("errs = %+v", errs)
	}
	wantA, wantR := diff.Counts([]byte(src), cs.Changes[0].After.Data)
	if f := cs.Files[0]; f.Added != wantA || f.Removed != wantR {
		t.Fatalf("counts %d/%d, whole-file diff %d/%d", f.Added, f.Removed, wantA, wantR)
	}
}
