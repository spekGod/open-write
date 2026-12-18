package edit

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestLineSpan(t *testing.T) {
	cases := []struct {
		name string
		data string
		a, b int
		want Span
		ok   bool
	}{
		{"middle line", "a\nbb\nccc\n", 2, 2, Span{2, 5}, true},
		{"whole file", "a\nbb\nccc\n", 1, 3, Span{0, 9}, true},
		{"last line", "a\nbb\nccc\n", 3, 3, Span{5, 9}, true},
		{"unterminated last line", "a\nb", 2, 2, Span{2, 3}, true},
		{"multi-byte lines are byte offsets", "café\nx\n", 2, 2, Span{6, 8}, true},
		{"empty file has no lines", "", 1, 1, Span{}, false},
		{"zero start", "a\n", 0, 1, Span{}, false},
		{"reversed", "a\nb\n", 2, 1, Span{}, false},
		{"past the end", "a\nb\n", 1, 3, Span{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := LineSpan([]byte(c.data), c.a, c.b)
			if ok != c.ok || got != c.want {
				t.Errorf("LineSpan(%q, %d, %d) = %v, %v; want %v, %v", c.data, c.a, c.b, got, ok, c.want, c.ok)
			}
		})
	}
}

func TestGuardOK(t *testing.T) {
	const seg = "  foo(é)\nbar\n"
	cases := []struct {
		name  string
		data  string
		guard Guard
		want  bool
	}{
		{"expect exact", seg, Guard{Expect: seg, HasExpect: true}, true},
		{"expect without final newline", seg, Guard{Expect: "  foo(é)\nbar", HasExpect: true}, true},
		{"expect with different indent", seg, Guard{Expect: "foo(é)\nbar", HasExpect: true}, false},
		{"expect with trailing space", seg, Guard{Expect: "  foo(é) \nbar", HasExpect: true}, false},
		{"expect with an extra final newline on an unterminated line", "bar", Guard{Expect: "bar\n", HasExpect: true}, false},
		{"expect equal on an unterminated line", "bar", Guard{Expect: "bar", HasExpect: true}, true},
		{"expect without the CRLF terminator", "bar\r\n", Guard{Expect: "bar", HasExpect: true}, true},
		{"expect that is only a prefix of a line", "foobar\n", Guard{Expect: "foo", HasExpect: true}, false},
		{"empty expect matches a blank line", "\n", Guard{Expect: "", HasExpect: true}, true},
		{"empty expect does not match a text line", "x\n", Guard{Expect: "", HasExpect: true}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.guard.OK([]byte(c.data)); got != c.want {
				t.Errorf("OK(%q) = %v, want %v", c.data, got, c.want)
			}
		})
	}
}

func TestGuardRangeHashUsesTheSegmentBytes(t *testing.T) {
	sum := sha256.Sum256([]byte("b\n"))
	good := hex.EncodeToString(sum[:])[:12]
	if !(Guard{RangeHash: good}).OK([]byte("b\n")) {
		t.Error("correct range_hash rejected")
	}
	if (Guard{RangeHash: good}).OK([]byte("b")) {
		t.Error("range_hash must cover the terminator")
	}
	if (Guard{RangeHash: "000000000000"}).OK([]byte("b\n")) {
		t.Error("wrong range_hash accepted")
	}
}
