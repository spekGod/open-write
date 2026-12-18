package edit

import (
	"bytes"
	"sort"
)

// Edit replaces Span of the original bytes with Repl. OpIndex is the index of the batch op it
// came from; several edits may share one op.
type Edit struct {
	Span
	Repl    []byte
	OpIndex int
	// Join, when set, is written before Repl if the output so far is not empty and does not end
	// in a newline: it ends a last line that is still unterminated once the other edits are in.
	Join string
}

// Conflict says edits of op Op and op With overlap. Op is the later op.
type Conflict struct{ Op, With int }

// Apply returns data with every edit applied. All edits address data as it was before the call,
// in any order. Edits of different ops must not touch the same line (an insertion, a zero-width
// edit, touches no line but may not sit inside another edit or share a point with another
// insertion); if they do, Apply returns the conflicts and no output.
func Apply(data []byte, edits []Edit) ([]byte, []Conflict) {
	sorted := append([]Edit(nil), edits...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Start != sorted[j].Start {
			return sorted[i].Start < sorted[j].Start
		}
		return sorted[i].End < sorted[j].End
	})
	if conflicts := conflictsOf(data, sorted); conflicts != nil {
		return nil, conflicts
	}
	out := make([]byte, 0, len(data))
	pos := 0
	for _, e := range sorted {
		out = append(out, data[pos:e.Start]...)
		if e.Join != "" && len(out) > 0 && out[len(out)-1] != '\n' {
			out = append(out, e.Join...)
		}
		out = append(out, e.Repl...)
		pos = e.End
	}
	return append(out, data[pos:]...), nil
}

// conflictsOf sweeps edits sorted by position. Each edit claims whole lines: from where it
// starts to the end of the last line it touches. An edit conflicts with the furthest-reaching
// earlier edit of another op if that edit's claim reaches past where it starts. Edits of one op
// (many matches of one replace) may share lines.
func conflictsOf(data []byte, sorted []Edit) []Conflict {
	nl := newlines(data)
	var out []Conflict
	seen := map[Conflict]bool{}
	add := func(a, b int) {
		c := Conflict{Op: max(a, b), With: min(a, b)}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	farEnd, farOp := -1, -1
	points := map[int]int{} // insertion offset -> op
	for _, e := range sorted {
		if farOp != e.OpIndex && farEnd > e.Start {
			add(farOp, e.OpIndex)
		}
		end := e.End
		if e.Start == e.End {
			if other, ok := points[e.Start]; ok && other != e.OpIndex {
				add(other, e.OpIndex)
			}
			points[e.Start] = e.OpIndex
		} else {
			end = lineEnd(nl, len(data), e.End-1)
		}
		if end > farEnd {
			farEnd, farOp = end, e.OpIndex
		}
	}
	return out
}

func newlines(data []byte) []int {
	var nl []int
	for i := 0; ; {
		j := bytes.IndexByte(data[i:], '\n')
		if j < 0 {
			return nl
		}
		nl = append(nl, i+j)
		i += j + 1
	}
}

// lineEnd is the offset just past the line containing the byte at offset off.
func lineEnd(nl []int, size, off int) int {
	i := sort.SearchInts(nl, off)
	if i == len(nl) {
		return size
	}
	return nl[i] + 1
}
