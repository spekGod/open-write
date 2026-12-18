package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The real binary: stdin is read, one JSON line is printed, and the exit code is the process status.
func TestBinaryApplyOverStdin(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "open-write")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, ".git"), 0o755)

	run := func(stdin string, args ...string) (string, int) {
		cmd := exec.Command(bin, args...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(stdin)
		var out bytes.Buffer
		cmd.Stdout = &out
		err := cmd.Run()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return out.String(), code
	}

	out, code := run(`{"ops":[{"op":"create","path":"h.txt","content":"hi\n"}]}`, "apply")
	var m map[string]any
	if code != 0 || strings.Count(out, "\n") != 1 || json.Unmarshal([]byte(out), &m) != nil || m["ok"] != true {
		t.Fatalf("exit %d, stdout %q", code, out)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "h.txt")); string(got) != "hi\n" {
		t.Errorf("h.txt = %q", got)
	}

	out, code = run(`{"ops":[{"op":"remove","path":"nope.txt"}]}`, "apply")
	if code != 1 || json.Unmarshal([]byte(out), &m) != nil || m["ok"] != false {
		t.Errorf("failure: exit %d, stdout %q", code, out)
	}
}
