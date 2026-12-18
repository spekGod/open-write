package config

import "testing"

// Spec 11: an explicit allow overrides the default .env deny; hard denies cannot be
// overridden; a non-empty allow list admits only matching paths.
func TestAllowRules(t *testing.T) {
	p := Default()
	p.Allow = []string{".env"}
	if !p.Check(".env") {
		t.Error("explicit allow should override default .env deny")
	}
	if p.Check("main.go") {
		t.Error("main.go is not in a non-empty allow list and should be denied")
	}

	p = Default()
	p.Allow = []string{".git/**"}
	if p.Check(".git/HEAD") {
		t.Error("hard deny must not be overridable")
	}

	p = Default()
	p.Allow = []string{"src/**"}
	p.Deny = append(p.Deny, "src/secret/**")
	if p.Check("src/secret/k.pem") {
		t.Error("deny wins over a broad allow")
	}
	if !p.Check("src/a.go") {
		t.Error("src/a.go is allowed")
	}
}

// Spec 11 built-in and default denies, applied at any depth (user-approved plan decision).
func TestDefaultPolicy(t *testing.T) {
	p := Default()
	for _, denied := range []string{
		".git/HEAD", ".git", "sub/.git/config", "sub/.git",
		".open-write", ".open-write/journal/x/meta.json", ".open-write.json",
		".env", "svc/.env.prod",
	} {
		if p.Check(denied) {
			t.Errorf("%s should be denied", denied)
		}
	}
	for _, ok := range []string{"main.go", "docs/.envrc", "env/.gitignore", ".gitignore", "sub/.open-write.json"} {
		if !p.Check(ok) {
			t.Errorf("%s should be allowed", ok)
		}
	}
}

// Spec 11 (review finding): the hard denies cannot be bypassed by case, which matters on
// case-insensitive filesystems. User patterns and the .env soft deny stay case-sensitive (user decision).
func TestHardDenyIgnoresCase(t *testing.T) {
	p := Default()
	for _, rel := range []string{".GIT/evil", "sub/.Git/config", ".OPEN-WRITE/journal/x", ".Open-Write.json", ".GIT"} {
		if p.Check(rel) {
			t.Errorf("Check(%q) = true, want denied", rel)
		}
	}
	if !p.Check(".ENV") {
		t.Errorf(".ENV stays allowed: the soft deny is case-sensitive")
	}
	u := Policy{Deny: []string{"Secret/**"}}
	if !u.Check("secret/a") {
		t.Errorf("user Deny patterns stay case-sensitive")
	}
}
