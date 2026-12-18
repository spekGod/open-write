// Package batch parses and schema-validates the JSON batch an agent sends to apply.
package batch

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"

	"github.com/spekGod/open-write/internal/edit"
	"github.com/spekGod/open-write/internal/glob"
	"github.com/spekGod/open-write/internal/result"
)

// MaxInput is the largest batch accepted, in bytes (spec section 6).
const MaxInput = 33554432

// Op is one operation of a batch. Index is its zero-based position.
type Op struct {
	Index       int
	Op          string
	Path        string
	Content     *string
	ContentFile string
	Mode        *os.FileMode
	IfHash      string

	// Fields of the edit ops (replace, replace_range, delete_range, insert_after).
	Old, New   string
	Occurrence edit.Occurrence
	WSTolerant bool   // replace only: fall back to whitespace-tolerant matching (spec section 8)
	Word       bool   // replace only: match old only as a whole word
	Regex      bool   // replace only: old is a regular expression
	Glob       string // replace only: the files to edit, instead of Path
	Lines      [2]int
	Line       int
	Guard      edit.Guard // range_hash or expect, on the line ops
}

// opTraits says what each op accepts. It is the one place the op names are listed.
var opTraits = map[string]struct{ edit, content, mode, lines bool }{
	"create":        {content: true, mode: true},
	"overwrite":     {content: true, mode: true},
	"remove":        {},
	"replace":       {edit: true},
	"replace_range": {edit: true, content: true, lines: true},
	"delete_range":  {edit: true, lines: true},
	"insert_after":  {edit: true, content: true, lines: true},
	"append":        {edit: true, content: true},
	"prepend":       {edit: true, content: true},
}

// OpNames returns the names of every op, sorted.
func OpNames() []string {
	names := make([]string, 0, len(opTraits))
	for name := range opTraits {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// IsEdit reports whether the named op changes part of a file instead of the whole file.
func IsEdit(name string) bool { return opTraits[name].edit }

// TakesContent reports whether the named op carries content or content_file.
func TakesContent(name string) bool { return opTraits[name].content }

// Batch is a parsed batch.
type Batch struct {
	Root   string
	DryRun bool
	Ops    []Op
}

func fail(code result.Code, msg string) []result.Error {
	return []result.Error{{Code: code, Msg: msg}}
}

// Parse reads and validates a batch.
func Parse(r io.Reader) (Batch, []result.Error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxInput+1))
	if err != nil {
		return Batch{}, fail(result.IOError, err.Error())
	}
	if len(data) > MaxInput {
		return Batch{}, fail(result.TooLarge, "batch input exceeds 32 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var top map[string]json.RawMessage
	if err := dec.Decode(&top); err != nil {
		return Batch{}, fail(result.InvalidJSON, err.Error())
	}
	if _, err := dec.Token(); err != io.EOF {
		return Batch{}, fail(result.InvalidJSON, "unexpected data after the batch")
	}
	for key := range top {
		if key != "root" && key != "dry_run" && key != "ops" {
			return Batch{}, fail(result.InvalidField, "unknown field "+strconv.Quote(key))
		}
	}
	var b Batch
	if raw, ok := top["root"]; ok && (string(raw) == "null" || json.Unmarshal(raw, &b.Root) != nil) {
		return Batch{}, fail(result.InvalidField, "root must be a string")
	}
	if raw, ok := top["dry_run"]; ok && (string(raw) == "null" || json.Unmarshal(raw, &b.DryRun) != nil) {
		return Batch{}, fail(result.InvalidField, "dry_run must be true or false")
	}
	var rawOps []map[string]json.RawMessage
	if raw, ok := top["ops"]; ok && (string(raw) == "null" || json.Unmarshal(raw, &rawOps) != nil) {
		return Batch{}, fail(result.InvalidField, "ops must be an array of objects")
	}
	if len(rawOps) == 0 {
		return Batch{}, fail(result.InvalidField, "ops must be a non-empty array")
	}
	var errs []result.Error
	for i, fields := range rawOps {
		op, opErrs := parseOp(i, fields)
		errs = append(errs, opErrs...)
		b.Ops = append(b.Ops, op)
	}
	if len(errs) > 0 {
		return Batch{}, errs
	}
	return b, nil
}

var (
	modeRe = regexp.MustCompile(`^0?[0-7]{3}$`)
	hashRe = regexp.MustCompile(`^[0-9a-f]{12}$`)
)

func parseOp(i int, fields map[string]json.RawMessage) (Op, []result.Error) {
	op := Op{Index: i}
	idx := i
	var errs []result.Error
	add := func(code result.Code, msg string) {
		errs = append(errs, result.Error{Op: &idx, Path: op.Path, Code: code, Msg: msg})
	}
	// str decodes a string field; a non-string (including null) is invalid_field.
	str := func(key string) (s string, ok bool) {
		raw, present := fields[key]
		if !present {
			return "", true
		}
		if string(raw) == "null" || json.Unmarshal(raw, &s) != nil {
			add(result.InvalidField, key+" must be a string")
			return "", false
		}
		return s, true
	}

	op.Path, _ = str("path")
	var opOK bool
	if op.Op, opOK = str("op"); !opOK {
		return op, errs
	}
	if op.Op == "" {
		add(result.MissingField, "op is required")
		return op, errs
	}
	if _, known := opTraits[op.Op]; !known {
		add(result.UnknownOp, "unknown op "+strconv.Quote(op.Op))
		return op, errs
	}
	for key := range fields {
		switch key {
		case "op", "path", "content", "content_file", "mode", "if_hash":
		case "old", "new", "occurrence", "ws_tolerant", "word", "regex", "glob", "lines", "line", "range_hash", "expect":
			if !fieldOps[key][op.Op] {
				add(result.InvalidField, key+" is not valid on "+op.Op)
			}
		default:
			add(result.InvalidField, "unknown field "+strconv.Quote(key))
		}
	}
	if _, ok := fields["path"]; !ok && !(op.Op == "replace" && fields["glob"] != nil) {
		add(result.MissingField, "path is required")
	}

	ifHash := func() {
		if h, ok := str("if_hash"); ok && fields["if_hash"] != nil {
			switch {
			case op.Op == "create":
				add(result.InvalidField, "if_hash cannot be used with create")
			case !hashRe.MatchString(h):
				add(result.InvalidField, "if_hash must be 12 lowercase hex characters")
			default:
				op.IfHash = h
			}
		}
	}
	if op.Op == "replace" {
		parseReplace(&op, fields, str, add)
	} else {
		parseContent(&op, fields, str, add)
		if opTraits[op.Op].lines {
			parseLineOp(&op, fields, str, add)
		}
	}
	ifHash()
	return op, errs
}

// parseContent reads content or content_file, and mode, for every op except replace.
func parseContent(op *Op, fields map[string]json.RawMessage, str func(string) (string, bool), add func(result.Code, string)) {
	_, hasContent := fields["content"]
	_, hasFile := fields["content_file"]
	_, hasMode := fields["mode"]
	if !TakesContent(op.Op) {
		if hasContent || hasFile || hasMode {
			add(result.InvalidField, op.Op+" takes no content, content_file or mode")
		}
		return
	}
	if c, ok := str("content"); ok && hasContent {
		op.Content = &c
	}
	op.ContentFile, _ = str("content_file")
	switch {
	case hasContent && hasFile:
		add(result.InvalidField, "give content or content_file, not both")
	case !hasContent && !hasFile:
		add(result.MissingField, "content or content_file is required")
	}
	if !hasMode {
		return
	}
	if !opTraits[op.Op].mode {
		add(result.InvalidField, op.Op+" takes no mode")
	} else if m, ok := str("mode"); ok && fields["mode"] != nil {
		if !modeRe.MatchString(m) {
			add(result.InvalidField, "mode must be 3 or 4 octal digits up to 0777")
		} else {
			n, _ := strconv.ParseUint(m, 8, 32)
			mode := os.FileMode(n)
			op.Mode = &mode
		}
	}
}

// fieldOps lists, for each edit-only field, the ops that accept it.
var fieldOps = map[string]map[string]bool{
	"old":         {"replace": true},
	"new":         {"replace": true},
	"occurrence":  {"replace": true},
	"ws_tolerant": {"replace": true},
	"word":        {"replace": true},
	"regex":       {"replace": true},
	"glob":        {"replace": true},
	"lines":       {"replace_range": true, "delete_range": true},
	"line":        {"insert_after": true},
	"range_hash":  {"replace_range": true, "delete_range": true, "insert_after": true},
	"expect":      {"replace_range": true, "delete_range": true, "insert_after": true},
}

// parseLineOp reads lines or line, and the range_hash/expect guard, of the line ops.
func parseLineOp(op *Op, fields map[string]json.RawMessage, str func(string) (string, bool), add func(result.Code, string)) {
	lineOK := true // false when an insert_after has no usable line
	if op.Op == "insert_after" {
		raw, present := fields["line"]
		switch {
		case !present:
			add(result.MissingField, "line is required")
			lineOK = false
		case json.Unmarshal(raw, &op.Line) != nil || op.Line < 0 || !digits.Match(raw):
			add(result.InvalidField, "line must be an integer of 0 or more")
			lineOK = false
		}
	} else {
		raw, present := fields["lines"]
		var pair []int
		switch {
		case !present:
			add(result.MissingField, "lines is required")
		case json.Unmarshal(raw, &pair) != nil || len(pair) != 2 || pair[0] < 1 || pair[1] < pair[0]:
			add(result.InvalidField, "lines must be [first, last] with 1 <= first <= last")
		default:
			op.Lines = [2]int{pair[0], pair[1]}
		}
	}

	_, hasHash := fields["range_hash"]
	_, hasExpect := fields["expect"]
	if hasHash {
		if h, ok := str("range_hash"); ok {
			if hashRe.MatchString(h) {
				op.Guard.RangeHash = h
			} else {
				add(result.InvalidField, "range_hash must be 12 lowercase hex characters")
			}
		}
	}
	if hasExpect {
		if e, ok := str("expect"); ok {
			op.Guard.Expect, op.Guard.HasExpect = e, true
		}
	}
	if !lineOK {
		return
	}
	needsGuard := op.Op != "insert_after" || op.Line >= 1
	switch {
	case hasHash && hasExpect:
		add(result.InvalidField, "give range_hash or expect, not both")
	case !hasHash && !hasExpect && needsGuard:
		add(result.MissingField, "range_hash or expect is required")
	case (hasHash || hasExpect) && !needsGuard:
		add(result.InvalidField, "insert_after at line 0 takes no guard")
	}
}

// parseReplace reads the fields of a replace op: old (non-empty) and new (may be empty).
func parseReplace(op *Op, fields map[string]json.RawMessage, str func(string) (string, bool), add func(result.Code, string)) {
	for _, key := range []string{"content", "content_file", "mode"} {
		if _, present := fields[key]; present {
			add(result.InvalidField, "replace takes no "+key)
		}
	}
	if _, present := fields["old"]; !present {
		add(result.MissingField, "old is required")
	} else if old, ok := str("old"); ok {
		if old == "" {
			add(result.InvalidField, "old must not be empty")
		}
		op.Old = old
	}
	if _, present := fields["new"]; !present {
		add(result.MissingField, "new is required")
	} else if nw, ok := str("new"); ok {
		op.New = nw
	}
	if raw, present := fields["ws_tolerant"]; present {
		if string(raw) == "null" || json.Unmarshal(raw, &op.WSTolerant) != nil {
			add(result.InvalidField, "ws_tolerant must be true or false")
		}
	}
	for _, f := range []struct {
		key string
		to  *bool
	}{{"word", &op.Word}, {"regex", &op.Regex}} {
		if raw, present := fields[f.key]; present && (string(raw) == "null" || json.Unmarshal(raw, f.to) != nil) {
			add(result.InvalidField, f.key+" must be true or false")
		}
	}
	if op.Regex && op.Old != "" {
		if _, err := regexp.Compile(op.Old); err != nil {
			add(result.InvalidField, "old is not a valid regex: "+err.Error())
		}
	}
	if (op.Word || op.Regex) && op.WSTolerant {
		add(result.InvalidField, "ws_tolerant cannot be combined with word or regex")
	}
	parseGlob(op, fields, str, add)
	if raw, present := fields["occurrence"]; present {
		if occ, ok := parseOccurrence(raw); ok {
			op.Occurrence = occ
		} else {
			add(result.InvalidField, `occurrence must be "only", "all" or a positive integer`)
		}
		if op.WSTolerant && op.Occurrence.Kind != edit.OccOnly {
			add(result.InvalidField, `ws_tolerant needs the default occurrence "only": a tolerant match must be unique`)
		}
	}
}

// parseGlob reads glob, which replaces path, and makes the occurrence default to every match.
func parseGlob(op *Op, fields map[string]json.RawMessage, str func(string) (string, bool), add func(result.Code, string)) {
	if _, present := fields["glob"]; !present {
		return
	}
	if _, hasPath := fields["path"]; hasPath {
		add(result.InvalidField, "give path or glob, not both")
	}
	g, ok := str("glob")
	switch {
	case !ok:
	case g == "":
		add(result.InvalidField, "glob must not be empty")
	case !glob.Valid(g):
		add(result.InvalidField, "glob is not a valid pattern")
	default:
		op.Glob = g
		op.Occurrence = edit.Occurrence{Kind: edit.OccAll}
	}
	if op.WSTolerant {
		add(result.InvalidField, "ws_tolerant cannot be combined with glob")
	}
}

var (
	positiveInt = regexp.MustCompile(`^[1-9][0-9]*$`)
	digits      = regexp.MustCompile(`^[0-9]+$`)
)

// parseOccurrence reads "only", "all" or a positive integer.
func parseOccurrence(raw json.RawMessage) (edit.Occurrence, bool) {
	var word string
	if json.Unmarshal(raw, &word) == nil {
		switch word {
		case "only":
			return edit.Occurrence{Kind: edit.OccOnly}, true
		case "all":
			return edit.Occurrence{Kind: edit.OccAll}, true
		}
		return edit.Occurrence{}, false
	}
	if positiveInt.Match(raw) {
		n, err := strconv.Atoi(string(raw))
		return edit.Occurrence{Kind: edit.OccNth, N: n}, err == nil
	}
	return edit.Occurrence{}, false
}
