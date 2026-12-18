package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spekGod/open-write/internal/result"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".open-write.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestLoadReadsAllowDenyAndLimits(t *testing.T) {
	root := writeConfig(t, `{
  "allow": ["src/**", "docs/**"],
  "deny": ["**/*.pem", "secrets/**"],
  "max_file_bytes": 1000,
  "journal": {"keep": 7, "max_entry_file_bytes": 500}
}`)
	s, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %+v", err)
	}
	if !reflect.DeepEqual(s.Policy.Allow, []string{"src/**", "docs/**"}) || !reflect.DeepEqual(s.Policy.Deny, []string{"**/*.pem", "secrets/**"}) {
		t.Errorf("policy = allow %v deny %v", s.Policy.Allow, s.Policy.Deny)
	}
	if want := (Limits{MaxFile: 1000, MaxStoredFile: 500, Keep: 7}); s.Limits != want {
		t.Errorf("limits = %+v, want %+v", s.Limits, want)
	}
	if s.Policy.Check("src/a.go") != true || s.Policy.Check("lib/a.go") != false || s.Policy.Check("src/k.pem") != false {
		t.Error("the loaded policy must apply allow and deny")
	}
	if s.Policy.Check(".git/config") || s.Policy.Check(".open-write.json") {
		t.Error("the built-in denies must survive loading")
	}
}

func TestLoadAbsentFileGivesDefaults(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("Load: %+v", err)
	}
	if want := (Limits{MaxFile: 67108864, MaxStoredFile: 5242880, Keep: 50}); s.Limits != want {
		t.Errorf("limits = %+v, want %+v", s.Limits, want)
	}
	if !s.Policy.Check("a.txt") || s.Policy.Check(".env") {
		t.Error("an absent file must give the built-in policy")
	}
}

func TestLoadRejectsABadConfig(t *testing.T) {
	cases := map[string]string{
		"not json":               `{`,
		"trailing data":          `{} {}`,
		"unknown key":            `{"alow": ["a"]}`,
		"unknown journal key":    `{"journal": {"kepe": 3}}`,
		"allow not a list":       `{"allow": "src/**"}`,
		"allow has a non-string": `{"allow": [1]}`,
		"zero max_file_bytes":    `{"max_file_bytes": 0}`,
		"negative max_file":      `{"max_file_bytes": -5}`,
		"zero keep":              `{"journal": {"keep": 0}}`,
		"zero entry bytes":       `{"journal": {"max_entry_file_bytes": 0}}`,
		"null":                   `null`,
		"an array":               `[]`,
		"empty allow pattern":    `{"allow": [""]}`,
		"empty deny pattern":     `{"deny": ["a", ""]}`,
		"unclosed class":         `{"allow": ["src/[a"]}`,
		"trailing backslash":     `{"deny": ["x\\"]}`,
	}
	for name, content := range cases {
		_, err := Load(writeConfig(t, content))
		if err == nil || err.Code != result.InvalidField || !strings.Contains(err.Msg, ".open-write.json") {
			t.Errorf("%s: err = %+v, want invalid_field naming .open-write.json", name, err)
		}
	}
}

func TestLoadRefusesAConfigThatIsNotARegularFile(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".open-write.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err == nil || err.Code != result.InvalidField {
		t.Errorf("err = %+v, want invalid_field", err)
	}
	other := filepath.Join(t.TempDir(), "real.json")
	os.WriteFile(other, []byte(`{}`), 0o644)
	linked := t.TempDir()
	if err := os.Symlink(other, filepath.Join(linked, ".open-write.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(linked); err == nil || err.Code != result.InvalidField {
		t.Errorf("a symlinked config: err = %+v, want invalid_field", err)
	}
}
