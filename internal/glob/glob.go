// Package glob matches slash-separated relative paths against patterns where ** stands for any
// number of directories. It is pure: no I/O.
package glob

import (
	"path"
	"strings"
)

// Valid reports whether pattern is a usable pattern: relative, free of ".." and of bad bracket syntax.
func Valid(pattern string) bool {
	if pattern == "" || strings.HasPrefix(pattern, "/") {
		return false
	}
	for _, seg := range strings.Split(pattern, "/") {
		if seg == ".." || seg == "" {
			return false
		}
		if _, err := path.Match(seg, ""); err != nil {
			return false
		}
	}
	return true
}

// Match reports whether the slash-separated relative path name matches pattern. A segment is
// matched with path.Match; the segment ** matches zero or more whole segments.
func Match(pattern, name string) bool {
	return match(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func match(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for len(pat) > 1 && pat[1] == "**" {
				pat = pat[1:]
			}
			if len(pat) == 1 {
				return len(name) > 0 // a trailing ** needs at least one segment, so it names files only
			}
			for i := 0; i <= len(name); i++ {
				if match(pat[1:], name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, _ := path.Match(pat[0], name[0]); !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}

// Root is the longest leading run of pattern segments with no wildcard, where a walk can start.
// It is "" when the pattern starts with a wildcard, and never includes the last segment.
func Root(pattern string) string {
	segs := strings.Split(pattern, "/")
	var keep []string
	for _, s := range segs[:len(segs)-1] {
		if strings.ContainsAny(s, `*?[\`) {
			break
		}
		keep = append(keep, s)
	}
	return strings.Join(keep, "/")
}
