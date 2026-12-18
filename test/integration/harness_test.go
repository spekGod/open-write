// Package integration drives the real open-write binary end to end: real stdin, real exit codes,
// real temp workspaces. Expected values come from the spec, not from the code under test.
package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var binPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "open-write-it-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binPath = filepath.Join(dir, "open-write")
	if out, err := exec.Command("go", "build", "-o", binPath, "../../cmd/open-write").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build failed: %v\n%s", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// Response is every field any command may print.
type Response struct {
	OK       bool       `json:"ok"`
	Exit     int        `json:"exit"`
	ID       *string    `json:"id"`
	Root     string     `json:"root"`
	DryRun   bool       `json:"dry_run"`
	Version  string     `json:"version"`
	Rollback string     `json:"rollback"`
	Files    []FileOut  `json:"files"`
	Errors   []ErrorOut `json:"errors"`
}

type FileOut struct {
	Path      string  `json:"path"`
	Op        string  `json:"op"`
	Hash      *string `json:"hash"`
	Added     int     `json:"added"`
	Removed   int     `json:"removed"`
	Lines     int     `json:"lines"`
	Range     []int   `json:"range"`
	RangeHash string  `json:"range_hash"`
	Diff      string  `json:"diff"`
}

type ErrorOut struct {
	Op           *int     `json:"op"`
	Path         string   `json:"path"`
	Code         string   `json:"code"`
	Msg          string   `json:"msg"`
	CurrentHash  string   `json:"current_hash"`
	CurrentLines []string `json:"current_lines"`
	Matches      []struct {
		Line int    `json:"line"`
		Ctx  string `json:"ctx"`
	} `json:"matches"`
	Candidates []struct {
		Line int    `json:"line"`
		Text string `json:"text"`
	} `json:"candidates"`
}

// Outcome is one finished process.
type Outcome struct {
	Code int
	Raw  string
	R    Response
}

// codes lists the error codes in order.
func (o Outcome) codes() []string {
	var c []string
	for _, e := range o.R.Errors {
		c = append(c, e.Code)
	}
	return c
}

type workspace struct {
	t   *testing.T
	dir string
}

// newWorkspace makes an empty temp workspace; git adds a .git directory so it is a root marker.
func newWorkspace(t *testing.T, git bool) *workspace {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if git {
		if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return &workspace{t: t, dir: dir}
}

func (w *workspace) abs(rel string) string { return filepath.Join(w.dir, rel) }

func (w *workspace) write(rel, content string, mode os.FileMode) {
	w.t.Helper()
	w.writeBytes(rel, []byte(content), mode)
}

func (w *workspace) writeBytes(rel string, content []byte, mode os.FileMode) {
	w.t.Helper()
	p := w.abs(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, content, mode); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		w.t.Fatal(err)
	}
}

// read returns a file's bytes; ok is false if it does not exist.
func (w *workspace) read(rel string) (string, bool) {
	b, err := os.ReadFile(w.abs(rel))
	if err != nil {
		return "", false
	}
	return string(b), true
}

func (w *workspace) mustRead(rel string) string {
	w.t.Helper()
	s, ok := w.read(rel)
	if !ok {
		w.t.Fatalf("%s should exist", rel)
	}
	return s
}

func (w *workspace) exists(rel string) bool {
	_, err := os.Lstat(w.abs(rel))
	return err == nil
}

func (w *workspace) mode(rel string) os.FileMode {
	w.t.Helper()
	info, err := os.Stat(w.abs(rel))
	if err != nil {
		w.t.Fatal(err)
	}
	return info.Mode().Perm()
}

func (w *workspace) symlink(target, rel string) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(w.abs(rel)), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Symlink(target, w.abs(rel)); err != nil {
		w.t.Fatal(err)
	}
}

// run executes the binary with cwd = the workspace.
func (w *workspace) run(stdin string, args ...string) Outcome {
	w.t.Helper()
	return w.runIn(".", stdin, args...)
}

// runIn executes the binary with cwd = a directory under the workspace.
func (w *workspace) runIn(cwdRel, stdin string, args ...string) Outcome {
	w.t.Helper()
	return execute(w.t, w.abs(cwdRel), strings.NewReader(stdin), args...)
}

// runWithin is run with a deadline; the process is killed when it passes.
func (w *workspace) runWithin(d time.Duration, stdin string, args ...string) (Outcome, bool) {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = w.dir
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if ctx.Err() != nil {
		return Outcome{}, true
	}
	o := Outcome{Raw: out.String()}
	if ee, ok := err.(*exec.ExitError); ok {
		o.Code = ee.ExitCode()
	}
	if jerr := json.Unmarshal([]byte(o.Raw), &o.R); jerr != nil {
		w.t.Fatalf("stdout is not JSON: %v\n%.300s", jerr, o.Raw)
	}
	return o, false
}

func execute(t *testing.T, cwd string, stdin *strings.Reader, args ...string) Outcome {
	t.Helper()
	cmd := exec.Command(binPath, args...)
	cmd.Dir = cwd
	cmd.Stdin = stdin
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("running %v: %v", args, err)
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr must stay empty, got %q", errOut.String())
	}
	o := Outcome{Code: code, Raw: out.String()}
	if !strings.HasSuffix(o.Raw, "\n") || strings.Count(o.Raw, "\n") != 1 {
		t.Fatalf("stdout must be exactly one line, got %.300q", o.Raw)
	}
	if err := json.Unmarshal([]byte(o.Raw), &o.R); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%.300s", err, o.Raw)
	}
	if o.R.OK != (code == 0) {
		t.Errorf("ok=%v but exit code %d", o.R.OK, code)
	}
	if !o.R.OK && o.R.Exit != code {
		t.Errorf("result says exit %d, process exited %d", o.R.Exit, code)
	}
	return o
}

// apply runs `apply` with the given op JSON objects wrapped into a batch.
func (w *workspace) apply(ops ...string) Outcome {
	w.t.Helper()
	return w.run(batch(ops...), "apply")
}

func batch(ops ...string) string { return `{"ops":[` + strings.Join(ops, ",") + `]}` }

// jsonOp builds one op object; kv is key, value pairs where values are marshalled to JSON.
func jsonOp(op, path string, kv ...any) string {
	m := map[string]any{"op": op, "path": path}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func create(path, content string, kv ...any) string {
	return jsonOp("create", path, append([]any{"content", content}, kv...)...)
}

func overwrite(path, content string, kv ...any) string {
	return jsonOp("overwrite", path, append([]any{"content", content}, kv...)...)
}

func remove(path string, kv ...any) string { return jsonOp("remove", path, kv...) }

// sha returns the sha256 of s as hex, computed independently of the program under test.
func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func short(s string) string { return sha(s)[:12] }

var idRe = regexp.MustCompile(`^\d{8}T\d{6}-[0-9a-f]{4}$`)

// wantOK fails the test unless the run succeeded.
func wantOK(t *testing.T, o Outcome) {
	t.Helper()
	if o.Code != 0 || !o.R.OK {
		t.Fatalf("want success, got exit %d: %s", o.Code, o.Raw)
	}
}

// wantFail fails unless the run failed with the exit code and exactly these error codes, in order.
func wantFail(t *testing.T, o Outcome, exit int, codes ...string) {
	t.Helper()
	got := o.codes()
	if o.Code != exit || len(got) != len(codes) {
		t.Fatalf("want exit %d codes %v, got exit %d codes %v: %.400s", exit, codes, o.Code, got, o.Raw)
	}
	for i := range codes {
		if got[i] != codes[i] {
			t.Fatalf("want codes %v, got %v: %.400s", codes, got, o.Raw)
		}
	}
}

// snapshot lists every file under dir (relative, slash-separated) with its content, skipping .open-write and .git.
func (w *workspace) snapshot() map[string]string {
	w.t.Helper()
	out := map[string]string{}
	filepath.Walk(w.dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(w.dir, p)
		if info.IsDir() {
			if rel == ".open-write" || rel == ".git" {
				return filepath.SkipDir
			}
			if rel != "." {
				out[rel+"/"] = ""
			}
			return nil
		}
		b, _ := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	return out
}

func sameSnapshot(t *testing.T, before, after map[string]string) {
	t.Helper()
	if len(before) != len(after) {
		t.Fatalf("workspace changed: before %d entries, after %d\nbefore=%v\nafter=%v", len(before), len(after), keys(before), keys(after))
	}
	for k, v := range before {
		if got, ok := after[k]; !ok || got != v {
			t.Fatalf("workspace changed at %q", k)
		}
	}
}

func keys(m map[string]string) []string {
	var k []string
	for key := range m {
		k = append(k, key)
	}
	return k
}

func stringsReader(s string) *strings.Reader { return strings.NewReader(s) }
