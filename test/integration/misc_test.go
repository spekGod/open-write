package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestApplyingTwiceIsRefusedSecondTime(t *testing.T) {
	w := newWorkspace(t, false)
	b := batch(create("a.txt", "x\n"))
	wantOK(t, w.run(b, "apply"))
	wantFail(t, w.run(b, "apply"), 1, "already_exists")
	if w.mustRead("a.txt") != "x\n" {
		t.Errorf("the first result must be untouched")
	}
}

func TestIdenticalOverwriteIsANoOpChange(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "same\n", 0o600)
	o := w.apply(overwrite("a.txt", "same\n"))
	wantOK(t, o)
	f := o.R.Files[0]
	if f.Added != 0 || f.Removed != 0 || *f.Hash != short("same\n") || w.mode("a.txt") != 0o600 {
		t.Errorf("entry %+v mode %v", f, w.mode("a.txt"))
	}
}

// Spec 9.1: added and removed are line counts of the change.
func TestLineCounts(t *testing.T) {
	cases := []struct {
		name, old, new string
		added, removed int
	}{
		{"one line changed", "a\nb\nc\n", "a\nX\nc\n", 1, 1},
		{"lines appended", "a\n", "a\nb\nc\n", 2, 0},
		{"lines prepended", "c\n", "a\nb\nc\n", 2, 0},
		{"lines deleted from the middle", "a\nb\nc\nd\n", "a\nd\n", 0, 2},
		{"everything replaced", "a\nb\n", "x\ny\nz\n", 3, 2},
		{"identical", "a\nb\n", "a\nb\n", 0, 0},
		{"to empty", "a\nb\nc\n", "", 0, 3},
		{"from empty", "", "a\nb\n", 2, 0},
		{"duplicated lines", "x\nx\nx\n", "x\nx\n", 0, 1},
		{"swap two lines", "a\nb\n", "b\na\n", 1, 1},
		{"blank lines count", "a\n\n\nb\n", "a\nb\n", 0, 2},
		{"crlf lines", "a\r\nb\r\n", "a\r\nB\r\n", 1, 1},
	}
	for _, c := range cases {
		w := newWorkspace(t, false)
		if c.old != "" {
			w.write("f.txt", c.old, 0o644)
		}
		var o Outcome
		if c.old == "" {
			o = w.apply(create("f.txt", c.new))
		} else {
			o = w.apply(overwrite("f.txt", c.new))
		}
		wantOK(t, o)
		if f := o.R.Files[0]; f.Added != c.added || f.Removed != c.removed {
			t.Errorf("%s: +%d -%d, want +%d -%d", c.name, f.Added, f.Removed, c.added, c.removed)
		}
	}
}

// A whole story: create, hash, guarded edit, guarded remove, workspace empty again.
func TestRoundTripStory(t *testing.T) {
	w := newWorkspace(t, true)
	o := w.apply(create("notes/todo.md", "- one\n- two\n"))
	wantOK(t, o)
	h := w.run("", "hash", "notes/todo.md", "--lines", "2-2")
	wantOK(t, h)
	if h.R.Files[0].RangeHash != short("- two\n") || *h.R.Files[0].Hash != *o.R.Files[0].Hash {
		t.Fatalf("%s", h.Raw)
	}
	o = w.apply(overwrite("notes/todo.md", "- one\n- two\n- three\n", "if_hash", *h.R.Files[0].Hash))
	wantOK(t, o)
	if o.R.Files[0].Added != 1 || o.R.Files[0].Removed != 0 {
		t.Errorf("%+v", o.R.Files[0])
	}
	// the earlier hash is now stale, and the failure explains how to retry
	stale := w.apply(overwrite("notes/todo.md", "x\n", "if_hash", *h.R.Files[0].Hash))
	wantFail(t, stale, 1, "stale_file")
	if stale.R.Errors[0].CurrentHash != *o.R.Files[0].Hash {
		t.Errorf("current_hash should be the new hash")
	}
	wantOK(t, w.apply(remove("notes/todo.md", "if_hash", *o.R.Files[0].Hash)))
	if w.exists("notes/todo.md") {
		t.Errorf("todo.md should be gone")
	}
	if info, err := os.Stat(w.abs("notes")); err != nil || !info.IsDir() {
		t.Errorf("an empty parent directory stays: remove only deletes files")
	}
}

// Files are created with the mode the batch says, whatever the caller's umask is.
func TestModeIgnoresUmask(t *testing.T) {
	w := newWorkspace(t, false)
	cmd := exec.Command("sh", "-c", `umask 077; exec "$0" apply`, binPath)
	cmd.Dir = w.dir
	cmd.Stdin = strings.NewReader(batch(create("a.txt", "x\n"), create("b.sh", "x\n", "mode", "755")))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if w.mode("a.txt") != 0o644 || w.mode("b.sh") != 0o755 {
		t.Errorf("modes = %v %v, want 0644 0755 regardless of umask", w.mode("a.txt"), w.mode("b.sh"))
	}
}

func TestDeeplyNestedPath(t *testing.T) {
	w := newWorkspace(t, false)
	p := strings.Repeat("d/", 60) + "f.txt"
	wantOK(t, w.apply(create(p, "deep\n")))
	if w.mustRead(p) != "deep\n" {
		t.Errorf("deep file missing")
	}
	wantOK(t, w.apply(remove(p)))
}

func TestOverlongNameFailsCleanly(t *testing.T) {
	w := newWorkspace(t, false)
	before := w.snapshot()
	o := w.apply(create(strings.Repeat("x", 400)+".txt", "x\n"))
	if o.Code == 0 {
		t.Fatalf("a 400-character file name cannot exist: %s", o.Raw)
	}
	if o.Code != 4 || o.R.Errors[0].Code != "io_error" {
		t.Errorf("want exit 4 io_error, got exit %d: %.200s", o.Code, o.Raw)
	}
	sameSnapshot(t, before, w.snapshot())
}

// A path containing a newline is legal on unix; output stays one JSON line.
func TestNewlineInPathKeepsOutputOneLine(t *testing.T) {
	w := newWorkspace(t, false)
	o := w.apply(create("odd\nname.txt", "x\n"))
	wantOK(t, o)
	if o.R.Files[0].Path != "odd\nname.txt" || !w.exists("odd\nname.txt") {
		t.Errorf("%s", o.Raw)
	}
	o = w.run("", "hash", "odd\nname.txt")
	wantOK(t, o)
}

func TestHTMLCharactersAreNotEscapedInOutput(t *testing.T) {
	w := newWorkspace(t, false)
	o := w.apply(create("a&b<c>.txt", "x\n"))
	wantOK(t, o)
	if !strings.Contains(o.Raw, `"a&b<c>.txt"`) {
		t.Errorf("paths must appear unescaped: %s", o.Raw)
	}
}

// Several agents in one workspace at once, on different files: every one succeeds.
func TestParallelAppliesOnDifferentFiles(t *testing.T) {
	w := newWorkspace(t, true)
	var wg sync.WaitGroup
	results := make([]Outcome, 8)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cmd := exec.Command(binPath, "apply")
			cmd.Dir = w.dir
			cmd.Stdin = strings.NewReader(batch(create("p"+strconv.Itoa(i)+"/f.txt", "n"+strconv.Itoa(i)+"\n")))
			out, _ := cmd.Output()
			results[i] = Outcome{Raw: string(out), Code: cmd.ProcessState.ExitCode()}
		}(i)
	}
	wg.Wait()
	for i, r := range results {
		if r.Code != 0 {
			t.Errorf("process %d: exit %d %s", i, r.Code, r.Raw)
		}
		if got, _ := w.read("p" + strconv.Itoa(i) + "/f.txt"); got != "n"+strconv.Itoa(i)+"\n" {
			t.Errorf("p%d/f.txt = %q", i, got)
		}
	}
	if gi := w.mustRead(".gitignore"); strings.Count(gi, ".open-write") != 1 {
		t.Errorf(".gitignore = %q", gi)
	}
}

func TestStdinNeverReadByHash(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "a\n", 0o644)
	o := w.run("garbage on stdin that must be ignored", "hash", "a.txt")
	wantOK(t, o)
}

func TestOutputIsAlwaysOneJSONLine(t *testing.T) {
	w := newWorkspace(t, true)
	w.write("a.txt", "a\n", 0o644)
	for _, c := range []struct {
		stdin string
		args  []string
	}{
		{"", []string{"version"}}, {"", []string{"nope"}}, {"", nil}, {"junk", []string{"apply"}},
		{batch(create("z.txt", "z")), []string{"apply"}}, {batch(remove("gone")), []string{"apply"}},
		{"", []string{"hash", "a.txt"}}, {"", []string{"hash", "gone"}}, {"", []string{"hash"}},
	} {
		w.run(c.stdin, c.args...) // execute() fails the test unless stdout is exactly one JSON line and stderr is empty
	}
}

// The release script stamps the version with -ldflags -X (milestone 4); a plain build keeps the default.
func TestVersionCanBeStampedAtBuildTime(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "open-write")
	flags := "-X github.com/spekGod/open-write/internal/cli.Version=9.9.9-test"
	if out, err := exec.Command("go", "build", "-ldflags", flags, "-o", bin, "../../cmd/open-write").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	out, err := exec.Command(bin, "version").Output()
	if err != nil || string(out) != `{"ok":true,"version":"9.9.9-test"}`+"\n" {
		t.Errorf("stamped build prints %q (err %v)", out, err)
	}
	w := newWorkspace(t, false)
	if o := w.run("", "version"); o.R.Version != "0.1.0-dev" {
		t.Errorf("the plain test build must keep the default version, got %q", o.R.Version)
	}
}
