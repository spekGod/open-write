// Package text holds byte-level line handling shared by hashing and diffing.
package text

import "bytes"

// SplitLines splits b into lines. Each line keeps its "\n" terminator; an
// unterminated last line is its own element; empty input has zero lines.
func SplitLines(b []byte) [][]byte {
	lines := bytes.SplitAfter(b, []byte("\n"))
	if len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	return lines
}
