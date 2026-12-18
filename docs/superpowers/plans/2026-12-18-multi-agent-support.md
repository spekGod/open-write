# Multi-agent support Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give Codex, Gemini CLI, Cursor and GitHub Copilot users the same open-write guidance, MCP access and (where possible) reminder hook that Claude Code users have.

**Architecture:** `skills/open-write/SKILL.md` stays the canonical rules. `scripts/sync-integrations.sh` generates every per-agent file under `integrations/` (and the repo's own Claude copies) from it plus small hand-written sources in `integrations/src/`; a Go test runs it in `--check` mode so drift fails `go test ./...`. Hook adapters are self-contained shell scripts: the generator inlines the shared detection core into each, because users copy a directory out of the repo.

**Tech Stack:** POSIX `sh`, Go standard library tests, static JSON/TOML/Markdown files. No change to the open-write binary.

**Spec:** `docs/superpowers/specs/2026-12-18-multi-agent-support-design.md`

## Global Constraints

- Go standard library only; macOS and Linux; scripts are POSIX `sh`.
- No new Go command, no change to the output contract, exit codes or error codes.
- Only Codex, Gemini CLI, Cursor and Copilot. Nothing is published, tagged or released.
- A hook that cannot add a non-blocking reminder is not shipped; the docs say that agent has none. No hook ever blocks (always exit 0).
- Behaviour changes update `README.md`, `docs/agents.md`, `docs/integrations.md` and the site in the same change.
- Every vendor file name, key and payload field is checked against the vendor's current documentation in the task that uses it; the design's research was search summaries only. Record `Verified YYYY-MM-DD: <url>` in `docs/integrations.md`.
- Test-first (`/tdd`): red before green. Edit files with `~/.local/bin/open-write`. Commit messages end with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`. Do not push or open PRs unless asked.
- Three PRs, in order: Part 1 docs, Part 2 files, Part 3 hooks. Each ends with `gofmt -l .` printing nothing, `go vet ./...` and `go test -count=1 ./...` passing.

## Review Focus

1. A hook payload that is empty, not JSON, or has no command field: exit 0, print nothing (Task 5).
2. A shell command that already uses open-write (`open-write apply <<'JSON'`): no reminder, even though it contains a heredoc (Task 5).
3. open-write not installed: the reminder becomes the install hint, in each agent's output shape (Tasks 5 to 9).
4. `SKILL.md` edited but the generator not run: `go test` fails and names the stale files (Task 3).
5. The user already has an `AGENTS.md`, `.cursor/hooks.json` or `.github/copilot-instructions.md`: the docs say merge, and nothing in this work overwrites user files (Tasks 1 and 4).

---

## Part 1: Docs (PR 1)

### Task 1: Verified `docs/integrations.md`

**Files:**
- Create: `docs/integrations.md`, `test/integrations/integrations_test.go`

**Interfaces:**
- Produces: `docs/integrations.md` with one `## <Agent>` section each for `Codex`, `Gemini CLI`, `Cursor`, `GitHub Copilot`, each with `### Instructions`, `### MCP`, `### Hook` subsections. Test helper `repoRoot(t *testing.T) string` (walks up to `go.mod`), used by later tasks.

- [ ] **Step 1: Write the failing test** `TestIntegrationsDoc` in `test/integrations/integrations_test.go`: reads `docs/integrations.md`; asserts the four `## ` headings and the three `### ` subsections under each; every fenced `json` block parses with `encoding/json`; the text contains the word `merge` (Review Focus 5); every agent section has a `Verified ` line.
- [ ] **Step 2: Run** `go test -count=1 ./test/integrations -run TestIntegrationsDoc` and see it fail (file missing).
- [ ] **Step 3: Research and write the doc.** For each agent read the vendor's current docs (instructions file name and location, MCP config file and keys, whether hooks exist, where they live, their payload and output schema, whether a hook can add context without blocking). Write each section with the real snippet to copy, the `claude mcp add` equivalent (`codex mcp add open-write -- open-write mcp` and so on), and an honest `### Hook` note: what it does, or why there is none. Add a `Verified` line per section.
- [ ] **Step 4: Run the test** and see it pass. Also run each documented MCP command or config that can be run locally and state in the doc which ones could not be run here.
- [ ] **Step 5: Commit** `git add docs/integrations.md test/integrations && git commit -m "Document open-write for Codex, Gemini CLI, Cursor and Copilot"`

### Task 2: Site page, nav and links

**Files:**
- Create: `site/integrations.html`
- Modify: `site/index.html`, `site/agents.html`, `site/reference.html`, `site/benchmarks.html` (nav), `README.md`, `docs/agents.md`

**Interfaces:**
- Consumes: `docs/integrations.md` content from Task 1; `repoRoot`.

- [ ] **Step 1: Write the failing tests** in the same test file: `TestSiteNavHasIntegrations` (all five site pages contain `href="integrations.html"` in their `<nav>`); `TestSiteIntegrationsAnchors` (every `href="#x"` on `integrations.html` has a matching `id="x"`); `TestReadmeLinksIntegrations` (README and `docs/agents.md` contain `integrations.md`).
- [ ] **Step 2: Run** them and see them fail.
- [ ] **Step 3: Write `site/integrations.html`** in the structure of `site/agents.html` (header, side table of contents, same stylesheet), content matching `docs/integrations.md`; add the "Integrations" nav link to all pages; add a short "Other agents" README section and a pointer from the `AGENTS.md` snippet section of `docs/agents.md`.
- [ ] **Step 4: Run** the tests, then open the page in a browser and check layout and links by eye.
- [ ] **Step 5: Commit** `git commit -m "Add integrations page to the site"`

## Part 2: Shipped files and generator (PR 2)

### Task 3: Generator and drift test

**Files:**
- Create: `scripts/sync-integrations.sh`, `integrations/src/` (hand-written wrappers per agent)
- Modify: `.claude/skills/open-write/SKILL.md` (becomes generated), `CLAUDE.md`, `test/integrations/integrations_test.go`

**Interfaces:**
- Produces: `scripts/sync-integrations.sh [--check]`. Without a flag it writes every generated file. With `--check` it writes nothing, prints one line per stale file and exits 1 if any differ, else exits 0. Test helper `runSync(t *testing.T, check bool) (out string, code int)`.
- Generated from the body of `skills/open-write/SKILL.md` (everything after the front matter): `.claude/skills/open-write/SKILL.md` and the per-agent instruction files of Task 4.

- [ ] **Step 1: Write failing tests:** `TestSyncCheckClean` (`--check` exits 0 on a fresh tree); `TestSyncCheckDetectsStale` (copy the repo's SKILL.md to a temp root, append a line, run `--check` there, expect exit 1 and the generated path named, which is Review Focus 4); `TestSyncIdempotent` (run twice, second run changes nothing).
- [ ] **Step 2: Run** and see them fail (script missing).
- [ ] **Step 3: Implement the script.** Root is the script's parent directory, overridable with `OPEN_WRITE_ROOT` for the temp-tree test. Per-agent wrappers (front matter, file names) live in `integrations/src/`. The user-level `~/.claude/skills/open-write/SKILL.md` stays outside the repo.
- [ ] **Step 4: Update `CLAUDE.md`:** the three-copy rule becomes "edit `skills/open-write/SKILL.md`, run `scripts/sync-integrations.sh`; `cmp` the `~/.claude/skills` copy by hand".
- [ ] **Step 5: Run** the tests, then `go test -count=1 ./...`.
- [ ] **Step 6: Commit** `git commit -m "Generate agent integrations from the skill"`

### Task 4: Per-agent instruction and MCP files

**Files:**
- Create (generated by Task 3's script, wrappers in `integrations/src/`): `integrations/codex/AGENTS.md`, `integrations/codex/config.toml` (MCP example only), `integrations/gemini/gemini-extension.json`, `integrations/gemini/GEMINI.md`, `integrations/cursor/.cursor/rules/open-write.mdc`, `integrations/cursor/.cursor/mcp.json`, `integrations/copilot/.github/copilot-instructions.md`, `integrations/copilot/.vscode/mcp.json`
- Test: `test/integrations/integrations_test.go`

**Interfaces:**
- Consumes: the generator and `repoRoot`. Exact keys and file names come from the Task 1 verification, not from this plan.

- [ ] **Step 1: Write failing tests:** `TestIntegrationJSONParses` (every `integrations/**/*.json` parses); `TestGeminiManifest` (has `name`, `version`, and an `mcpServers.open-write` entry whose command is `open-write` with `mcp` in its args); `TestCursorRuleHeader` (the `.mdc` starts with front matter that makes it always apply); `TestInstructionFilesCarryRules` (each instruction file contains the line `Never add `--force` unless the user says so.` from the skill); `TestNoUserFileOverwritten` (the docs say to merge into existing files, Review Focus 5).
- [ ] **Step 2: Run** and see them fail.
- [ ] **Step 3: Add the wrappers and static MCP files**, run the generator, and make the docs from Task 1 point at these paths.
- [ ] **Step 4: Run** `go test -count=1 ./...` and `claude plugin validate .`.
- [ ] **Step 5: Commit** `git commit -m "Ship per-agent instruction and MCP files"`

## Part 3: Hooks (PR 3)

### Task 5: Shared hook core, Claude hook characterised then generated

**Files:**
- Create: `integrations/src/hook-core.sh`, `test/integrations/hook_test.go`
- Modify: `scripts/sync-integrations.sh`, `.claude/hooks/use-open-write.sh` (becomes generated)

**Interfaces:**
- Produces: in `hook-core.sh`, `ow_is_file_write` (reads the raw payload text from a variable `OW_PAYLOAD`, returns 0 for a file-writing tool call that does not already use open-write) and `ow_message` (prints the reminder text, or the install hint when open-write is missing). Test helper `runHook(t, scriptPath, payload string) (stdout string, code int)`.

- [ ] **Step 1: Characterise the Claude hook first.** Write passing tests against the current `.claude/hooks/use-open-write.sh`: `TestClaudeHookWriteTool` (Write payload → JSON with `additionalContext`), `TestClaudeHookBashRedirect` (`echo hi > a.txt` → reminder), `TestClaudeHookAlreadyUsesOpenWrite` (`open-write apply <<'JSON'` → no output, Review Focus 2), `TestClaudeHookGarbage` (empty and non-JSON input → exit 0, no output, Review Focus 1), `TestClaudeHookNotInstalled` (empty `PATH` and `HOME` → install hint, Review Focus 3).
- [ ] **Step 2: Run** them against the existing script and see them pass.
- [ ] **Step 3: Extract the detection into `hook-core.sh`** and have the generator build `.claude/hooks/use-open-write.sh` from core plus the Claude tail.
- [ ] **Step 4: Run** the same tests unchanged and see them still pass; run `claude plugin validate .`.
- [ ] **Step 5: Commit** `git commit -m "Share hook detection between agents"`

### Tasks 6 to 9: Codex, Gemini CLI, Cursor, Copilot hooks (one task each, same shape)

**Files (per agent):**
- Create: `integrations/src/hook-<agent>.sh` (tail), generated `integrations/<agent>/.../use-open-write.sh`, the agent's hook config file (`hooks.json`, `hooks/hooks.json`, `.cursor/hooks.json` or `.github/hooks/open-write.json`)
- Test: `test/integrations/hook_test.go`

**Interfaces:**
- Consumes: `ow_is_file_write`, `ow_message`, `runHook`. The payload field names and the output shape for a non-blocking reminder come from that vendor's hooks documentation.

- [ ] **Step 1: Decide ship or not.** Read the vendor's hooks page. If a hook can add context or a message to the model without blocking, continue. If not, write the "no reminder hook" note in `docs/integrations.md` and `site/integrations.html`, add `TestNoHookDocumented<Agent>`, commit and stop this task.
- [ ] **Step 2: Write failing tests** with a payload copied from the vendor's docs: `Test<Agent>HookReminderOnFileWrite` (the agent's edit tool or shell redirect → output in the vendor's shape, exit 0); `Test<Agent>HookSilentOnRead` (a `cat` or read-file call → no output); `Test<Agent>HookOpenWriteCommand`, `Test<Agent>HookGarbage`, `Test<Agent>HookNotInstalled` (Review Focus 1 to 3). Codex also: `TestCodexHookApplyPatch` (an `apply_patch` tool call counts as a file write).
- [ ] **Step 3: Run** and see them fail.
- [ ] **Step 4: Write the tail and config file**, have the generator inline core plus tail into the shipped script, and make it executable (`TestHookScriptsExecutable`).
- [ ] **Step 5: Run** the tests and see them pass; run the shipped script by hand with the documented payload.
- [ ] **Step 6: Update** `docs/integrations.md` and the site page `### Hook` text for this agent; run `scripts/sync-integrations.sh --check`.
- [ ] **Step 7: Commit** `git commit -m "Add <agent> reminder hook"`

### Task 10: Close out

**Files:**
- Modify: `README.md`, `docs/agents.md`, `CLAUDE.md`, `site/integrations.html`

- [ ] **Step 1:** Check every doc and site statement about hooks matches what shipped (agents with no hook say so). Run `gofmt -l .`, `go vet ./...`, `go test -count=1 ./...`, `scripts/sync-integrations.sh --check`, `claude plugin validate .`.
- [ ] **Step 2:** Add a short "Adding an agent" note to `CLAUDE.md` (wrapper in `integrations/src/`, generator, tests, docs).
- [ ] **Step 3: Commit** `git commit -m "Document how to add an agent integration"`
