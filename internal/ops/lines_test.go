package ops

import (
	"testing"

	"github.com/spekGod/open-write/internal/batch"
	"github.com/spekGod/open-write/internal/result"
)

func rangeOp(index int, kind, path string, a, b int) batch.Op {
	return batch.Op{Index: index, Op: kind, Path: path, Lines: [2]int{a, b}}
}

func withHash(o batch.Op, h string) batch.Op { o.Guard.RangeHash = h; return o }

func withExpect(o batch.Op, e string) batch.Op { o.Guard.Expect, o.Guard.HasExpect = e, true; return o }

func withContent(o batch.Op, c string) batch.Op { o.Content = &c; return o }

// planOne plans a single op against a fresh workspace holding path with content.
func planOne(t *testing.T, content string, o batch.Op) (ChangeSet, []result.Error) {
	t.Helper()
	w := newWorkspace(t)
	w.write("f.txt", content, 0o644)
	return Plan(batch.Batch{Ops: []batch.Op{o}}, w.jail)
}

func after(t *testing.T, cs ChangeSet, errs []result.Error) string {
	t.Helper()
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	return string(cs.Changes[0].After.Data)
}

func TestPlanReplaceRangeWithRangeHash(t *testing.T) {
	o := withContent(withHash(rangeOp(0, "replace_range", "f.txt", 2, 3), short("beta\ngamma\n")), "X\nY\n")
	cs, errs := planOne(t, "alpha\nbeta\ngamma\ndelta\n", o)
	if got := after(t, cs, errs); got != "alpha\nX\nY\ndelta\n" {
		t.Errorf("after = %q", got)
	}
	if f := cs.Files[0]; f.Op != "replace_range" || f.Added != 2 || f.Removed != 2 || *f.Hash != short("alpha\nX\nY\ndelta\n") {
		t.Errorf("file result = %+v", f)
	}
}

func TestPlanReplaceRangeWithExpectNeedsNoFinalNewline(t *testing.T) {
	o := withContent(withExpect(rangeOp(0, "replace_range", "f.txt", 2, 3), "beta\ngamma"), "X\n")
	cs, errs := planOne(t, "alpha\nbeta\ngamma\ndelta\n", o)
	if got := after(t, cs, errs); got != "alpha\nX\ndelta\n" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanReplaceRangeAddsMissingNewlineExceptAtEndOfUnterminatedFile(t *testing.T) {
	mid := withContent(withExpect(rangeOp(0, "replace_range", "f.txt", 2, 2), "b"), "Z")
	cs, errs := planOne(t, "a\nb\nc\n", mid)
	if got := after(t, cs, errs); got != "a\nZ\nc\n" {
		t.Errorf("middle: after = %q", got)
	}
	end := withContent(withExpect(rangeOp(0, "replace_range", "f.txt", 2, 2), "b"), "Z")
	cs, errs = planOne(t, "a\nb", end)
	if got := after(t, cs, errs); got != "a\nZ" {
		t.Errorf("end of unterminated file: after = %q, want no newline added", got)
	}
	endNL := withContent(withExpect(rangeOp(0, "replace_range", "f.txt", 2, 2), "b"), "Z\n")
	cs, errs = planOne(t, "a\nb", endNL)
	if got := after(t, cs, errs); got != "a\nZ\n" {
		t.Errorf("content given with a newline is written as given: after = %q", got)
	}
}

func TestPlanDeleteRange(t *testing.T) {
	o := withExpect(rangeOp(0, "delete_range", "f.txt", 2, 3), "beta\ngamma\n")
	cs, errs := planOne(t, "alpha\nbeta\ngamma\ndelta\n", o)
	if got := after(t, cs, errs); got != "alpha\ndelta\n" {
		t.Errorf("after = %q", got)
	}
	if f := cs.Files[0]; f.Added != 0 || f.Removed != 2 {
		t.Errorf("counts = +%d -%d", f.Added, f.Removed)
	}
	all := withExpect(rangeOp(0, "delete_range", "f.txt", 1, 2), "a\nb\n")
	cs, errs = planOne(t, "a\nb\n", all)
	if got := after(t, cs, errs); got != "" || !cs.Changes[0].After.Exists {
		t.Errorf("deleting every line must leave an empty file, got %q exists=%v", got, cs.Changes[0].After.Exists)
	}
}

func TestPlanRangeGuardFailureIsStaleRangeWithCurrentLines(t *testing.T) {
	o := withContent(withHash(rangeOp(0, "replace_range", "f.txt", 2, 3), "000000000000"), "X\n")
	cs, errs := planOne(t, "alpha\nbeta\ngamma\ndelta\n", o)
	expectErrors(t, cs, errs, nil, result.StaleRange)
	e := errs[0]
	if e.CurrentHash != short("beta\ngamma\n") || len(e.CurrentLines) != 2 || e.CurrentLines[0] != "beta" || e.CurrentLines[1] != "gamma" {
		t.Errorf("current = %q %q", e.CurrentHash, e.CurrentLines)
	}
	byText := withExpect(rangeOp(0, "delete_range", "f.txt", 2, 2), "BETA")
	cs, errs = planOne(t, "alpha\nbeta\n", byText)
	expectErrors(t, cs, errs, nil, result.StaleRange)
}

func TestPlanRangeOutsideTheFile(t *testing.T) {
	for _, r := range [][2]int{{1, 4}, {3, 3}, {5, 6}} {
		o := withExpect(rangeOp(0, "delete_range", "f.txt", r[0], r[1]), "x")
		cs, errs := planOne(t, "a\nb\n", o)
		expectErrors(t, cs, errs, nil, result.RangeOutOfBounds)
	}
	o := withExpect(rangeOp(0, "delete_range", "f.txt", 1, 1), "")
	cs, errs := planOne(t, "", o)
	expectErrors(t, cs, errs, nil, result.RangeOutOfBounds)
}

func TestPlanRangeOpsShareTheFileLevelChecks(t *testing.T) {
	w := newWorkspace(t)
	w.write("bin.dat", "a\x00\nb\n", 0o644)
	stale := withExpect(rangeOp(0, "delete_range", "f.txt", 1, 1), "a")
	stale.IfHash = "000000000000"
	w.write("f.txt", "a\n", 0o644)
	for _, c := range []struct {
		name string
		op   batch.Op
		want result.Code
	}{
		{"missing file", withExpect(rangeOp(0, "delete_range", "nope.txt", 1, 1), "a"), result.NotFound},
		{"binary", withExpect(rangeOp(0, "delete_range", "bin.dat", 2, 2), "b"), result.BinaryFile},
		{"if_hash", stale, result.StaleFile},
	} {
		t.Run(c.name, func(t *testing.T) {
			cs, errs := Plan(batch.Batch{Ops: []batch.Op{c.op}}, w.jail)
			expectErrors(t, cs, errs, nil, c.want)
		})
	}
}

func TestPlanReplaceRangeFromContentFile(t *testing.T) {
	w := newWorkspace(t)
	w.write("f.txt", "a\nb\nc\n", 0o644)
	w.write("src.txt", "NEW\n", 0o644)
	o := withExpect(rangeOp(0, "replace_range", "f.txt", 2, 2), "b")
	o.ContentFile = "src.txt"
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{o}}, w.jail)
	if got := after(t, cs, errs); got != "a\nNEW\nc\n" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanReplaceRangeInTheMiddleOfAFileWithoutFinalNewlineStillAddsOne(t *testing.T) {
	o := withContent(withExpect(rangeOp(0, "replace_range", "f.txt", 2, 2), "b"), "Z")
	cs, errs := planOne(t, "a\nb\nc", o)
	if got := after(t, cs, errs); got != "a\nZ\nc" {
		t.Errorf("after = %q, want the missing newline added before c", got)
	}
}

func TestPlanReplaceRangeWithEmptyContentDeletesTheLines(t *testing.T) {
	o := withContent(withExpect(rangeOp(0, "replace_range", "f.txt", 2, 2), "b"), "")
	cs, errs := planOne(t, "a\nb\nc\n", o)
	if got := after(t, cs, errs); got != "a\nc\n" {
		t.Errorf("after = %q", got)
	}
}

func insertOp(index int, line int, content string) batch.Op {
	return batch.Op{Index: index, Op: "insert_after", Path: "f.txt", Line: line, Content: &content}
}

func TestPlanInsertAfterLineZeroGoesFirstWithoutAGuard(t *testing.T) {
	cs, errs := planOne(t, "a\nb\n", insertOp(0, 0, "top\n"))
	if got := after(t, cs, errs); got != "top\na\nb\n" {
		t.Errorf("after = %q", got)
	}
	if f := cs.Files[0]; f.Op != "insert_after" || f.Added != 1 || f.Removed != 0 {
		t.Errorf("file result = %+v", f)
	}
}

func TestPlanInsertAfterLineZeroIntoEmptyFile(t *testing.T) {
	cs, errs := planOne(t, "", insertOp(0, 0, "top"))
	if got := after(t, cs, errs); got != "top\n" {
		t.Errorf("after = %q, want a newline added to an empty file", got)
	}
}

func TestPlanInsertAfterGuardedLine(t *testing.T) {
	byHash := withHash(insertOp(0, 2, "X\n"), short("b\n"))
	cs, errs := planOne(t, "a\nb\nc\n", byHash)
	if got := after(t, cs, errs); got != "a\nb\nX\nc\n" {
		t.Errorf("by range_hash: after = %q", got)
	}
	byText := withExpect(insertOp(0, 1, "X\n"), "a")
	cs, errs = planOne(t, "a\nb\nc\n", byText)
	if got := after(t, cs, errs); got != "a\nX\nb\nc\n" {
		t.Errorf("by expect: after = %q", got)
	}
}

func TestPlanInsertAfterAddsAMissingNewlineMidFile(t *testing.T) {
	cs, errs := planOne(t, "a\nb\nc\n", withExpect(insertOp(0, 1, "X"), "a"))
	if got := after(t, cs, errs); got != "a\nX\nb\nc\n" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanInsertAfterTheLastLine(t *testing.T) {
	cs, errs := planOne(t, "a\nb\n", withExpect(insertOp(0, 2, "Z"), "b"))
	if got := after(t, cs, errs); got != "a\nb\nZ\n" {
		t.Errorf("terminated file: after = %q", got)
	}
	cs, errs = planOne(t, "a\nb", withExpect(insertOp(0, 2, "Z"), "b"))
	if got := after(t, cs, errs); got != "a\nb\nZ" {
		t.Errorf("unterminated file: after = %q, want b terminated and Z left unterminated", got)
	}
	cs, errs = planOne(t, "a\nb", withExpect(insertOp(0, 2, "Z\n"), "b"))
	if got := after(t, cs, errs); got != "a\nb\nZ\n" {
		t.Errorf("unterminated file, content with newline: after = %q", got)
	}
}

func TestPlanInsertAfterEmptyContentChangesNothing(t *testing.T) {
	cs, errs := planOne(t, "a\nb", withExpect(insertOp(0, 2, ""), "b"))
	if got := after(t, cs, errs); got != "a\nb" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanInsertAfterGuardFailureAndBounds(t *testing.T) {
	cs, errs := planOne(t, "a\nb\n", withExpect(insertOp(0, 2, "X\n"), "WRONG"))
	expectErrors(t, cs, errs, nil, result.StaleRange)
	if errs[0].CurrentHash != short("b\n") || len(errs[0].CurrentLines) != 1 || errs[0].CurrentLines[0] != "b" {
		t.Errorf("current = %q %q", errs[0].CurrentHash, errs[0].CurrentLines)
	}
	cs, errs = planOne(t, "a\nb\n", withExpect(insertOp(0, 3, "X\n"), "x"))
	expectErrors(t, cs, errs, nil, result.RangeOutOfBounds)
	cs, errs = planOne(t, "", withExpect(insertOp(0, 1, "X\n"), "x"))
	expectErrors(t, cs, errs, nil, result.RangeOutOfBounds)
}
