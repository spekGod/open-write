// Package mcp serves open-write's commands as Model Context Protocol tools over JSON-RPC, one
// message per line on stdin and stdout. It knows nothing of files: each tool call is run by a
// Runner, which the cli package backs with the real commands.
package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// ProtocolVersion is the MCP revision this server speaks.
const ProtocolVersion = "2025-06-18"

// Runner runs one open-write command and returns its exit code. It writes the command's one JSON
// line to stdout.
type Runner func(args []string, stdin io.Reader, stdout io.Writer) int

// maxLine is the longest message accepted, the same 32 MiB the batch input limit allows.
const maxLine = 33 << 20

const (
	codeParse     = -32700
	codeMethod    = -32601
	codeParams    = -32602
	errUnknownTip = "use tools/list to see the tools"
)

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve answers messages from in until it ends, writing replies to out. Notifications get none.
func Serve(in io.Reader, out io.Writer, version string, run Runner) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64<<10), maxLine)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if reply, ok := handle(line, version, run); ok {
			b, err := json.Marshal(reply)
			if err != nil {
				return err
			}
			if _, err := out.Write(append(b, '\n')); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

// handle answers one message; ok is false for a notification.
func handle(line []byte, version string, run Runner) (response, bool) {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return failure(json.RawMessage("null"), codeParse, "parse error"), true
	}
	if len(req.ID) == 0 {
		return response{}, false
	}
	switch req.Method {
	case "initialize":
		return success(req.ID, map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "open-write", "version": version},
		}), true
	case "ping":
		return success(req.ID, map[string]any{}), true
	case "tools/list":
		return success(req.ID, map[string]any{"tools": toolList()}), true
	case "tools/call":
		return callTool(req, run), true
	}
	return failure(req.ID, codeMethod, "method not found: "+req.Method), true
}

func success(id json.RawMessage, result any) response {
	return response{JSONRPC: "2.0", ID: id, Result: result}
}

func failure(id json.RawMessage, code int, msg string) response {
	return response{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}
}

// callTool runs the named tool. A command that fails is a tool result with isError set, not a
// protocol error, so the agent reads the same JSON it would from the shell.
func callTool(req request, run Runner) response {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return failure(req.ID, codeParams, "tools/call needs a name and arguments")
	}
	t, ok := tools[p.Name]
	if !ok {
		return failure(req.ID, codeParams, fmt.Sprintf("unknown tool %q; %s", p.Name, errUnknownTip))
	}
	if len(p.Arguments) == 0 || string(p.Arguments) == "null" {
		p.Arguments = json.RawMessage("{}")
	}
	args, stdin, err := t.build(p.Arguments)
	if err != nil {
		return failure(req.ID, codeParams, p.Name+": "+err.Error())
	}
	var out bytes.Buffer
	code := run(args, strings.NewReader(stdin), &out)
	return success(req.ID, map[string]any{
		"content": []any{map[string]any{"type": "text", "text": strings.TrimRight(out.String(), "\n")}},
		"isError": code != 0,
	})
}
