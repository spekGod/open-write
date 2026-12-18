# Using open-write with other agents

open-write works from any agent that can run a shell command, and from any agent that speaks MCP. This page shows, for Codex, Gemini CLI, Cursor and GitHub Copilot, where to put the instructions that tell the agent to use it, how to register the MCP server, and what a reminder hook can and cannot do. Claude Code is covered in the [README](../README.md).

Install the binary first (see the README). Every MCP entry below runs `open-write mcp`, so the binary must be on the `PATH` of the process that starts the agent.

**Merge, do not overwrite.** Each file below may already exist in your project or home directory (`AGENTS.md`, a hooks file, an MCP config, an instructions file). Add the open-write entry to the existing file. Nothing in this repository writes to your configuration for you.

Ready-made copies of every file below are in `integrations/codex/`, `integrations/gemini/` (a Gemini CLI extension), `integrations/cursor/` and `integrations/copilot/`, laid out as you would copy them into a project. The instruction files are generated from the skill with `scripts/sync-integrations.sh`; do not edit them by hand.

Agent tools change quickly. Each section ends with a `Verified` line saying which vendor pages it was checked against and when; if something does not work, check the vendor page first.

## The instruction text

Every agent gets the same message. Put this where the agent's section says:

```markdown
## Changing files

Use `open-write` for every file change: new files, whole-file rewrites, edits inside a file, removals, and any change that touches several files. Do not use heredocs, `cat >`, `sed -i`, `tee` or the editor's own write tools. Reading stays with `cat` and `rg`.

- Run `open-write help` once: it prints every command, op, field and error code as one line of JSON.
- Send a batch on stdin with a quoted heredoc: `open-write apply <<'JSON'` then `{"ops":[...]}`. The whole batch applies or none of it does. Preview with `--dry-run`.
- Read the result by `ok` and `errors[].code`, never by `msg`.
- Line edits need a guard: `expect` or `range_hash` from `open-write hash PATH --lines A-B`.
- `open-write undo` reverts the newest batch. Never add `--force` unless the user says so.
- It refuses `.git`, `.env*`, paths outside the workspace root and symlinks. Do not work around that; ask the user.
```

The longer version, with recipes and error handling, is [the guide for agents](agents.md).

## Codex

### Instructions

Codex reads `AGENTS.md`: `~/.codex/AGENTS.md` for every project (`AGENTS.override.md` wins if present), and `AGENTS.md` in the project root and each directory down to the working directory, closer files later. It stops adding files at `project_doc_max_bytes` (32 KiB by default). Append the instruction text above to your `AGENTS.md`.

### MCP

Either run the command, or add the table to `~/.codex/config.toml` (or to `.codex/config.toml` in a trusted project):

```bash
codex mcp add open-write -- open-write mcp
```

```toml
[mcp_servers.open-write]
command = "open-write"
args = ["mcp"]
```

### Hook

Codex runs hooks from `hooks.json` or a `[hooks]` table in `config.toml`, in `~/.codex/` or, for a trusted project, `.codex/`. A `PreToolUse` hook gets the tool call on stdin (`tool_name` is `Bash` for shell commands and `apply_patch` for file edits) and may print `{"hookSpecificOutput":{"hookEventName":"PreToolUse","additionalContext":"..."}}`, which adds text for the model without blocking the call. Hooks must be reviewed and trusted with `/hooks` before they run. Exit code 2 blocks, so an open-write hook always exits 0.

`integrations/codex/.codex/` ships `hooks.json` and `hooks/use-open-write.sh`: copy both into your project's `.codex/` (merge `hooks.json` into an existing one), then trust them with `/hooks`. The hook reminds on `apply_patch` and on shell commands that write files, and stays silent on anything that already uses open-write.

Verified 2026-12-18 against [hooks](https://learn.chatgpt.com/docs/hooks), [MCP](https://learn.chatgpt.com/docs/extend/mcp?surface=cli) and [AGENTS.md](https://learn.chatgpt.com/docs/agent-configuration/agents-md) (parts of these pages were read as a summary; the `additionalContext` behaviour needs a run on a real Codex install).

## Gemini CLI

Gemini CLI's own site says it was replaced by the Antigravity CLI on 18 June 2026. The formats below are those documented for Gemini CLI at geminicli.com; check whether they still apply to the tool you use.

### Instructions

Gemini CLI reads `GEMINI.md`: `~/.gemini/GEMINI.md` for every project and `GEMINI.md` files in the workspace and its parent directories. To reuse an `AGENTS.md` instead, set `context.fileName` in `settings.json` to a list such as `["AGENTS.md", "GEMINI.md"]`. Append the instruction text above to `GEMINI.md`.

### MCP

Add the server to `.gemini/settings.json` (project) or `~/.gemini/settings.json` (user):

```json
{
  "mcpServers": {
    "open-write": {
      "command": "open-write",
      "args": ["mcp"]
    }
  }
}
```

A project's stdio servers only connect in a folder you have trusted. An extension can carry the same `mcpServers` entry in its `gemini-extension.json`.

### Hook

Hooks live under `"hooks"` in `settings.json`, or in `hooks/hooks.json` inside an extension. The write tools are `write_file` and `replace`, and shell commands are `run_shell_command`. A `BeforeTool` hook cannot add context for the model without blocking: its output fields are a decision, a reason and replacement arguments. An `AfterTool` hook can append `hookSpecificOutput.additionalContext` to the tool result, so a reminder can follow a raw write but cannot precede it. Output must be only the JSON on stdout, and exit code 2 blocks.

The extension in `integrations/gemini/` ships an `AfterTool` reminder: `hooks/hooks.json` and `hooks/use-open-write.sh`. It follows a raw `write_file`, `replace` or shell write rather than preceding it, and it never blocks. Install the extension with `gemini extensions install <path>` or `gemini extensions link <path>`.

Verified 2026-12-18 against [GEMINI.md](https://geminicli.com/docs/cli/gemini-md/), [MCP servers](https://geminicli.com/docs/tools/mcp-server/), [extensions](https://geminicli.com/docs/extensions/reference/), [hooks](https://geminicli.com/docs/hooks/reference/) and [tools](https://geminicli.com/docs/reference/tools/) (the `gemini mcp add` syntax and the layout of an extension's `hooks/hooks.json` were not confirmed).

## Cursor

### Instructions

Cursor reads project rules from `.cursor/rules/`. A rule needs the `.mdc` extension and front matter; with `alwaysApply: true` it is always included. Save the instruction text as `.cursor/rules/open-write.mdc`:

```markdown
---
description: Change files with open-write
alwaysApply: true
---
```

followed by the instruction text above. A plain `.md` file in that directory is ignored. Cursor also reads `AGENTS.md`.

### MCP

Project servers go in `.cursor/mcp.json` and user-wide servers in `~/.cursor/mcp.json`:

```json
{
  "mcpServers": {
    "open-write": {
      "command": "open-write",
      "args": ["mcp"]
    }
  }
}
```

### Hook

Cursor reads hooks from `.cursor/hooks.json` (project) or `~/.cursor/hooks.json`, a file with `"version": 1` and a `hooks` object keyed by event, with events such as `beforeShellExecution`, `preToolUse` and `afterFileEdit`. Each hook is a command that reads JSON on stdin and prints JSON. Whether a hook can add a message for the model without blocking, and the exact field for it, could not be confirmed, so no Cursor reminder hook is shipped.

Verified 2026-12-18 against secondary sources only (search summaries of Cursor's documentation and community posts): Cursor's own documentation pages were not readable from where this was written, because every `cursor.com/docs` address redirected to another host. Treat this section as less certain than the others and check it against [cursor.com/docs](https://cursor.com/docs) before relying on it.

## GitHub Copilot

### Instructions

Put the instruction text in `.github/copilot-instructions.md`, or in `AGENTS.md`, which VS Code, Copilot CLI and the Copilot coding agent all read. For instructions that apply to some paths only, use `.github/instructions/NAME.instructions.md` with front matter `applyTo: 'glob'`.

### MCP

Copilot's native MCP file is `.mcp.json` in the workspace root (shared) or `~/.copilot/mcp-config.json` (personal, Copilot CLI), using the key `mcpServers`:

```json
{
  "mcpServers": {
    "open-write": {
      "type": "stdio",
      "command": "open-write",
      "args": ["mcp"],
      "tools": ["*"]
    }
  }
}
```

VS Code's older `.vscode/mcp.json` uses the key `servers` with the same fields (without `tools`) and is documented as the legacy format.

### Hook

Hooks go in `.github/hooks/*.json` (repository), `~/.copilot/hooks/` (user) or a `hooks` key in `.github/copilot/settings.json`. VS Code, the Copilot app and Copilot CLI share the format. A `preToolUse` hook can only allow, deny or ask, so it cannot carry a reminder. A `postToolUse` hook can print `{"additionalContext":"..."}`, which is appended to the tool result for the model, so a reminder can follow a raw write but cannot precede it. A `preToolUse` hook that exits non-zero denies the call.

`integrations/copilot/.github/hooks/` ships a `postToolUse` reminder: `open-write.json` and `use-open-write.sh`. Copy both into the same place in your repository (merge into an existing hooks file if you have one). It follows a raw edit or shell write rather than preceding it, and it never blocks.

Verified 2026-12-18 against [hooks (VS Code)](https://code.visualstudio.com/docs/agent-customization/hooks), [hooks reference (GitHub)](https://docs.github.com/en/copilot/reference/hooks-reference), [custom instructions](https://code.visualstudio.com/docs/agent-customization/custom-instructions), [instruction support](https://docs.github.com/en/copilot/reference/custom-instructions-support) and [MCP configuration](https://code.visualstudio.com/docs/agents/reference/mcp-configuration) (the field names inside a shell or edit tool call were not confirmed).
