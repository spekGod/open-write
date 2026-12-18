package integration

import (
	"encoding/json"
	"strings"
	"testing"
)

// Milestone 4: the config file, ws_tolerant, append and prepend, and help, through the real binary.

func TestConfigDeniesAPathAndAnInvalidConfigRefusesEverything(t *testing.T) {
	w := newWorkspace(t, true)
	w.write(".open-write.json", `{"deny":["secrets/**"],"journal":{"keep":2}}`, 0o644)
	wantFail(t, w.apply(create("secrets/k.txt", "x")), 3, "denied_path")
	if w.exists("secrets") {
		t.Error("a denied path must not be created")
	}
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		wantOK(t, w.apply(create(name, "x")))
	}
	if j := w.journal(); len(j.Entries) != 2 {
		t.Errorf("journal.keep 2 left %d entries", len(j.Entries))
	}

	w.write(".open-write.json", `{"dney":[]}`, 0o644)
	for _, args := range [][]string{{"apply"}, {"apply", "--dry-run"}, {"journal"}, {"undo"}, {"hash", "a.txt"}} {
		wantFail(t, w.run(batch(create("n.txt", "x")), args...), 2, "invalid_field")
	}
	if w.exists("n.txt") {
		t.Error("an invalid config must stop every write")
	}
}

func TestConfigCanNeverMakeItselfWritable(t *testing.T) {
	w := newWorkspace(t, true)
	w.write(".open-write.json", `{"allow":[".open-write.json","a.txt"]}`, 0o644)
	wantFail(t, w.apply(overwrite(".open-write.json", "{}")), 3, "denied_path")
}

func TestWsTolerantReplaceReindentsAndReportsFuzzy(t *testing.T) {
	w := newWorkspace(t, true)
	w.write("a.go", "func f() {\n\tif x {\n\t\tdo(  a,  b)\n\t}\n}\n", 0o644)
	o := w.apply(jsonOp("replace", "a.go", "old", "do( a, b)", "new", "do(a)\nmore()", "ws_tolerant", true))
	wantOK(t, o)
	if got := w.mustRead("a.go"); got != "func f() {\n\tif x {\n\t\tdo(a)\n\t\tmore()\n\t}\n}\n" {
		t.Errorf("a.go = %q", got)
	}
	var raw struct {
		Files []struct {
			Fuzzy bool  `json:"fuzzy"`
			Lines []int `json:"matched_lines"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(o.Raw), &raw); err != nil || !raw.Files[0].Fuzzy || len(raw.Files[0].Lines) != 2 || raw.Files[0].Lines[0] != 3 || raw.Files[0].Lines[1] != 3 {
		t.Errorf("result = %s", o.Raw)
	}
	// a second, now-ambiguous situation: two lines that only match tolerantly
	w.write("b.txt", "\tx  = 1\nmid\n  x   = 1\n", 0o644)
	wantFail(t, w.apply(jsonOp("replace", "b.txt", "old", "x = 1", "new", "y", "ws_tolerant", true)), 1, "ambiguous_match")
	wantFail(t, w.apply(jsonOp("replace", "b.txt", "old", "x = 1", "new", "y", "ws_tolerant", true, "occurrence", "all")), 2, "invalid_field")
}

func TestAppendAndPrependRoundTripThroughUndoAndRedo(t *testing.T) {
	w := newWorkspace(t, true)
	w.write("log.txt", "m\n", 0o640)
	o := w.apply(jsonOp("prepend", "log.txt", "content", "head"), jsonOp("append", "log.txt", "content", "tail\n"))
	wantOK(t, o)
	after := "head\nm\ntail\n"
	if got := w.mustRead("log.txt"); got != after || w.mode("log.txt") != 0o640 {
		t.Fatalf("log.txt = %q mode %v", got, w.mode("log.txt"))
	}
	wantOK(t, w.run("", "undo"))
	if got := w.mustRead("log.txt"); got != "m\n" || w.mode("log.txt") != 0o640 {
		t.Errorf("after undo: %q mode %v", got, w.mode("log.txt"))
	}
	wantOK(t, w.run("", "redo"))
	if got := w.mustRead("log.txt"); got != after {
		t.Errorf("after redo: %q", got)
	}
	// the shortcuts
	wantOK(t, w.run("more\n", "append", "log.txt"))
	if got := w.mustRead("log.txt"); got != after+"more\n" {
		t.Errorf("after the append shortcut: %q", got)
	}
	wantFail(t, w.apply(jsonOp("append", "nope.txt", "content", "x")), 1, "not_found")
}

func TestHelpDescribesEveryOpAndNeedsNoWorkspace(t *testing.T) {
	w := newWorkspace(t, false) // no .git: not a workspace
	o := w.run("", "help")
	wantOK(t, o)
	if strings.Count(o.Raw, "\n") != 1 {
		t.Errorf("help must be one line: %q", o.Raw)
	}
	for _, op := range []string{"create", "overwrite", "remove", "replace", "replace_range", "delete_range", "insert_after", "append", "prepend"} {
		if !strings.Contains(o.Raw, `"op":"`+op+`"`) {
			t.Errorf("help does not mention op %s", op)
		}
	}
	if w.exists(".open-write") {
		t.Error("help must not create anything")
	}
}
