package edit

import (
	"sort"
	"strings"

	"github.com/spekGod/open-write/internal/result"
)

// minSimilarity is the lowest Dice score a line (or window of lines) needs to be offered as a candidate.
const minSimilarity = 0.3

// candidates returns up to three windows of data most similar to old. A window has as many lines
// as old, so the line that differs is visible; its text is those lines, each cut to 200 characters.
func candidates(data []byte, old string) []result.Candidate {
	type scored struct {
		c     result.Candidate
		score float64
	}
	want := strings.Split(strings.TrimSuffix(old, "\n"), "\n")
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	ref := strings.Join(want, "\n")
	var all []scored
	for i := 0; i+len(want) <= len(lines); i++ {
		win := lines[i : i+len(want)]
		if sc := dice(ref, strings.Join(win, "\n")); sc >= minSimilarity {
			clipped := make([]string, len(win))
			for k, l := range win {
				clipped[k] = clip(l)
			}
			all = append(all, scored{result.Candidate{Line: i + 1, Text: strings.Join(clipped, "\n")}, sc})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].score > all[j].score })
	var out []result.Candidate
	for _, s := range all[:min(3, len(all))] {
		out = append(out, s.c)
	}
	return out
}

// dice is the Dice coefficient of the character bigrams of a and b.
func dice(a, b string) float64 {
	if a == b {
		return 1
	}
	ba, bb := bigrams(a), bigrams(b)
	if len(ba)+len(bb) == 0 {
		return 0
	}
	common := 0
	for g, n := range ba {
		common += min(n, bb[g])
	}
	return 2 * float64(common) / float64(sum(ba)+sum(bb))
}

func bigrams(s string) map[string]int {
	r := []rune(s)
	m := map[string]int{}
	for i := 0; i+1 < len(r); i++ {
		m[string(r[i:i+2])]++
	}
	return m
}

func sum(m map[string]int) (n int) {
	for _, c := range m {
		n += c
	}
	return n
}
