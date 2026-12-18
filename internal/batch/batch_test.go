package batch

import (
	"github.com/spekGod/open-write/internal/edit"
	"os"
	"strings"
	"testing"

	"github.com/spekGod/open-write/internal/result"
)

// Spec 7 example, restricted to the ops available in milestone 1.
func TestParseValidBatch(t *testing.T) {
	in := `{
	  "root": ".",
	  "ops": [
	    {"op": "create", "path": "src/new.go", "content": "package src\n", "mode": "0755"},
	    {"op": "overwrite", "path": "a.txt", "content_file": "b.txt", "if_hash": "5891b5b522d5"},
	    {"op": "remove", "path": "tmp/scratch.txt"}
	  ]
	}`
	b, errs := Parse(strings.NewReader(in))
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	if b.Root != "." || b.DryRun || len(b.Ops) != 3 {
		t.Fatalf("batch = %+v", b)
	}
	c := b.Ops[0]
	if c.Index != 0 || c.Op != "create" || c.Path != "src/new.go" || c.Content == nil || *c.Content != "package src\n" {
		t.Errorf("op 0 = %+v", c)
	}
	if c.Mode == nil || *c.Mode != os.FileMode(0o755) {
		t.Errorf("op 0 mode = %v", c.Mode)
	}
	o := b.Ops[1]
	if o.Content != nil || o.ContentFile != "b.txt" || o.IfHash != "5891b5b522d5" {
		t.Errorf("op 1 = %+v", o)
	}
	if r := b.Ops[2]; r.Index != 2 || r.Op != "remove" || r.Path != "tmp/scratch.txt" {
		t.Errorf("op 2 = %+v", r)
	}
}

// codesOf parses in and returns the error codes, in order.
func codesOf(in string) []result.Code {
	_, errs := Parse(strings.NewReader(in))
	var codes []result.Code
	for _, e := range errs {
		codes = append(codes, e.Code)
	}
	return codes
}

func expectOne(t *testing.T, in string, want result.Code) {
	t.Helper()
	got := codesOf(in)
	if len(got) != 1 || got[0] != want {
		t.Errorf("Parse(%s) codes = %v, want [%s]", in, got, want)
	}
}

// Spec 9.4 / plan Task 6: top-level failures.
func TestParseTopLevelFailures(t *testing.T) {
	const op = `{"op":"remove","path":"a"}`
	expectOne(t, `not json`, result.InvalidJSON)
	expectOne(t, `{"ops":[`+op+`]} {"ops":[`+op+`]}`, result.InvalidJSON) // user decision: trailing data rejected
	expectOne(t, `{"ops":[`+op+`]} junk`, result.InvalidJSON)
	expectOne(t, `{"ops":[]}`, result.InvalidField)
	expectOne(t, `{}`, result.InvalidField)
	expectOne(t, `{"ops":[`+op+`],"colour":1}`, result.InvalidField)
}

// Plan Task 6: every failing op is reported with its index; ops from later milestones are unknown_op.
func TestParseCollectsAllOpErrors(t *testing.T) {
	in := `{"ops":[{"op":"create","path":"a"},{"op":"move","path":"b"},{"op":"remove"}]}`
	_, errs := Parse(strings.NewReader(in))
	want := []result.Code{result.MissingField, result.UnknownOp, result.MissingField}
	if len(errs) != len(want) {
		t.Fatalf("errs = %+v, want codes %v", errs, want)
	}
	for i, e := range errs {
		if e.Code != want[i] || e.Op == nil || *e.Op != i {
			t.Errorf("errs[%d] = %+v, want code %s with op %d", i, e, want[i], i)
		}
	}
	if errs[0].Path != "a" {
		t.Errorf("error should carry the op's path, got %q", errs[0].Path)
	}
}

// Plan Task 6 field rules: each input is one op that must fail with exactly one error.
func TestParseRejectsInvalidOps(t *testing.T) {
	cases := []struct {
		name string
		op   string
		want result.Code
	}{
		{"content and content_file", `{"op":"create","path":"a","content":"x","content_file":"b"}`, result.InvalidField},
		{"remove with content", `{"op":"remove","path":"a","content":"x"}`, result.InvalidField},
		{"remove with content_file", `{"op":"remove","path":"a","content_file":"b"}`, result.InvalidField},
		{"remove with mode", `{"op":"remove","path":"a","mode":"0644"}`, result.InvalidField},
		{"mode not octal", `{"op":"create","path":"a","content":"","mode":"999"}`, result.InvalidField},
		{"mode beyond permission bits", `{"op":"create","path":"a","content":"","mode":"1755"}`, result.InvalidField},
		{"mode too short", `{"op":"create","path":"a","content":"","mode":"64"}`, result.InvalidField},
		{"mode as number", `{"op":"create","path":"a","content":"","mode":755}`, result.InvalidField},
		{"if_hash on create", `{"op":"create","path":"a","content":"","if_hash":"5891b5b522d5"}`, result.InvalidField},
		{"if_hash uppercase", `{"op":"remove","path":"a","if_hash":"5891B5B522D5"}`, result.InvalidField},
		{"if_hash wrong length", `{"op":"remove","path":"a","if_hash":"5891b5b522d"}`, result.InvalidField},
		{"unknown op key", `{"op":"remove","path":"a","colour":"red"}`, result.InvalidField},
		{"op not a string", `{"op":5,"path":"a"}`, result.InvalidField},
		{"path not a string", `{"op":"remove","path":5}`, result.InvalidField},
		{"content not a string", `{"op":"create","path":"a","content":5}`, result.InvalidField},
		{"content null", `{"op":"create","path":"a","content":null}`, result.InvalidField},
	}
	for _, c := range cases {
		got := codesOf(`{"ops":[` + c.op + `]}`)
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%s: codes = %v, want [%s]", c.name, got, c.want)
		}
	}
}

// Valid modes: 3 or 4 octal digits, permission bits only.
func TestParseAcceptsModes(t *testing.T) {
	for in, want := range map[string]os.FileMode{"644": 0o644, "0644": 0o644, "0755": 0o755, "600": 0o600, "0777": 0o777} {
		b, errs := Parse(strings.NewReader(`{"ops":[{"op":"create","path":"a","content":"","mode":"` + in + `"}]}`))
		if len(errs) != 0 || b.Ops[0].Mode == nil || *b.Ops[0].Mode != want {
			t.Errorf("mode %q: got %v, %+v", in, b.Ops, errs)
		}
	}
}

// Spec 6: batch input up to 32 MiB (33554432 bytes); more fails with too_large.
func TestParseInputSizeLimit(t *testing.T) {
	if MaxInput != 33554432 {
		t.Fatalf("MaxInput = %d, want 33554432", MaxInput)
	}
	const op = `{"ops":[{"op":"remove","path":"a"}]}`
	atLimit := op + strings.Repeat(" ", MaxInput-len(op))
	if _, errs := Parse(strings.NewReader(atLimit)); len(errs) != 0 {
		t.Fatalf("exactly MaxInput bytes should parse: %+v", errs)
	}
	if got := codesOf(atLimit + " "); len(got) != 1 || got[0] != result.TooLarge {
		t.Fatalf("MaxInput+1 bytes: codes = %v, want [too_large]", got)
	}
}

func TestParseKeepsDryRun(t *testing.T) {
	b, errs := Parse(strings.NewReader(`{"dry_run":true,"ops":[{"op":"remove","path":"a"}]}`))
	if len(errs) != 0 || !b.DryRun {
		t.Fatalf("batch = %+v errs = %+v", b, errs)
	}
}

// An empty string is valid content (an empty file), distinct from absent content.
func TestParseEmptyContentIsPresent(t *testing.T) {
	b, errs := Parse(strings.NewReader(`{"ops":[{"op":"create","path":"e.txt","content":""}]}`))
	if len(errs) != 0 || b.Ops[0].Content == nil || *b.Ops[0].Content != "" {
		t.Fatalf("batch = %+v, errs = %+v", b, errs)
	}
}

// Spec 9.4 (review finding): a top-level field of the wrong type is invalid_field, never ignored
// (a string "true" for dry_run must not turn into a real write).
func TestParseWrongTypedTopLevelFields(t *testing.T) {
	const op = `{"op":"remove","path":"a"}`
	for _, in := range []string{
		`{"dry_run":"true","ops":[` + op + `]}`,
		`{"dry_run":null,"ops":[` + op + `]}`,
		`{"root":5,"ops":[` + op + `]}`,
		`{"root":null,"ops":[` + op + `]}`,
		`{"ops":"nope"}`,
		`{"ops":{"op":"remove"}}`,
		`{"ops":[1]}`,
		`{"ops":null}`,
	} {
		_, errs := Parse(strings.NewReader(in))
		if len(errs) != 1 || errs[0].Code != result.InvalidField || errs[0].Msg == "dry-run is not available yet" {
			t.Errorf("%s: errs = %+v", in, errs)
		}
	}
}

func TestParseReplaceKeepsOldNewAndGuard(t *testing.T) {
	in := `{"ops":[{"op":"replace","path":"a.go","old":"foo(","new":"","if_hash":"5891b5b522d5"}]}`
	b, errs := Parse(strings.NewReader(in))
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	o := b.Ops[0]
	if o.Op != "replace" || o.Old != "foo(" || o.New != "" || o.IfHash != "5891b5b522d5" {
		t.Errorf("op = %+v", o)
	}
}

func TestParseReplaceRejectsBadFields(t *testing.T) {
	cases := []struct {
		name, in string
		want     result.Code
	}{
		{"missing old", `{"ops":[{"op":"replace","path":"a","new":"y"}]}`, result.MissingField},
		{"empty old", `{"ops":[{"op":"replace","path":"a","old":"","new":"y"}]}`, result.InvalidField},
		{"missing new", `{"ops":[{"op":"replace","path":"a","old":"x"}]}`, result.MissingField},
		{"null new", `{"ops":[{"op":"replace","path":"a","old":"x","new":null}]}`, result.InvalidField},
		{"numeric old", `{"ops":[{"op":"replace","path":"a","old":1,"new":"y"}]}`, result.InvalidField},
		{"content on replace", `{"ops":[{"op":"replace","path":"a","old":"x","new":"y","content":"z"}]}`, result.InvalidField},
		{"bad if_hash", `{"ops":[{"op":"replace","path":"a","old":"x","new":"y","if_hash":"XYZ"}]}`, result.InvalidField},
		{"old on create", `{"ops":[{"op":"create","path":"a","content":"c","old":"x"}]}`, result.InvalidField},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { expectOne(t, c.in, c.want) })
	}
}

func TestParseOccurrenceValues(t *testing.T) {
	good := []struct {
		raw  string
		want edit.Occurrence
	}{
		{``, edit.Occurrence{Kind: edit.OccOnly}},
		{`"only"`, edit.Occurrence{Kind: edit.OccOnly}},
		{`"all"`, edit.Occurrence{Kind: edit.OccAll}},
		{`3`, edit.Occurrence{Kind: edit.OccNth, N: 3}},
	}
	for _, g := range good {
		field := ""
		if g.raw != "" {
			field = `,"occurrence":` + g.raw
		}
		b, errs := Parse(strings.NewReader(`{"ops":[{"op":"replace","path":"a","old":"x","new":"y"` + field + `}]}`))
		if len(errs) != 0 || b.Ops[0].Occurrence != g.want {
			t.Errorf("occurrence %q: got %+v errs %+v, want %+v", g.raw, b.Ops, errs, g.want)
		}
	}
	for _, raw := range []string{`0`, `-1`, `1.5`, `"x"`, `"2"`, `null`, `true`, `[1]`} {
		expectOne(t, `{"ops":[{"op":"replace","path":"a","old":"x","new":"y","occurrence":`+raw+`}]}`, result.InvalidField)
	}
}

func TestParseLineOps(t *testing.T) {
	in := `{"ops":[
	  {"op":"replace_range","path":"a","lines":[2,4],"range_hash":"5891b5b522d5","content":"x\n","if_hash":"aaaaaaaaaaaa"},
	  {"op":"replace_range","path":"b","lines":[1,1],"expect":"old\n","content_file":"c"},
	  {"op":"delete_range","path":"d","lines":[3,3],"expect":"gone"},
	  {"op":"insert_after","path":"e","line":7,"range_hash":"5891b5b522d5","content":"new\n"},
	  {"op":"insert_after","path":"f","line":0,"content":"top\n"}
	]}`
	b, errs := Parse(strings.NewReader(in))
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	o := b.Ops
	if o[0].Lines != [2]int{2, 4} || o[0].Guard.RangeHash != "5891b5b522d5" || o[0].Guard.Expect != "" ||
		o[0].Content == nil || *o[0].Content != "x\n" || o[0].IfHash != "aaaaaaaaaaaa" {
		t.Errorf("op 0 = %+v", o[0])
	}
	if o[1].Guard.Expect != "old\n" || !o[1].Guard.HasExpect || o[1].Guard.RangeHash != "" || o[1].ContentFile != "c" {
		t.Errorf("op 1 = %+v", o[1])
	}
	if o[2].Op != "delete_range" || o[2].Guard.Expect != "gone" || o[2].Content != nil {
		t.Errorf("op 2 = %+v", o[2])
	}
	if o[3].Line != 7 || o[3].Guard.RangeHash != "5891b5b522d5" {
		t.Errorf("op 3 = %+v", o[3])
	}
	if o[4].Line != 0 || o[4].Guard.RangeHash != "" || o[4].Guard.HasExpect {
		t.Errorf("op 4 = %+v", o[4])
	}
}

func TestParseLineOpsRejectBadFields(t *testing.T) {
	const h = `"5891b5b522d5"`
	cases := []struct {
		name, in string
		want     result.Code
	}{
		{"range op without lines", `{"ops":[{"op":"delete_range","path":"a","expect":"x"}]}`, result.MissingField},
		{"lines not a pair", `{"ops":[{"op":"delete_range","path":"a","lines":[1],"expect":"x"}]}`, result.InvalidField},
		{"lines zero", `{"ops":[{"op":"delete_range","path":"a","lines":[0,2],"expect":"x"}]}`, result.InvalidField},
		{"lines reversed", `{"ops":[{"op":"delete_range","path":"a","lines":[3,2],"expect":"x"}]}`, result.InvalidField},
		{"lines not integers", `{"ops":[{"op":"delete_range","path":"a","lines":[1.5,2],"expect":"x"}]}`, result.InvalidField},
		{"no guard on range", `{"ops":[{"op":"delete_range","path":"a","lines":[1,2]}]}`, result.MissingField},
		{"both guards", `{"ops":[{"op":"delete_range","path":"a","lines":[1,2],"expect":"x","range_hash":` + h + `}]}`, result.InvalidField},
		{"bad range_hash", `{"ops":[{"op":"delete_range","path":"a","lines":[1,2],"range_hash":"nope"}]}`, result.InvalidField},
		{"numeric expect", `{"ops":[{"op":"delete_range","path":"a","lines":[1,2],"expect":5}]}`, result.InvalidField},
		{"delete_range with content", `{"ops":[{"op":"delete_range","path":"a","lines":[1,2],"expect":"x","content":"c"}]}`, result.InvalidField},
		{"replace_range without content", `{"ops":[{"op":"replace_range","path":"a","lines":[1,2],"expect":"x"}]}`, result.MissingField},
		{"replace_range content and file", `{"ops":[{"op":"replace_range","path":"a","lines":[1,2],"expect":"x","content":"c","content_file":"f"}]}`, result.InvalidField},
		{"replace_range with mode", `{"ops":[{"op":"replace_range","path":"a","lines":[1,2],"expect":"x","content":"c","mode":"644"}]}`, result.InvalidField},
		{"insert_after without line", `{"ops":[{"op":"insert_after","path":"a","content":"c"}]}`, result.MissingField},
		{"insert_after negative line", `{"ops":[{"op":"insert_after","path":"a","line":-1,"content":"c"}]}`, result.InvalidField},
		{"insert_after fractional line", `{"ops":[{"op":"insert_after","path":"a","line":1.5,"content":"c"}]}`, result.InvalidField},
		{"insert_after line 3 without guard", `{"ops":[{"op":"insert_after","path":"a","line":3,"content":"c"}]}`, result.MissingField},
		{"insert_after line 0 with guard", `{"ops":[{"op":"insert_after","path":"a","line":0,"expect":"x","content":"c"}]}`, result.InvalidField},
		{"lines on insert_after", `{"ops":[{"op":"insert_after","path":"a","line":0,"lines":[1,1],"content":"c"}]}`, result.InvalidField},
		{"expect on replace", `{"ops":[{"op":"replace","path":"a","old":"x","new":"y","expect":"x"}]}`, result.InvalidField},
		{"expect on create", `{"ops":[{"op":"create","path":"a","content":"c","expect":"x"}]}`, result.InvalidField},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { expectOne(t, c.in, c.want) })
	}
}

// Spec 7.1 lists ws_tolerant as an optional replace field (milestone 4 builds it).
func TestParseWsTolerant(t *testing.T) {
	const pre = `{"ops":[{"op":"replace","path":"a","old":"x","new":"y"`
	for in, want := range map[string]bool{`,"ws_tolerant":false}]}`: false, `,"ws_tolerant":true}]}`: true, `}]}`: false} {
		b, errs := Parse(strings.NewReader(pre + in))
		if len(errs) != 0 || b.Ops[0].WSTolerant != want {
			t.Errorf("%s: ws_tolerant = %v, errs %+v, want %v", in, b.Ops[0].WSTolerant, errs, want)
		}
	}
	expectOne(t, pre+`,"ws_tolerant":"no"}]}`, result.InvalidField)
	expectOne(t, pre+`,"ws_tolerant":null}]}`, result.InvalidField)
	expectOne(t, `{"ops":[{"op":"remove","path":"a","ws_tolerant":false}]}`, result.InvalidField)
}

// Tolerant matching must be unique (spec section 8), so it has no use for a counted occurrence.
func TestParseWsTolerantRejectsAnOccurrenceOtherThanOnly(t *testing.T) {
	const pre = `{"ops":[{"op":"replace","path":"a","old":"x","new":"y","ws_tolerant":true`
	expectOne(t, pre+`,"occurrence":2}]}`, result.InvalidField)
	expectOne(t, pre+`,"occurrence":"all"}]}`, result.InvalidField)
	if _, errs := Parse(strings.NewReader(pre + `,"occurrence":"only"}]}`)); len(errs) != 0 {
		t.Errorf("occurrence only is the default and must be accepted: %+v", errs)
	}
	if _, errs := Parse(strings.NewReader(`{"ops":[{"op":"replace","path":"a","old":"x","new":"y","ws_tolerant":false,"occurrence":"all"}]}`)); len(errs) != 0 {
		t.Errorf("without ws_tolerant any occurrence is fine: %+v", errs)
	}
}

// An insert_after whose line is unusable reports that one problem, not also a missing guard.
func TestParseInsertAfterWithABadLineReportsOnlyTheLine(t *testing.T) {
	expectOne(t, `{"ops":[{"op":"insert_after","path":"a","content":"x"}]}`, result.MissingField)
	expectOne(t, `{"ops":[{"op":"insert_after","path":"a","line":-1,"content":"x"}]}`, result.InvalidField)
	expectOne(t, `{"ops":[{"op":"insert_after","path":"a","expect":"x","content":"y"}]}`, result.MissingField)
	expectOne(t, `{"ops":[{"op":"insert_after","path":"a","line":"x","expect":"x","content":"y"}]}`, result.InvalidField)
}

// append and prepend (milestone 4): content or content_file, an optional if_hash, no guard,
// no range, no mode.
func TestParseAppendAndPrepend(t *testing.T) {
	for _, name := range []string{"append", "prepend"} {
		in := `{"ops":[{"op":"` + name + `","path":"a","content":"x","if_hash":"0123456789ab"}]}`
		b, errs := Parse(strings.NewReader(in))
		if len(errs) != 0 || b.Ops[0].Op != name || b.Ops[0].Content == nil || *b.Ops[0].Content != "x" || b.Ops[0].IfHash != "0123456789ab" {
			t.Errorf("%s: %+v %+v", name, b, errs)
		}
		if _, errs := Parse(strings.NewReader(`{"ops":[{"op":"` + name + `","path":"a","content_file":"c.txt"}]}`)); len(errs) != 0 {
			t.Errorf("%s content_file: %+v", name, errs)
		}
		if !IsEdit(name) || !TakesContent(name) {
			t.Errorf("%s must be an edit op that takes content", name)
		}
		for what, extra := range map[string]string{
			"line": `"line":1`, "lines": `"lines":[1,1]`, "old": `"old":"x"`, "range_hash": `"range_hash":"0123456789ab"`,
			"expect": `"expect":"x"`, "mode": `"mode":"0644"`, "occurrence": `"occurrence":1`,
		} {
			expectOne(t, `{"ops":[{"op":"`+name+`","path":"a","content":"x",`+extra+`}]}`, result.InvalidField)
			_ = what
		}
		expectOne(t, `{"ops":[{"op":"`+name+`","path":"a"}]}`, result.MissingField)
		expectOne(t, `{"ops":[{"op":"`+name+`","path":"a","content":"x","content_file":"c"}]}`, result.InvalidField)
		expectOne(t, `{"ops":[{"op":"`+name+`","content":"x"}]}`, result.MissingField)
	}
}

func TestParseWordAndRegex(t *testing.T) {
	const pre = `{"ops":[{"op":"replace","path":"a","old":"x","new":"y"`
	b, errs := Parse(strings.NewReader(pre + `,"word":true,"regex":true}]}`))
	if len(errs) != 0 || !b.Ops[0].Word || !b.Ops[0].Regex {
		t.Fatalf("word/regex = %v/%v, errs %+v", b.Ops[0].Word, b.Ops[0].Regex, errs)
	}
	expectOne(t, pre+`,"word":"yes"}]}`, result.InvalidField)
	expectOne(t, pre+`,"regex":null}]}`, result.InvalidField)
	expectOne(t, pre+`,"word":true,"ws_tolerant":true}]}`, result.InvalidField)
	expectOne(t, pre+`,"regex":true,"ws_tolerant":true}]}`, result.InvalidField)
	expectOne(t, `{"ops":[{"op":"remove","path":"a","word":true}]}`, result.InvalidField)
	expectOne(t, `{"ops":[{"op":"replace","path":"a","old":"(","new":"y","regex":true}]}`, result.InvalidField)
}

func TestParseReplaceGlob(t *testing.T) {
	const pre = `{"ops":[{"op":"replace","old":"x","new":"y"`
	b, errs := Parse(strings.NewReader(pre + `,"glob":"src/**/*.js"}]}`))
	if len(errs) != 0 || b.Ops[0].Glob != "src/**/*.js" || b.Ops[0].Occurrence.Kind != edit.OccAll {
		t.Fatalf("glob op = %+v, errs %+v; want glob kept and occurrence defaulting to all", b.Ops[0], errs)
	}
	b, errs = Parse(strings.NewReader(pre + `,"glob":"*.js","occurrence":"only"}]}`))
	if len(errs) != 0 || b.Ops[0].Occurrence.Kind != edit.OccOnly {
		t.Fatalf("explicit occurrence must win over the glob default: %+v %+v", b.Ops[0], errs)
	}
	expectOne(t, pre+`,"glob":"*.js","path":"a"}]}`, result.InvalidField)
	expectOne(t, pre+`}]}`, result.MissingField)
	expectOne(t, pre+`,"glob":""}]}`, result.InvalidField)
	expectOne(t, pre+`,"glob":"[a"}]}`, result.InvalidField)
	expectOne(t, `{"ops":[{"op":"remove","path":"a","glob":"*.js"}]}`, result.InvalidField)
	expectOne(t, pre+`,"glob":"*.js","ws_tolerant":true}]}`, result.InvalidField)
}
