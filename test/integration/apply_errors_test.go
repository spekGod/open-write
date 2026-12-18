package integration

import (
	"os"
	"strings"
	"testing"
)

// Spec 9.4 with 9.3: each failure has its stable code and the exit class the spec gives it.
func TestValidationFailures(t *testing.T) {
	cases := []struct {
		name  string
		setup func(w *workspace)
		ops   []string
		exit  int
		codes []string
	}{
		{"create over existing file", func(w *workspace) { w.write("a.txt", "x\n", 0o644) }, []string{create("a.txt", "y\n")}, 1, []string{"already_exists"}},
		{"create twice in one batch", nil, []string{create("a.txt", "1\n"), create("a.txt", "2\n")}, 1, []string{"already_exists"}},
		{"overwrite missing file", nil, []string{overwrite("nope.txt", "y\n")}, 1, []string{"not_found"}},
		{"remove missing file", nil, []string{remove("nope.txt")}, 1, []string{"not_found"}},
		{"remove twice in one batch", func(w *workspace) { w.write("a.txt", "x\n", 0o644) }, []string{remove("a.txt"), remove("a.txt")}, 1, []string{"not_found"}},
		{"overwrite after remove", func(w *workspace) { w.write("a.txt", "x\n", 0o644) }, []string{remove("a.txt"), overwrite("a.txt", "y\n")}, 1, []string{"not_found"}},
		{"stale overwrite", func(w *workspace) { w.write("a.txt", "x\n", 0o644) }, []string{overwrite("a.txt", "y\n", "if_hash", "000000000000")}, 1, []string{"stale_file"}},
		{"stale remove", func(w *workspace) { w.write("a.txt", "x\n", 0o644) }, []string{remove("a.txt", "if_hash", "ffffffffffff")}, 1, []string{"stale_file"}},
		{"overwrite a directory", func(w *workspace) { os.Mkdir(w.abs("d"), 0o755) }, []string{overwrite("d", "x")}, 1, []string{"not_a_file"}},
		{"remove a directory", func(w *workspace) { os.Mkdir(w.abs("d"), 0o755) }, []string{remove("d")}, 1, []string{"not_a_file"}},
		{"create over a directory", func(w *workspace) { os.Mkdir(w.abs("d"), 0o755) }, []string{create("d", "x")}, 1, []string{"not_a_file"}},
		{"file used as a directory", func(w *workspace) { w.write("f.txt", "x\n", 0o644) }, []string{create("f.txt/child.txt", "y\n")}, 1, []string{"not_a_file"}},
		{"file and directory share a path in one batch", nil, []string{create("p", "x"), create("p/q", "y")}, 1, []string{"not_a_file"}},
		{"content_file missing", nil, []string{jsonOp("create", "a.txt", "content_file", "nope.src")}, 1, []string{"not_found"}},
		{"content_file is a directory", func(w *workspace) { os.Mkdir(w.abs("d"), 0o755) }, []string{jsonOp("create", "a.txt", "content_file", "d")}, 1, []string{"not_a_file"}},
	}
	for _, c := range cases {
		w := newWorkspace(t, true)
		if c.setup != nil {
			c.setup(w)
		}
		before := w.snapshot()
		o := w.apply(c.ops...)
		t.Run(c.name, func(t *testing.T) {
			wantFail(t, o, c.exit, c.codes...)
			if o.R.Root != w.dir {
				t.Errorf("failures carry the root: %q", o.R.Root)
			}
			sameSnapshot(t, before, w.snapshot())
			if w.exists(".open-write") {
				t.Errorf("a failed validation must not create a journal")
			}
		})
	}
}

// Spec 9.2: validation reports every failing op, with its index, and writes nothing.
func TestAllErrorsReportedWithOpIndex(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("exists.txt", "x\n", 0o644)
	before := w.snapshot()
	o := w.apply(
		create("fine.txt", "ok\n"),                                // 0 valid
		create("exists.txt", "y\n"),                               // 1 already_exists
		remove("missing.txt"),                                     // 2 not_found
		overwrite("exists.txt", "z\n", "if_hash", "000000000000"), // 3 stale_file
	)
	wantFail(t, o, 1, "already_exists", "not_found", "stale_file")
	for i, want := range []int{1, 2, 3} {
		if o.R.Errors[i].Op == nil || *o.R.Errors[i].Op != want {
			t.Errorf("errors[%d].op = %v, want %d", i, o.R.Errors[i].Op, want)
		}
	}
	for i, want := range []string{"exists.txt", "missing.txt", "exists.txt"} {
		if o.R.Errors[i].Path != want {
			t.Errorf("errors[%d].path = %q, want %q", i, o.R.Errors[i].Path, want)
		}
	}
	sameSnapshot(t, before, w.snapshot())
}

// Spec 7.3 / 9.2: a stale failure hands back the current hash and the start of the file, so one retry suffices.
func TestStaleFailureCarriesRetryData(t *testing.T) {
	w := newWorkspace(t, false)
	var b strings.Builder
	for i := 1; i <= 30; i++ {
		b.WriteString("line " + string(rune('A'+i%26)) + "\n")
	}
	b.WriteString("")
	content := b.String()
	long := strings.Repeat("é", 250) + "\n"
	content = long + content
	w.write("g.txt", content, 0o644)
	o := w.apply(overwrite("g.txt", "x\n", "if_hash", "000000000000"))
	wantFail(t, o, 1, "stale_file")
	e := o.R.Errors[0]
	if e.CurrentHash != short(content) {
		t.Errorf("current_hash = %q, want %q", e.CurrentHash, short(content))
	}
	if len(e.CurrentLines) != 20 || e.CurrentLines[0] != strings.Repeat("é", 200) || strings.Contains(e.CurrentLines[1], "\n") {
		t.Errorf("current_lines = %q", e.CurrentLines)
	}
	// the retry with the reported hash succeeds
	wantOK(t, w.apply(overwrite("g.txt", "x\n", "if_hash", e.CurrentHash)))
}

// Spec 9.4: batches that cannot be understood are exit 2 and write nothing.
func TestInvalidBatches(t *testing.T) {
	const okOp = `{"op":"remove","path":"a.txt"}`
	cases := []struct {
		name, in string
		code     string
	}{
		{"not json", `hello`, "invalid_json"},
		{"empty input", ``, "invalid_json"},
		{"truncated json", `{"ops":[{"op":"create"`, "invalid_json"},
		{"trailing second document", `{"ops":[` + okOp + `]} {"ops":[` + okOp + `]}`, "invalid_json"},
		{"trailing garbage", `{"ops":[` + okOp + `]} junk`, "invalid_json"},
		{"top level array", `[` + okOp + `]`, "invalid_json"},
		{"missing ops", `{}`, "invalid_field"},
		{"empty ops", `{"ops":[]}`, "invalid_field"},
		{"ops not an array", `{"ops":"x"}`, "invalid_field"},
		{"ops null", `{"ops":null}`, "invalid_field"},
		{"op not an object", `{"ops":[1]}`, "invalid_field"},
		{"unknown top-level key", `{"ops":[` + okOp + `],"colour":1}`, "invalid_field"},
		{"dry_run wrong type", `{"dry_run":"true","ops":[` + okOp + `]}`, "invalid_field"},
		{"root wrong type", `{"root":5,"ops":[` + okOp + `]}`, "invalid_field"},
		{"missing op", `{"ops":[{"path":"a"}]}`, "missing_field"},
		{"missing path", `{"ops":[{"op":"remove"}]}`, "missing_field"},
		{"unknown op", `{"ops":[{"op":"explode","path":"a"}]}`, "unknown_op"},
		{"op wrong type", `{"ops":[{"op":5,"path":"a"}]}`, "invalid_field"},
		{"path wrong type", `{"ops":[{"op":"remove","path":5}]}`, "invalid_field"},
		{"path null", `{"ops":[{"op":"remove","path":null}]}`, "invalid_field"},
		{"unknown op key", `{"ops":[{"op":"remove","path":"a","colour":1}]}`, "invalid_field"},
		{"create without content", `{"ops":[{"op":"create","path":"a"}]}`, "missing_field"},
		{"overwrite without content", `{"ops":[{"op":"overwrite","path":"a"}]}`, "missing_field"},
		{"content and content_file", `{"ops":[{"op":"create","path":"a","content":"x","content_file":"b"}]}`, "invalid_field"},
		{"content wrong type", `{"ops":[{"op":"create","path":"a","content":5}]}`, "invalid_field"},
		{"content null", `{"ops":[{"op":"create","path":"a","content":null}]}`, "invalid_field"},
		{"remove with content", `{"ops":[{"op":"remove","path":"a","content":"x"}]}`, "invalid_field"},
		{"remove with mode", `{"ops":[{"op":"remove","path":"a","mode":"644"}]}`, "invalid_field"},
		{"mode not octal", `{"ops":[{"op":"create","path":"a","content":"x","mode":"999"}]}`, "invalid_field"},
		{"mode words", `{"ops":[{"op":"create","path":"a","content":"x","mode":"rwxr-xr-x"}]}`, "invalid_field"},
		{"mode as number", `{"ops":[{"op":"create","path":"a","content":"x","mode":644}]}`, "invalid_field"},
		{"mode too long", `{"ops":[{"op":"create","path":"a","content":"x","mode":"07777"}]}`, "invalid_field"},
		{"if_hash too short", `{"ops":[{"op":"remove","path":"a","if_hash":"abc"}]}`, "invalid_field"},
		{"if_hash not hex", `{"ops":[{"op":"remove","path":"a","if_hash":"zzzzzzzzzzzz"}]}`, "invalid_field"},
		{"if_hash uppercase", `{"ops":[{"op":"remove","path":"a","if_hash":"ABCDEF012345"}]}`, "invalid_field"},
		{"if_hash on create", `{"ops":[{"op":"create","path":"a","content":"x","if_hash":"abcdef012345"}]}`, "invalid_field"},
	}
	for _, c := range cases {
		w := newWorkspace(t, true)
		w.write("a.txt", "keep\n", 0o644)
		before := w.snapshot()
		o := w.run(c.in, "apply")
		t.Run(c.name, func(t *testing.T) {
			if o.Code != 2 || len(o.R.Errors) == 0 || o.R.Errors[0].Code != c.code {
				t.Fatalf("want exit 2 / %s, got exit %d: %.300s", c.code, o.Code, o.Raw)
			}
			sameSnapshot(t, before, w.snapshot())
			if w.exists(".open-write") {
				t.Errorf("no journal for an invalid batch")
			}
		})
	}
}

func TestInvalidPathValues(t *testing.T) {
	for _, p := range []string{"", ".", "./", "dir/", "a\x00b", "/", "a/.."} {
		w := newWorkspace(t, false)
		before := w.snapshot()
		o := w.apply(create(p, "x"))
		if o.Code == 0 {
			t.Errorf("path %q must be refused: %s", p, o.Raw)
		}
		sameSnapshot(t, before, w.snapshot())
	}
	w := newWorkspace(t, false)
	for _, p := range []string{"", ".", "dir/", "a\x00b"} {
		wantFail(t, w.apply(create(p, "x")), 2, "invalid_field")
	}
}

// Several things wrong in one batch: the exit code is the most serious class present.
func TestMixedClassesPickOneExitCode(t *testing.T) {
	w := newWorkspace(t, false)
	o := w.apply(remove("missing.txt"), create(".env", "x"))
	if o.Code != 3 || len(o.R.Errors) != 2 {
		t.Fatalf("1 + 3 -> want exit 3 with both errors, got exit %d: %s", o.Code, o.Raw)
	}
	o = w.apply(remove("missing.txt"), create("../out.txt", "x"))
	if o.Code != 3 {
		t.Errorf("not_found + outside_root -> exit %d, want 3", o.Code)
	}
}

func TestInputSizeLimit(t *testing.T) {
	w := newWorkspace(t, false)
	pad := strings.Repeat("x", 32*1024*1024+16)
	o := w.run(`{"ops":[{"op":"create","path":"a.txt","content":"`+pad+`"}]}`, "apply")
	if o.Code == 0 || len(o.R.Errors) == 0 || o.R.Errors[0].Code != "too_large" {
		t.Fatalf("a batch over 32 MiB is refused as too_large: exit %d %.200s", o.Code, o.Raw)
	}
	if w.exists("a.txt") {
		t.Errorf("nothing may be written")
	}
	if strings.Contains(o.Raw, "xxxxxxxxxx") {
		t.Errorf("the result must not echo the input")
	}
}

func TestFileSizeLimit(t *testing.T) {
	w := newWorkspace(t, false)
	f, err := os.Create(w.abs("huge.bin"))
	if err != nil {
		t.Fatal(err)
	}
	f.Truncate(64*1024*1024 + 1) // sparse: one byte over 64 MiB
	f.Close()
	o := w.apply(overwrite("huge.bin", "x"))
	if len(o.R.Errors) == 0 || o.R.Errors[0].Code != "too_large" {
		t.Fatalf("a file over 64 MiB is refused as too_large: exit %d %.200s", o.Code, o.Raw)
	}
	o = w.apply(jsonOp("create", "copy.bin", "content_file", "huge.bin"))
	if len(o.R.Errors) == 0 || o.R.Errors[0].Code != "too_large" {
		t.Fatalf("content_file over 64 MiB is refused as too_large: %.200s", o.Raw)
	}
}

func TestBadInvocations(t *testing.T) {
	w := newWorkspace(t, false)
	for _, args := range [][]string{{}, {"frobnicate"}, {"apply", "--bogus"}, {"apply", "--root"}, {"hash"}, {"hash", "--bogus", "a"}, {"help", "extra"}} {
		o := w.run(batch(create("a.txt", "x")), args...)
		if o.Code != 2 || len(o.R.Errors) == 0 || o.R.Errors[0].Code != "invalid_field" {
			t.Errorf("%v: exit %d %.200s", args, o.Code, o.Raw)
		}
	}
	if w.exists("a.txt") {
		t.Errorf("a bad invocation must not write anything")
	}
	o := w.run("", "apply", "--file", w.abs("does-not-exist.json"))
	wantFail(t, o, 2, "invalid_field")
}
