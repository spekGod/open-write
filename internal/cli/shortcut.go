package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"

	"github.com/spekGod/open-write/internal/batch"
	"github.com/spekGod/open-write/internal/result"
)

// payload says what a shortcut reads from stdin.
type payload int

const (
	noPayload   payload = iota
	rawPayload          // the bytes become the op's content
	jsonPayload         // a JSON object holding the op's other fields
)

// shortcut is a one-op command: it builds a one-op batch and runs it through apply's pipeline.
type shortcut struct {
	op    string
	stdin payload
	flags []string // flags beyond --root and --dry-run
}

var shortcuts = map[string]shortcut{
	"create":        {"create", rawPayload, nil},
	"overwrite":     {"overwrite", rawPayload, []string{"if-hash"}},
	"remove":        {"remove", noPayload, []string{"if-hash"}},
	"replace":       {"replace", jsonPayload, []string{"if-hash"}},
	"insert":        {"insert_after", jsonPayload, []string{"if-hash"}},
	"delete-lines":  {"delete_range", noPayload, []string{"if-hash", "lines", "range-hash"}},
	"replace-lines": {"replace_range", rawPayload, []string{"if-hash", "lines", "range-hash"}},
	"append":        {"append", rawPayload, []string{"if-hash"}},
	"prepend":       {"prepend", rawPayload, []string{"if-hash"}},
}

// runShortcut implements `open-write NAME PATH [flags] < payload`. Only the path is ever in argv.
func runShortcut(name string, args []string, stdin io.Reader, stdout io.Writer, getwd func() (string, error)) int {
	sc := shortcuts[name]
	fs := newFlagSet(name)
	rootFlag := fs.String("root", "", "")
	dry := fs.Bool("dry-run", false, "")
	vals := map[string]*string{}
	for _, f := range sc.flags {
		vals[f] = fs.String(f, "", "")
	}
	var paths []string
	for rest := args; ; {
		if err := fs.Parse(rest); err != nil {
			return fail(stdout, result.InvalidField, err.Error())
		}
		if rest = fs.Args(); len(rest) == 0 {
			break
		}
		paths, rest = append(paths, rest[0]), rest[1:]
	}
	if len(paths) != 1 {
		return fail(stdout, result.InvalidField, name+" takes exactly one path")
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })

	fields := map[string]json.RawMessage{}
	var in []byte
	if sc.stdin != noPayload {
		var e *result.Error
		if in, e = readStdin(stdin); e != nil {
			return failWith(stdout, "", []result.Error{*e}, "")
		}
	}
	switch sc.stdin {
	case jsonPayload:
		if err := json.Unmarshal(in, &fields); err != nil || fields == nil {
			return fail(stdout, result.InvalidJSON, "stdin must be a JSON object of op fields")
		}
		if _, ok := fields["op"]; ok {
			return fail(stdout, result.InvalidField, "op comes from the command, not stdin")
		}
		if _, ok := fields["path"]; ok {
			return fail(stdout, result.InvalidField, "path comes from the command line, not stdin")
		}
	case rawPayload:
		// Content must reach the op byte for byte, and JSON would turn invalid UTF-8 into U+FFFD, so
		// the batch is parsed with an empty content and the real bytes are set on the op afterwards.
		fields["content"] = mustJSON("")
	}
	fields["op"], fields["path"] = mustJSON(sc.op), mustJSON(paths[0])
	for flagName, key := range map[string]string{"if-hash": "if_hash", "range-hash": "range_hash"} {
		if !given[flagName] {
			continue
		}
		if _, dup := fields[key]; dup {
			return fail(stdout, result.InvalidField, key+" is given twice")
		}
		fields[key] = mustJSON(*vals[flagName])
	}
	if given["lines"] {
		a, z, ok := parseRange(*vals["lines"])
		if !ok {
			return fail(stdout, result.InvalidField, "--lines must be A-B with 1 <= A <= B")
		}
		fields["lines"] = mustJSON([]int{a, z})
	}

	body, _ := json.Marshal(map[string]any{"ops": []map[string]json.RawMessage{fields}})
	b, errs := batch.Parse(bytes.NewReader(body))
	if len(errs) > 0 {
		return failWith(stdout, "", errs, "")
	}
	if sc.stdin == rawPayload {
		s := string(in)
		b.Ops[0].Content = &s
	}
	return runBatch(b, *rootFlag, *dry, stdout, getwd)
}

// readStdin reads at most one batch's worth of input.
func readStdin(r io.Reader) ([]byte, *result.Error) {
	data, err := io.ReadAll(io.LimitReader(r, batch.MaxInput+1))
	if err != nil {
		return nil, &result.Error{Code: result.IOError, Msg: err.Error()}
	}
	if len(data) > batch.MaxInput {
		return nil, &result.Error{Code: result.TooLarge, Msg: "input exceeds 32 MiB"}
	}
	return data, nil
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
