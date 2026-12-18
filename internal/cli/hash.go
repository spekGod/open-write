package cli

import (
	"errors"
	"flag"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/spekGod/open-write/internal/hash"
	"github.com/spekGod/open-write/internal/result"
	"github.com/spekGod/open-write/internal/text"
)

type hashFile struct {
	Path      string `json:"path"`
	Hash      string `json:"hash"`
	Lines     int    `json:"lines"`
	Range     []int  `json:"range,omitempty"`
	RangeHash string `json:"range_hash,omitempty"`
}

type hashResult struct {
	OK     bool           `json:"ok"`
	Exit   int            `json:"exit,omitempty"`
	Root   string         `json:"root"`
	Files  []hashFile     `json:"files"`
	Errors []result.Error `json:"errors,omitempty"`
}

// runHash implements `open-write hash PATH... [--lines A-B] [--full] [--root P]`.
func runHash(args []string, stdout io.Writer, getwd func() (string, error)) int {
	fs := newFlagSet("hash")
	rootFlag := fs.String("root", "", "")
	lines := fs.String("lines", "", "")
	full := fs.Bool("full", false, "")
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
	if len(paths) == 0 {
		return fail(stdout, result.InvalidField, "hash needs at least one path")
	}
	linesGiven := false
	fs.Visit(func(f *flag.Flag) { linesGiven = linesGiven || f.Name == "lines" })
	var a, z int
	if linesGiven {
		var ok bool
		if a, z, ok = parseRange(*lines); !ok {
			return fail(stdout, result.InvalidField, "--lines must be A-B with 1 <= A <= B")
		}
	}

	jail, jerr := openJail(*rootFlag, "", getwd)
	if jerr != nil {
		return failWith(stdout, "", []result.Error{*jerr}, "")
	}
	root := jail.Root

	res := hashResult{OK: true, Root: root, Files: []hashFile{}}
	for _, p := range paths {
		path, e := jail.Resolve(p)
		if e != nil {
			res.Errors = append(res.Errors, *e)
			continue
		}
		data, code, msg := readFile(path.Abs)
		if code != "" {
			res.Errors = append(res.Errors, result.Error{Path: p, Code: code, Msg: msg})
			continue
		}
		f := hashFile{Path: path.Rel, Hash: hash.Display(data, *full), Lines: len(text.SplitLines(data))}
		if linesGiven {
			sel, err := hash.Range(data, a, z)
			if err != nil {
				res.Errors = append(res.Errors, result.Error{Path: p, Code: result.RangeOutOfBounds, Msg: err.Error()})
				continue
			}
			f.Range, f.RangeHash = []int{a, z}, hash.Display(sel, *full)
		}
		res.Files = append(res.Files, f)
	}
	if len(res.Errors) > 0 {
		res.OK, res.Exit = false, result.ExitCode(res.Errors)
		result.Write(stdout, res)
		return res.Exit
	}
	result.Write(stdout, res)
	return 0
}

// readFile reads a regular file; a non-empty code means failure.
func readFile(abs string) ([]byte, result.Code, string) {
	info, err := os.Lstat(abs)
	switch {
	case os.IsNotExist(err):
		return nil, result.NotFound, "file does not exist"
	case errors.Is(err, syscall.ENOTDIR):
		return nil, result.NotAFile, "a parent of this path is a file"
	case err != nil:
		return nil, result.IOError, err.Error()
	case !info.Mode().IsRegular():
		return nil, result.NotAFile, "path is not a regular file"
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, result.IOError, err.Error()
	}
	return data, "", ""
}

// parseRange parses "A-B" with 1 <= A <= B.
func parseRange(s string) (a, z int, ok bool) {
	left, right, found := strings.Cut(s, "-")
	if !found {
		return 0, 0, false
	}
	if !plainNumber(left) || !plainNumber(right) {
		return 0, 0, false
	}
	a, errA := strconv.Atoi(left)
	z, errZ := strconv.Atoi(right)
	if errA != nil || errZ != nil || a < 1 || a > z {
		return 0, 0, false
	}
	return a, z, true
}

// plainNumber reports whether s is one or more ASCII digits: no sign, space or prefix.
func plainNumber(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
