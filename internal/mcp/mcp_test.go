package mcp

import (
	"encoding/json"
	"io"
	"reflect"
	"sort"
	"strings"
	"testing"
)

type call struct {
	args  []string
	stdin string
}

// session feeds the lines to a server whose runner records its calls and prints reply with exit.
func session(t *testing.T, reply string, exit int, lines ...string) (replies []map[string]any, calls []call) {
	t.Helper()
	run := func(args []string, stdin io.Reader, stdout io.Writer) int {
		b, _ := io.ReadAll(stdin)
		calls = append(calls, call{args, string(b)})
		io.WriteString(stdout, reply+"\n")
		return exit
	}
	var out strings.Builder
	if err := Serve(strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, "9.9.9", run); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("reply is not one JSON object per line: %q", l)
		}
		replies = append(replies, m)
	}
	return replies, calls
}

func TestInitializeAnswersWithTheProtocolVersionAndServerInfo(t *testing.T) {
	r, _ := session(t, "", 0, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}`)
	if len(r) != 1 || r[0]["id"] != float64(1) || r[0]["jsonrpc"] != "2.0" {
		t.Fatalf("replies = %v", r)
	}
	res := r[0]["result"].(map[string]any)
	info := res["serverInfo"].(map[string]any)
	if res["protocolVersion"] != "2025-06-18" || info["name"] != "open-write" || info["version"] != "9.9.9" {
		t.Errorf("result = %v", res)
	}
	if _, ok := res["capabilities"].(map[string]any)["tools"]; !ok {
		t.Errorf("capabilities = %v, want tools", res["capabilities"])
	}
}

func TestNotificationsGetNoReplyAndPingGetsAnEmptyResult(t *testing.T) {
	r, _ := session(t, "", 0,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		``,
		`{"jsonrpc":"2.0","id":"p","method":"ping"}`)
	if len(r) != 1 || r[0]["id"] != "p" || !reflect.DeepEqual(r[0]["result"], map[string]any{}) {
		t.Fatalf("replies = %v, want only the ping reply", r)
	}
}

func TestToolsListNamesEveryCommandWithAnObjectSchema(t *testing.T) {
	r, _ := session(t, "", 0, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	tools := r[0]["result"].(map[string]any)["tools"].([]any)
	var names []string
	for _, x := range tools {
		tool := x.(map[string]any)
		names = append(names, tool["name"].(string))
		if tool["description"] == "" || tool["inputSchema"].(map[string]any)["type"] != "object" {
			t.Errorf("tool %v needs a description and an object inputSchema", tool["name"])
		}
	}
	sort.Strings(names)
	if want := []string{"apply", "hash", "help", "journal", "redo", "undo"}; !reflect.DeepEqual(names, want) {
		t.Errorf("tools = %v, want %v", names, want)
	}
}

func TestApplyPassesTheArgumentsAsTheBatchAndReturnsTheCLIResult(t *testing.T) {
	const batch = `{"ops":[{"op":"create","path":"a.txt","content":"x"}],"dry_run":true}`
	r, calls := session(t, `{"ok":true,"id":"x"}`, 0,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"apply","arguments":`+batch+`}}`)
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].args, []string{"apply"}) {
		t.Fatalf("calls = %+v", calls)
	}
	var got, want any
	json.Unmarshal([]byte(calls[0].stdin), &got)
	json.Unmarshal([]byte(batch), &want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stdin = %s, want the arguments object", calls[0].stdin)
	}
	res := r[0]["result"].(map[string]any)
	content := res["content"].([]any)[0].(map[string]any)
	if content["type"] != "text" || content["text"] != `{"ok":true,"id":"x"}` {
		t.Errorf("content = %v, want the CLI's JSON line without its newline", content)
	}
	if res["isError"] == true {
		t.Error("exit 0 must not set isError")
	}
}

func TestAFailedCommandSetsIsErrorAndKeepsTheCLIText(t *testing.T) {
	r, _ := session(t, `{"ok":false,"exit":1}`, 1,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"apply","arguments":{"ops":[]}}}`)
	res := r[0]["result"].(map[string]any)
	if res["isError"] != true || res["content"].([]any)[0].(map[string]any)["text"] != `{"ok":false,"exit":1}` {
		t.Errorf("result = %v", res)
	}
	if _, isProtocolError := r[0]["error"]; isProtocolError {
		t.Error("a failed command is a tool error, not a protocol error")
	}
}

func TestCommandToolsBuildTheirArguments(t *testing.T) {
	cases := []struct {
		name, args string
		want       []string
	}{
		{"undo", `{}`, []string{"undo"}},
		{"undo", `{"id":"20260101T000000-abcd","force":true,"dry_run":true}`, []string{"undo", "20260101T000000-abcd", "--force", "--dry-run"}},
		{"redo", `{"id":"I"}`, []string{"redo", "I"}},
		{"journal", `{"id":"I","full":true}`, []string{"journal", "I", "--full"}},
		{"journal", `{}`, []string{"journal"}},
		{"hash", `{"paths":["a","b c"],"lines":"3-5","full":true}`, []string{"hash", "a", "b c", "--lines", "3-5", "--full"}},
		{"help", `{}`, []string{"help"}},
	}
	for _, c := range cases {
		_, calls := session(t, `{"ok":true}`, 0,
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+c.name+`","arguments":`+c.args+`}}`)
		if len(calls) != 1 || !reflect.DeepEqual(calls[0].args, c.want) {
			t.Errorf("%s %s: args = %+v, want %v", c.name, c.args, calls, c.want)
		}
	}
}

func TestHashNeedsPathsAndNoToolRunsOnBadArguments(t *testing.T) {
	for _, args := range []string{`{}`, `{"paths":[]}`, `{"paths":"a"}`, `{"paths":["-x"]}`} {
		r, calls := session(t, `{"ok":true}`, 0,
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"hash","arguments":`+args+`}}`)
		if len(calls) != 0 || r[0]["error"].(map[string]any)["code"] != float64(-32602) {
			t.Errorf("hash %s: calls %v reply %v, want invalid params and no run", args, calls, r[0])
		}
	}
	r, calls := session(t, `{}`, 0, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"undo","arguments":{"force":"yes"}}}`)
	if len(calls) != 0 || r[0]["error"].(map[string]any)["code"] != float64(-32602) {
		t.Errorf("undo with a non-boolean force: calls %v reply %v", calls, r[0])
	}
}

func TestProtocolErrors(t *testing.T) {
	r, calls := session(t, `{}`, 0,
		`not json`,
		`{"jsonrpc":"2.0","id":7,"method":"nope"}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"rm","arguments":{}}}`)
	if len(calls) != 0 || len(r) != 3 {
		t.Fatalf("calls %v replies %v", calls, r)
	}
	for i, want := range []float64{-32700, -32601, -32602} {
		if got := r[i]["error"].(map[string]any)["code"]; got != want {
			t.Errorf("reply %d code = %v, want %v", i, got, want)
		}
	}
	if id, present := r[0]["id"]; !present || id != nil {
		t.Errorf("a parse error answers with id null, got %v", r[0])
	}
	if r[1]["id"] != float64(7) || r[2]["id"] != float64(8) {
		t.Errorf("ids = %v %v", r[1]["id"], r[2]["id"])
	}
}
