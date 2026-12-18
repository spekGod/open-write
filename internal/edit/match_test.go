package edit

import (
	"github.com/spekGod/open-write/internal/result"
	"reflect"
	"strings"
	"testing"
)

func TestFind_uniqueMatchReturnsItsSpan(t *testing.T) {
	spans, err := Find([]byte("alpha\nbeta\ngamma\n"), "beta", Occurrence{})
	if err != nil {
		t.Fatalf("unexpected error: %+v", err)
	}
	want := []Span{{Start: 6, End: 10}}
	if !reflect.DeepEqual(spans, want) {
		t.Fatalf("spans = %v, want %v", spans, want)
	}
}

func TestFind_twoMatchesIsAmbiguousAndListsEachWithContext(t *testing.T) {
	data := []byte("one\nfoo()\nthree\nfour\nfoo()\n")
	spans, err := Find(data, "foo()", Occurrence{})
	if spans != nil {
		t.Fatalf("spans = %v, want none", spans)
	}
	if err == nil || err.Code != result.AmbiguousMatch {
		t.Fatalf("err = %+v, want ambiguous_match", err)
	}
	want := []result.Match{
		{Line: 2, Ctx: "one\nfoo()\nthree"},
		{Line: 5, Ctx: "four\nfoo()"},
	}
	if !reflect.DeepEqual(err.Matches, want) {
		t.Fatalf("matches = %+v, want %+v", err.Matches, want)
	}
}

func TestFind_noMatchListsNearestLinesFirst(t *testing.T) {
	data := []byte("name: demo\nport: 8080\ndebug: true\n")
	spans, err := Find(data, "port:  8080", Occurrence{})
	if spans != nil {
		t.Fatalf("spans = %v, want none", spans)
	}
	if err == nil || err.Code != result.NoMatch {
		t.Fatalf("err = %+v, want no_match", err)
	}
	if len(err.Candidates) == 0 || err.Candidates[0] != (result.Candidate{Line: 2, Text: "port: 8080"}) {
		t.Fatalf("candidates = %+v, want the port line first", err.Candidates)
	}
}

func TestFind_nthOccurrenceReturnsOnlyThatSpan(t *testing.T) {
	spans, err := Find([]byte("ab ab ab"), "ab", Occurrence{Kind: OccNth, N: 2})
	if err != nil {
		t.Fatalf("unexpected error: %+v", err)
	}
	if want := []Span{{3, 5}}; !reflect.DeepEqual(spans, want) {
		t.Fatalf("spans = %v, want %v", spans, want)
	}
}

func TestFind_nthBeyondTheCountIsNoMatch(t *testing.T) {
	spans, err := Find([]byte("ab ab"), "ab", Occurrence{Kind: OccNth, N: 3})
	if spans != nil || err == nil || err.Code != result.NoMatch {
		t.Fatalf("spans=%v err=%+v, want no_match", spans, err)
	}
}

func TestFind_allReturnsEverySpanLeftToRightWithoutOverlap(t *testing.T) {
	spans, err := Find([]byte("aaa a"), "aa", Occurrence{Kind: OccAll})
	if err != nil {
		t.Fatalf("unexpected error: %+v", err)
	}
	if want := []Span{{0, 2}}; !reflect.DeepEqual(spans, want) {
		t.Fatalf("spans = %v, want %v", spans, want)
	}
}

func TestFind_multiByteOldGivesByteOffsets(t *testing.T) {
	spans, err := Find([]byte("café café x"), "é x", Occurrence{})
	if err != nil {
		t.Fatalf("unexpected error: %+v", err)
	}
	// "café café x": c a f é(2 bytes) space c a f then é starts at byte 9.
	if want := []Span{{9, 13}}; !reflect.DeepEqual(spans, want) {
		t.Fatalf("spans = %v, want %v", spans, want)
	}
}

func TestFind_candidatesAreCappedAtThreeAndSkipUnrelatedLines(t *testing.T) {
	data := []byte("port 1\nport 2\nport 3\nport 4\nzzzzzz\n")
	_, err := Find(data, "port:", Occurrence{})
	if err == nil || len(err.Candidates) != 3 {
		t.Fatalf("candidates = %+v, want exactly 3", err)
	}
	for _, c := range err.Candidates {
		if c.Text == "zzzzzz" {
			t.Fatalf("unrelated line listed: %+v", err.Candidates)
		}
	}
}

func TestFind_ambiguousContextLinesAreCutAt200Characters(t *testing.T) {
	long := strings.Repeat("x", 300)
	_, err := Find([]byte(long+"\nfoo\nfoo\n"), "foo", Occurrence{})
	if err == nil || len(err.Matches) != 2 {
		t.Fatalf("err = %+v, want 2 matches", err)
	}
	if first := strings.SplitN(err.Matches[0].Ctx, "\n", 2)[0]; len(first) != 200 {
		t.Fatalf("context line is %d characters, want 200", len(first))
	}
}

func TestFind_candidateTextIsCutAt200Characters(t *testing.T) {
	_, err := Find([]byte("port: "+strings.Repeat("9", 300)+"\n"), "port: "+strings.Repeat("9", 299)+"8", Occurrence{})
	if err == nil || len(err.Candidates) != 1 || len([]rune(err.Candidates[0].Text)) != 200 {
		t.Fatalf("candidates = %+v, want one cut to 200 characters", err)
	}
}

func TestFind_reportsLinesWithoutCarriageReturns(t *testing.T) {
	_, err := Find([]byte("one\r\nfoo\r\nthree\r\nfoo\r\n"), "foo", Occurrence{})
	if err == nil || err.Matches[0].Ctx != "one\nfoo\nthree" {
		t.Fatalf("matches = %+v", err)
	}
	_, err = Find([]byte("port: 80\r\n"), "port:  80", Occurrence{})
	if err == nil || err.Candidates[0].Text != "port: 80" {
		t.Fatalf("candidates = %+v", err)
	}
}

func TestFindCapsAmbiguousMatchesAndSaysHowManyThereWere(t *testing.T) {
	data := []byte(strings.Repeat("x\n", 30))
	_, err := Find(data, "x", Occurrence{})
	if err == nil || err.Code != result.AmbiguousMatch || len(err.Matches) != 20 || err.MatchesTotal != 30 {
		t.Fatalf("err = %+v", err)
	}
	if err.Matches[19].Line != 20 {
		t.Errorf("the first 20 matches are kept, in order: last = %+v", err.Matches[19])
	}
	_, err = Find([]byte(strings.Repeat("x\n", 20)), "x", Occurrence{})
	if len(err.Matches) != 20 || err.MatchesTotal != 0 {
		t.Errorf("exactly 20 matches are not truncated: %d, total %d", len(err.Matches), err.MatchesTotal)
	}
}

// The nearest candidate for a multi-line old is a window of the same number of lines, so the
// line that differs is visible, not just the first line that matched.
func TestCandidatesCompareTheWholeOfAMultiLineOld(t *testing.T) {
	data := []byte("func a() {\n  y\n}\nfunc b() {\n  z\n}\n")
	_, err := Find(data, "func a() {\n  x\n}", Occurrence{})
	if err == nil || err.Code != result.NoMatch || len(err.Candidates) == 0 {
		t.Fatalf("err = %+v", err)
	}
	if got := err.Candidates[0]; got.Line != 1 || got.Text != "func a() {\n  y\n}" {
		t.Errorf("best candidate = %+v", got)
	}
}

func TestCandidatesOmitUnrelatedLines(t *testing.T) {
	_, err := Find([]byte("alpha\nbeta\n"), "alqq zzzz", Occurrence{}) // shares only the bigram "al"
	if err == nil || err.Code != result.NoMatch || len(err.Candidates) != 0 {
		t.Fatalf("err = %+v", err)
	}
}

func TestCandidatesStripCRAndClipEveryLineOfAWindow(t *testing.T) {
	long := strings.Repeat("é", 300)
	data := []byte("first line\r\n" + long + "\r\n")
	_, err := Find(data, "first line!\n"+long+"!", Occurrence{})
	if err == nil || len(err.Candidates) == 0 {
		t.Fatalf("err = %+v", err)
	}
	if want := "first line\n" + strings.Repeat("é", 200); err.Candidates[0].Text != want {
		t.Errorf("text = %q", err.Candidates[0].Text)
	}
}

// The parser never sends occurrence 0, but Find must not depend on that.
func TestFindRejectsAnOccurrenceBelowOne(t *testing.T) {
	for _, n := range []int{0, -1} {
		_, err := Find([]byte("x\n"), "x", Occurrence{Kind: OccNth, N: n})
		if err == nil || err.Code != result.InvalidField {
			t.Errorf("N=%d: err = %+v", n, err)
		}
	}
}
