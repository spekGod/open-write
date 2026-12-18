package diff

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func check(t *testing.T, name, a, b string, wantAdded, wantRemoved int) {
	t.Helper()
	added, removed := Counts([]byte(a), []byte(b))
	if added != wantAdded || removed != wantRemoved {
		t.Errorf("%s: Counts(%q, %q) = +%d -%d, want +%d -%d", name, a, b, added, removed, wantAdded, wantRemoved)
	}
}

// Line-level shortest edit script: lines kept in order are not counted even without a shared prefix.
func TestCountsShortestEditScript(t *testing.T) {
	check(t, "slide window", "a\nb\nc\n", "b\nc\nd\n", 1, 1)
	check(t, "moved block", "a\nb\nc\nd\n", "c\nd\na\nb\n", 2, 2)
	check(t, "blank line removed", "a\n\nb\n", "a\nb\n", 0, 1)
	check(t, "repeated lines", "x\nx\nx\n", "x\nx\n", 0, 1)
}

func TestCountsChangedLine(t *testing.T) {
	check(t, "middle line changed", "a\nb\nc\n", "a\nB\nc\n", 1, 1)
	check(t, "final newline added", "a\nb", "a\nb\n", 1, 1)
}

func TestCountsInsertDeleteUnchanged(t *testing.T) {
	check(t, "insert", "", "x\ny\n", 2, 0)
	check(t, "delete", "x\ny\n", "", 0, 2)
	check(t, "unchanged", "a\nb\n", "a\nb\n", 0, 0)
}

func lines(prefix string, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "%s%d\n", prefix, i)
	}
	return b.String()
}

// Spec 6 allows files up to 64 MiB: counting a whole-file add, remove or rewrite must stay fast
// (review finding: it grew with the square of the line count). Big rewrites are counted by comparing
// the lines each side has (user decision), which is exact when no large block is merely reordered.
func TestCountsStayFastOnLargeEdits(t *testing.T) {
	const n = 200000
	big := lines("line ", n)
	other := lines("other ", n)
	cases := []struct {
		name, a, b      string
		wantAdd, wantRm int
	}{
		{"create", "", big, n, 0},
		{"remove all", big, "", 0, n},
		{"replace with one line", big, "x\n", 1, n},
		{"rewrite everything", big, other, n, n},
		{"append to a big file", big, big + "tail\n", 1, 0},
	}
	for _, c := range cases {
		start := time.Now()
		added, removed := Counts([]byte(c.a), []byte(c.b))
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Errorf("%s: took %v", c.name, elapsed)
		}
		if added != c.wantAdd || removed != c.wantRm {
			t.Errorf("%s: +%d -%d, want +%d -%d", c.name, added, removed, c.wantAdd, c.wantRm)
		}
	}
}
