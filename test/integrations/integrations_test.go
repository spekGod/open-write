package integrations_test

import (
	"encoding/json"
	"os"
	"os/exec"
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

// runSync runs scripts/sync-integrations.sh in root (the repo, or a copy of it).
func runSync(t *testing.T, root string, check bool) (string, int) {
	t.Helper()
	args := []string{filepath.Join(root, "scripts", "sync-integrations.sh")}
	if check {
		args = append(args, "--check")
	}
	cmd := exec.Command("sh", args...)
	cmd.Env = append(os.Environ(), "OPEN_WRITE_ROOT="+root)
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("run sync: %v", err)
	}
	return string(out), code
}

// copyRepoSubset copies what the generator reads and writes into a temp root.
func copyRepoSubset(t *testing.T) string {
	t.Helper()
	src, dst := repoRoot(t), t.TempDir()
	for _, dir := range []string{"scripts", "skills", "integrations", ".claude"} {
		filepath.Walk(filepath.Join(src, dir), func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(src, p)
			if info.IsDir() {
				return os.MkdirAll(filepath.Join(dst, rel), 0o755)
			}
			b, _ := os.ReadFile(p)
			return os.WriteFile(filepath.Join(dst, rel), b, info.Mode())
		})
	}
	return dst
}

func TestSyncCheckClean(t *testing.T) {
	if out, code := runSync(t, repoRoot(t), true); code != 0 {
		t.Fatalf("--check on the repo exited %d:\n%s", code, out)
	}
}

func TestSyncCheckDetectsStale(t *testing.T) {
	root := copyRepoSubset(t)
	skill := filepath.Join(root, "skills", "open-write", "SKILL.md")
	b, _ := os.ReadFile(skill)
	os.WriteFile(skill, append(b, []byte("\n- A new rule.\n")...), 0o644)
	out, code := runSync(t, root, true)
	if code != 1 {
		t.Fatalf("--check exited %d, want 1:\n%s", code, out)
	}
	if !strings.Contains(out, ".claude/skills/open-write/SKILL.md") {
		t.Errorf("--check did not name the stale file:\n%s", out)
	}
	if got, _ := os.ReadFile(filepath.Join(root, ".claude", "skills", "open-write", "SKILL.md")); strings.Contains(string(got), "A new rule") {
		t.Error("--check must not write")
	}
}

func TestSyncIdempotent(t *testing.T) {
	root := copyRepoSubset(t)
	skill := filepath.Join(root, "skills", "open-write", "SKILL.md")
	b, _ := os.ReadFile(skill)
	os.WriteFile(skill, append(b, []byte("\n- A new rule.\n")...), 0o644)
	if out, code := runSync(t, root, false); code != 0 {
		t.Fatalf("sync exited %d:\n%s", code, out)
	}
	if out, code := runSync(t, root, true); code != 0 {
		t.Fatalf("--check after sync exited %d:\n%s", code, out)
	}
	got, _ := os.ReadFile(filepath.Join(root, ".claude", "skills", "open-write", "SKILL.md"))
	if !strings.Contains(string(got), "A new rule") {
		t.Error("sync did not update the generated copy")
	}
}

var instructionFiles = []string{
	"integrations/codex/AGENTS.md",
	"integrations/gemini/GEMINI.md",
	"integrations/cursor/.cursor/rules/open-write.mdc",
	"integrations/copilot/.github/copilot-instructions.md",
}

func TestIntegrationJSONParses(t *testing.T) {
	root := repoRoot(t)
	n := 0
	filepath.Walk(filepath.Join(root, "integrations"), func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".json") {
			return nil
		}
		n++
		b, _ := os.ReadFile(p)
		if !json.Valid(b) {
			t.Errorf("%s is not valid JSON", p)
		}
		return nil
	})
	if n == 0 {
		t.Error("no JSON files under integrations/")
	}
}

type mcpServer struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

func openWriteServer(t *testing.T, rel string) mcpServer {
	t.Helper()
	var f struct {
		MCPServers map[string]mcpServer `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(readFile(t, rel)), &f); err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	s, ok := f.MCPServers["open-write"]
	if !ok {
		t.Fatalf("%s has no mcpServers.open-write entry", rel)
	}
	return s
}

func TestMCPEntriesRunOpenWriteMcp(t *testing.T) {
	for _, rel := range []string{
		"integrations/cursor/.cursor/mcp.json",
		"integrations/copilot/.mcp.json",
	} {
		s := openWriteServer(t, rel)
		if s.Command != "open-write" || len(s.Args) != 1 || s.Args[0] != "mcp" {
			t.Errorf("%s: want command open-write with args [mcp], got %+v", rel, s)
		}
	}
	if s := openWriteServer(t, "integrations/copilot/.mcp.json"); s.Type != "stdio" {
		t.Errorf("copilot .mcp.json: type = %q, want stdio", s.Type)
	}
	if toml := readFile(t, "integrations/codex/config.toml"); !strings.Contains(toml, "[mcp_servers.open-write]") ||
		!strings.Contains(toml, `command = "open-write"`) || !strings.Contains(toml, `args = ["mcp"]`) {
		t.Error("codex config.toml lacks the open-write MCP table")
	}
}

func TestGeminiManifest(t *testing.T) {
	var m struct {
		Name            string `json:"name"`
		Version         string `json:"version"`
		ContextFileName string `json:"contextFileName"`
	}
	raw := readFile(t, "integrations/gemini/gemini-extension.json")
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	if m.Name != "open-write" || m.ContextFileName != "GEMINI.md" {
		t.Errorf("manifest name/contextFileName = %q/%q", m.Name, m.ContextFileName)
	}
	if s := openWriteServer(t, "integrations/gemini/gemini-extension.json"); s.Command != "open-write" || len(s.Args) != 1 || s.Args[0] != "mcp" {
		t.Errorf("manifest MCP server = %+v", s)
	}
	var plugin struct {
		Version string `json:"version"`
	}
	json.Unmarshal([]byte(readFile(t, ".claude-plugin/plugin.json")), &plugin)
	if m.Version != plugin.Version {
		t.Errorf("manifest version %q differs from .claude-plugin/plugin.json %q", m.Version, plugin.Version)
	}
}

func TestCursorRuleHeader(t *testing.T) {
	rule := readFile(t, "integrations/cursor/.cursor/rules/open-write.mdc")
	if !strings.HasPrefix(rule, "---\n") {
		t.Fatal("the .mdc rule must start with front matter")
	}
	fm, _, ok := strings.Cut(rule[4:], "\n---\n")
	if !ok || !strings.Contains(fm, "alwaysApply: true") {
		t.Errorf("front matter must close and set alwaysApply: true, got:\n%s", fm)
	}
}

func TestInstructionFilesCarryRules(t *testing.T) {
	const rule = "Never add `--force` unless the user says so."
	for _, rel := range instructionFiles {
		if !strings.Contains(readFile(t, rel), rule) {
			t.Errorf("%s lacks the skill's rules", rel)
		}
	}
}

func TestDocPointsAtShippedFiles(t *testing.T) {
	doc := readFile(t, "docs/integrations.md")
	for _, dir := range []string{"integrations/codex/", "integrations/gemini/", "integrations/cursor/", "integrations/copilot/"} {
		if !strings.Contains(doc, dir) {
			t.Errorf("docs/integrations.md does not mention %s", dir)
		}
	}
}

func TestReadmeCoversAgentSupport(t *testing.T) {
	readme := readFile(t, "README.md")
	for _, want := range []string{
		"| `open-write mcp",         // the commands table lists the MCP server
		"| `open-write help`",       // and help
		"claude mcp add open-write", // MCP registration
		"codex mcp add open-write",
		"`integrations/`",                      // the shipped files
		"scripts/sync-integrations.sh",         // the generator
		"[Integrations](docs/integrations.md)", // the "More" list
		"2026-12-18-multi-agent-support-design.md",
	} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.md lacks %q", want)
		}
	}
}

func TestReadmeBannerAndStructure(t *testing.T) {
	readme := readFile(t, "README.md")
	const img = "docs/images/open-write-banner.png"
	if !strings.Contains(readme, `src="`+img+`"`) {
		t.Errorf("README.md does not show %s", img)
	}
	png, err := os.ReadFile(filepath.Join(repoRoot(t), img))
	if err != nil || !strings.HasPrefix(string(png), "\x89PNG") {
		t.Errorf("%s must exist and be a PNG (err=%v)", img, err)
	}
	for _, h := range []string{"## Features", "### Safe writes", "### Editing", "### Built for agents", "## Status"} {
		if !strings.Contains(readme, "\n"+h+"\n") {
			t.Errorf("README.md lacks the heading %q", h)
		}
	}
	if !strings.Contains(readme, `href="#install"`) {
		t.Error("README.md lacks the quick-links row")
	}
}
