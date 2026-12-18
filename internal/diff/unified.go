package diff

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/spekGod/open-write/internal/text"
)

// contextLines is how many unchanged lines surround each change in a unified diff.
const contextLines = 3

// lineOp is one step of an edit script: ' ' keeps a line, '-' deletes it, '+' adds it.
type lineOp struct {
	kind byte
	line []byte
}

// Unified returns a unified diff from before to after, labelled oldName and newName (for
// example "a/x.go" and "b/x.go", or "/dev/null" for a file that does not exist). It is empty
// when the two are identical. Very large rewrites (beyond the exact-search cap) become one
// hunk that deletes every old line and adds every new one.
func Unified(oldName, newName string, before, after []byte) string {
	script := editScript(text.SplitLines(before), text.SplitLines(after))
	var b strings.Builder
	oldBefore, newBefore := 0, 0 // lines of each side before script[i]
	type pos struct{ o, n int }
	at := make([]pos, len(script)+1)
	var changes []int
	for i, op := range script {
		at[i] = pos{oldBefore, newBefore}
		if op.kind != '+' {
			oldBefore++
		}
		if op.kind != '-' {
			newBefore++
		}
		if op.kind != ' ' {
			changes = append(changes, i)
		}
	}
	at[len(script)] = pos{oldBefore, newBefore}
	if len(changes) == 0 {
		return ""
	}
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", oldName, newName)

	for first := 0; first < len(changes); {
		last := first
		for last+1 < len(changes) && changes[last+1]-changes[last]-1 <= 2*contextLines {
			last++
		}
		start := max(changes[first]-contextLines, 0)
		end := min(changes[last]+1+contextLines, len(script))
		oldN, newN := at[end].o-at[start].o, at[end].n-at[start].n
		fmt.Fprintf(&b, "@@ -%s +%s @@\n", rangeOf(at[start].o, oldN), rangeOf(at[start].n, newN))
		for _, op := range script[start:end] {
			b.WriteByte(op.kind)
			b.Write(op.line)
			if !bytes.HasSuffix(op.line, []byte("\n")) {
				b.WriteString("\n\\ No newline at end of file\n")
			}
		}
		first = last + 1
	}
	return b.String()
}

// rangeOf formats one side of a hunk header: "start,count", "start" for one line, and for no
// lines the number of the line before.
func rangeOf(before, count int) string {
	switch count {
	case 0:
		return fmt.Sprintf("%d,0", before)
	case 1:
		return fmt.Sprintf("%d", before+1)
	}
	return fmt.Sprintf("%d,%d", before+1, count)
}

// editScript returns a shortest script (up to the exact-search cap) turning a into b.
func editScript(a, b [][]byte) []lineOp {
	var head, tail []lineOp
	for len(a) > 0 && len(b) > 0 && bytes.Equal(a[0], b[0]) {
		head = append(head, lineOp{' ', a[0]})
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && bytes.Equal(a[len(a)-1], b[len(b)-1]) {
		tail = append([]lineOp{{' ', a[len(a)-1]}}, tail...)
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	mid, ok := myers(a, b, maxEdits)
	if !ok {
		mid = nil
		for _, l := range a {
			mid = append(mid, lineOp{'-', l})
		}
		for _, l := range b {
			mid = append(mid, lineOp{'+', l})
		}
	}
	return append(append(head, mid...), tail...)
}

// myers is Myers' algorithm with backtracking. ok is false if more than limit edits are needed.
func myers(a, b [][]byte, limit int) (script []lineOp, ok bool) {
	d, trace := search(a, b, limit, true)
	if d < 0 {
		return nil, false
	}
	return backtrack(a, b, trace), true
}

// backtrack walks trace from the end of both inputs to the start and returns the edit script.
func backtrack(a, b [][]byte, trace [][]int) []lineOp {
	n, m := len(a), len(b)
	var rev []lineOp
	x, y := n, m
	for d := len(trace) - 1; d >= 0; d-- {
		get := func(k int) int { return trace[d][k+d+1] }
		k := x - y
		prevK := k - 1
		if k == -d || (k != d && get(k-1) < get(k+1)) {
			prevK = k + 1
		}
		prevX := get(prevK)
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			rev = append(rev, lineOp{' ', a[x-1]})
			x--
			y--
		}
		if d > 0 {
			if x == prevX {
				rev = append(rev, lineOp{'+', b[y-1]})
				y--
			} else {
				rev = append(rev, lineOp{'-', a[x-1]})
				x--
			}
		}
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}
