package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/spekGod/open-write/internal/hash"
)

// run drives Run with the given cwd and stdin and returns raw stdout and the exit code.
func run(t *testing.T, cwd, stdin string, args ...string) (string, int) {
	t.Helper()
	var out bytes.Buffer
	code := Run(args, strings.NewReader(stdin), &out, func() (string, error) { return cwd, nil })
	return out.String(), code
}

// decode checks stdout is exactly one JSON line and returns it as a map.
func decode(t *testing.T, out string) map[string]any {
	t.Helper()
	if !strings.HasSuffix(out, "\n") || strings.Count(out, "\n") != 1 {
		t.Fatalf("stdout must be exactly one line ending in a newline, got %q", out)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, out)
	}
	return m
}

// repo is a git-marked temp directory, so the root is discovered from it.
func repo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Spec 5.5: version prints {"ok":true,"version":"..."}; --version is an alias.
func TestVersion(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		out, code := run(t, t.TempDir(), "", arg)
		if code != 0 || out != `{"ok":true,"version":"0.1.0-dev"}`+"\n" {
			t.Errorf("%s: exit %d, stdout %q", arg, code, out)
		}
	}
}

// firstError returns errors[0] of a failure result.
func firstError(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	errs, _ := m["errors"].([]any)
	if len(errs) == 0 {
		t.Fatalf("no errors in %v", m)
	}
	return errs[0].(map[string]any)
}

// Spec 9.3: no command, an unknown command and an unknown flag are bad invocations: exit 2.
func TestBadInvocationExit2(t *testing.T) {
	for _, args := range [][]string{{}, {"frobnicate"}, {"apply", "--bogus"}, {"hash", "--bogus", "a.txt"}} {
		out, code := run(t, t.TempDir(), "", args...)
		m := decode(t, out)
		if code != 2 || m["ok"] != false || m["exit"] != float64(2) || firstError(t, m)["code"] != "invalid_field" {
			t.Errorf("%v: exit %d, stdout %s", args, code, out)
		}
	}
}

const idPattern = `^\d{8}T\d{6}-[0-9a-f]{4}$`

// Spec 9.1: apply creates, overwrites and removes; the result carries root, id, hashes and line counts.
func TestApplyEndToEnd(t *testing.T) {
	dir := repo(t)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("old\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "c.txt"), []byte("1\n2\n"), 0o644)
	batchJSON := `{"ops":[
	  {"op":"create","path":"src/a.txt","content":"one\ntwo\n"},
	  {"op":"overwrite","path":"b.txt","content":"new\n"},
	  {"op":"remove","path":"c.txt"}]}`

	out, code := run(t, dir, batchJSON, "apply")
	m := decode(t, out)
	if code != 0 || m["ok"] != true || m["dry_run"] != false || m["root"] != dir {
		t.Fatalf("exit %d, stdout %s", code, out)
	}
	if id, _ := m["id"].(string); !regexp.MustCompile(idPattern).MatchString(id) {
		t.Errorf("id = %v", m["id"])
	}
	files := m["files"].([]any)
	if len(files) != 3 {
		t.Fatalf("files = %v", files)
	}
	f0 := files[0].(map[string]any)
	if f0["path"] != "src/a.txt" || f0["op"] != "create" || f0["hash"] != hash.Short([]byte("one\ntwo\n")) || f0["added"] != float64(2) || f0["removed"] != float64(0) {
		t.Errorf("files[0] = %v", f0)
	}
	if f2 := files[2].(map[string]any); f2["hash"] != nil || f2["removed"] != float64(2) {
		t.Errorf("files[2] = %v", f2)
	}
	for rel, want := range map[string]string{"src/a.txt": "one\ntwo\n", "b.txt": "new\n"} {
		if got, _ := os.ReadFile(filepath.Join(dir, rel)); string(got) != want {
			t.Errorf("%s = %q", rel, got)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "c.txt")); !os.IsNotExist(err) {
		t.Errorf("c.txt should be removed: %v", err)
	}
	if gi, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); string(gi) != ".open-write/\n" {
		t.Errorf(".gitignore = %q", gi)
	}
}

// Spec 9: a failing op fails the whole batch with exit 1 and writes nothing, not even the journal.
func TestApplyValidationWritesNothing(t *testing.T) {
	dir := repo(t)
	batchJSON := `{"ops":[{"op":"create","path":"good.txt","content":"x\n"},{"op":"remove","path":"missing.txt"}]}`
	out, code := run(t, dir, batchJSON, "apply")
	m := decode(t, out)
	e := firstError(t, m)
	if code != 1 || m["ok"] != false || m["exit"] != float64(1) || e["code"] != "not_found" || e["op"] != float64(1) || e["path"] != "missing.txt" {
		t.Fatalf("exit %d, stdout %s", code, out)
	}
	if m["root"] != dir {
		t.Errorf("failure should carry the resolved root, got %v", m["root"])
	}
	for _, rel := range []string{"good.txt", ".open-write", ".gitignore"} {
		if _, err := os.Lstat(filepath.Join(dir, rel)); !os.IsNotExist(err) {
			t.Errorf("%s must not exist after a failed validation: %v", rel, err)
		}
	}
}

// Spec 9.3: input and policy failures.
func TestApplyFailureExitCodes(t *testing.T) {
	cases := []struct {
		name, stdin string
		args        []string
		wantExit    int
		wantCode    string
		wantMsg     string
	}{
		{"policy", `{"ops":[{"op":"create","path":".env","content":"x"}]}`, nil, 3, "denied_path", ""},
		{"outside root", `{"ops":[{"op":"create","path":"../x.txt","content":"x"}]}`, nil, 3, "outside_root", ""},
		{"bad json", `not json`, nil, 2, "invalid_json", ""},
		{"unknown op", `{"ops":[{"op":"move","path":"a"}]}`, nil, 2, "unknown_op", ""},
	}
	for _, c := range cases {
		dir := repo(t)
		out, code := run(t, dir, c.stdin, append([]string{"apply"}, c.args...)...)
		m := decode(t, out)
		e := firstError(t, m)
		if code != c.wantExit || m["exit"] != float64(c.wantExit) || e["code"] != c.wantCode {
			t.Errorf("%s: exit %d, stdout %s", c.name, code, out)
		}
		if c.wantMsg != "" && e["msg"] != c.wantMsg {
			t.Errorf("%s: msg = %v", c.name, e["msg"])
		}
	}
}

// Spec 5.1: the batch can come from --file; a missing --file is a bad invocation (user decision).
func TestApplyFileFlag(t *testing.T) {
	dir := repo(t)
	batchFile := filepath.Join(t.TempDir(), "batch.json")
	os.WriteFile(batchFile, []byte(`{"ops":[{"op":"create","path":"f.txt","content":"from file\n"}]}`), 0o644)
	out, code := run(t, dir, "ignored stdin", "apply", "--file", batchFile)
	if code != 0 {
		t.Fatalf("exit %d, stdout %s", code, out)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "f.txt")); string(got) != "from file\n" {
		t.Errorf("f.txt = %q", got)
	}
	out, code = run(t, dir, "", "apply", "--file", filepath.Join(dir, "nope.json"))
	if code != 2 || firstError(t, decode(t, out))["code"] != "invalid_field" {
		t.Errorf("missing --file: exit %d, stdout %s", code, out)
	}
}

// Plan Review Focus 1 / user decision: absolute paths spelled with the unresolved root are
// accepted, for a discovered root and for --root.
func TestApplyAcceptsUnresolvedRootSpelling(t *testing.T) {
	raw := t.TempDir() // on macOS this sits under the symlinked /var
	os.Mkdir(filepath.Join(raw, ".git"), 0o755)
	resolved, _ := filepath.EvalSymlinks(raw)
	for name, c := range map[string]struct {
		path string
		args []string
	}{
		"discovered, raw spelling":      {filepath.Join(raw, "a.txt"), nil},
		"discovered, resolved spelling": {filepath.Join(resolved, "b.txt"), nil},
		"--root raw spelling":           {filepath.Join(raw, "c.txt"), []string{"--root", raw}},
	} {
		batchJSON := `{"ops":[{"op":"create","path":` + strconv.Quote(c.path) + `,"content":"x"}]}`
		out, code := run(t, raw, batchJSON, append([]string{"apply"}, c.args...)...)
		if code != 0 {
			t.Errorf("%s: exit %d, stdout %s", name, code, out)
		}
	}
	for _, f := range []string{"a.txt", "b.txt", "c.txt"} {
		if _, err := os.Stat(filepath.Join(resolved, f)); err != nil {
			t.Errorf("%s not written: %v", f, err)
		}
	}
}

// fileEntry returns files[i] of a hash result.
func fileEntry(t *testing.T, m map[string]any, i int) map[string]any {
	t.Helper()
	files, _ := m["files"].([]any)
	if i >= len(files) {
		t.Fatalf("no files[%d] in %v", i, m)
	}
	return files[i].(map[string]any)
}

// Spec 5.7: hash returns the file hash and line count; --lines adds the range and its hash;
// --full gives all 64 characters. Reference values from shasum -a 256.
func TestHashFileAndRange(t *testing.T) {
	dir := repo(t)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\nthree"), 0o644)

	out, code := run(t, dir, "", "hash", "a.txt")
	m := decode(t, out)
	f := fileEntry(t, m, 0)
	if code != 0 || m["ok"] != true || m["root"] != dir || f["path"] != "a.txt" || f["lines"] != float64(3) {
		t.Fatalf("exit %d, stdout %s", code, out)
	}
	if h, _ := f["hash"].(string); len(h) != 12 || h != hash.Short([]byte("one\ntwo\nthree")) {
		t.Errorf("hash = %v", f["hash"])
	}
	if _, ok := f["range_hash"]; ok {
		t.Errorf("no range_hash without --lines: %v", f)
	}

	out, _ = run(t, dir, "", "hash", "a.txt", "--lines", "2-3")
	f = fileEntry(t, decode(t, out), 0)
	if f["range_hash"] != "43fc3d02ea6e" || f["range"].([]any)[0] != float64(2) || f["range"].([]any)[1] != float64(3) {
		t.Errorf("range entry = %v", f)
	}

	out, _ = run(t, dir, "", "hash", "--full", "a.txt", "--lines", "2-3")
	f = fileEntry(t, decode(t, out), 0)
	if h, _ := f["hash"].(string); len(h) != 64 || h != hash.Full([]byte("one\ntwo\nthree")) {
		t.Errorf("--full hash = %v", f["hash"])
	}
	if rh, _ := f["range_hash"].(string); len(rh) != 64 || !strings.HasPrefix(rh, "43fc3d02ea6e") {
		t.Errorf("--full range_hash = %v", f["range_hash"])
	}
}

// Plan Task 11: per-path problems are reported with their path while good paths still appear;
// the exit code follows the usual precedence (3 beats 1).
func TestHashMixedResults(t *testing.T) {
	dir := repo(t)
	os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("a\nb\n"), 0o644)
	os.WriteFile(filepath.Join(dir, ".env"), []byte("S=1\n"), 0o644)
	os.Mkdir(filepath.Join(dir, "adir"), 0o755)

	out, code := run(t, dir, "", "hash", "ok.txt", "missing.txt", ".env", "adir")
	m := decode(t, out)
	if code != 3 || m["ok"] != false || m["exit"] != float64(3) {
		t.Fatalf("exit %d, stdout %s", code, out)
	}
	if f := fileEntry(t, m, 0); f["path"] != "ok.txt" || len(m["files"].([]any)) != 1 {
		t.Errorf("files = %v", m["files"])
	}
	want := map[string]string{"missing.txt": "not_found", ".env": "denied_path", "adir": "not_a_file"}
	errs := m["errors"].([]any)
	if len(errs) != len(want) {
		t.Fatalf("errors = %v", errs)
	}
	for _, e := range errs {
		em := e.(map[string]any)
		if want[em["path"].(string)] != em["code"] {
			t.Errorf("error %v, want code %s", em, want[em["path"].(string)])
		}
	}
}

// Spec 7.4: a range outside the file is range_out_of_bounds, reported against the path.
func TestHashRangeOutOfBounds(t *testing.T) {
	dir := repo(t)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nb\n"), 0o644)
	out, code := run(t, dir, "", "hash", "a.txt", "--lines", "2-9")
	m := decode(t, out)
	e := firstError(t, m)
	if code != 1 || e["code"] != "range_out_of_bounds" || e["path"] != "a.txt" || len(m["files"].([]any)) != 0 {
		t.Fatalf("exit %d, stdout %s", code, out)
	}
}

// Bad invocation: no paths, or a malformed --lines, is exit 2.
func TestHashUsageErrors(t *testing.T) {
	dir := repo(t)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644)
	for _, args := range [][]string{
		{"hash"}, {"hash", "--full"},
		{"hash", "a.txt", "--lines", "5"}, {"hash", "a.txt", "--lines", "0-2"}, {"hash", "a.txt", "--lines", "3-2"},
		{"hash", "a.txt", "--lines", "a-b"}, {"hash", "a.txt", "--lines", "1-2-3"},
	} {
		out, code := run(t, dir, "", args...)
		if code != 2 || firstError(t, decode(t, out))["code"] != "invalid_field" {
			t.Errorf("%v: exit %d, stdout %s", args, code, out)
		}
	}
}
