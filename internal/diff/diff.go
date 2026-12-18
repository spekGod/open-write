// Package diff counts added and removed lines between two byte slices.
package diff

import (
	"bytes"

	"github.com/spekGod/open-write/internal/text"
)

// Counts returns how many lines were added and removed going from old to new,
// using a shortest edit script at line level.
func Counts(old, new []byte) (added, removed int) {
	a, b := text.SplitLines(old), text.SplitLines(new)
	for len(a) > 0 && len(b) > 0 && bytes.Equal(a[0], b[0]) {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && bytes.Equal(a[len(a)-1], b[len(b)-1]) {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	// With D = added+removed and added-removed = len(b)-len(a), both follow from D.
	delta := len(b) - len(a)
	if len(a) == 0 || len(b) == 0 {
		return len(b), len(a)
	}
	d, _ := search(a, b, maxEdits, false)
	if d < 0 {
		return multisetCounts(a, b)
	}
	return (d + delta) / 2, (d - delta) / 2
}

// maxEdits caps the exact search: Myers' cost grows with the square of the edit distance.
const maxEdits = 2000

// multisetCounts counts lines present on one side more often than on the other. It ignores order,
// so it is exact for big rewrites and approximate only when large blocks are merely moved.
func multisetCounts(a, b [][]byte) (added, removed int) {
	seen := make(map[string]int, len(a))
	for _, l := range a {
		seen[string(l)]++
	}
	for _, l := range b {
		if seen[string(l)] > 0 {
			seen[string(l)]--
		} else {
			added++
		}
	}
	for _, left := range seen {
		removed += left
	}
	return added, removed
}

// search is Myers' O(ND) greedy algorithm: the number of single-line insertions and deletions
// needed to turn a into b, or -1 if that exceeds limit. With keep, trace[d] also holds v, the
// furthest x on each diagonal -d-1..d+1, as it was before round d, which myers backtracks through.
func search(a, b [][]byte, limit int, keep bool) (d int, trace [][]int) {
	n, m := len(a), len(b)
	off := n + m + 1
	v := make([]int, 2*off+1)
	for d := 0; d <= n+m && d <= limit; d++ {
		if keep {
			trace = append(trace, append([]int(nil), v[off-d-1:off+d+2]...))
		}
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && bytes.Equal(a[x], b[y]) {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				return d, trace
			}
		}
	}
	return -1, nil
}
