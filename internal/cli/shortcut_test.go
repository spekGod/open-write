package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// hashOf is an independent oracle for the 12-character hash.
func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}

func readDisk(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeDisk(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCreateShortcutWritesRawStdinExactly(t *testing.T) {
	dir := repo(t)
	raw := "no newline, quotes \" ' $HOME `x` \\ and bytes \xff\xfe"
	out, code := run(t, dir, raw, "create", "sub/new.bin")
	m := decode(t, out)
	if code != 0 || m["ok"] != true || m["id"] == nil {
		t.Fatalf("exit %d: %s", code, out)
	}
	if got := readDisk(t, dir, "sub/new.bin"); got != raw {
		t.Errorf("file = %q, want %q", got, raw)
	}
	f := m["files"].([]any)[0].(map[string]any)
	if f["path"] != "sub/new.bin" || f["op"] != "create" {
		t.Errorf("file result = %v", f)
	}
}

func TestShortcutResultMatchesTheEquivalentApply(t *testing.T) {
	a, b := repo(t), repo(t)
	outA, _ := run(t, a, "hello\n", "create", "x.txt")
	outB, _ := run(t, b, `{"ops":[{"op":"create","path":"x.txt","content":"hello\n"}]}`, "apply")
	if fa, fb := decode(t, outA)["files"], decode(t, outB)["files"]; !reflect.DeepEqual(fa, fb) {
		t.Errorf("shortcut files %v != apply files %v", fa, fb)
	}
}

func TestCreateShortcutFailsOnAnExistingFile(t *testing.T) {
	dir := repo(t)
	writeDisk(t, dir, "x.txt", "keep\n")
	out, code := run(t, dir, "new\n", "create", "x.txt")
	if code != 1 || firstError(t, decode(t, out))["code"] != "already_exists" {
		t.Fatalf("exit %d: %s", code, out)
	}
	if readDisk(t, dir, "x.txt") != "keep\n" {
		t.Error("existing file was changed")
	}
}

func TestOverwriteAndRemoveShortcutsAcceptIfHashAfterThePath(t *testing.T) {
	dir := repo(t)
	writeDisk(t, dir, "a.txt", "old\n")
	h := hashOf("old\n")
	out, code := run(t, dir, "new\n", "overwrite", "a.txt", "--if-hash", h)
	if code != 0 || readDisk(t, dir, "a.txt") != "new\n" {
		t.Fatalf("overwrite exit %d: %s", code, out)
	}
	out, code = run(t, dir, "", "remove", "a.txt", "--if-hash", h) // h is now stale
	if code != 1 || firstError(t, decode(t, out))["code"] != "stale_file" {
		t.Fatalf("stale remove exit %d: %s", code, out)
	}
	out, code = run(t, dir, "", "remove", "--if-hash", hashOf("new\n"), "a.txt") // flags may come first
	if code != 0 {
		t.Fatalf("remove exit %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); err == nil {
		t.Error("a.txt should be gone")
	}
}

func TestShortcutCommonFlags(t *testing.T) {
	dir := repo(t)
	out, code := run(t, dir, "x\n", "create", "n.txt", "--dry-run")
	m := decode(t, out)
	d := m["files"].([]any)[0].(map[string]any)["diff"]
	if code != 0 || m["dry_run"] != true || !strings.Contains(d.(string), "+x\n") {
		t.Fatalf("dry-run exit %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "n.txt")); err == nil {
		t.Error("dry run wrote the file")
	}
	other := t.TempDir()
	out, code = run(t, dir, "y\n", "create", "--root", other, "n.txt")
	if code != 0 || readDisk(t, other, "n.txt") != "y\n" {
		t.Fatalf("--root exit %d: %s", code, out)
	}
}

func TestShortcutBadInvocations(t *testing.T) {
	dir := repo(t)
	writeDisk(t, dir, "a.txt", "x\n")
	cases := []struct {
		name string
		args []string
	}{
		{"no path", []string{"create"}},
		{"two paths", []string{"create", "a", "b"}},
		{"unknown flag", []string{"create", "a", "--bogus"}},
		{"if-hash on create", []string{"create", "a", "--if-hash", "5891b5b522d5"}},
		{"bad if-hash", []string{"overwrite", "a.txt", "--if-hash", "XYZ"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, code := run(t, dir, "x", c.args...)
			if code != 2 || firstError(t, decode(t, out))["code"] != "invalid_field" && firstError(t, decode(t, out))["code"] != "missing_field" {
				t.Errorf("exit %d: %s", code, out)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(dir, "a")); err == nil {
		t.Error("a bad invocation wrote a file")
	}
}

func TestReplaceShortcutTakesJSONOnStdin(t *testing.T) {
	dir := repo(t)
	writeDisk(t, dir, "a.go", "foo()\nbar()\nfoo()\n")
	out, code := run(t, dir, `{"old":"bar()","new":"baz(\"q\")"}`, "replace", "a.go")
	if code != 0 || readDisk(t, dir, "a.go") != "foo()\nbaz(\"q\")\nfoo()\n" {
		t.Fatalf("exit %d: %s\n%q", code, out, readDisk(t, dir, "a.go"))
	}
	out, code = run(t, dir, `{"old":"foo()","new":"F()"}`, "replace", "a.go")
	e := firstError(t, decode(t, out))
	if code != 1 || e["code"] != "ambiguous_match" || len(e["matches"].([]any)) != 2 {
		t.Fatalf("ambiguous: exit %d: %s", code, out)
	}
	out, code = run(t, dir, `{"old":"foo()","new":"F()","occurrence":"all"}`, "replace", "a.go", "--if-hash", hashOf("foo()\nbaz(\"q\")\nfoo()\n"))
	if code != 0 || readDisk(t, dir, "a.go") != "F()\nbaz(\"q\")\nF()\n" {
		t.Fatalf("all + --if-hash: exit %d: %s", code, out)
	}
}

func TestReplaceShortcutRejectsBadStdin(t *testing.T) {
	dir := repo(t)
	writeDisk(t, dir, "a.go", "x\n")
	for name, c := range map[string]struct{ stdin, code string }{
		"not json":       {`nope`, "invalid_json"},
		"not an object":  {`[1]`, "invalid_json"},
		"op in stdin":    {`{"op":"remove","old":"x","new":"y"}`, "invalid_field"},
		"path in stdin":  {`{"path":"b","old":"x","new":"y"}`, "invalid_field"},
		"missing old":    {`{"new":"y"}`, "missing_field"},
		"unknown field":  {`{"old":"x","new":"y","wstolerant":true}`, "invalid_field"},
		"bad occurrence": {`{"old":"x","new":"y","occurrence":0}`, "invalid_field"},
	} {
		out, code := run(t, dir, c.stdin, "replace", "a.go")
		if code != 2 || firstError(t, decode(t, out))["code"] != c.code {
			t.Errorf("%s: exit %d: %s", name, code, out)
		}
	}
	out, code := run(t, dir, `{"old":"x","new":"y","if_hash":"5891b5b522d5"}`, "replace", "a.go", "--if-hash", "5891b5b522d5")
	if code != 2 {
		t.Errorf("if_hash twice: exit %d: %s", code, out)
	}
	if readDisk(t, dir, "a.go") != "x\n" {
		t.Error("a failed invocation changed the file")
	}
}

func TestInsertShortcut(t *testing.T) {
	dir := repo(t)
	writeDisk(t, dir, "a.txt", "l1\nl2\n")
	out, code := run(t, dir, `{"line":0,"content":"top\n"}`, "insert", "a.txt")
	if code != 0 || readDisk(t, dir, "a.txt") != "top\nl1\nl2\n" {
		t.Fatalf("line 0: exit %d: %s", code, out)
	}
	out, code = run(t, dir, `{"line":2,"range_hash":"`+hashOf("l1\n")+`","content":"mid\n"}`, "insert", "a.txt")
	if code != 0 || readDisk(t, dir, "a.txt") != "top\nl1\nmid\nl2\n" {
		t.Fatalf("range_hash: exit %d: %s", code, out)
	}
	out, code = run(t, dir, `{"line":4,"expect":"l2","content":"end\n"}`, "insert", "a.txt")
	if code != 0 || readDisk(t, dir, "a.txt") != "top\nl1\nmid\nl2\nend\n" {
		t.Fatalf("expect: exit %d: %s", code, out)
	}
	out, code = run(t, dir, `{"line":1,"expect":"WRONG","content":"x\n"}`, "insert", "a.txt")
	if code != 1 || firstError(t, decode(t, out))["code"] != "stale_range" {
		t.Fatalf("stale: exit %d: %s", code, out)
	}
}

func TestDeleteLinesShortcut(t *testing.T) {
	dir := repo(t)
	writeDisk(t, dir, "a.txt", "l1\nl2\nl3\nl4\n")
	out, code := run(t, dir, "", "delete-lines", "a.txt", "--lines", "2-3", "--range-hash", hashOf("l2\nl3\n"))
	if code != 0 || readDisk(t, dir, "a.txt") != "l1\nl4\n" {
		t.Fatalf("exit %d: %s", code, out)
	}
	out, code = run(t, dir, "", "delete-lines", "a.txt", "--lines", "1-1", "--range-hash", "000000000000")
	if code != 1 || firstError(t, decode(t, out))["code"] != "stale_range" {
		t.Fatalf("stale: exit %d: %s", code, out)
	}
	out, code = run(t, dir, "", "delete-lines", "a.txt", "--lines", "5-9", "--range-hash", "000000000000")
	if code != 1 || firstError(t, decode(t, out))["code"] != "range_out_of_bounds" {
		t.Fatalf("bounds: exit %d: %s", code, out)
	}
}

func TestReplaceLinesShortcutTakesRawContent(t *testing.T) {
	dir := repo(t)
	writeDisk(t, dir, "a.txt", "l1\nl2\nl3\n")
	raw := "NEW \"two\" $HOME `x`"
	out, code := run(t, dir, raw, "replace-lines", "a.txt", "--lines", "2-2", "--range-hash", hashOf("l2\n"))
	if code != 0 || readDisk(t, dir, "a.txt") != "l1\n"+raw+"\nl3\n" {
		t.Fatalf("exit %d: %s\n%q", code, out, readDisk(t, dir, "a.txt"))
	}
}

func TestLineShortcutsNeedLinesAndAGuardAndOnlyTakeArgvGuards(t *testing.T) {
	dir := repo(t)
	writeDisk(t, dir, "a.txt", "l1\nl2\n")
	cases := []struct {
		name, code string
		args       []string
	}{
		{"no --lines", "missing_field", []string{"delete-lines", "a.txt", "--range-hash", "000000000000"}},
		{"no guard", "missing_field", []string{"delete-lines", "a.txt", "--lines", "1-1"}},
		{"bad --lines", "invalid_field", []string{"delete-lines", "a.txt", "--lines", "2-1", "--range-hash", "000000000000"}},
		{"--lines not a range", "invalid_field", []string{"delete-lines", "a.txt", "--lines", "x", "--range-hash", "000000000000"}},
		{"bad --range-hash", "invalid_field", []string{"delete-lines", "a.txt", "--lines", "1-1", "--range-hash", "zz"}},
		{"no --expect flag", "invalid_field", []string{"delete-lines", "a.txt", "--lines", "1-1", "--expect", "l1"}},
		{"--lines on remove", "invalid_field", []string{"remove", "a.txt", "--lines", "1-1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, code := run(t, dir, "", c.args...)
			if code != 2 || firstError(t, decode(t, out))["code"] != c.code {
				t.Errorf("exit %d: %s", code, out)
			}
		})
	}
	if readDisk(t, dir, "a.txt") != "l1\nl2\n" {
		t.Error("a bad invocation changed the file")
	}
}

func TestShortcutStdinOverTheBatchLimitIsTooLarge(t *testing.T) {
	dir := repo(t)
	big := strings.Repeat("x", 32*1024*1024+1)
	out, code := run(t, dir, big, "create", "big.txt")
	if code != 1 || firstError(t, decode(t, out))["code"] != "too_large" {
		t.Fatalf("exit %d: %.200s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "big.txt")); err == nil {
		t.Error("an oversized input wrote a file")
	}
}

func TestLinesFlagIsStrictAboutItsForm(t *testing.T) {
	dir := repo(t)
	writeDisk(t, dir, "a.txt", "l1\nl2\nl3\n")
	for _, lines := range []string{"+2-2", "2-+2", "-1-2", " 2-2", "2-2 ", "0x2-3"} {
		out, code := run(t, dir, "", "hash", "a.txt", "--lines", lines)
		if code != 2 || firstError(t, decode(t, out))["code"] != "invalid_field" {
			t.Errorf("hash --lines %q: exit %d: %s", lines, code, out)
		}
		out, code = run(t, dir, "", "delete-lines", "a.txt", "--lines", lines, "--range-hash", "000000000000")
		if code != 2 {
			t.Errorf("delete-lines --lines %q: exit %d: %s", lines, code, out)
		}
	}
	if out, code := run(t, dir, "", "hash", "a.txt", "--lines", "2-3"); code != 0 {
		t.Errorf("2-3 must work: %s", out)
	}
}

func TestReplaceShortcutWsTolerant(t *testing.T) {
	dir := repo(t)
	writeDisk(t, dir, "a.txt", "x\n")
	out, code := run(t, dir, `{"old":"x","new":"y","ws_tolerant":false}`, "replace", "a.txt")
	if code != 0 || readDisk(t, dir, "a.txt") != "y\n" {
		t.Fatalf("exit %d: %s", code, out)
	}
	writeDisk(t, dir, "b.go", "func f() {\n\tdo(  a,  b)\n}\n")
	out, code = run(t, dir, `{"old":"do( a, b)","new":"do(a)","ws_tolerant":true}`, "replace", "b.go")
	f := decode(t, out)["files"].([]any)[0].(map[string]any)
	if code != 0 || readDisk(t, dir, "b.go") != "func f() {\n\tdo(a)\n}\n" || f["fuzzy"] != true {
		t.Fatalf("tolerant: exit %d: %s", code, out)
	}
	lines := f["matched_lines"].([]any)
	if lines[0] != float64(2) || lines[1] != float64(2) {
		t.Errorf("lines = %v, want [2 2]", lines)
	}
	out, code = run(t, dir, `{"old":"x","new":"y","ws_tolerant":true,"occurrence":"all"}`, "replace", "a.txt")
	if code != 2 {
		t.Errorf("ws_tolerant with occurrence all: exit %d: %s", code, out)
	}
}

func TestAppendAndPrependShortcuts(t *testing.T) {
	dir := repo(t)
	writeDisk(t, dir, "a.txt", "m\n")
	out, code := run(t, dir, "tail\n", "append", "a.txt")
	f := decode(t, out)["files"].([]any)[0].(map[string]any)
	if code != 0 || readDisk(t, dir, "a.txt") != "m\ntail\n" || f["op"] != "append" || f["added"] != float64(1) {
		t.Fatalf("append: exit %d: %s", code, out)
	}
	if out, code := run(t, dir, "head", "prepend", "a.txt"); code != 0 || readDisk(t, dir, "a.txt") != "head\nm\ntail\n" {
		t.Fatalf("prepend: exit %d: %s", code, out)
	}
	if out, code := run(t, dir, "x", "append", "missing.txt"); code != 1 || firstCode(t, out) != "not_found" {
		t.Errorf("missing file: exit %d: %s", code, out)
	}
	if out, code := run(t, dir, "x", "append", "a.txt", "--if-hash", "000000000000"); code != 1 || firstCode(t, out) != "stale_file" {
		t.Errorf("stale hash: exit %d: %s", code, out)
	}
	out, code = run(t, dir, "z\n", "append", "a.txt", "--dry-run")
	m := decode(t, out)
	diff := m["files"].([]any)[0].(map[string]any)["diff"]
	if code != 0 || m["dry_run"] != true || diff == nil || readDisk(t, dir, "a.txt") != "head\nm\ntail\n" {
		t.Errorf("dry run: exit %d: %s", code, out)
	}
}

// A batch that leaves every file byte-identical writes no journal entry (like a no-op undo), so
// the next bare undo reverts the last real change, not the no-op.
func TestABatchWithNoNetChangeWritesNoJournalEntry(t *testing.T) {
	dir := repo(t)
	writeDisk(t, dir, "f.txt", "a\n")
	if out, code := run(t, dir, "b\n", "append", "f.txt"); code != 0 {
		t.Fatalf("append: exit %d: %s", code, out)
	}
	noops := map[string][]string{
		"empty append":        {"", "append", "f.txt"},
		"empty prepend":       {"", "prepend", "f.txt"},
		"identical overwrite": {"a\nb\n", "overwrite", "f.txt"},
	}
	for name, args := range noops {
		out, code := run(t, dir, args[0], args[1:]...)
		m := decode(t, out)
		files, _ := m["files"].([]any)
		if code != 0 || m["ok"] != true || m["id"] != nil || len(files) != 1 {
			t.Errorf("%s: exit %d: %s", name, code, out)
		}
	}
	out, code := run(t, dir, `{"old":"a","new":"a"}`, "replace", "f.txt")
	if m := decode(t, out); code != 0 || m["id"] != nil {
		t.Errorf("replace old==new: exit %d: %s", code, out)
	}
	if out, code := run(t, dir, "", "undo"); code != 0 || readDisk(t, dir, "f.txt") != "a\n" {
		t.Errorf("undo should revert the append: exit %d, file %q: %s", code, readDisk(t, dir, "f.txt"), out)
	}
}
