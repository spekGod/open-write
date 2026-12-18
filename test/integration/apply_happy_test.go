package integration

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Spec 9.1: the success result has id, root, dry_run false and one entry per op with hash and counts.
func TestApplyResultShape(t *testing.T) {
	w := newWorkspace(t, true)
	w.write("b.txt", "old1\nold2\n", 0o644)
	w.write("c.txt", "1\n2\n3\n", 0o644)
	o := w.apply(create("src/a.txt", "one\ntwo\n"), overwrite("b.txt", "new\n"), remove("c.txt"))
	wantOK(t, o)
	if o.R.ID == nil || !idRe.MatchString(*o.R.ID) || o.R.Root != w.dir || o.R.DryRun {
		t.Fatalf("id/root/dry_run wrong: %s", o.Raw)
	}
	if len(o.R.Files) != 3 {
		t.Fatalf("files = %+v", o.R.Files)
	}
	f := o.R.Files
	if f[0].Path != "src/a.txt" || f[0].Op != "create" || f[0].Added != 2 || f[0].Removed != 0 || f[0].Hash == nil || *f[0].Hash != short("one\ntwo\n") {
		t.Errorf("create entry = %+v", f[0])
	}
	if f[1].Op != "overwrite" || f[1].Added != 1 || f[1].Removed != 2 || *f[1].Hash != short("new\n") {
		t.Errorf("overwrite entry = %+v", f[1])
	}
	if f[2].Op != "remove" || f[2].Hash != nil || f[2].Added != 0 || f[2].Removed != 3 {
		t.Errorf("remove entry = %+v", f[2])
	}
	if !strings.Contains(o.Raw, `"hash":null`) {
		t.Errorf("a removed file reports a JSON null hash: %s", o.Raw)
	}
	if strings.Contains(o.Raw, "one") || strings.Contains(o.Raw, "new\\n") {
		t.Errorf("file content must never be echoed: %s", o.Raw)
	}
}

func TestCreateNewFile(t *testing.T) {
	w := newWorkspace(t, false)
	wantOK(t, w.apply(create("a.txt", "hello\n")))
	if got := w.mustRead("a.txt"); got != "hello\n" {
		t.Errorf("a.txt = %q", got)
	}
	if m := w.mode("a.txt"); m != 0o644 {
		t.Errorf("default mode = %v, want 0644", m)
	}
}

func TestCreateMakesNestedParents(t *testing.T) {
	w := newWorkspace(t, false)
	wantOK(t, w.apply(create("a/b/c/d/e.txt", "deep\n")))
	if w.mustRead("a/b/c/d/e.txt") != "deep\n" {
		t.Errorf("nested file missing")
	}
	for _, d := range []string{"a", "a/b", "a/b/c", "a/b/c/d"} {
		if info, err := os.Stat(w.abs(d)); err != nil || !info.IsDir() || info.Mode().Perm() != 0o755 {
			t.Errorf("%s: %v %v", d, info, err)
		}
	}
}

func TestOverwriteReplacesWholeContent(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "old content that is long\nmore\n", 0o644)
	wantOK(t, w.apply(overwrite("a.txt", "x")))
	if got := w.mustRead("a.txt"); got != "x" {
		t.Errorf("a.txt = %q", got)
	}
}

func TestRemoveFile(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "x\n", 0o644)
	w.write("keep.txt", "y\n", 0o644)
	wantOK(t, w.apply(remove("a.txt")))
	if w.exists("a.txt") || w.mustRead("keep.txt") != "y\n" {
		t.Errorf("remove touched the wrong files: %v", w.snapshot())
	}
}

func TestRemoveLeavesEmptyParentDirectory(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("d/a.txt", "x\n", 0o644)
	wantOK(t, w.apply(remove("d/a.txt")))
	if info, err := os.Stat(w.abs("d")); err != nil || !info.IsDir() {
		t.Errorf("remove must not delete the parent directory it did not create: %v", err)
	}
}

// Empty content is a valid file, distinct from missing content.
func TestEmptyContent(t *testing.T) {
	w := newWorkspace(t, false)
	wantOK(t, w.apply(create("empty.txt", "")))
	if got, ok := w.read("empty.txt"); !ok || got != "" {
		t.Errorf("empty.txt = %q, %v", got, ok)
	}
	w.write("full.txt", "x\n", 0o644)
	o := w.apply(overwrite("full.txt", ""))
	wantOK(t, o)
	if got, _ := w.read("full.txt"); got != "" || o.R.Files[0].Removed != 1 {
		t.Errorf("overwrite with empty: content %q, entry %+v", got, o.R.Files[0])
	}
}

// Bytes in, same bytes out: no newline or encoding normalisation (spec 6).
func TestContentIsByteExact(t *testing.T) {
	cases := map[string]string{
		"no trailing newline": "a\nb",
		"crlf":                "a\r\nb\r\n",
		"mixed endings":       "a\r\nb\nc\r",
		"unicode":             "héllo wörld ✓ 日本語 🚀\n",
		"tabs and spaces":     "\tindented  \n  \t\n",
		"only newlines":       "\n\n\n",
		"json escapes":        "quote \" backslash \\ slash / bell \a\n",
		"long line":           strings.Repeat("x", 100000) + "\n",
	}
	for name, content := range cases {
		w := newWorkspace(t, false)
		wantOK(t, w.apply(create("f.txt", content)))
		if got := w.mustRead("f.txt"); got != content {
			t.Errorf("%s: content changed (len %d -> %d)", name, len(content), len(got))
		}
	}
}

// content_file reads the bytes of another file in the workspace, including NUL and invalid UTF-8.
func TestContentFileByteExact(t *testing.T) {
	w := newWorkspace(t, false)
	blob := []byte{0x00, 0xff, 0xfe, 'a', '\r', '\n', 0x80, 0x00}
	w.writeBytes("src.bin", blob, 0o644)
	o := w.apply(jsonOp("create", "copy.bin", "content_file", "src.bin"))
	wantOK(t, o)
	got, _ := os.ReadFile(w.abs("copy.bin"))
	if !bytes.Equal(got, blob) {
		t.Errorf("copy.bin = %v, want %v", got, blob)
	}
	if o.R.Files[0].Hash == nil || *o.R.Files[0].Hash != short(string(blob)) {
		t.Errorf("hash = %v", o.R.Files[0].Hash)
	}
	w.write("target.txt", "old\n", 0o644)
	wantOK(t, w.apply(jsonOp("overwrite", "target.txt", "content_file", "src.bin")))
	if got, _ := os.ReadFile(w.abs("target.txt")); !bytes.Equal(got, blob) {
		t.Errorf("overwrite via content_file = %v", got)
	}
}

// content_file is read when the batch is validated, before any write, so a batch can
// replace a file with another file's content and then remove the source.
func TestContentFileSourceRemovedInSameBatch(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("src.txt", "payload\n", 0o644)
	wantOK(t, w.apply(jsonOp("create", "dst.txt", "content_file", "src.txt"), remove("src.txt")))
	if w.mustRead("dst.txt") != "payload\n" || w.exists("src.txt") {
		t.Errorf("snapshot = %v", w.snapshot())
	}
}

func TestModes(t *testing.T) {
	w := newWorkspace(t, false)
	wantOK(t, w.apply(
		create("exec.sh", "#!/bin/sh\n", "mode", "755"),
		create("private.txt", "s\n", "mode", "0600"),
		create("default.txt", "d\n"),
	))
	for rel, want := range map[string]os.FileMode{"exec.sh": 0o755, "private.txt": 0o600, "default.txt": 0o644} {
		if got := w.mode(rel); got != want {
			t.Errorf("%s mode = %v, want %v", rel, got, want)
		}
	}
}

func TestOverwriteKeepsModeUnlessGiven(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("x.sh", "old\n", 0o755)
	w.write("y.txt", "old\n", 0o600)
	wantOK(t, w.apply(overwrite("x.sh", "new\n"), overwrite("y.txt", "new\n", "mode", "644")))
	if w.mode("x.sh") != 0o755 {
		t.Errorf("x.sh mode = %v, want 0755 kept", w.mode("x.sh"))
	}
	if w.mode("y.txt") != 0o644 {
		t.Errorf("y.txt mode = %v, want 0644 as asked", w.mode("y.txt"))
	}
}

// Ops on one path apply in order against the evolving state (spec 10).
func TestSequentialOpsOnOnePath(t *testing.T) {
	w := newWorkspace(t, false)
	o := w.apply(create("a.txt", "v1\n"), overwrite("a.txt", "v2\n"), overwrite("a.txt", "v3\n"))
	wantOK(t, o)
	if w.mustRead("a.txt") != "v3\n" {
		t.Errorf("a.txt = %q", w.mustRead("a.txt"))
	}
	if len(o.R.Files) != 3 {
		t.Fatalf("every op is reported: %+v", o.R.Files)
	}
	if *o.R.Files[0].Hash != short("v1\n") || *o.R.Files[2].Hash != short("v3\n") {
		t.Errorf("each entry reports the state after its own op: %+v", o.R.Files)
	}
}

func TestRemoveThenCreateSamePath(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "old\n", 0o600)
	wantOK(t, w.apply(remove("a.txt"), create("a.txt", "fresh\n")))
	if w.mustRead("a.txt") != "fresh\n" {
		t.Errorf("a.txt = %q", w.mustRead("a.txt"))
	}
}

// Review Focus 3: create then remove in one batch leaves nothing, not even parent directories.
func TestCreateThenRemoveLeavesNothing(t *testing.T) {
	w := newWorkspace(t, false)
	before := w.snapshot()
	o := w.apply(create("tmp/dir/n.txt", "x\n"), remove("tmp/dir/n.txt"))
	wantOK(t, o)
	if len(o.R.Files) != 2 {
		t.Errorf("both ops are reported: %+v", o.R.Files)
	}
	sameSnapshot(t, before, w.snapshot())
}

func TestCreateThenOverwriteThenRemove(t *testing.T) {
	w := newWorkspace(t, false)
	wantOK(t, w.apply(create("a.txt", "1\n"), overwrite("a.txt", "2\n"), remove("a.txt")))
	if w.exists("a.txt") {
		t.Errorf("a.txt should be gone")
	}
}

func TestMultiFileBatch(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("keep.txt", "k\n", 0o644)
	w.write("old.txt", "o\n", 0o644)
	wantOK(t, w.apply(create("a.txt", "a\n"), create("dir/b.txt", "b\n"), overwrite("keep.txt", "K\n"), remove("old.txt")))
	want := map[string]string{"a.txt": "a\n", "dir/b.txt": "b\n", "keep.txt": "K\n"}
	for rel, content := range want {
		if w.mustRead(rel) != content {
			t.Errorf("%s = %q", rel, w.mustRead(rel))
		}
	}
	if w.exists("old.txt") {
		t.Errorf("old.txt should be gone")
	}
}

func TestLargeBatchOfManyFiles(t *testing.T) {
	w := newWorkspace(t, false)
	var ops []string
	for i := 0; i < 300; i++ {
		ops = append(ops, create("many/f"+strconv.Itoa(i)+".txt", "n"+strconv.Itoa(i)+"\n"))
	}
	o := w.apply(ops...)
	wantOK(t, o)
	if len(o.R.Files) != 300 {
		t.Fatalf("files = %d", len(o.R.Files))
	}
	for _, i := range []int{0, 149, 299} {
		if got := w.mustRead("many/f" + strconv.Itoa(i) + ".txt"); got != "n"+strconv.Itoa(i)+"\n" {
			t.Errorf("file %d = %q", i, got)
		}
	}
}

func TestLargeFile(t *testing.T) {
	w := newWorkspace(t, false)
	big := strings.Repeat("0123456789abcdef\n", 20000) // 340 KB
	o := w.apply(create("big.txt", big))
	wantOK(t, o)
	if w.mustRead("big.txt") != big || o.R.Files[0].Added != 20000 || *o.R.Files[0].Hash != short(big) {
		t.Errorf("big file wrong: entry %+v", o.R.Files[0])
	}
}

// Spec 6 allows files up to 64 MiB, so a plain create or overwrite of a large file must not take
// time that grows with the square of its line count.
func TestLargeFileStaysFast(t *testing.T) {
	w := newWorkspace(t, false)
	big := strings.Repeat("0123456789abcdef\n", 100000) // 1.7 MB, 100k lines
	o, timedOut := w.runWithin(5*time.Second, batch(create("big.txt", big)), "apply")
	if timedOut {
		t.Fatalf("creating a 100,000-line file took longer than 5s")
	}
	wantOK(t, o)
	o, timedOut = w.runWithin(5*time.Second, batch(overwrite("big.txt", "x\n")), "apply")
	if timedOut {
		t.Fatalf("replacing a 100,000-line file took longer than 5s")
	}
	wantOK(t, o)
}

func TestPathSpellingsAreNormalised(t *testing.T) {
	w := newWorkspace(t, false)
	o := w.apply(create("./a.txt", "1\n"), create("d//b.txt", "2\n"), create("x/../c.txt", "3\n"))
	wantOK(t, o)
	for rel, content := range map[string]string{"a.txt": "1\n", "d/b.txt": "2\n", "c.txt": "3\n"} {
		if w.mustRead(rel) != content {
			t.Errorf("%s = %q", rel, w.mustRead(rel))
		}
	}
	for i, want := range []string{"a.txt", "d/b.txt", "c.txt"} {
		if o.R.Files[i].Path != want {
			t.Errorf("files[%d].path = %q, want the cleaned path %q", i, o.R.Files[i].Path, want)
		}
	}
}

func TestAwkwardFileNames(t *testing.T) {
	w := newWorkspace(t, false)
	names := []string{"with space.txt", "dir with space/file.txt", "ünï-çødé.txt", "-leading-dash.txt", "semi;colon&amp.txt", "quote'single.txt", "日本語/ファイル.txt", ".hidden", "a.b.c.d", "UPPER.TXT"}
	var ops []string
	for _, n := range names {
		ops = append(ops, create(n, "x\n"))
	}
	wantOK(t, w.apply(ops...))
	for _, n := range names {
		if w.mustRead(n) != "x\n" {
			t.Errorf("%q not written", n)
		}
	}
}

func TestIfHashGuardPasses(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("g.txt", "guarded\n", 0o644)
	wantOK(t, w.apply(overwrite("g.txt", "next\n", "if_hash", short("guarded\n"))))
	// the hash reported by apply chains into the next guarded edit without calling hash
	o := w.apply(overwrite("g.txt", "last\n", "if_hash", short("next\n")))
	wantOK(t, o)
	if w.mustRead("g.txt") != "last\n" {
		t.Errorf("g.txt = %q", w.mustRead("g.txt"))
	}
	wantOK(t, w.apply(remove("g.txt", "if_hash", short("last\n"))))
}

func TestChainedGuardUsesReportedHash(t *testing.T) {
	w := newWorkspace(t, false)
	o := w.apply(create("c.txt", "one\n"))
	wantOK(t, o)
	h := *o.R.Files[0].Hash
	wantOK(t, w.apply(overwrite("c.txt", "two\n", "if_hash", h)))
}

// A guard applies at the point in the batch where its op runs, against the state so far.
func TestIfHashChecksStateWithinBatch(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("g.txt", "start\n", 0o644)
	wantOK(t, w.apply(
		overwrite("g.txt", "mid\n", "if_hash", short("start\n")),
		overwrite("g.txt", "end\n", "if_hash", short("mid\n")),
	))
	if w.mustRead("g.txt") != "end\n" {
		t.Errorf("g.txt = %q", w.mustRead("g.txt"))
	}
}

func TestBatchFromFileFlag(t *testing.T) {
	w := newWorkspace(t, false)
	bf := filepath.Join(t.TempDir(), "batch.json")
	os.WriteFile(bf, []byte(batch(create("f.txt", "from file\n"))), 0o644)
	o := w.run("this stdin is ignored", "apply", "--file", bf)
	wantOK(t, o)
	if w.mustRead("f.txt") != "from file\n" {
		t.Errorf("f.txt missing")
	}
}

func TestWhitespaceAndFormattingInBatchJSON(t *testing.T) {
	w := newWorkspace(t, false)
	pretty := "  {\n\t\"ops\" : [\n\t\t{ \"op\" : \"create\" ,\n\t\t  \"path\":\"a.txt\", \"content\": \"x\" }\n\t]\n}\n\n"
	wantOK(t, w.run(pretty, "apply"))
	if w.mustRead("a.txt") != "x" {
		t.Errorf("a.txt missing")
	}
}

func TestUnicodeEscapesInBatchJSON(t *testing.T) {
	w := newWorkspace(t, false)
	wantOK(t, w.run(`{"ops":[{"op":"create","path":"u.txt","content":"café 🚀\n\ttab"}]}`, "apply"))
	if got := w.mustRead("u.txt"); got != "café 🚀\n\ttab" {
		t.Errorf("u.txt = %q", got)
	}
}

func TestExecutableBitSurvivesOverwriteOfScript(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("run.sh", "#!/bin/sh\necho one\n", 0o755)
	wantOK(t, w.apply(overwrite("run.sh", "#!/bin/sh\necho two\n")))
	if w.mode("run.sh") != 0o755 {
		t.Errorf("mode = %v", w.mode("run.sh"))
	}
}

func TestAbsolutePathInsideRoot(t *testing.T) {
	w := newWorkspace(t, true)
	wantOK(t, w.apply(create(w.abs("abs.txt"), "x\n"), create(w.abs("sub/abs2.txt"), "y\n")))
	if w.mustRead("abs.txt") != "x\n" || w.mustRead("sub/abs2.txt") != "y\n" {
		t.Errorf("absolute paths inside the root should work")
	}
	if wantPath := "abs.txt"; len(w.snapshot()) == 0 {
		t.Errorf("missing %s", wantPath)
	}
}
