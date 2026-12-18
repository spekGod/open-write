package integrations_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// repoRoot walks up from the test's directory to the directory holding go.mod.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

func readFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

var agents = []string{"Codex", "Gemini CLI", "Cursor", "GitHub Copilot"}

func TestIntegrationsDoc(t *testing.T) {
	doc := readFile(t, "docs/integrations.md")
	parts := strings.Split(doc, "\n## ")
	sections := map[string]string{}
	for _, p := range parts[1:] {
		name, body, _ := strings.Cut(p, "\n")
		sections[strings.TrimSpace(name)] = body
	}
	for _, a := range agents {
		body, ok := sections[a]
		if !ok {
			t.Errorf("docs/integrations.md has no \"## %s\" section", a)
			continue
		}
		for _, sub := range []string{"### Instructions", "### MCP", "### Hook"} {
			if !strings.Contains(body, sub) {
				t.Errorf("section %q lacks %q", a, sub)
			}
		}
		if !strings.Contains(body, "Verified ") {
			t.Errorf("section %q has no \"Verified\" line naming the vendor docs it was checked against", a)
		}
	}
	for i, m := range regexp.MustCompile("(?s)```json\n(.*?)```").FindAllStringSubmatch(doc, -1) {
		if !json.Valid([]byte(m[1])) {
			t.Errorf("json block %d does not parse:\n%s", i+1, m[1])
		}
	}
	if !strings.Contains(strings.ToLower(doc), "merge") {
		t.Error("docs/integrations.md must tell users to merge into existing config files, not overwrite them")
	}
}

func TestSiteNavHasIntegrations(t *testing.T) {
	for _, page := range []string{"index", "agents", "reference", "benchmarks", "integrations"} {
		html := readFile(t, "site/"+page+".html")
		nav := regexp.MustCompile(`(?s)<nav>.*?</nav>`).FindString(html)
		if !strings.Contains(nav, `href="integrations.html"`) {
			t.Errorf("site/%s.html nav has no link to integrations.html", page)
		}
	}
}

func TestSiteIntegrationsAnchors(t *testing.T) {
	html := readFile(t, "site/integrations.html")
	ids := map[string]bool{}
	for _, m := range regexp.MustCompile(`id="([^"]+)"`).FindAllStringSubmatch(html, -1) {
		ids[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`href="#([^"]+)"`).FindAllStringSubmatch(html, -1) {
		if !ids[m[1]] {
			t.Errorf("site/integrations.html links to #%s, which does not exist", m[1])
		}
	}
	for _, a := range agents {
		if !strings.Contains(html, ">"+a+"</h2>") {
			t.Errorf("site/integrations.html has no heading for %s", a)
		}
	}
}

func TestReadmeLinksIntegrations(t *testing.T) {
	for _, f := range []string{"README.md", "docs/agents.md"} {
		if !strings.Contains(readFile(t, f), "integrations.md") {
			t.Errorf("%s does not link to integrations.md", f)
		}
	}
}
