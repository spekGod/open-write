package config

import "testing"

func checkMatch(t *testing.T, yes, no [][2]string) {
	t.Helper()
	for _, c := range yes {
		if !Match(c[0], c[1]) {
			t.Errorf("Match(%q, %q) = false, want true", c[0], c[1])
		}
	}
	for _, c := range no {
		if Match(c[0], c[1]) {
			t.Errorf("Match(%q, %q) = true, want false", c[0], c[1])
		}
	}
}

// Spec 11: `**` matches across segments; as a whole segment it also matches zero segments.
func TestMatchDoubleStar(t *testing.T) {
	checkMatch(t,
		[][2]string{
			{"src/**", "src/a/b.go"}, {"src/**", "src"},
			{"**/.env", ".env"}, {"**/.env", "app/.env"}, {"**/.env.*", "a/.env.local"},
			{"**/.git/**", ".git/config"},
		},
		[][2]string{{"src/**", "srcx/a"}, {"**/.env", ".envrc"}},
	)
}

// Spec 11: `?` matches one character.
func TestMatchQuestionMark(t *testing.T) {
	checkMatch(t,
		[][2]string{{"?.txt", "a.txt"}},
		[][2]string{{"?.txt", "ab.txt"}, {"a?b", "a/b"}},
	)
}

// Spec 11: `*` matches within one path segment.
func TestMatchStarStaysInSegment(t *testing.T) {
	checkMatch(t,
		[][2]string{{"*.go", "main.go"}},
		[][2]string{{"*.go", "cmd/main.go"}},
	)
}
