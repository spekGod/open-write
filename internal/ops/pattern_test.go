package ops

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spekGod/open-write/internal/batch"
	"github.com/spekGod/open-write/internal/edit"
	"github.com/spekGod/open-write/internal/result"
)

func allOcc() edit.Occurrence { return edit.Occurrence{Kind: edit.OccAll} }

func planOK(t *testing.T, w *workspace, o batch.Op) ChangeSet {
	t.Helper()
	cs, errs := Plan(batch.Batch{Ops: []batch.Op{o}}, w.jail)
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	return cs
}

func TestPlanReplaceWordKeepsLongerIdentifiers(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.js", "fmtPrice(x); myfmtPrice(y); fmtPrice(z)\n", 0o644)
	o := replaceOp(0, "a.js", "fmtPrice", "formatPrice")
	o.Word, o.Occurrence = true, allOcc()
	cs := planOK(t, w, o)
	if got, want := string(cs.Changes[0].After.Data), "formatPrice(x); myfmtPrice(y); formatPrice(z)\n"; got != want {
		t.Errorf("after = %q, want %q", got, want)
	}
}

func TestPlanReplaceRegexExpandsGroups(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "from=1 to=2\n", 0o644)
	o := replaceOp(0, "a.txt", `(\w+)=(\d)`, "$2:$1")
	o.Regex, o.Occurrence = true, allOcc()
	cs := planOK(t, w, o)
	if got, want := string(cs.Changes[0].After.Data), "1:from 2:to\n"; got != want {
		t.Errorf("after = %q, want %q", got, want)
	}
}

func TestPlanReplaceRegexNewlinesFollowACRLFFile(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "a=1\r\nb=2\r\n", 0o644)
	o := replaceOp(0, "a.txt", `a=(\d)`, "a=$1\nx=$1")
	o.Regex = true
	cs := planOK(t, w, o)
	if got, want := string(cs.Changes[0].After.Data), "a=1\r\nx=1\r\nb=2\r\n"; got != want {
		t.Errorf("after = %q, want %q", got, want)
	}
}

func TestPlanReplaceRegexNoMatchIsNoMatch(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.txt", "abc\n", 0o644)
	o := replaceOp(0, "a.txt", `\d+`, "n")
	o.Regex = true
	_, errs := Plan(batch.Batch{Ops: []batch.Op{o}}, w.jail)
	if len(errs) != 1 || errs[0].Code != result.NoMatch || errs[0].Path != "a.txt" {
		t.Fatalf("errs = %+v, want one no_match on a.txt", errs)
	}
}

func globOp(index int, pattern, old, new string) batch.Op {
	return batch.Op{Index: index, Op: "replace", Glob: pattern, Old: old, New: new, Occurrence: allOcc()}
}

func changedPaths(cs ChangeSet) map[string]string {
	out := map[string]string{}
	for _, c := range cs.Changes {
		out[c.Path.Rel] = string(c.After.Data)
	}
	return out
}

func TestPlanGlobEditsEveryMatchingFileAndLeavesTheRest(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.js", "let foo = 1\n", 0o644)
	w.write("sub/b.js", "no match here\n", 0o644)
	w.write("sub/deep/c.js", "foo(foo)\n", 0o644)
	w.write("d.txt", "foo\n", 0o644)
	cs := planOK(t, w, globOp(0, "**/*.js", "foo", "bar"))
	want := map[string]string{"a.js": "let bar = 1\n", "sub/deep/c.js": "bar(bar)\n"}
	got := changedPaths(cs)
	if len(got) != len(want) {
		t.Fatalf("changed = %v, want %v", got, want)
	}
	for p, c := range want {
		if got[p] != c {
			t.Errorf("%s = %q, want %q", p, got[p], c)
		}
	}
	if len(cs.Files) != 2 || cs.Files[0].Path != "a.js" || cs.Files[1].Path != "sub/deep/c.js" {
		t.Errorf("files = %+v, want a.js then sub/deep/c.js", cs.Files)
	}
}

func TestPlanGlobStaysInsideItsDirectory(t *testing.T) {
	w := newWorkspace(t)
	w.write("src/a.js", "foo\n", 0o644)
	w.write("src/x/b.js", "foo\n", 0o644)
	w.write("lib/c.js", "foo\n", 0o644)
	cs := planOK(t, w, globOp(0, "src/*.js", "foo", "bar"))
	if got := changedPaths(cs); len(got) != 1 || got["src/a.js"] != "bar\n" {
		t.Errorf("changed = %v, want only src/a.js", got)
	}
}

func TestPlanGlobSkipsDeniedSymlinkedBinaryAndOversizeFiles(t *testing.T) {
	w := newWorkspace(t)
	w.write("ok.txt", "foo\n", 0o644)
	w.write(".env", "foo\n", 0o644)
	w.write(".git/config", "foo\n", 0o644)
	w.write("bin.dat", "foo\x00foo", 0o644)
	w.write("real.txt", "foo\n", 0o644)
	if err := os.Symlink(filepath.Join(w.root, "real.txt"), filepath.Join(w.root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	w.write("sub/in.txt", "foo\n", 0o644)
	if err := os.Symlink(filepath.Join(w.root, "sub"), filepath.Join(w.root, "linkdir")); err != nil {
		t.Fatal(err)
	}
	w.jail.Limits.MaxFile = 100
	w.write("big.txt", "foo\n"+string(repeat('x', 200)), 0o644)
	cs := planOK(t, w, globOp(0, "**", "foo", "bar"))
	got := changedPaths(cs)
	if len(got) != 3 || got["ok.txt"] != "bar\n" || got["real.txt"] != "bar\n" || got["sub/in.txt"] != "bar\n" {
		t.Errorf("changed = %v, want ok.txt, real.txt and sub/in.txt only", got)
	}
}

func repeat(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}

func TestPlanGlobNoFileWithTheTextIsNoMatch(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.js", "nothing\n", 0o644)
	_, errs := Plan(batch.Batch{Ops: []batch.Op{globOp(3, "*.js", "foo", "bar")}}, w.jail)
	if len(errs) != 1 || errs[0].Code != result.NoMatch || errs[0].Op == nil || *errs[0].Op != 3 {
		t.Fatalf("errs = %+v, want one no_match on op 3", errs)
	}
}

func TestPlanGlobFailsWholeBatchOnAnAmbiguousExplicitOccurrence(t *testing.T) {
	w := newWorkspace(t)
	w.write("a.js", "foo foo\n", 0o644)
	o := globOp(0, "*.js", "foo", "bar")
	o.Occurrence = edit.Occurrence{} // only
	_, errs := Plan(batch.Batch{Ops: []batch.Op{o}}, w.jail)
	if len(errs) != 1 || errs[0].Code != result.AmbiguousMatch || errs[0].Path != "a.js" {
		t.Fatalf("errs = %+v, want one ambiguous_match on a.js", errs)
	}
}

func TestPlanGlobComposesWithAnEarlierCreateInTheSameBatch(t *testing.T) {
	w := newWorkspace(t)
	b := batch.Batch{Ops: []batch.Op{
		{Index: 0, Op: "create", Path: "new.js", Content: str("foo\n")},
		globOp(1, "*.js", "foo", "bar"),
	}}
	// the glob sees disk, not the batch: new.js does not exist yet, so nothing matches
	if _, errs := Plan(b, w.jail); len(errs) != 1 || errs[0].Code != result.NoMatch {
		t.Fatalf("errs = %+v, want no_match: a glob matches files on disk", errs)
	}
}
