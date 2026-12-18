package edit

import (
	"testing"

	"github.com/spekGod/open-write/internal/result"
)

func TestTolerantFindsAcrossIndentAndSpacing(t *testing.T) {
	data := []byte("x\n\tfoo(  a,\tb)  \ny\n")
	sp, fuzzy, err := FindTolerant(data, "foo( a, b)")
	if err != nil {
		t.Fatalf("err = %+v", err)
	}
	// the whole line's content: from its first byte to just before the newline
	if !fuzzy || string(data[sp.Start:sp.End]) != "\tfoo(  a,\tb)  " {
		t.Errorf("fuzzy %v, span = %q", fuzzy, data[sp.Start:sp.End])
	}
}

func TestTolerantUsesAnExactMatchWhenThereIsOne(t *testing.T) {
	data := []byte("a\nfoo(a)\nb\n")
	sp, fuzzy, err := FindTolerant(data, "foo(a)")
	if err != nil || fuzzy || string(data[sp.Start:sp.End]) != "foo(a)" {
		t.Errorf("span %q fuzzy %v err %+v, want the exact match, not fuzzy", data[sp.Start:sp.End], fuzzy, err)
	}
}

func TestTolerantDoesNotHideAnExactAmbiguity(t *testing.T) {
	_, _, err := FindTolerant([]byte("x\nx\n"), "x")
	if err == nil || err.Code != result.AmbiguousMatch {
		t.Errorf("err = %+v, want the exact ambiguous_match", err)
	}
}

func TestTolerantMultiLineBlankLinesMustMatch(t *testing.T) {
	data := []byte("head\n  a  b\n\n\tc\ntail\n")
	sp, fuzzy, err := FindTolerant(data, "a b\n\nc")
	if err != nil || !fuzzy || string(data[sp.Start:sp.End]) != "  a  b\n\n\tc" {
		t.Fatalf("span %q fuzzy %v err %+v", data[sp.Start:sp.End], fuzzy, err)
	}
	if _, _, err := FindTolerant(data, "a b\nc"); err == nil || err.Code != result.NoMatch {
		t.Errorf("a missing blank line: err = %+v, want no_match", err)
	}
	if _, _, err := FindTolerant(data, "a b\n\n\nc"); err == nil || err.Code != result.NoMatch {
		t.Errorf("an extra blank line: err = %+v, want no_match", err)
	}
}

func TestTolerantOldEndingInANewlineTakesTheNewlineToo(t *testing.T) {
	data := []byte("a\n  b  \nc\n")
	sp, _, err := FindTolerant(data, "b\n")
	if err != nil || string(data[sp.Start:sp.End]) != "  b  \n" {
		t.Errorf("span %q err %+v", data[sp.Start:sp.End], err)
	}
}

func TestTolerantMatchesALineWithoutAFinalNewline(t *testing.T) {
	data := []byte("a\n  b   c")
	sp, fuzzy, err := FindTolerant(data, "b c")
	if err != nil || !fuzzy || string(data[sp.Start:sp.End]) != "  b   c" {
		t.Errorf("span %q fuzzy %v err %+v", data[sp.Start:sp.End], fuzzy, err)
	}
}

func TestTolerantCRLFFile(t *testing.T) {
	data := []byte("a\r\n\tfoo(  x )\r\nb\r\n")
	sp, fuzzy, err := FindTolerant(data, "foo( x )\r\n")
	if err != nil || !fuzzy || string(data[sp.Start:sp.End]) != "\tfoo(  x )\r\n" {
		t.Errorf("span %q fuzzy %v err %+v", data[sp.Start:sp.End], fuzzy, err)
	}
}

func TestTolerantAmbiguousListsTheMatches(t *testing.T) {
	data := []byte("\tx  =  1\nmid\n    x   = 1\n")
	_, _, err := FindTolerant(data, "x = 1")
	if err == nil || err.Code != result.AmbiguousMatch || len(err.Matches) != 2 || err.Matches[0].Line != 1 || err.Matches[1].Line != 3 {
		t.Errorf("err = %+v, want ambiguous_match at lines 1 and 3", err)
	}
}

func TestTolerantNoMatchKeepsTheCandidates(t *testing.T) {
	_, _, err := FindTolerant([]byte("alpha beta\ngamma\n"), "alpha betx")
	if err == nil || err.Code != result.NoMatch || len(err.Candidates) == 0 {
		t.Errorf("err = %+v, want no_match with candidates", err)
	}
}

func TestTolerantCollapsesInnerWhitespaceOnlyWithinALine(t *testing.T) {
	// "a b" must not match "ab": collapsing never removes a separator
	if _, _, err := FindTolerant([]byte("ab\n"), "a b"); err == nil || err.Code != result.NoMatch {
		t.Errorf("err = %+v, want no_match", err)
	}
}

func TestReindentMovesNewToTheFilesIndentation(t *testing.T) {
	cases := []struct {
		name, old, new, file, want string
	}{
		{"old unindented, file indented", "foo( )", "bar()\nbaz()", "\t\tfoo(  )\n", "\t\tbar()\n\t\tbaz()"},
		{"old indented with spaces, file with a tab", "    foo( )", "    bar()\n        baz()\nplain", "\tfoo(  )\n", "\tbar()\n\t    baz()\nplain"},
		{"same indent leaves new alone", "  foo( )", "  bar()", "  foo(  )\n", "  bar()"},
		{"blank lines get no trailing whitespace", "foo( )", "a\n\nb", "\tfoo(  )\n", "\ta\n\n\tb"},
		{"CRLF text keeps its line breaks", "foo( )", "a\r\nb", "\tfoo(  )\r\n", "\ta\r\n\tb"},
	}
	for _, c := range cases {
		data := []byte(c.file)
		sp, _, err := FindTolerant(data, c.old)
		if err != nil {
			t.Errorf("%s: %+v", c.name, err)
			continue
		}
		if got := Reindent(c.old, c.new, data, sp); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSpanLinesGivesTheRealLineRange(t *testing.T) {
	data := []byte("a\n  b\n  c\nd\n")
	for _, c := range []struct {
		old  string
		want [2]int
	}{{"b\nc", [2]int{2, 3}}, {"b\nc\n", [2]int{2, 3}}, {"d", [2]int{4, 4}}} {
		sp, _, err := FindTolerant(data, c.old)
		if err != nil {
			t.Fatal(err)
		}
		if got := SpanLines(data, sp); got != c.want {
			t.Errorf("%q: lines %v, want %v", c.old, got, c.want)
		}
	}
}

// FindTolerant never panics, and a span it returns lies inside the data on whole lines when fuzzy.
func FuzzFindTolerant(f *testing.F) {
	f.Add("a\n  b  c\nd\n", "b c")
	f.Add("\tx\r\n\ty\r\n", "x\r\ny")
	f.Add("", "x")
	f.Add("a\n\n\nb", "a\n\nb")
	f.Fuzz(func(t *testing.T, data, old string) {
		if old == "" {
			return
		}
		sp, fuzzy, err := FindTolerant([]byte(data), old)
		if err != nil {
			return
		}
		if sp.Start < 0 || sp.End < sp.Start || sp.End > len(data) {
			t.Fatalf("span %+v outside %q", sp, data)
		}
		if fuzzy && sp.Start > 0 && data[sp.Start-1] != '\n' {
			t.Fatalf("a fuzzy span must start on a line start: %+v in %q", sp, data)
		}
		_ = SpanLines([]byte(data), sp)
		_ = Reindent(old, "n", []byte(data), sp)
	})
}

// A CRLF line's "\r" is part of its line break: a match without a trailing newline stops before
// it, so a replacement without one cannot leave a bare "\n" behind (review finding).
func TestTolerantSpanLeavesTheCRBeforeTheNewlineAlone(t *testing.T) {
	data := []byte("a\r\n  foo(  a)\r\nb\r\n")
	sp, fuzzy, err := FindTolerant(data, "foo( a)")
	if err != nil || !fuzzy || string(data[sp.Start:sp.End]) != "  foo(  a)" {
		t.Errorf("span %q fuzzy %v err %+v, want the text without its \\r", data[sp.Start:sp.End], fuzzy, err)
	}
	sp, _, err = FindTolerant(data, "foo( a)\n")
	if err != nil || string(data[sp.Start:sp.End]) != "  foo(  a)\r\n" {
		t.Errorf("with a trailing newline in old: span %q err %+v, want the whole CRLF break", data[sp.Start:sp.End], err)
	}
}
