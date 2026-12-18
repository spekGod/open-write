package integration

import (
	"os"
	"strings"
	"testing"
)

// Spec 5.7: hash is sha256 over the raw bytes, 12 hex characters (64 with --full).
// Expected values are computed here with crypto/sha256, independently of the program.
func TestHashBasics(t *testing.T) {
	w := newWorkspace(t, true)
	content := "one\ntwo\nthree"
	w.write("a.txt", content, 0o644)
	o := w.run("", "hash", "a.txt")
	wantOK(t, o)
	if o.R.Root != w.dir || len(o.R.Files) != 1 {
		t.Fatalf("%s", o.Raw)
	}
	f := o.R.Files[0]
	if f.Path != "a.txt" || f.Lines != 3 || f.Range != nil || f.RangeHash != "" {
		t.Errorf("entry = %+v", f)
	}
	if f.Hash == nil || *f.Hash != short(content) || len(*f.Hash) != 12 {
		t.Errorf("hash = %v, want %s", f.Hash, short(content))
	}
	o = w.run("", "hash", "--full", "a.txt")
	if h := *o.R.Files[0].Hash; h != sha(content) || len(h) != 64 {
		t.Errorf("--full hash = %s", h)
	}
}

func TestHashRanges(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "one\ntwo\nthree", 0o644)
	cases := []struct {
		arg   string
		a, z  int
		slice string
	}{
		{"1-1", 1, 1, "one\n"},
		{"2-3", 2, 3, "two\nthree"}, // the last line has no terminator and is hashed as is
		{"1-3", 1, 3, "one\ntwo\nthree"},
		{"3-3", 3, 3, "three"},
		{"1-2", 1, 2, "one\ntwo\n"},
	}
	for _, c := range cases {
		o := w.run("", "hash", "a.txt", "--lines", c.arg)
		wantOK(t, o)
		f := o.R.Files[0]
		if len(f.Range) != 2 || f.Range[0] != c.a || f.Range[1] != c.z || f.RangeHash != short(c.slice) {
			t.Errorf("--lines %s: entry %+v, want range_hash %s", c.arg, f, short(c.slice))
		}
		if *f.Hash != short("one\ntwo\nthree") {
			t.Errorf("the whole-file hash is always reported: %+v", f)
		}
	}
	o := w.run("", "hash", "--full", "--lines", "2-3", "a.txt")
	if rh := o.R.Files[0].RangeHash; rh != sha("two\nthree") {
		t.Errorf("--full range_hash = %s", rh)
	}
}

func TestHashLineCounts(t *testing.T) {
	w := newWorkspace(t, false)
	for name, c := range map[string]struct {
		content string
		lines   int
	}{
		"empty": {"", 0}, "one unterminated": {"a", 1}, "one terminated": {"a\n", 1},
		"two": {"a\nb\n", 2}, "blank lines": {"\n\n\n", 3}, "crlf": {"a\r\nb\r\n", 2}, "trailing blank": {"a\n\n", 2},
	} {
		w.write(name+".txt", c.content, 0o644)
		o := w.run("", "hash", name+".txt")
		wantOK(t, o)
		if o.R.Files[0].Lines != c.lines {
			t.Errorf("%s: lines = %d, want %d", name, o.R.Files[0].Lines, c.lines)
		}
	}
	// empty file hash is the well-known sha256 of nothing
	o := w.run("", "hash", "--full", "empty.txt")
	if *o.R.Files[0].Hash != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Errorf("empty hash = %s", *o.R.Files[0].Hash)
	}
}

// The hash command and apply agree, so a hash can be fed straight back as if_hash.
func TestHashMatchesApplyAndGuard(t *testing.T) {
	w := newWorkspace(t, false)
	o := w.apply(create("a.txt", "alpha\nbeta\n"))
	wantOK(t, o)
	h := w.run("", "hash", "a.txt")
	if *h.R.Files[0].Hash != *o.R.Files[0].Hash {
		t.Errorf("apply reported %s, hash reported %s", *o.R.Files[0].Hash, *h.R.Files[0].Hash)
	}
	wantOK(t, w.apply(overwrite("a.txt", "gamma\n", "if_hash", *h.R.Files[0].Hash)))
}

func TestHashMultiplePathsAndFlagOrder(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "a\n", 0o644)
	w.write("d/b.txt", "b\n", 0o644)
	w.write("c.txt", "c\n", 0o644)
	for _, args := range [][]string{
		{"hash", "a.txt", "d/b.txt", "c.txt"},
		{"hash", "--full", "a.txt", "d/b.txt", "c.txt"},
		{"hash", "a.txt", "d/b.txt", "c.txt", "--full"},
		{"hash", "a.txt", "--full", "d/b.txt", "c.txt"},
	} {
		o := w.run("", args...)
		wantOK(t, o)
		if len(o.R.Files) != 3 || o.R.Files[0].Path != "a.txt" || o.R.Files[1].Path != "d/b.txt" || o.R.Files[2].Path != "c.txt" {
			t.Errorf("%v: files = %+v", args, o.R.Files)
		}
		full := false
		for _, a := range args {
			full = full || a == "--full"
		}
		if got := len(*o.R.Files[0].Hash); (got == 64) != full {
			t.Errorf("%v: hash length %d", args, got)
		}
	}
}

func TestHashWithRootAndFromSubdirectory(t *testing.T) {
	w := newWorkspace(t, true)
	w.write("src/a.txt", "a\n", 0o644)
	o := w.runIn("src", "", "hash", "src/a.txt") // paths are root-relative, even from a subdirectory
	wantOK(t, o)
	if o.R.Root != w.dir || o.R.Files[0].Path != "src/a.txt" {
		t.Errorf("%s", o.Raw)
	}
	other := newWorkspace(t, false)
	other.write("z.txt", "z\n", 0o644)
	o = w.run("", "hash", "z.txt", "--root", other.dir)
	wantOK(t, o)
	if o.R.Root != other.dir || *o.R.Files[0].Hash != short("z\n") {
		t.Errorf("%s", o.Raw)
	}
}

// Per-path problems are reported with their path while good paths still appear; exit is the worst class.
func TestHashMixedResults(t *testing.T) {
	w := newWorkspace(t, true)
	w.write("ok.txt", "a\nb\n", 0o644)
	w.write(".env", "S=1\n", 0o600)
	os.Mkdir(w.abs("adir"), 0o755)
	w.symlink("ok.txt", "link.txt")
	o := w.run("", "hash", "ok.txt", "missing.txt", ".env", "adir", "link.txt", "../outside.txt")
	if o.Code != 3 || o.R.OK {
		t.Fatalf("exit %d: %s", o.Code, o.Raw)
	}
	if len(o.R.Files) != 1 || o.R.Files[0].Path != "ok.txt" {
		t.Errorf("good paths still appear: %+v", o.R.Files)
	}
	want := map[string]string{"missing.txt": "not_found", ".env": "denied_path", "adir": "not_a_file", "link.txt": "symlink", "../outside.txt": "outside_root"}
	if len(o.R.Errors) != len(want) {
		t.Fatalf("errors = %+v", o.R.Errors)
	}
	for _, e := range o.R.Errors {
		if want[e.Path] != e.Code {
			t.Errorf("%s: code %s, want %s", e.Path, e.Code, want[e.Path])
		}
	}
	// validation-class failures alone are exit 1
	o = w.run("", "hash", "missing.txt")
	wantFail(t, o, 1, "not_found")
}

func TestHashRangeErrors(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "a\nb\n", 0o644)
	w.write("empty.txt", "", 0o644)
	for _, c := range [][]string{{"a.txt", "2-9"}, {"a.txt", "3-3"}, {"empty.txt", "1-1"}} {
		o := w.run("", "hash", c[0], "--lines", c[1])
		wantFail(t, o, 1, "range_out_of_bounds")
		if o.R.Errors[0].Path != c[0] || len(o.R.Files) != 0 {
			t.Errorf("%v: %s", c, o.Raw)
		}
	}
}

func TestHashUsageErrors(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "a\n", 0o644)
	for _, args := range [][]string{
		{"hash"}, {"hash", "--full"},
		{"hash", "a.txt", "--lines", "5"}, {"hash", "a.txt", "--lines", "0-2"}, {"hash", "a.txt", "--lines", "3-2"},
		{"hash", "a.txt", "--lines", "a-b"}, {"hash", "a.txt", "--lines", "1-2-3"}, {"hash", "a.txt", "--lines", ""},
		{"hash", "a.txt", "--lines", "-1-2"}, {"hash", "a.txt", "--lines"},
	} {
		o := w.run("", args...)
		if o.Code != 2 || len(o.R.Errors) == 0 || o.R.Errors[0].Code != "invalid_field" {
			t.Errorf("%v: exit %d %.200s", args, o.Code, o.Raw)
		}
	}
}

// hash reads only: it creates no journal, no .gitignore and changes nothing.
func TestHashWritesNothing(t *testing.T) {
	w := newWorkspace(t, true)
	w.write("a.txt", "a\n", 0o644)
	before := w.snapshot()
	wantOK(t, w.run("", "hash", "a.txt", "--lines", "1-1"))
	sameSnapshot(t, before, w.snapshot())
	if w.exists(".open-write") || w.exists(".gitignore") {
		t.Errorf("hash must not write anything")
	}
}

func TestHashLargeFile(t *testing.T) {
	w := newWorkspace(t, false)
	big := strings.Repeat("0123456789abcdef\n", 100000)
	w.write("big.txt", big, 0o644)
	o := w.run("", "hash", "big.txt", "--lines", "50000-50001")
	wantOK(t, o)
	if o.R.Files[0].Lines != 100000 || o.R.Files[0].RangeHash != short("0123456789abcdef\n0123456789abcdef\n") {
		t.Errorf("%+v", o.R.Files[0])
	}
}

func TestHashBinaryAndUnicode(t *testing.T) {
	w := newWorkspace(t, false)
	blob := string([]byte{0, 1, 2, 0xff, 0xfe, '\n', 0, '\n'})
	w.write("b.bin", blob, 0o644)
	w.write("u.txt", "héllo\n日本語\n", 0o644)
	o := w.run("", "hash", "b.bin", "u.txt")
	wantOK(t, o)
	if *o.R.Files[0].Hash != short(blob) || *o.R.Files[1].Hash != short("héllo\n日本語\n") {
		t.Errorf("%+v", o.R.Files)
	}
	if o.R.Files[0].Lines != 2 || o.R.Files[1].Lines != 2 {
		t.Errorf("lines %d %d", o.R.Files[0].Lines, o.R.Files[1].Lines)
	}
}
