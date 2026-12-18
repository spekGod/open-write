package integration

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

// serve runs `open-write mcp` with stdin and returns its raw stdout and exit code. The server prints
// one JSON-RPC message per line, not the single result line the other commands print.
func (w *workspace) serve(stdin string, args ...string) (string, int) {
	w.t.Helper()
	cmd := exec.Command(binPath, append([]string{"mcp"}, args...)...)
	cmd.Dir = w.dir
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	code := 0
	if err := cmd.Run(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			w.t.Fatal(err)
		}
		code = ee.ExitCode()
	}
	return out.String(), code
}

// The MCP server, through the real binary: JSON-RPC lines in, one reply line each out.
func TestMCPServesTheCommandsOverStdio(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "one\ntwo\n", 0o644)
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"apply","arguments":{"ops":[{"op":"replace","path":"a.txt","old":"two","new":"2"},{"op":"create","path":"b.txt","content":"new\n"}]}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"hash","arguments":{"paths":["a.txt"]}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"apply","arguments":{"ops":[{"op":"replace","path":"a.txt","old":"absent","new":"x"}]}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"undo","arguments":{}}}`,
	}, "\n") + "\n"
	raw, code := w.serve(in)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, raw)
	}
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) != 6 { // the notification gets no reply
		t.Fatalf("got %d reply lines, want 6:\n%s", len(lines), raw)
	}
	toolText := func(i int) (text string, isErr bool) {
		var r struct {
			Result struct {
				Content []struct{ Text string } `json:"content"`
				IsError bool                    `json:"isError"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(lines[i]), &r); err != nil || len(r.Result.Content) != 1 {
			t.Fatalf("reply %d = %s", i, lines[i])
		}
		return r.Result.Content[0].Text, r.Result.IsError
	}
	if text, isErr := toolText(2); isErr || !strings.Contains(text, `"ok":true`) {
		t.Errorf("apply = %s (isError %v)", text, isErr)
	}
	if text, _ := toolText(3); !strings.Contains(text, short("one\n2\n")) {
		t.Errorf("hash = %s, want the edited file's hash %s", text, short("one\n2\n"))
	}
	if text, isErr := toolText(4); !isErr || !strings.Contains(text, `"no_match"`) {
		t.Errorf("failing apply = %s (isError %v), want the CLI's no_match with isError", text, isErr)
	}
	if text, isErr := toolText(5); isErr || !strings.Contains(text, `"ok":true`) {
		t.Errorf("undo = %s (isError %v)", text, isErr)
	}
	if got := w.mustRead("a.txt"); got != "one\ntwo\n" {
		t.Errorf("a.txt after undo = %q", got)
	}
	if w.exists("b.txt") {
		t.Error("undo must remove b.txt")
	}
}

func TestMCPRootFlagPointsTheToolsAtAnotherDirectory(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("proj/a.txt", "x\n", 0o644)
	in := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"apply","arguments":{"ops":[{"op":"overwrite","path":"a.txt","content":"y\n"}]}}}` + "\n"
	if raw, code := w.serve(in, "--root", "proj"); code != 0 {
		t.Fatalf("exit %d: %s", code, raw)
	}
	if got := w.mustRead("proj/a.txt"); got != "y\n" {
		t.Errorf("proj/a.txt = %q", got)
	}
}

func TestMCPRejectsArguments(t *testing.T) {
	w := newWorkspace(t, false)
	wantFail(t, w.run("", "mcp", "extra"), 2, "invalid_field")
}
