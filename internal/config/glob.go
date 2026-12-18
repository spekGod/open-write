// Package config holds the path policy: glob matching and allow/deny rules.
package config

import (
	"errors"
	"path"
	"strings"
)

// checkPattern rejects a pattern that could never match what the author meant: an empty one, or a
// segment path.Match calls malformed (an unclosed [class, a trailing backslash).
func checkPattern(pattern string) error {
	if pattern == "" {
		return errors.New("must not be empty")
	}
	for _, seg := range strings.Split(pattern, "/") {
		if _, err := path.Match(seg, ""); err != nil {
			return err
		}
	}
	return nil
}

// Match reports whether rel (a root-relative path using "/") matches pattern.
// `*` and `?` match within one segment; a `**` segment matches zero or more segments.
func Match(pattern, rel string) bool {
	return matchSegs(strings.Split(pattern, "/"), strings.Split(rel, "/"))
}

func matchSegs(pat, segs []string) bool {
	if len(pat) == 0 {
		return len(segs) == 0
	}
	if pat[0] == "**" {
		for i := 0; i <= len(segs); i++ {
			if matchSegs(pat[1:], segs[i:]) {
				return true
			}
		}
		return false
	}
	if len(segs) == 0 {
		return false
	}
	ok, _ := path.Match(pat[0], segs[0])
	return ok && matchSegs(pat[1:], segs[1:])
}
