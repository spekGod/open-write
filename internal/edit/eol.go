package edit

import "strings"

// Style reports a file's line-ending style. uniform is true only when the file has newlines and
// every one is "\r\n" (crlf) or every one is a bare "\n". A file with no newline, or a mix, is
// not uniform and gets no conversion, and crlf is false: text added to it ends in a bare "\n".
// A lone "\r" is not a newline.
func Style(data []byte) (crlf, uniform bool) {
	s := string(data)
	all := strings.Count(s, "\n")
	if all == 0 {
		return false, false
	}
	switch strings.Count(s, "\r\n") {
	case all:
		return true, true
	case 0:
		return false, true
	}
	return false, false
}

// ToStyle rewrites every newline in s ("\n" or "\r\n") to the given style.
func ToStyle(s string, crlf bool) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if crlf {
		s = strings.ReplaceAll(s, "\n", "\r\n")
	}
	return s
}
