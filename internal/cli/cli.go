// Package cli is the command-line front end: argument handling and JSON output.
package cli

import (
	"flag"
	"fmt"
	"io"

	"github.com/spekGod/open-write/internal/result"
)

// Version is the open-write version. A release build stamps it with -ldflags -X.
var Version = "0.1.0-dev"

// Run executes one command and returns the process exit code. Every command writes one JSON line to stdout.
func Run(args []string, stdin io.Reader, stdout io.Writer, getwd func() (string, error)) int {
	if len(args) == 0 {
		return fail(stdout, result.InvalidField, "no command given; use apply, undo, redo, journal, hash, help, version or a shortcut such as create")
	}
	switch args[0] {
	case "version", "--version":
		fmt.Fprintf(stdout, "{\"ok\":true,\"version\":%q}\n", Version)
		return 0
	case "help":
		return runHelp(args[1:], stdout)
	case "apply":
		return runApply(args[1:], stdin, stdout, getwd)
	case "hash":
		return runHash(args[1:], stdout, getwd)
	case "undo":
		return runUndo(args[1:], stdout, getwd)
	case "redo":
		return runRedo(args[1:], stdout, getwd)
	case "journal":
		return runJournal(args[1:], stdout, getwd)
	case "mcp":
		return runMCP(args[1:], stdin, stdout, getwd)
	}
	if _, ok := shortcuts[args[0]]; ok {
		return runShortcut(args[0], args[1:], stdin, stdout, getwd)
	}
	return fail(stdout, result.InvalidField, fmt.Sprintf("unknown command %q", args[0]))
}

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parseIntermixed parses fs over args and returns the positional arguments, so flags may come
// before or after them. Everything after a "--" is positional, flag-like or not.
func parseIntermixed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		if consumed := args[:len(args)-len(rest)]; len(consumed) > 0 && consumed[len(consumed)-1] == "--" {
			return append(positional, rest...), nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

// fail writes a failure result for one error and returns its exit code.
func fail(w io.Writer, code result.Code, msg string) int {
	return failWith(w, "", []result.Error{{Code: code, Msg: msg}}, "")
}

// failWith writes a failure result for errs and returns its exit code.
func failWith(w io.Writer, root string, errs []result.Error, rollback string) int {
	return failRecovered(w, root, errs, rollback, nil)
}

// failRecovered is failWith for a command that healed interrupted batches before it failed.
func failRecovered(w io.Writer, root string, errs []result.Error, rollback string, recovered []string) int {
	exit := result.ExitCode(errs)
	result.Write(w, result.Failure{OK: false, Exit: exit, Root: root, Errors: errs, Rollback: rollback, Recovered: recovered})
	return exit
}
