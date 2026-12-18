// Package edit finds text in file bytes and applies byte-span edits. It is pure: no I/O.
package edit

import (
	"bytes"
	"strings"

	"github.com/spekGod/open-write/internal/result"
)

// Span is a byte range of a file; End is exclusive.
type Span struct{ Start, End int }

// OccKind says which matches of old an op replaces.
type OccKind int

const (
	OccOnly OccKind = iota // the zero value: the match must be unique
	OccNth
	OccAll
)

// Occurrence selects matches; N is used only by OccNth and counts from 1.
type Occurrence struct {
	Kind OccKind
	N    int
}

// Err is a failed match, with the detail an agent needs to retry: a result error the caller
// completes with the op's index and path.
type Err = result.Error

// maxMatches is the most matches an ambiguous_match error lists.
const maxMatches = 20

// Find returns the spans of old in data selected by occ.
func Find(data []byte, old string, occ Occurrence) ([]Span, *Err) {
	if e := badOccurrence(occ); e != nil {
		return nil, e
	}
	var all []Span
	for off := 0; ; {
		i := bytes.Index(data[off:], []byte(old))
		if i < 0 {
			break
		}
		all = append(all, Span{off + i, off + i + len(old)})
		off += i + len(old)
	}
	if len(all) == 0 {
		return nil, &Err{Code: result.NoMatch, Msg: "old text not found", Candidates: candidates(data, old)}
	}
	idx, e := choose(data, all, occ)
	if e != nil {
		return nil, e
	}
	out := make([]Span, len(idx))
	for i, j := range idx {
		out[i] = all[j]
	}
	return out, nil
}

// badOccurrence rejects an Nth occurrence below 1.
func badOccurrence(occ Occurrence) *Err {
	if occ.Kind == OccNth && occ.N < 1 {
		return &Err{Code: result.InvalidField, Msg: "occurrence must be 1 or more"}
	}
	return nil
}

// choose returns the indexes of the matches in all (at least one) that occ selects.
func choose(data []byte, all []Span, occ Occurrence) ([]int, *Err) {
	if occ.Kind == OccOnly && len(all) > 1 {
		e := &Err{Code: result.AmbiguousMatch, Msg: "old text matches several times; use occurrence or add context"}
		if len(all) > maxMatches {
			e.MatchesTotal = len(all)
			all = all[:maxMatches]
		}
		e.Matches = matchesOf(data, all)
		return nil, e
	}
	if occ.Kind == OccNth {
		if occ.N > len(all) {
			return nil, &Err{Code: result.NoMatch, Msg: "old text has fewer occurrences than requested"}
		}
		return []int{occ.N - 1}, nil
	}
	idx := make([]int, len(all))
	for i := range idx {
		idx[i] = i
	}
	return idx, nil
}

// matchesOf describes each span by its line and surrounding lines.
func matchesOf(data []byte, spans []Span) []result.Match {
	lines := bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
	var out []result.Match
	for _, sp := range spans {
		line := bytes.Count(data[:sp.Start], []byte("\n")) + 1
		lo, hi := max(line-2, 0), min(line+1, len(lines))
		parts := make([]string, 0, 3)
		for _, l := range lines[lo:hi] {
			parts = append(parts, clip(strings.TrimSuffix(string(l), "\r")))
		}
		out = append(out, result.Match{Line: line, Ctx: strings.Join(parts, "\n")})
	}
	return out
}

// clip cuts s to 200 characters, the most a result carries per line.
func clip(s string) string {
	if r := []rune(s); len(r) > 200 {
		return string(r[:200])
	}
	return s
}
