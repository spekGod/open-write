// Package result holds the stable error codes, exit codes and JSON output of open-write.
package result

import (
	"encoding/json"
	"io"
)

// Code is a stable, machine-readable error code (spec section 9.4).
type Code string

const (
	InvalidJSON      Code = "invalid_json"
	UnknownOp        Code = "unknown_op"
	MissingField     Code = "missing_field"
	InvalidField     Code = "invalid_field"
	OutsideRoot      Code = "outside_root"
	DeniedPath       Code = "denied_path"
	Symlink          Code = "symlink"
	NotFound         Code = "not_found"
	AlreadyExists    Code = "already_exists"
	NotAFile         Code = "not_a_file"
	NoMatch          Code = "no_match"
	AmbiguousMatch   Code = "ambiguous_match"
	StaleFile        Code = "stale_file"
	StaleRange       Code = "stale_range"
	RangeOutOfBounds Code = "range_out_of_bounds"
	OverlappingOps   Code = "overlapping_ops"
	BinaryFile       Code = "binary_file"
	TooLarge         Code = "too_large"
	ModifiedSince    Code = "modified_since"
	AlreadyReverted  Code = "already_reverted"
	NotRestorable    Code = "not_restorable"
	JournalNotFound  Code = "journal_not_found"
	IOError          Code = "io_error"
	JournalError     Code = "journal_error"
	Locked           Code = "locked"
	RollbackFailed   Code = "rollback_failed"
)

// Codes lists every code, in the order they are declared.
var Codes = []Code{
	InvalidJSON,
	UnknownOp,
	MissingField,
	InvalidField,
	OutsideRoot,
	DeniedPath,
	Symlink,
	NotFound,
	AlreadyExists,
	NotAFile,
	NoMatch,
	AmbiguousMatch,
	StaleFile,
	StaleRange,
	RangeOutOfBounds,
	OverlappingOps,
	BinaryFile,
	TooLarge,
	ModifiedSince,
	AlreadyReverted,
	NotRestorable,
	JournalNotFound,
	IOError,
	JournalError,
	Locked,
	RollbackFailed,
}

// Class returns the exit-code class of c: 1 op validation, 2 invalid input,
// 3 policy refusal, 4 I/O failure.
func (c Code) Class() int {
	switch c {
	case InvalidJSON, UnknownOp, MissingField, InvalidField:
		return 2
	case OutsideRoot, DeniedPath, Symlink:
		return 3
	case IOError, JournalError, Locked, RollbackFailed:
		return 4
	}
	return 1
}

// Error is one failure in a result.
type Error struct {
	Op          *int   `json:"op,omitempty"`
	Path        string `json:"path,omitempty"`
	Code        Code   `json:"code"`
	Msg         string `json:"msg"`
	CurrentHash string `json:"current_hash,omitempty"`
	// CurrentLines is the start of the file's current content on a stale failure.
	CurrentLines []string `json:"current_lines,omitempty"`
	// Matches lists the places old was found, on ambiguous_match: at most 20.
	// MatchesTotal is how many there were, set only when the list was cut.
	Matches      []Match `json:"matches,omitempty"`
	MatchesTotal int     `json:"matches_total,omitempty"`
	// Candidates lists the nearest lines to old, on no_match.
	Candidates []Candidate `json:"candidates,omitempty"`
}

// JournalErr wraps err as a journal_error.
func JournalErr(err error) Error { return Error{Code: JournalError, Msg: err.Error()} }

// Match is one place old was found: its 1-based line and that line with one line of context each side.
type Match struct {
	Line int    `json:"line"`
	Ctx  string `json:"ctx"`
}

// Candidate is a file line that nearly matches old.
type Candidate struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// File reports one applied op (spec section 9.1). Hash is nil when the file
// no longer exists; Added and Removed are line counts.
type File struct {
	Path    string  `json:"path"`
	Op      string  `json:"op"`
	Hash    *string `json:"hash"`
	Added   int     `json:"added"`
	Removed int     `json:"removed"`
	// Fuzzy is set when a replace matched only after whitespace was ignored (ws_tolerant); Lines
	// then gives the lines it really matched.
	Fuzzy        bool    `json:"fuzzy,omitempty"`
	MatchedLines *[2]int `json:"matched_lines,omitempty"`
	// Diff is a unified diff of the path's net change, set only on a dry run.
	Diff string `json:"diff,omitempty"`
}

// Success is the result of a command whose ops all applied (spec section 9.1).
// ID is nil for a dry-run, and for a batch that changes nothing.
type Success struct {
	OK     bool    `json:"ok"`
	ID     *string `json:"id"`
	Root   string  `json:"root"`
	DryRun bool    `json:"dry_run"`
	// Recovered lists the interrupted batches this run rolled back before starting.
	Recovered []string `json:"recovered,omitempty"`
	// Reverts is the id of the entry an undo or redo reverted.
	Reverts string `json:"reverts,omitempty"`
	// Warnings lists problems that did not stop the command, such as old journal entries that
	// could not be pruned.
	Warnings []string `json:"warnings,omitempty"`
	Files    []File   `json:"files"`
}

// Failure is the result of a command that did not succeed (spec section 9.2).
// Root is set whenever the root was resolved; Rollback is "clean" or "failed"
// only when writing had begun.
type Failure struct {
	OK       bool    `json:"ok"`
	Exit     int     `json:"exit"`
	Root     string  `json:"root,omitempty"`
	Errors   []Error `json:"errors"`
	Rollback string  `json:"rollback,omitempty"`
	// Recovered lists the interrupted batches rolled back before the command failed.
	Recovered []string `json:"recovered,omitempty"`
}

// Write encodes v as one compact JSON line ending in a newline.
func Write(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// ExitCode returns the process exit code for errs: 0 when empty, otherwise
// 4 if any class 4, else the first of 2, 3, 1 present.
func ExitCode(errs []Error) int {
	if len(errs) == 0 {
		return 0
	}
	seen := map[int]bool{}
	for _, e := range errs {
		seen[e.Code.Class()] = true
	}
	for _, class := range []int{4, 2, 3} {
		if seen[class] {
			return class
		}
	}
	return 1
}
