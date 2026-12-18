package ops

import (
	"strings"
	"testing"
)

func TestWithDiffsCarriesOneNetDiffPerPathOnItsFirstEntry(t *testing.T) {
	cs, errs, _ := planBatch(t, map[string]string{"a.txt": "one\ntwo\nthree\n", "same.txt": "x\n"},
		replaceOp(0, "a.txt", "one", "ONE"),
		replaceOp(1, "a.txt", "three", "THREE"),
		withContent(op(2, "create", "n.txt"), "new\n"),
		replaceOp(3, "same.txt", "x", "x"),
		withContent(op(4, "create", "t.txt"), "tmp\n"),
		op(5, "remove", "t.txt"))
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	files := cs.WithDiffs()
	if len(files) != len(cs.Files) {
		t.Fatalf("got %d entries, want %d", len(files), len(cs.Files))
	}
	if want := "--- a/a.txt\n+++ b/a.txt\n@@ -1,3 +1,3 @@\n-one\n+ONE\n two\n-three\n+THREE\n"; files[0].Diff != want {
		t.Errorf("a.txt diff = %q", files[0].Diff)
	}
	if files[1].Diff != "" {
		t.Errorf("second op on a.txt must carry no diff, got %q", files[1].Diff)
	}
	if want := "--- /dev/null\n+++ b/n.txt\n@@ -0,0 +1 @@\n+new\n"; files[2].Diff != want {
		t.Errorf("create diff = %q", files[2].Diff)
	}
	for _, i := range []int{3, 4, 5} {
		if files[i].Diff != "" {
			t.Errorf("entry %d has no net change and must carry no diff, got %q", i, files[i].Diff)
		}
	}
	if cs.Files[0].Diff != "" {
		t.Error("WithDiffs must not modify the change set")
	}
}

func TestWithDiffsDoesNotDumpBinaryContent(t *testing.T) {
	bin := "a\x00b\x01\n"
	cs, errs, _ := planBatch(t, map[string]string{"b.bin": "old\x00\n"},
		withContent(op(0, "overwrite", "b.bin"), bin))
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	d := cs.WithDiffs()[0].Diff
	if d != "Binary files a/b.bin and b/b.bin differ\n" || strings.Contains(d, "\x00") {
		t.Errorf("diff = %q", d)
	}
}
