package edit

import (
	"reflect"
	"testing"

	"github.com/spekGod/open-write/internal/result"
)

func hitsOf(t *testing.T, data, old, repl string, occ Occurrence, m Mode) []Hit {
	t.Helper()
	hits, err := FindPattern([]byte(data), old, repl, occ, m)
	if err != nil {
		t.Fatalf("unexpected error: %+v", err)
	}
	return hits
}

func TestFindPattern_wordMatchesOnlyWholeWords(t *testing.T) {
	data := "fmtPrice myfmtPrice fmtPriceExtra fmtPrice()"
	got := hitsOf(t, data, "fmtPrice", "price", Occurrence{Kind: OccAll}, Mode{Word: true})
	want := []Hit{{Span{0, 8}, "price"}, {Span{34, 42}, "price"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hits = %v, want %v", got, want)
	}
}

func TestFindPattern_wordTreatsUnderscoreAndDigitsAsWordCharacters(t *testing.T) {
	data := "a_b a_b1 _a_b a_b"
	got := hitsOf(t, data, "a_b", "X", Occurrence{Kind: OccAll}, Mode{Word: true})
	want := []Hit{{Span{0, 3}, "X"}, {Span{14, 17}, "X"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hits = %v, want %v", got, want)
	}
}

func TestFindPattern_wordAroundAPunctuationEdgeOnlyChecksTheWordEdge(t *testing.T) {
	// "$x" starts with a non-word byte, so only its end needs a boundary.
	got := hitsOf(t, "a$x $xy $x", "$x", "$z", Occurrence{Kind: OccAll}, Mode{Word: true})
	want := []Hit{{Span{1, 3}, "$z"}, {Span{8, 10}, "$z"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hits = %v, want %v", got, want)
	}
}

func TestFindPattern_wordTwoMatchesIsAmbiguousByDefault(t *testing.T) {
	_, err := FindPattern([]byte("foo x foo"), "foo", "bar", Occurrence{}, Mode{Word: true})
	if err == nil || err.Code != result.AmbiguousMatch {
		t.Fatalf("err = %+v, want ambiguous_match", err)
	}
}

func TestFindPattern_regexExpandsCaptureGroupsInTheReplacement(t *testing.T) {
	got := hitsOf(t, "v1.2 and v10.30", `v(\d+)\.(\d+)`, "$2.$1", Occurrence{Kind: OccAll}, Mode{Regex: true})
	want := []Hit{{Span{0, 4}, "2.1"}, {Span{9, 15}, "30.10"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hits = %v, want %v", got, want)
	}
}

func TestFindPattern_regexNamedGroupsAndLiteralDollar(t *testing.T) {
	got := hitsOf(t, "cost: 5", `(?P<n>\d+)`, "$$${n}", Occurrence{}, Mode{Regex: true})
	want := []Hit{{Span{6, 7}, "$5"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hits = %v, want %v", got, want)
	}
}

func TestFindPattern_regexInlineFlagsWork(t *testing.T) {
	got := hitsOf(t, "a\nb\n", `(?m)^b$`, "B", Occurrence{}, Mode{Regex: true})
	want := []Hit{{Span{2, 3}, "B"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hits = %v, want %v", got, want)
	}
}

func TestFindPattern_invalidRegexIsInvalidField(t *testing.T) {
	_, err := FindPattern([]byte("x"), "(", "", Occurrence{}, Mode{Regex: true})
	if err == nil || err.Code != result.InvalidField {
		t.Fatalf("err = %+v, want invalid_field", err)
	}
}

func TestFindPattern_regexEmptyMatchesDoNotCount(t *testing.T) {
	_, err := FindPattern([]byte("abc"), `x*`, "-", Occurrence{Kind: OccAll}, Mode{Regex: true})
	if err == nil || err.Code != result.NoMatch {
		t.Fatalf("err = %+v, want no_match", err)
	}
}

func TestFindPattern_wordPlusRegexWrapsTheWholePatternInBoundaries(t *testing.T) {
	got := hitsOf(t, "price myprice pricey price2 price", `price|cost`, "X", Occurrence{Kind: OccAll}, Mode{Word: true, Regex: true})
	want := []Hit{{Span{0, 5}, "X"}, {Span{28, 33}, "X"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hits = %v, want %v", got, want)
	}
}

func TestFindPattern_nthOccurrencePicksOneHit(t *testing.T) {
	got := hitsOf(t, "ab ab ab", "ab", "X", Occurrence{Kind: OccNth, N: 2}, Mode{Word: true})
	want := []Hit{{Span{3, 5}, "X"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hits = %v, want %v", got, want)
	}
}
