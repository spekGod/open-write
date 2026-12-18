package cli

import (
	"io"

	"github.com/spekGod/open-write/internal/mcp"
	"github.com/spekGod/open-write/internal/result"
)

// runMCP implements `open-write mcp [--root DIR]`: it serves the commands as MCP tools on stdin and
// stdout until stdin closes. Protocol traffic owns stdout, so a failure to start is the only JSON
// result line this command prints.
func runMCP(args []string, stdin io.Reader, stdout io.Writer, getwd func() (string, error)) int {
	fs := newFlagSet("mcp")
	root := fs.String("root", "", "")
	if err := fs.Parse(args); err != nil {
		return fail(stdout, result.InvalidField, err.Error())
	}
	if fs.NArg() > 0 {
		return fail(stdout, result.InvalidField, "mcp takes no arguments besides --root")
	}
	run := func(cmdArgs []string, in io.Reader, out io.Writer) int {
		if *root != "" && cmdArgs[0] != "help" {
			cmdArgs = append(cmdArgs, "--root", *root)
		}
		return Run(cmdArgs, in, out, getwd)
	}
	if err := mcp.Serve(stdin, stdout, Version, run); err != nil {
		return fail(stdout, result.IOError, err.Error())
	}
	return 0
}
