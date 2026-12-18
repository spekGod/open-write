package edit

import (
	"bytes"
	"math/rand"
	"testing"
)

func ed(op, start, end int, repl string) Edit {
	return Edit{Span: Span{start, end}, Repl: []byte(repl), OpIndex: op}
}

func TestApplyUsesOriginalOffsetsInAnyInputOrder(t *testing.T) {
	data := []byte("aaa\nbbb\nccc\nddd\n")
	edits := []Edit{ed(2, 12, 16, "DDDD\n"), ed(0, 0, 4, "A\n"), ed(1, 4, 8, "")}
	out, conflicts := Apply(data, edits)
	if conflicts != nil || string(out) != "A\nccc\nDDDD\n" {
		t.Fatalf("out = %q conflicts = %v", out, conflicts)
	}
	if string(data) != "aaa\nbbb\nccc\nddd\n" {
		t.Error("Apply mutated its input")
	}
}

func TestApplyAllowsPointsNextToSpansAndAdjacentSpans(t *testing.T) {
	data := []byte("aaa\nbbb\nccc\n")
	edits := []Edit{ed(0, 4, 4, "X\n"), ed(1, 4, 8, "B\n"), ed(2, 8, 12, "C\n")} // insert at start of line 2, then replace 2 and 3
	out, conflicts := Apply(data, edits)
	if conflicts != nil || string(out) != "aaa\nX\nB\nC\n" {
		t.Fatalf("out = %q conflicts = %v", out, conflicts)
	}
}

func TestApplyReportsOverlaps(t *testing.T) {
	data := []byte("aaa bbb\nccc\nddd\n")
	cases := []struct {
		name  string
		edits []Edit
		want  []Conflict
	}{
		{"two ops on one line", []Edit{ed(0, 0, 3, "x"), ed(1, 4, 7, "y")}, []Conflict{{Op: 1, With: 0}}},
		{"overlapping bytes", []Edit{ed(3, 0, 6, "x"), ed(5, 4, 9, "y")}, []Conflict{{Op: 5, With: 3}}},
		{"span over a later line", []Edit{ed(0, 0, 12, "x"), ed(1, 8, 11, "y")}, []Conflict{{Op: 1, With: 0}}},
		{"point inside a span", []Edit{ed(0, 0, 12, "x"), ed(1, 8, 8, "y")}, []Conflict{{Op: 1, With: 0}}},
		{"two points at one offset", []Edit{ed(0, 8, 8, "x"), ed(1, 8, 8, "y")}, []Conflict{{Op: 1, With: 0}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, got := Apply(data, c.edits)
			if out != nil || len(got) != len(c.want) || got[0] != c.want[0] {
				t.Errorf("out=%q conflicts=%v, want %v", out, got, c.want)
			}
		})
	}
}

func TestApplyAllowsManySpansOfOneOpOnOneLine(t *testing.T) {
	data := []byte("ab ab ab\n")
	edits := []Edit{ed(0, 0, 2, "X"), ed(0, 3, 5, "X"), ed(0, 6, 8, "X")}
	out, conflicts := Apply(data, edits)
	if conflicts != nil || string(out) != "X X X\n" {
		t.Fatalf("out = %q conflicts = %v", out, conflicts)
	}
}

// oracleConflicts is a brute-force restatement of the rule: edits of different ops conflict when
// their whole-line zones overlap, or when a point lies strictly inside another zone, or when two
// points share an offset.
func oracleConflicts(data []byte, edits []Edit) map[Conflict]bool {
	zone := func(e Edit) (int, int) {
		if e.Start == e.End {
			return e.Start, e.End
		}
		s := bytes.LastIndexByte(data[:e.Start], '\n') + 1
		end := e.End
		if i := bytes.IndexByte(data[e.End-1:], '\n'); i >= 0 {
			end = e.End - 1 + i + 1
		} else {
			end = len(data)
		}
		return s, end
	}
	out := map[Conflict]bool{}
	for i, a := range edits {
		for _, b := range edits[i+1:] {
			if a.OpIndex == b.OpIndex {
				continue
			}
			as, ae := zone(a)
			bs, be := zone(b)
			hit := (as < be && bs < ae) || (as == ae && bs == be && as == bs)
			if hit {
				out[Conflict{Op: max(a.OpIndex, b.OpIndex), With: min(a.OpIndex, b.OpIndex)}] = true
			}
		}
	}
	return out
}

func TestApplyConflictDetectionAgreesWithBruteForce(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for trial := 0; trial < 3000; trial++ {
		var sb bytes.Buffer
		for i, n := 0, 3+rng.Intn(6); i < n; i++ {
			sb.WriteString("line text here\n")
		}
		data := sb.Bytes()
		var edits []Edit
		for op, n := 0, 2+rng.Intn(5); op < n; op++ {
			if rng.Intn(4) == 0 { // an insertion: a single point at a line start, like insert_after
				p := 15 * rng.Intn(len(data)/15+1)
				edits = append(edits, ed(op, min(p, len(data)), min(p, len(data)), "R"))
				continue
			}
			pos := rng.Intn(len(data)) // text or range edits: one op may match several disjoint spans
			for k, spans := 0, 1+rng.Intn(3); k < spans && pos < len(data); k++ {
				s := pos
				e := s + 1 + rng.Intn(min(20, len(data)-s))
				edits = append(edits, ed(op, s, e, "R"))
				pos = e + 1 + rng.Intn(25)
			}
		}
		_, got := Apply(data, edits)
		want := oracleConflicts(data, edits)
		if len(want) == 0 {
			if got != nil {
				t.Fatalf("trial %d: unexpected conflicts %v for %v", trial, got, edits)
			}
			continue
		}
		if len(got) == 0 {
			t.Fatalf("trial %d: missed conflicts %v for %v", trial, want, edits)
		}
		for _, c := range got {
			if !want[c] {
				t.Fatalf("trial %d: reported %v, not in %v (edits %v)", trial, c, want, edits)
			}
		}
		// Some op of every conflicting pair must be named in a report.
		named := map[int]bool{}
		for _, c := range got {
			named[c.Op], named[c.With] = true, true
		}
		for c := range want {
			if !named[c.Op] && !named[c.With] {
				t.Fatalf("trial %d: conflict %v not covered by %v (edits %v)", trial, c, got, edits)
			}
		}
	}
}
