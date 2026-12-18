package edit

import (
	"github.com/spekGod/open-write/internal/hash"
	"github.com/spekGod/open-write/internal/text"
)

// LineSpan returns the byte span of lines a through b inclusive (1-based), terminators included.
// ok is false unless 1 <= a <= b <= the number of lines.
func LineSpan(data []byte, a, b int) (sp Span, ok bool) {
	lines := text.SplitLines(data)
	if a < 1 || a > b || b > len(lines) {
		return Span{}, false
	}
	for _, l := range lines[:a-1] {
		sp.Start += len(l)
	}
	sp.End = sp.Start
	for _, l := range lines[a-1 : b] {
		sp.End += len(l)
	}
	return sp, true
}

// Guard is the proof an agent gives that the lines it targets are unchanged: the hash of
// their bytes, or their text. Exactly one is set.
type Guard struct {
	RangeHash string
	Expect    string
	HasExpect bool
}

// OK reports whether seg, the bytes of the guarded lines, still matches the guard.
// Expect is compared byte for byte, except that it may omit seg's final newline (LF or CRLF).
func (g Guard) OK(seg []byte) bool {
	if !g.HasExpect {
		return hash.Short(seg) == g.RangeHash
	}
	got := string(seg)
	return got == g.Expect || got == g.Expect+"\n" || got == g.Expect+"\r\n"
}
