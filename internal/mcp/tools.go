package mcp

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

// tool is one MCP tool: how its arguments become a command line and standard input.
type tool struct {
	description string
	schema      string // the JSON Schema of the arguments
	build       func(raw json.RawMessage) (args []string, stdin string, err error)
}

var tools = map[string]tool{
	"apply": {
		description: "Create, overwrite, edit in place and remove files as one atomic batch. The arguments are the batch: {\"ops\":[...],\"dry_run\":bool}. Call help for every op and field.",
		schema:      `{"type":"object","properties":{"ops":{"type":"array","items":{"type":"object"}},"dry_run":{"type":"boolean"}},"required":["ops"]}`,
		build:       func(raw json.RawMessage) ([]string, string, error) { return []string{"apply"}, string(raw), nil },
	},
	"undo": {
		description: "Revert the newest batch, or the one with the given id. Do not set force unless the user said so.",
		schema:      `{"type":"object","properties":{"id":{"type":"string"},"force":{"type":"boolean"},"dry_run":{"type":"boolean"}}}`,
		build:       revertArgs("undo"),
	},
	"redo": {
		description: "Re-apply a batch that undo reverted.",
		schema:      `{"type":"object","properties":{"id":{"type":"string"},"force":{"type":"boolean"},"dry_run":{"type":"boolean"}}}`,
		build:       revertArgs("redo"),
	},
	"journal": {
		description: "List the undo journal, or show one entry.",
		schema:      `{"type":"object","properties":{"id":{"type":"string"},"full":{"type":"boolean"}}}`,
		build: func(raw json.RawMessage) ([]string, string, error) {
			var a struct {
				ID   string `json:"id"`
				Full bool   `json:"full"`
			}
			if err := decode(raw, &a); err != nil {
				return nil, "", err
			}
			args, err := withID([]string{"journal"}, a.ID)
			return flag(args, "--full", a.Full), "", err
		},
	},
	"hash": {
		description: "Hash files, or a line range of them, for if_hash and range_hash guards.",
		schema:      `{"type":"object","properties":{"paths":{"type":"array","items":{"type":"string"},"minItems":1},"lines":{"type":"string","description":"A-B"},"full":{"type":"boolean"}},"required":["paths"]}`,
		build: func(raw json.RawMessage) ([]string, string, error) {
			var a struct {
				Paths []string `json:"paths"`
				Lines string   `json:"lines"`
				Full  bool     `json:"full"`
			}
			if err := decode(raw, &a); err != nil {
				return nil, "", err
			}
			if len(a.Paths) == 0 {
				return nil, "", errors.New("paths must list at least one path")
			}
			args := []string{"hash"}
			for _, p := range a.Paths {
				if strings.HasPrefix(p, "-") {
					return nil, "", errors.New("a path must not start with -")
				}
				args = append(args, p)
			}
			if a.Lines != "" {
				args = append(args, "--lines", a.Lines)
			}
			return flag(args, "--full", a.Full), "", nil
		},
	},
	"help": {
		description: "Describe every command, op, field shape and error code. Call this once before the first apply.",
		schema:      `{"type":"object","properties":{}}`,
		build:       func(json.RawMessage) ([]string, string, error) { return []string{"help"}, "", nil },
	},
}

func revertArgs(cmd string) func(json.RawMessage) ([]string, string, error) {
	return func(raw json.RawMessage) ([]string, string, error) {
		var a struct {
			ID     string `json:"id"`
			Force  bool   `json:"force"`
			DryRun bool   `json:"dry_run"`
		}
		if err := decode(raw, &a); err != nil {
			return nil, "", err
		}
		args, err := withID([]string{cmd}, a.ID)
		return flag(flag(args, "--force", a.Force), "--dry-run", a.DryRun), "", err
	}
}

// decode reads tool arguments, refusing a field of the wrong type.
func decode(raw json.RawMessage, v any) error {
	if err := json.Unmarshal(raw, v); err != nil {
		return errors.New("invalid arguments: " + err.Error())
	}
	return nil
}

// withID appends a journal id, which must not look like a flag.
func withID(args []string, id string) ([]string, error) {
	if strings.HasPrefix(id, "-") {
		return nil, errors.New("id must not start with -")
	}
	if id != "" {
		args = append(args, id)
	}
	return args, nil
}

func flag(args []string, name string, on bool) []string {
	if on {
		return append(args, name)
	}
	return args
}

// toolList is the tools/list result, sorted by name.
func toolList() []map[string]any {
	names := make([]string, 0, len(tools))
	for n := range tools {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]map[string]any, 0, len(names))
	for _, n := range names {
		out = append(out, map[string]any{"name": n, "description": tools[n].description, "inputSchema": json.RawMessage(tools[n].schema)})
	}
	return out
}
