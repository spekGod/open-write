package config

import "strings"

// Policy decides which root-relative paths open-write may touch (spec section 11).
// Allow and Deny are user-configured. hard patterns can never be overridden;
// soft patterns are default denies that a matching Allow pattern clears.
type Policy struct {
	Allow []string
	Deny  []string
	hard  []string
	soft  []string
}

// Default returns the built-in policy.
func Default() Policy {
	return Policy{
		hard: []string{"**/.git", "**/.git/**", ".open-write", ".open-write/**", ".open-write.json"},
		soft: []string{"**/.env", "**/.env.*"},
	}
}

// Check reports whether rel may be touched.
func (p Policy) Check(rel string) bool {
	if matchAny(p.hard, strings.ToLower(rel)) || matchAny(p.Deny, rel) {
		return false
	}
	allowed := matchAny(p.Allow, rel)
	if len(p.Allow) > 0 && !allowed {
		return false
	}
	return allowed || !matchAny(p.soft, rel)
}

func matchAny(patterns []string, rel string) bool {
	for _, pat := range patterns {
		if Match(pat, rel) {
			return true
		}
	}
	return false
}
