package hash

import "testing"

// Spec 5.7: lines A..B inclusive, with terminators; no terminator on an unterminated last line.
func TestRangeIncludesTerminatorsExceptUnterminatedLast(t *testing.T) {
	got, err := Range([]byte("one\ntwo\nthree"), 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "two\nthree" {
		t.Fatalf("got %q", got)
	}
}

// Spec 7.4: a range must satisfy 1 <= a <= b <= line count; an empty file has zero lines.
func TestRangeOutOfBounds(t *testing.T) {
	b := []byte("one\ntwo\nthree")
	cases := []struct {
		in   []byte
		a, z int
	}{
		{b, 0, 1},
		{b, 2, 4},
		{b, 3, 2},
		{nil, 1, 1},
	}
	for _, c := range cases {
		if _, err := Range(c.in, c.a, c.z); err != ErrOutOfBounds {
			t.Errorf("Range(%q, %d, %d) err = %v, want ErrOutOfBounds", c.in, c.a, c.z, err)
		}
	}
}

// Spec 7.4: a line includes its terminator ("\r" stays in the line); blank lines are lines;
// a final "\n" does not create an extra empty line.
func TestRangeLineSplitting(t *testing.T) {
	cases := []struct {
		in   string
		a, z int
		want string
	}{
		{"a\r\nb", 1, 1, "a\r\n"},
		{"a\n\nb\n", 2, 2, "\n"},
		{"a\n\nb\n", 3, 3, "b\n"},
	}
	for _, c := range cases {
		got, err := Range([]byte(c.in), c.a, c.z)
		if err != nil || string(got) != c.want {
			t.Errorf("Range(%q, %d, %d) = %q, %v; want %q", c.in, c.a, c.z, got, err, c.want)
		}
	}
	if _, err := Range([]byte("a\n\nb\n"), 4, 4); err != ErrOutOfBounds {
		t.Errorf("line 4 of a 3-line file: err = %v, want ErrOutOfBounds", err)
	}
}

func TestDisplay(t *testing.T) {
	b := []byte("hello\n")
	if got := Display(b, false); got != "5891b5b522d5" {
		t.Fatalf("short display = %s", got)
	}
	if got := Display(b, true); got != "5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03" {
		t.Fatalf("full display = %s", got)
	}
}

// Reference values from `printf 'hello\n' | shasum -a 256`.
func TestFullAndShort(t *testing.T) {
	b := []byte("hello\n")
	if got := Full(b); got != "5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03" {
		t.Fatalf("Full = %s", got)
	}
	if got := Short(b); got != "5891b5b522d5" {
		t.Fatalf("Short = %s", got)
	}
}
