package edit

import (
	"bytes"
	"regexp"

	"github.com/spekGod/open-write/internal/result"
)

// Mode says how old is read: Word keeps only matches not touched by a word character, Regex reads
// old as a Go (RE2) pattern. With neither, old is literal.
type Mode struct{ Word, Regex bool }

// Hit is one selected match and the text that replaces it.
type Hit struct {
	Span Span
	Repl string
}

// FindPattern is Find for word and regex matching. In regex mode $1, ${name} and $$ in repl expand
// from the match; otherwise repl is literal. Empty regex matches are ignored.
func FindPattern(data []byte, old, repl string, occ Occurrence, m Mode) ([]Hit, *Err) {
	if e := badOccurrence(occ); e != nil {
		return nil, e
	}
	var spans []Span
	var repls []string
	if m.Regex {
		pat := old
		if m.Word {
			pat = `\b(?:` + old + `)\b`
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, &Err{Code: result.InvalidField, Msg: "invalid regex: " + err.Error()}
		}
		for _, loc := range re.FindAllSubmatchIndex(data, -1) {
			if loc[0] == loc[1] {
				continue
			}
			spans = append(spans, Span{loc[0], loc[1]})
			repls = append(repls, string(re.Expand(nil, []byte(repl), data, loc)))
		}
	} else {
		spans = wordSpans(data, old)
		for range spans {
			repls = append(repls, repl)
		}
	}
	if len(spans) == 0 {
		e := &Err{Code: result.NoMatch, Msg: "old text not found"}
		if !m.Regex {
			e.Candidates = candidates(data, old)
		}
		return nil, e
	}
	idx, e := choose(data, spans, occ)
	if e != nil {
		return nil, e
	}
	hits := make([]Hit, len(idx))
	for i, j := range idx {
		hits[i] = Hit{spans[j], repls[j]}
	}
	return hits, nil
}

// wordSpans finds old where the byte before it and the byte after it are not word characters. An
// edge of old that is itself not a word character needs no check.
func wordSpans(data []byte, old string) []Span {
	var out []Span
	for off := 0; ; {
		i := bytes.Index(data[off:], []byte(old))
		if i < 0 {
			return out
		}
		start, end := off+i, off+i+len(old)
		leftOK := !isWord(old[0]) || start == 0 || !isWord(data[start-1])
		rightOK := !isWord(old[len(old)-1]) || end == len(data) || !isWord(data[end])
		if leftOK && rightOK {
			out = append(out, Span{start, end})
			off = end
		} else {
			off = start + 1
		}
	}
}

func isWord(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}
