package ops

import (
	"bytes"
	"fmt"

	"github.com/spekGod/open-write/internal/batch"
	"github.com/spekGod/open-write/internal/edit"
	"github.com/spekGod/open-write/internal/hash"
	"github.com/spekGod/open-write/internal/result"
	"github.com/spekGod/open-write/internal/text"
)

// binaryProbe is how many leading bytes are checked for a NUL (spec section 6).
const binaryProbe = 8192

func isBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), binaryProbe)], 0) >= 0
}

// target is the file an edit op addresses: its bytes at the start of the op's segment, and its
// line-ending style. In a file that is uniformly LF or CRLF, newlines in an op's text take that style.
type target struct {
	idx           int
	op            batch.Op
	data          []byte
	crlf, uniform bool
}

func (t target) conv(s string) string {
	if t.uniform {
		return edit.ToStyle(s, t.crlf)
	}
	return s
}

// nl is the newline added to text that lacks one: the file's own, LF unless the file is CRLF.
func (t target) nl() string {
	if t.crlf {
		return "\r\n"
	}
	return "\n"
}

func (t target) fail(code result.Code, msg string) *result.Error {
	return &result.Error{Op: &t.idx, Path: t.op.Path, Code: code, Msg: msg}
}

// staleRange reports a guard that no longer matches seg, with what is there now.
func (t target) staleRange(seg []byte, msg string) *result.Error {
	e := t.fail(result.StaleRange, msg)
	e.CurrentHash, e.CurrentLines = hash.Short(seg), headLines(seg)
	return e
}

// guard is the op's guard with its text in the file's line-ending style.
func (t target) guard() edit.Guard {
	g := t.op.Guard
	g.Expect = t.conv(g.Expect)
	return g
}

// resolveEdit turns one edit op into byte edits against base, the file as it was at the start of
// the op's segment. payload is the op's content for the ops that carry one.
// A replace that only matched through ws_tolerant also returns the lines it matched.
func resolveEdit(idx int, op batch.Op, base State, payload []byte) ([]edit.Edit, *[2]int, *result.Error) {
	crlf, uniform := edit.Style(base.Data)
	t := target{idx: idx, op: op, data: base.Data, crlf: crlf, uniform: uniform}
	payload = []byte(t.conv(string(payload)))
	switch op.Op {
	case "replace":
		return t.resolveReplace()
	case "replace_range", "delete_range":
		edits, e := t.resolveRange(payload)
		return edits, nil, e
	case "append":
		return t.resolveAppend(payload), nil, nil
	case "prepend":
		return t.resolvePrepend(payload), nil, nil
	}
	edits, e := t.resolveInsert(payload) // insert_after: Plan only sends edit ops here
	return edits, nil, e
}

func (t target) resolveReplace() ([]edit.Edit, *[2]int, *result.Error) {
	old, repl := t.conv(t.op.Old), t.conv(t.op.New)
	var spans []edit.Span
	var lines *[2]int
	var e *result.Error
	if t.op.WSTolerant {
		var sp edit.Span
		var fuzzy bool
		if sp, fuzzy, e = edit.FindTolerant(t.data, old); e == nil {
			spans = []edit.Span{sp}
			if fuzzy {
				repl = edit.Reindent(old, repl, t.data, sp)
				l := edit.SpanLines(t.data, sp)
				lines = &l
			}
		}
	} else if t.op.Word || t.op.Regex {
		return t.resolvePattern(old)
	} else {
		spans, e = edit.Find(t.data, old, t.op.Occurrence)
	}
	if e != nil {
		e.Op, e.Path = &t.idx, t.op.Path
		return nil, nil, e
	}
	edits := make([]edit.Edit, len(spans))
	for i, sp := range spans {
		edits[i] = edit.Edit{Span: sp, Repl: []byte(repl), OpIndex: t.idx}
	}
	return edits, lines, nil
}

// resolvePattern is resolveReplace for word and regex matching. The replacement is expanded from
// the raw new text first, then given the file's line endings.
func (t target) resolvePattern(old string) ([]edit.Edit, *[2]int, *result.Error) {
	hits, e := edit.FindPattern(t.data, old, t.op.New, t.op.Occurrence, edit.Mode{Word: t.op.Word, Regex: t.op.Regex})
	if e != nil {
		e.Op, e.Path = &t.idx, t.op.Path
		return nil, nil, e
	}
	edits := make([]edit.Edit, len(hits))
	for i, h := range hits {
		edits[i] = edit.Edit{Span: h.Span, Repl: []byte(t.conv(h.Repl)), OpIndex: t.idx}
	}
	return edits, nil, nil
}

func (t target) resolveRange(payload []byte) ([]edit.Edit, *result.Error) {
	sp, ok := edit.LineSpan(t.data, t.op.Lines[0], t.op.Lines[1])
	if !ok {
		return nil, t.fail(result.RangeOutOfBounds, fmt.Sprintf("lines %d-%d are outside the file's %d lines",
			t.op.Lines[0], t.op.Lines[1], len(text.SplitLines(t.data))))
	}
	if !t.guard().OK(t.data[sp.Start:sp.End]) {
		return nil, t.staleRange(t.data[sp.Start:sp.End], "the guarded lines changed")
	}
	var repl []byte
	if t.op.Op == "replace_range" {
		atUnterminatedEnd := sp.End == len(t.data) && !bytes.HasSuffix(t.data, []byte("\n"))
		repl = terminated(payload, t.nl(), atUnterminatedEnd)
	}
	return []edit.Edit{{Span: sp, Repl: repl, OpIndex: t.idx}}, nil
}

// resolveAppend adds payload at the end of the file, written exactly as given. A last line that
// has no newline is ended first, in the file's own style.
func (t target) resolveAppend(payload []byte) []edit.Edit {
	e := edit.Edit{Span: edit.Span{Start: len(t.data), End: len(t.data)}, Repl: payload, OpIndex: t.idx}
	if len(payload) > 0 {
		e.Join = t.nl() // judged by edit.Apply, against the file as the batch leaves it
	}
	return []edit.Edit{e}
}

// resolvePrepend adds payload at the start of the file, ended with the file's newline when it
// lacks one.
func (t target) resolvePrepend(payload []byte) []edit.Edit {
	return []edit.Edit{{Span: edit.Span{}, Repl: terminated(payload, t.nl(), false), OpIndex: t.idx}}
}

func (t target) resolveInsert(payload []byte) ([]edit.Edit, *result.Error) {
	at, repl := 0, terminated(payload, t.nl(), false)
	if t.op.Line >= 1 {
		sp, ok := edit.LineSpan(t.data, t.op.Line, t.op.Line)
		if !ok {
			return nil, t.fail(result.RangeOutOfBounds, fmt.Sprintf("line %d is outside the file's %d lines",
				t.op.Line, len(text.SplitLines(t.data))))
		}
		seg := t.data[sp.Start:sp.End]
		if !t.guard().OK(seg) {
			return nil, t.staleRange(seg, "the guarded line changed")
		}
		at = sp.End
		if !bytes.HasSuffix(seg, []byte("\n")) && len(payload) > 0 {
			repl = append([]byte(t.nl()), payload...) // end the last line; the new text stays unterminated
		}
	}
	return []edit.Edit{{Span: edit.Span{Start: at, End: at}, Repl: repl, OpIndex: t.idx}}, nil
}

// terminated returns b with the file's newline nl added when it lacks one, unless b is empty or
// the text lands at the end of a file that has no final newline.
func terminated(b []byte, nl string, atUnterminatedEnd bool) []byte {
	if len(b) == 0 || bytes.HasSuffix(b, []byte("\n")) || atUnterminatedEnd {
		return b
	}
	return append(b[:len(b):len(b)], nl...)
}
