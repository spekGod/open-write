package diff

import (
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestUnifiedOneChangedLineWithContext(t *testing.T) {
	before := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"
	after := "1\n2\n3\n4\nFIVE\n6\n7\n8\n9\n10\n"
	want := "--- a/f.txt\n+++ b/f.txt\n@@ -2,7 +2,7 @@\n 2\n 3\n 4\n-5\n+FIVE\n 6\n 7\n 8\n"
	if got := Unified("a/f.txt", "b/f.txt", []byte(before), []byte(after)); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestUnifiedFarApartChangesMakeTwoHunksAndNearOnesMerge(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&b, "l%d\n", i)
	}
	before := b.String()
	far := strings.Replace(strings.Replace(before, "l3\n", "X3\n", 1), "l28\n", "X28\n", 1)
	if got := Unified("a", "b", []byte(before), []byte(far)); strings.Count(got, "@@ -") != 2 {
		t.Errorf("far changes should give 2 hunks:\n%s", got)
	}
	near := strings.Replace(strings.Replace(before, "l3\n", "X3\n", 1), "l9\n", "X9\n", 1) // 5 lines between
	if got := Unified("a", "b", []byte(before), []byte(near)); strings.Count(got, "@@ -") != 1 {
		t.Errorf("near changes should merge into 1 hunk:\n%s", got)
	}
}

func TestUnifiedCreateRemoveAndEmptyHeaders(t *testing.T) {
	if got, want := Unified("/dev/null", "b/n", nil, []byte("x\ny\n")), "--- /dev/null\n+++ b/n\n@@ -0,0 +1,2 @@\n+x\n+y\n"; got != want {
		t.Errorf("create:\n%q\nwant\n%q", got, want)
	}
	if got, want := Unified("a/n", "/dev/null", []byte("x\ny\n"), nil), "--- a/n\n+++ /dev/null\n@@ -1,2 +0,0 @@\n-x\n-y\n"; got != want {
		t.Errorf("remove:\n%q\nwant\n%q", got, want)
	}
}

func TestUnifiedSingleLineCountsOmitTheComma(t *testing.T) {
	if got, want := Unified("a", "b", []byte("x\n"), []byte("y\n")), "--- a\n+++ b\n@@ -1 +1 @@\n-x\n+y\n"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestUnifiedNoNewlineAtEndOfFile(t *testing.T) {
	want := "--- a\n+++ b\n@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+b\n"
	if got := Unified("a", "b", []byte("a\nb"), []byte("a\nb\n")); got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestUnifiedIdenticalIsEmpty(t *testing.T) {
	if got := Unified("a", "b", []byte("a\nb\n"), []byte("a\nb\n")); got != "" {
		t.Errorf("got %q", got)
	}
	if got := Unified("a", "b", nil, nil); got != "" {
		t.Errorf("got %q", got)
	}
}

// patch applies a unified diff made by Unified to before. It is an independent oracle.
func patch(before, diff string) (string, error) {
	if diff == "" {
		return before, nil
	}
	old := splitKeep(before)
	var out []string
	pos := 0
	lines := splitKeep(diff)
	for i := 2; i < len(lines); {
		h := strings.TrimSuffix(lines[i], "\n")
		if !strings.HasPrefix(h, "@@ -") {
			return "", fmt.Errorf("expected hunk header, got %q", h)
		}
		spec := strings.Fields(h)[1] // -a,b
		a := strings.SplitN(strings.TrimPrefix(spec, "-"), ",", 2)
		start, _ := strconv.Atoi(a[0])
		cnt := 1
		if len(a) == 2 {
			cnt, _ = strconv.Atoi(a[1])
		}
		if cnt == 0 {
			start++ // an empty old side names the line before
		}
		for pos < start-1 {
			out = append(out, old[pos])
			pos++
		}
		i++
		for i < len(lines) && !strings.HasPrefix(lines[i], "@@ -") {
			l := lines[i]
			switch l[0] {
			case '\\': // "\ No newline at end of file" refers to the line just before it
				if lines[i-1][0] == '+' {
					out[len(out)-1] = strings.TrimSuffix(out[len(out)-1], "\n")
				}
			case ' ':
				if strings.TrimSuffix(old[pos], "\n") != strings.TrimSuffix(l[1:], "\n") {
					return "", fmt.Errorf("context mismatch at old line %d", pos+1)
				}
				out = append(out, old[pos])
				pos++
			case '-':
				pos++
			case '+':
				out = append(out, l[1:])
			}
			i++
		}
	}
	out = append(out, old[pos:]...)
	return strings.Join(out, ""), nil
}

func splitKeep(s string) []string {
	parts := strings.SplitAfter(s, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func TestUnifiedRoundTripsRandomEdits(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for trial := 0; trial < 500; trial++ {
		mk := func() string {
			var b strings.Builder
			for i, n := 0, rng.Intn(12); i < n; i++ {
				fmt.Fprintf(&b, "%d\n", rng.Intn(5))
			}
			return b.String()
		}
		before, after := mk(), mk()
		d := Unified("a", "b", []byte(before), []byte(after))
		got, err := patch(before, d)
		if err != nil || got != after {
			t.Fatalf("trial %d: patch(%q) = %q, %v; want %q\ndiff:\n%s", trial, before, got, err, after, d)
		}
	}
}

func TestUnifiedAgreesWithCounts(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	for trial := 0; trial < 300; trial++ {
		mk := func() string {
			var b strings.Builder
			for i, n := 0, rng.Intn(30); i < n; i++ {
				fmt.Fprintf(&b, "%d\n", rng.Intn(6))
			}
			return b.String()
		}
		before, after := mk(), mk()
		d := Unified("a", "b", []byte(before), []byte(after))
		added, removed := 0, 0
		for _, l := range strings.Split(d, "\n") {
			switch {
			case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
			case strings.HasPrefix(l, "+"):
				added++
			case strings.HasPrefix(l, "-"):
				removed++
			}
		}
		wa, wr := Counts([]byte(before), []byte(after))
		if added != wa || removed != wr {
			t.Fatalf("trial %d: diff has +%d -%d, Counts says +%d -%d", trial, added, removed, wa, wr)
		}
	}
}

func TestUnifiedHugeRewriteStaysFastAndCorrect(t *testing.T) {
	before, after := lines("old", 30000), lines("new", 30000)
	start := time.Now()
	d := Unified("a", "b", []byte(before), []byte(after))
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("took %v", elapsed)
	}
	if got, err := patch(before, d); err != nil || got != after {
		t.Errorf("patch did not reproduce the new file: %v", err)
	}
}

func TestUnifiedHunksMergeWhenContextsTouch(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&b, "l%d\n", i)
	}
	before := b.String()
	change := func(a, z int) string {
		s := strings.Replace(before, fmt.Sprintf("l%d\n", a), "X\n", 1)
		return strings.Replace(s, fmt.Sprintf("l%d\n", z), "Y\n", 1)
	}
	// Changes at lines 5 and 12 have 6 unchanged lines between them: 3+3 context touch, one hunk.
	if got := Unified("a", "b", []byte(before), []byte(change(5, 12))); strings.Count(got, "@@ -") != 1 {
		t.Errorf("6 unchanged lines between: want 1 hunk\n%s", got)
	}
	// Changes at lines 5 and 13 have 7 unchanged lines between them: a line is left out, two hunks.
	if got := Unified("a", "b", []byte(before), []byte(change(5, 13))); strings.Count(got, "@@ -") != 2 {
		t.Errorf("7 unchanged lines between: want 2 hunks\n%s", got)
	}
}
