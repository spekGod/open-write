# Multi-agent support: design

Status: approved by the maintainer. Date: 2026-12-18.

## Intent

open-write already works well inside Claude Code: a plugin ships the skill and a reminder hook, and `open-write mcp` serves the commands as MCP tools. Nothing equivalent exists for other agents. The goal is that someone using Codex, Gemini CLI, Cursor or GitHub Copilot gets the same guardrails and the same guidance: the agent is told to change files with open-write, can reach it (shell or MCP), and is nudged when it reaches for a raw file write.

The maintainer asked for four things per agent: instruction snippets, MCP setup docs, shipped integration files, and a hook equivalent where the agent has hooks.

## Goals

- For each of Codex, Gemini CLI, Cursor and Copilot: a ready-to-copy instruction file, tested-as-far-as-possible MCP config, a shipped integration (rules file, extension manifest or similar) and, where the agent's hooks allow it, a reminder hook.
- One source of truth for the instruction text and the hook reminder, so a rules change is made once and the copies cannot drift.
- Documentation in the repo (`docs/`) and on the site, linked from the README.

## Non-goals

- No new Go command (`open-write init --agent X` is a possible later step) and no change to the output contract, exit codes or error codes.
- No agents beyond these four in this change. Windsurf, Cline, Zed, Aider and others are a later, docs-only addition; the shared `AGENTS.md` snippet already covers tools that read it.
- No packaging for vendor marketplaces or extension galleries, and nothing is published or released by this work.
- The Claude Code plugin keeps working as it does now.

## Anti-goals

- A hook that blocks a write. The Claude hook only reminds and never blocks; an equivalent that can only allow or deny is not shipped (the docs say the agent has no reminder hook instead).
- Per-agent copies of the rules that are edited by hand and silently diverge.
- Config examples that were never checked against the vendor's current documentation.

## Constraints

- Go standard library only, macOS and Linux. Shipped files are static; scripts are POSIX `sh`, like the existing hook.
- Behaviour changes need the docs updated in the same change: `README.md`, `docs/reference.md`, `docs/agents.md`, `skills/open-write/SKILL.md`. Here that means `README.md`, `docs/agents.md`, a new `docs/integrations.md` and the site.
- The skill's three byte-identical copies stay identical until the generator takes over the rule (see Single source).
- `main` needs a code-owner approval, so everything goes through PRs. After changing `.claude-plugin` or `hooks/`, run `claude plugin validate .`.
- Agent config formats change quickly. Each format must be checked against the vendor's own current documentation when the plan is written; the research for this design used search summaries only.

## Approaches considered

1. **Docs only.** One "other agents" page with snippets and MCP setup. Cheap, cannot drift, but ships no files and no hooks, so it covers two of the four items.
2. **Shipped files from one source, with a drift test (chosen).** An `integrations/<agent>/` tree holds the real files; a script generates them from the canonical skill and one hook core; a test fails when they differ. Covers all four items with no Go code.
3. **`open-write init --agent X`.** Nicest to use, but adds a command to the stable surface and a new kind of write (agent config files) the current design does not cover. Deferred.

Chosen by the maintainer: 2.

## Design

### Layout

```
integrations/
  codex/    AGENTS.md snippet, config.toml MCP example, hooks.json + hook script
  gemini/   gemini-extension.json, GEMINI.md, hooks/hooks.json + hook script
  cursor/   .cursor/rules/open-write.mdc, .cursor/mcp.json, .cursor/hooks.json + hook script
  copilot/  .github/copilot-instructions.md, VS Code mcp.json, .github/hooks/*.json + hook script
docs/integrations.md        one section per agent: install, MCP, what the hook does
site/integrations.html      the same, on the site; "Integrations" added to the nav of every page
```

Each `integrations/<agent>/` directory is laid out as the user would copy it into a project (or, for Gemini, install as an extension), so the docs say "copy this directory's contents".

### Single source

- The instruction text for every agent is generated from the rules in `skills/open-write/SKILL.md`, wrapped in each agent's own front matter or file name (for example the `.mdc` header Cursor needs).
- Each agent's hook script is a thin adapter: it reads that agent's payload, decides whether the tool call is a file write, and prints that agent's reminder shape. The detection logic and the reminder text are shared with `.claude/hooks/use-open-write.sh`.
- One command regenerates everything. A test in `go test ./...` fails if any generated file differs from what the generator would write. The three-copy `cmp` rule in `CLAUDE.md` becomes "run the generator".

### Hooks

- A hook is shipped only if the agent's hook mechanism can add context or a message to the model without blocking. Whether each agent can is **unverified** and is the first thing the plan checks.
- Detection covers each agent's way of writing files: shell commands (the existing patterns), the agent's edit tools, and for Codex `apply_patch`.
- Hooks are exercised in tests by feeding them sample payloads taken from the vendor's documentation.

### Documentation

`docs/integrations.md` and the site page carry, per agent: where the files go, the MCP registration (command line or config), what the hook does or why there is none, and the trust and version caveats. `README.md` gets a short "Other agents" section linking to it, and `docs/agents.md` points there from its `AGENTS.md` snippet. MCP and instruction snippets are run or validated (JSON parses, TOML parses) before they are committed.

### Staging

The work is large enough for three milestones, each a PR:

1. Docs: `docs/integrations.md`, the site page, README and `docs/agents.md` links, with verified instruction and MCP snippets for all four agents.
2. Shipped files and the generator, with the drift test and the updated `CLAUDE.md` rule.
3. Hooks per agent, for those that can do a non-blocking reminder.

## Decisions made without the maintainer (my calls)

- A hook that cannot be non-blocking is not shipped; the docs say so.
- Hook adapters are POSIX `sh`, matching the existing hook; the generator is a script in `scripts/`, language left to the builder.
- Windsurf, Cline, Zed and Aider are out of scope for this change.
- The site gets an "Integrations" page rather than a section on an existing page.

## Left to the builder

- Exact file names, front matter and schemas per agent, verified against current vendor documentation.
- The generator's language and how the drift test runs it.
- Whether Copilot needs separate VS Code and Copilot CLI entries.
- How to word the "this agent has no reminder hook" notes.
