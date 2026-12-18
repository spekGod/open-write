package edit

import "testing"

func TestStyle(t *testing.T) {
	cases := []struct {
		name, data string
		crlf, ok   bool // ok: the file is uniformly one style
	}{
		{"all LF", "a\nb\n", false, true},
		{"all CRLF", "a\r\nb\r\n", true, true},
		{"CRLF without final newline", "a\r\nb", true, true},
		{"mixed", "a\r\nb\nc\r\n", false, false},
		{"mixed starting LF", "a\nb\r\n", false, false},
		{"no newline at all", "abc", false, false},
		{"empty", "", false, false},
		{"lone CR is not a newline", "a\rb", false, false},
		{"lone CRs in an LF file", "a\rb\nc\n", false, true},
		{"CR before a CRLF", "a\r\r\nb\r\n", true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			crlf, ok := Style([]byte(c.data))
			if ok != c.ok || (ok && crlf != c.crlf) {
				t.Errorf("Style(%q) = crlf %v, uniform %v; want crlf %v, uniform %v", c.data, crlf, ok, c.crlf, c.ok)
			}
		})
	}
}

func TestToStyle(t *testing.T) {
	cases := []struct {
		name, in string
		crlf     bool
		want     string
	}{
		{"LF to CRLF", "a\nb\n", true, "a\r\nb\r\n"},
		{"CRLF stays CRLF", "a\r\nb\r\n", true, "a\r\nb\r\n"},
		{"CRLF to LF", "a\r\nb\r\n", false, "a\nb\n"},
		{"LF stays LF", "a\nb", false, "a\nb"},
		{"mixed input becomes uniform", "a\r\nb\nc", true, "a\r\nb\r\nc"},
		{"lone CR is kept", "a\rb\n", true, "a\rb\r\n"},
		{"no newline", "abc", true, "abc"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ToStyle(c.in, c.crlf); got != c.want {
				t.Errorf("ToStyle(%q, %v) = %q, want %q", c.in, c.crlf, got, c.want)
			}
		})
	}
}
