package cli

import (
	"io"
	"sort"

	"github.com/spekGod/open-write/internal/batch"
	"github.com/spekGod/open-write/internal/result"
)

type helpCommand struct {
	Name    string `json:"name"`
	Usage   string `json:"usage"`
	Summary string `json:"summary"`
}

type helpOp struct {
	Op       string   `json:"op"`
	Summary  string   `json:"summary"`
	Required []string `json:"required"`
	Optional []string `json:"optional,omitempty"`
}

type helpResult struct {
	OK        bool              `json:"ok"`
	Version   string            `json:"version"`
	Commands  []helpCommand     `json:"commands"`
	Ops       []helpOp          `json:"ops"`
	ExitCodes map[string]string `json:"exit_codes"`
	Codes     []result.Code     `json:"codes"`
}

// commandUsage is the one-line usage of every command. Shortcuts take their payload on stdin and
// only the path in argv.
var commandUsage = map[string]string{
	"apply":         "apply [--root DIR] [--file F] [--dry-run] < batch JSON",
	"undo":          "undo [ID] [--force] [--dry-run] [--root DIR]",
	"redo":          "redo [ID] [--force] [--dry-run] [--root DIR]",
	"journal":       "journal [ID] [--full] [--root DIR]",
	"hash":          "hash PATH... [--lines A-B] [--full] [--root DIR]",
	"help":          "help",
	"version":       "version",
	"create":        "create PATH [--root DIR] [--dry-run] < content",
	"overwrite":     "overwrite PATH [--if-hash H] [--root DIR] [--dry-run] < content",
	"remove":        "remove PATH [--if-hash H] [--root DIR] [--dry-run]",
	"replace":       `replace PATH [--if-hash H] [--root DIR] [--dry-run] < {"old","new","occurrence","ws_tolerant"}`,
	"insert":        `insert PATH [--if-hash H] [--root DIR] [--dry-run] < {"line","content","range_hash"|"expect"}`,
	"delete-lines":  "delete-lines PATH --lines A-B --range-hash H [--if-hash H] [--root DIR] [--dry-run]",
	"replace-lines": "replace-lines PATH --lines A-B --range-hash H [--if-hash H] [--root DIR] [--dry-run] < content",
	"append":        "append PATH [--if-hash H] [--root DIR] [--dry-run] < content",
	"prepend":       "prepend PATH [--if-hash H] [--root DIR] [--dry-run] < content",
}

// opFields says, for every op, the fields it needs and the ones it may take (spec section 7.1).
// "a|b" means one of the two.
var commandSummary = map[string]string{
	"apply":         "apply a batch of ops from stdin, atomically",
	"undo":          "revert the newest batch (or the one named)",
	"redo":          "re-apply a batch that undo reverted",
	"journal":       "list the undo journal, or show one entry",
	"hash":          "print a file's or line range's hash, for guards",
	"help":          "print this description",
	"version":       "print the version",
	"create":        "create a new file from stdin",
	"overwrite":     "replace a whole file with stdin",
	"remove":        "delete a file",
	"replace":       "replace text inside a file",
	"insert":        "insert lines after a line",
	"delete-lines":  "delete a guarded line range",
	"replace-lines": "replace a guarded line range with stdin",
	"append":        "add stdin at the end of a file",
	"prepend":       "add stdin at the start of a file",
}

var opSummary = map[string]string{
	"create":        "create a new file; fails if it exists",
	"overwrite":     "replace a whole existing file",
	"remove":        "delete a file",
	"replace":       "replace matched text (exactly once by default)",
	"replace_range": "replace guarded lines A to B",
	"delete_range":  "delete guarded lines A to B",
	"insert_after":  "insert content after line N (0 = top)",
	"append":        "add content at the end of an existing file",
	"prepend":       "add content at the start of an existing file",
}

var opFields = map[string]helpOp{
	"create":        {Required: []string{"path", "content|content_file"}, Optional: []string{"mode"}},
	"overwrite":     {Required: []string{"path", "content|content_file"}, Optional: []string{"if_hash", "mode"}},
	"remove":        {Required: []string{"path"}, Optional: []string{"if_hash"}},
	"replace":       {Required: []string{"path", "old", "new"}, Optional: []string{"occurrence", "ws_tolerant", "if_hash"}},
	"replace_range": {Required: []string{"path", "lines", "range_hash|expect", "content|content_file"}, Optional: []string{"if_hash"}},
	"delete_range":  {Required: []string{"path", "lines", "range_hash|expect"}, Optional: []string{"if_hash"}},
	"insert_after":  {Required: []string{"path", "line", "content|content_file"}, Optional: []string{"range_hash|expect (required when line >= 1)", "if_hash"}},
	"append":        {Required: []string{"path", "content|content_file"}, Optional: []string{"if_hash"}},
	"prepend":       {Required: []string{"path", "content|content_file"}, Optional: []string{"if_hash"}},
}

var exitCodes = map[string]string{
	"0": "all ops applied, or a dry run succeeded",
	"1": "an op failed validation; nothing was written",
	"2": "bad invocation or invalid batch JSON or config",
	"3": "policy refusal (outside the root, denied path, symlink)",
	"4": "I/O, journal or lock failure; the batch was rolled back",
}

// runHelp implements `open-write help`: a compact self-description, built from the same tables
// the commands run from, so it cannot drift. It needs no workspace and writes nothing.
func runHelp(args []string, stdout io.Writer) int {
	if len(args) > 0 {
		return fail(stdout, result.InvalidField, "help takes no arguments")
	}
	var commands []helpCommand
	for name, usage := range commandUsage {
		commands = append(commands, helpCommand{name, usage, commandSummary[name]})
	}
	sort.Slice(commands, func(i, j int) bool { return commands[i].Name < commands[j].Name })
	var ops []helpOp
	for _, name := range batch.OpNames() {
		op := opFields[name]
		op.Op, op.Summary = name, opSummary[name]
		ops = append(ops, op)
	}
	result.Write(stdout, helpResult{OK: true, Version: Version, Commands: commands, Ops: ops, ExitCodes: exitCodes, Codes: result.Codes})
	return 0
}
