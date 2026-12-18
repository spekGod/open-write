package edit

import (
	"bytes"
	"strings"

	"github.com/spekGod/open-write/internal/result"
)

// FindTolerant finds old in data for an op that opted in to whitespace-tolerant matching (spec
// section 8). Exact matching runs first: one exact match is used (fuzzy false), several are
// ambiguous_match as usual. Only when there is none does the tolerant match run, line by line:
// leading and trailing spaces and tabs are dropped and inner runs of them collapse to one space,
// and the lines (blank ones included) must be equal. That match must be unique too. The span it
// returns covers the matched lines whole, from the first byte of the first to the end of the
// last line's text, plus its newline when old ends with one.
func FindTolerant(data []byte, old string) (sp Span, fuzzy bool, err *Err) {
	spans, e := Find(data, old, Occurrence{})
	if e == nil {
		return spans[0], false, nil
	}
	if e.Code != result.NoMatch {
		return Span{}, false, e
	}

	want := strings.Split(strings.TrimSuffix(old, "\n"), "\n")
	for i := range want {
		want[i] = squeeze(want[i])
	}
	type line struct {
		start, end int // the line's text, without its line break ("\n" or "\r\n")
		after      int // the start of the next line: the end of the text plus its line break
		squeezed   string
	}
	var lines []line
	for off := 0; off < len(data); {
		end := len(data)
		next := len(data)
		if i := bytes.IndexByte(data[off:], '\n'); i >= 0 {
			end, next = off+i, off+i+1
		}
		text := end
		if text > off && data[text-1] == '\r' && end < len(data) {
			text-- // the "\r" of a CRLF break belongs to the break, not the text
		}
		lines = append(lines, line{off, text, next, squeeze(string(data[off:text]))})
		off = next
	}

	var found []Span
	for i := 0; i+len(want) <= len(lines); i++ {
		ok := true
		for k, w := range want {
			if lines[i+k].squeezed != w {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		last := lines[i+len(want)-1]
		s := Span{lines[i].start, last.end}
		if strings.HasSuffix(old, "\n") {
			s.End = last.after // the whole line break of the last matched line
		}
		found = append(found, s)
	}
	switch {
	case len(found) == 0:
		return Span{}, false, e // the exact attempt's no_match, with its candidates
	case len(found) > 1:
		amb := &Err{Code: result.AmbiguousMatch, Msg: "old text matches several times once whitespace is ignored; add context"}
		if len(found) > maxMatches {
			amb.MatchesTotal = len(found)
			found = found[:maxMatches]
		}
		amb.Matches = matchesOf(data, found)
		return Span{}, false, amb
	}
	return found[0], true, nil
}

// squeeze drops a line's trailing "\r" (part of its line break), strips leading and trailing
// spaces and tabs, and collapses each inner run of them to one space.
func squeeze(s string) string {
	s = strings.TrimSuffix(s, "\r")
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '\t' }), " ")
}

// Reindent returns newText moved to the indentation of the lines FindTolerant matched. io is the
// leading whitespace of the first line of old, and ifs that of the first matched file line; each
// non-empty line of newText that starts with io has that prefix replaced by ifs. Other lines are
// left as given.
func Reindent(old, newText string, data []byte, sp Span) string {
	io, ifs := leadingSpace(old), leadingSpace(string(data[sp.Start:]))
	if io == ifs {
		return newText
	}
	lines := strings.SplitAfter(newText, "\n")
	for i, l := range lines {
		if strings.TrimRight(l, "\r\n") != "" && strings.HasPrefix(l, io) {
			lines[i] = ifs + l[len(io):]
		}
	}
	return strings.Join(lines, "")
}

// leadingSpace is the run of spaces and tabs at the start of s's first line.
func leadingSpace(s string) string {
	return s[:len(s)-len(strings.TrimLeft(s, " \t"))]
}

// SpanLines returns the 1-based first and last line the span touches.
func SpanLines(data []byte, sp Span) [2]int {
	first := bytes.Count(data[:sp.Start], []byte("\n")) + 1
	last := first
	if sp.End > sp.Start {
		last = bytes.Count(data[:sp.End-1], []byte("\n")) + 1
	}
	return [2]int{first, last}
}
