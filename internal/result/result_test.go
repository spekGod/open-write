package result

import (
	"bytes"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestWriteIsOneCompactLine(t *testing.T) {
	var b bytes.Buffer
	if err := Write(&b, Failure{OK: false, Exit: 1, Errors: []Error{{Code: NotFound, Msg: "a<b"}}}); err != nil {
		t.Fatal(err)
	}
	want := `{"ok":false,"exit":1,"errors":[{"code":"not_found","msg":"a<b"}]}` + "\n"
	if b.String() != want {
		t.Fatalf("got %q", b.String())
	}
}

// Shape from spec section 9.1: id is null on dry-run, hash is null for a removed file.
func TestWriteSuccessWithNulls(t *testing.T) {
	var b bytes.Buffer
	s := Success{OK: true, Root: "/r", Files: []File{{Path: "a.txt", Op: "remove", Removed: 2}}}
	if err := Write(&b, s); err != nil {
		t.Fatal(err)
	}
	want := `{"ok":true,"id":null,"root":"/r","dry_run":false,"files":[{"path":"a.txt","op":"remove","hash":null,"added":0,"removed":2}]}` + "\n"
	if b.String() != want {
		t.Fatalf("got %q", b.String())
	}
}

// Precedence: spec section 9.3 (2, then 3, then 1), plus the user-approved
// rule that class 4 outranks all others.
func TestExitCodePrecedence(t *testing.T) {
	cases := []struct {
		codes []Code
		want  int
	}{
		{nil, 0},
		{[]Code{NotFound}, 1},
		{[]Code{NotFound, DeniedPath}, 3},
		{[]Code{DeniedPath, InvalidField, NotFound}, 2},
		{[]Code{IOError}, 4},
		{[]Code{Symlink, RollbackFailed}, 4},
	}
	for _, c := range cases {
		var errs []Error
		for _, code := range c.codes {
			errs = append(errs, Error{Code: code})
		}
		if got := ExitCode(errs); got != c.want {
			t.Errorf("%v: got %d want %d", c.codes, got, c.want)
		}
	}
}

// Expected strings and classes come from spec section 9.4.
func TestEveryCodeHasClass(t *testing.T) {
	cases := []struct {
		code  Code
		str   string
		class int
	}{
		{InvalidJSON, "invalid_json", 2},
		{UnknownOp, "unknown_op", 2},
		{MissingField, "missing_field", 2},
		{InvalidField, "invalid_field", 2},
		{OutsideRoot, "outside_root", 3},
		{DeniedPath, "denied_path", 3},
		{Symlink, "symlink", 3},
		{NotFound, "not_found", 1},
		{AlreadyExists, "already_exists", 1},
		{NotAFile, "not_a_file", 1},
		{NoMatch, "no_match", 1},
		{AmbiguousMatch, "ambiguous_match", 1},
		{StaleFile, "stale_file", 1},
		{StaleRange, "stale_range", 1},
		{RangeOutOfBounds, "range_out_of_bounds", 1},
		{OverlappingOps, "overlapping_ops", 1},
		{BinaryFile, "binary_file", 1},
		{TooLarge, "too_large", 1},
		{ModifiedSince, "modified_since", 1},
		{AlreadyReverted, "already_reverted", 1},
		{NotRestorable, "not_restorable", 1},
		{JournalNotFound, "journal_not_found", 1},
		{IOError, "io_error", 4},
		{JournalError, "journal_error", 4},
		{Locked, "locked", 4},
		{RollbackFailed, "rollback_failed", 4},
	}
	for _, c := range cases {
		if string(c.code) != c.str {
			t.Errorf("code %q: want string %q", c.code, c.str)
		}
		if got := c.code.Class(); got != c.class {
			t.Errorf("%s: class %d, want %d", c.code, got, c.class)
		}
	}
}

func TestErrorJSONCarriesMatchesAndCandidates(t *testing.T) {
	var buf bytes.Buffer
	idx := 1
	Write(&buf, Failure{Exit: 1, Errors: []Error{
		{Op: &idx, Path: "a.go", Code: AmbiguousMatch, Msg: "m", Matches: []Match{{Line: 12, Ctx: "func foo() {"}}},
		{Op: &idx, Path: "a.go", Code: NoMatch, Msg: "m", Candidates: []Candidate{{Line: 3, Text: "port: 8080"}}},
	}})
	got := buf.String()
	for _, want := range []string{`"matches":[{"line":12,"ctx":"func foo() {"}]`, `"candidates":[{"line":3,"text":"port: 8080"}]`} {
		if !strings.Contains(got, want) {
			t.Errorf("output %s lacks %s", got, want)
		}
	}
}

// The journal command's shapes (spec section 16, milestone 3).
func TestWriteJournalList(t *testing.T) {
	var b bytes.Buffer
	list := JournalList{OK: true, Root: "/r", Entries: []JournalSummary{
		{ID: "20261217T160502-0002", Kind: "undo", State: "applied", Created: "2026-12-17T16:05:02Z", Ops: 1, Files: 2, Reverts: "20261217T160501-0001"},
		{ID: "20261217T160501-0001", Kind: "apply", State: "reverted", Created: "2026-12-17T16:05:01Z", Ops: 1, Files: 2, RevertedBy: "20261217T160502-0002"},
	}}
	if err := Write(&b, list); err != nil {
		t.Fatal(err)
	}
	want := `{"ok":true,"root":"/r","entries":[` +
		`{"id":"20261217T160502-0002","kind":"undo","state":"applied","created":"2026-12-17T16:05:02Z","ops":1,"files":2,"reverts":"20261217T160501-0001"},` +
		`{"id":"20261217T160501-0001","kind":"apply","state":"reverted","created":"2026-12-17T16:05:01Z","ops":1,"files":2,"reverted_by":"20261217T160502-0002"}]}` + "\n"
	if b.String() != want {
		t.Fatalf("got  %q\nwant %q", b.String(), want)
	}
}

func TestWriteJournalShow(t *testing.T) {
	var b bytes.Buffer
	show := JournalShow{OK: true, Root: "/r", Entry: JournalDetail{
		ID: "20261217T160501-0001", Kind: "apply", State: "applied", Created: "2026-12-17T16:05:01Z", Ops: 2,
		Files: []JournalFile{
			{Path: "a.txt", Op: "overwrite", PrevHash: "aaaaaaaaaaaa", NewHash: "bbbbbbbbbbbb", Restorable: true},
			{Path: "n.txt", Op: "create", NewHash: "cccccccccccc", Restorable: true},
			{Path: "big.bin", Op: "overwrite", PrevHash: "dddddddddddd", NewHash: "eeeeeeeeeeee", Restorable: false},
		}}}
	if err := Write(&b, show); err != nil {
		t.Fatal(err)
	}
	want := `{"ok":true,"root":"/r","entry":{"id":"20261217T160501-0001","kind":"apply","state":"applied","created":"2026-12-17T16:05:01Z","ops":2,"files":[` +
		`{"path":"a.txt","op":"overwrite","prev_hash":"aaaaaaaaaaaa","new_hash":"bbbbbbbbbbbb","restorable":true},` +
		`{"path":"n.txt","op":"create","new_hash":"cccccccccccc","restorable":true},` +
		`{"path":"big.bin","op":"overwrite","prev_hash":"dddddddddddd","new_hash":"eeeeeeeeeeee","restorable":false}]}}` + "\n"
	if b.String() != want {
		t.Fatalf("got  %q\nwant %q", b.String(), want)
	}
}

func TestWriteEmptyJournalListIsAnEmptyArray(t *testing.T) {
	var b bytes.Buffer
	if err := Write(&b, JournalList{OK: true, Root: "/r", Entries: []JournalSummary{}}); err != nil {
		t.Fatal(err)
	}
	if want := `{"ok":true,"root":"/r","entries":[]}` + "\n"; b.String() != want {
		t.Fatalf("got %q", b.String())
	}
}

func TestWriteFuzzyFileReportsTheMatchedLines(t *testing.T) {
	var b bytes.Buffer
	h := "aaaaaaaaaaaa"
	s := Success{OK: true, Root: "/r", Files: []File{{Path: "a.go", Op: "replace", Hash: &h, Added: 2, Removed: 1, Fuzzy: true, MatchedLines: &[2]int{3, 4}}}}
	if err := Write(&b, s); err != nil {
		t.Fatal(err)
	}
	want := `{"ok":true,"id":null,"root":"/r","dry_run":false,"files":[{"path":"a.go","op":"replace","hash":"aaaaaaaaaaaa","added":2,"removed":1,"fuzzy":true,"matched_lines":[3,4]}]}` + "\n"
	if b.String() != want {
		t.Fatalf("got %q", b.String())
	}
}

// Codes lists every code constant, so help can print the full set without drifting from it.
func TestCodesListsEveryCodeConstant(t *testing.T) {
	src, err := os.ReadFile("result.go")
	if err != nil {
		t.Fatal(err)
	}
	var declared []string
	for _, m := range regexp.MustCompile(`(?m)^\t\w+\s+Code = "(\w+)"$`).FindAllStringSubmatch(string(src), -1) {
		declared = append(declared, m[1])
	}
	var listed []string
	for _, c := range Codes {
		listed = append(listed, string(c))
	}
	sort.Strings(declared)
	sort.Strings(listed)
	if len(declared) < 20 || !reflect.DeepEqual(declared, listed) {
		t.Errorf("Codes = %v\nconstants = %v", listed, declared)
	}
}
