package ops

import (
	"testing"

	"github.com/spekGod/open-write/internal/result"
)

func TestPlanReplaceMatchesAcrossLinesInACRLFFile(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "one\r\ntwo\r\nthree\r\n"},
		replaceOp(0, "f.txt", "one\ntwo", "ONE\nTWO\nEXTRA"))
	if got := after(t, cs, errs); got != "ONE\r\nTWO\r\nEXTRA\r\nthree\r\n" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanCRLFInputIsNotDoubled(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "one\r\ntwo\r\n"},
		replaceOp(0, "f.txt", "one\r\ntwo", "A\r\nB"))
	if got := after(t, cs, errs); got != "A\r\nB\r\n" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanCRLFInputIsConvertedForAnLFFile(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "one\ntwo\n"},
		replaceOp(0, "f.txt", "one\r\ntwo", "A\r\nB"))
	if got := after(t, cs, errs); got != "A\nB\n" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanLineOpsUseTheFilesLineEndings(t *testing.T) {
	file := map[string]string{"f.txt": "a\r\nb\r\nc\r\n"}
	cs, errs, _ := planBatch(t, file, withContent(withExpect(rangeOp(0, "replace_range", "f.txt", 2, 3), "b\nc"), "X\nY"))
	if got := after(t, cs, errs); got != "a\r\nX\r\nY\r\n" {
		t.Errorf("replace_range: after = %q", got)
	}
	cs, errs, _ = planBatch(t, file, withExpect(insertOp(0, 1, "N\nM"), "a\r\n"))
	if got := after(t, cs, errs); got != "a\r\nN\r\nM\r\nb\r\nc\r\n" {
		t.Errorf("insert_after: after = %q", got)
	}
	cs, errs, _ = planBatch(t, file, withExpect(rangeOp(0, "delete_range", "f.txt", 1, 1), "a"))
	if got := after(t, cs, errs); got != "b\r\nc\r\n" {
		t.Errorf("delete_range: after = %q", got)
	}
}

func TestPlanInsertAfterAnUnterminatedLastLineInACRLFFile(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "a\r\nb"}, withExpect(insertOp(0, 2, "Z"), "b"))
	if got := after(t, cs, errs); got != "a\r\nb\r\nZ" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanRangeHashStillCoversTheRawBytes(t *testing.T) {
	o := withContent(withHash(rangeOp(0, "replace_range", "f.txt", 1, 1), short("a\r\n")), "X\n")
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "a\r\nb\r\n"}, o)
	if got := after(t, cs, errs); got != "X\r\nb\r\n" {
		t.Errorf("after = %q", got)
	}
	o = withContent(withHash(rangeOp(0, "replace_range", "f.txt", 1, 1), short("a\n")), "X\n") // hash of the LF form
	cs, errs, _ = planBatch(t, map[string]string{"f.txt": "a\r\nb\r\n"}, o)
	expectErrors(t, cs, errs, nil, result.StaleRange)
}

func TestPlanMixedLineEndingsGetExactMatchingAndNoConversion(t *testing.T) {
	file := map[string]string{"f.txt": "a\r\nb\nc\r\n"}
	cs, errs, _ := planBatch(t, file, replaceOp(0, "f.txt", "a\nb", "X"))
	expectErrors(t, cs, errs, nil, result.NoMatch)
	cs, errs, _ = planBatch(t, file, replaceOp(0, "f.txt", "a\r\nb", "X\nY"))
	if got := after(t, cs, errs); got != "X\nY\nc\r\n" {
		t.Errorf("after = %q, want the new text written as given", got)
	}
}

func TestPlanFileWithoutNewlinesGetsNoConversion(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "abc"}, replaceOp(0, "f.txt", "b", "X\r\nY"))
	if got := after(t, cs, errs); got != "aX\r\nYc" {
		t.Errorf("after = %q", got)
	}
}

func TestPlanLoneCarriageReturnIsNotANewline(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "a\rb\n"}, replaceOp(0, "f.txt", "a\nb", "X"))
	expectErrors(t, cs, errs, nil, result.NoMatch)
}

func TestPlanCRLFOnlyAppliesToEdits(t *testing.T) {
	o := withContent(op(0, "overwrite", "f.txt"), "x\ny\n")
	cs, errs, _ := planBatch(t, map[string]string{"f.txt": "a\r\nb\r\n"}, o)
	if got := after(t, cs, errs); got != "x\ny\n" {
		t.Errorf("overwrite must write content exactly, got %q", got)
	}
}
