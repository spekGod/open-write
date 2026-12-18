// Package hash computes the file and line-range hashes used by guards and results.
package hash

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/spekGod/open-write/internal/text"
)

// Full returns the sha256 of b as 64 lowercase hex characters.
func Full(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Short returns the first 12 characters of Full(b).
func Short(b []byte) string {
	return Full(b)[:12]
}

// ErrOutOfBounds is returned by Range for a range outside the file.
var ErrOutOfBounds = errors.New("line range out of bounds")

// Range returns the bytes of lines a through z inclusive (1-based),
// including their terminators.
func Range(b []byte, a, z int) ([]byte, error) {
	lines := text.SplitLines(b)
	if a < 1 || a > z || z > len(lines) {
		return nil, ErrOutOfBounds
	}
	return bytes.Join(lines[a-1:z], nil), nil
}

// Display returns Full(b) when full is true, otherwise Short(b).
func Display(b []byte, full bool) string {
	if full {
		return Full(b)
	}
	return Short(b)
}
