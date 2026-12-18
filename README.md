<p align="center">
  <img src="docs/images/open-write-banner.png" alt="open-write: let your AI agent edit files without wrecking your repo" width="100%">
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#commands">Commands</a> ·
  <a href="#safety-model">Safety model</a> ·
  <a href="docs/integrations.md">Integrations</a> ·
  <a href="docs/reference.md">Reference</a>
</p>

A small command-line tool that lets AI agents create, overwrite, edit in place and remove files safely, from a shell.

Agents that edit files with heredocs, `sed` and `echo >` run into quoting bugs, silent clobbering and half-written batches. open-write takes a batch of file operations as JSON on stdin, checks all of it before writing anything, applies it atomically, keeps an undo journal, and answers with one line of JSON.

## Features

### Safe writes

- **All or nothing.** Every op is validated first. If any fails, nothing is written. If a write fails part-way, the batch is rolled back.
- **Guarded edits.** An optional `if_hash` makes an op fail if the file changed since the agent last looked. Line edits must carry a guard on the lines they change.
- **Contained.** Paths stay inside a workspace root. `.git`, `.env` and open-write's own files are off limits. Symlinks are never followed.
- **Always journaled, and undoable.** Each applied batch is recorded under `.open-write/journal/`, in git repositories or not. `undo` and `redo` walk back and forward through it, refusing if a file changed since; `journal` lists it. The newest 50 entries are kept.
- **Safe under crashes and concurrency.** Writers take a workspace lock; a batch interrupted by a crash is rolled back by the next writer without touching newer work.

### Editing

- **In-place edits.** Replace text (down to a single character, optionally ignoring whitespace differences with `ws_tolerant`), replace or delete line ranges, insert after a line, append or prepend. Line numbers always refer to the file as it was before the batch.
- **Renames across files.** `replace` takes `word` (whole words only), `regex` (capture groups in `new`) and `glob` (`src/**/*.js`), so one op renames an identifier everywhere, still all or nothing and undoable.
- **Dry run.** `--dry-run` returns a unified diff per file and writes nothing.

### Built for agents

- **No quoting problems.** Content travels as JSON strings or is read from files, never from command-line arguments.
- **Machine-friendly output.** Exactly one line of JSON on stdout, stable error codes, five exit codes.
- **MCP server.** `open-write mcp` serves the same commands as tools to agents without a shell.
- **Other agents.** Ready-made instruction files, MCP config and reminder hooks for Codex, Gemini CLI, Cursor and GitHub Copilot, kept in sync with the Claude skill.
- **Configurable.** An optional `.open-write.json` adds allow and deny patterns and changes the size and journal limits. `open-write help` prints the whole command, op and error-code surface as one line of JSON.

Standard library only. macOS and Linux.

## Install

Download a binary for macOS or Linux (amd64 or arm64) from the repository's releases page and check it against `SHA256SUMS`, or build from source (Go 1.25 or newer):

```bash
git clone git@github.com:spekGod/open-write.git
cd open-write
go build -o bin/open-write ./cmd/open-write
```

Put `bin/open-write` on your `PATH`.

### As a Claude Code plugin

The plugin adds the open-write skill and a hook that reminds the agent to use open-write instead of Write, Edit and shell file writes (it never blocks). It does not include the binary, so install that first, as above.

```bash
claude plugin marketplace add spekGod/open-write
claude plugin install open-write@open-write
```

Or inside a session: `/plugin install open-write --marketplace spekGod/open-write`.

### As an MCP server

Any MCP client can run `open-write mcp`, a stdio server with the tools `apply`, `undo`, `redo`, `journal`, `hash` and `help`. It needs the binary on the `PATH`.

```bash
claude mcp add open-write -- open-write mcp
codex mcp add open-write -- open-write mcp
```

Other agents take the same command in their MCP config file; the next section has the files.

### With other agents

`integrations/` holds ready-made files for Codex, Gemini CLI (as an extension), Cursor and GitHub Copilot, laid out as you copy them into a project. Merge them into any files you already have; nothing here writes to your configuration for you.

| Agent | Instructions | MCP | Reminder hook |
|---|---|---|---|
| Codex | `AGENTS.md` | `config.toml` | `PreToolUse` |
| Gemini CLI | `GEMINI.md` | `gemini-extension.json` | `AfterTool` |
| Cursor | `.cursor/rules/open-write.mdc` | `.cursor/mcp.json` | none |
| GitHub Copilot | `.github/copilot-instructions.md` | `.mcp.json` | `postToolUse` |

A reminder hook only nudges the agent and never blocks a tool call. Gemini CLI and Copilot can only remind after a raw write, not before, and Cursor has no hook because a non-blocking message for the model could not be confirmed. The instruction files are generated from `skills/open-write/SKILL.md` by `scripts/sync-integrations.sh`, and a test fails if they drift. [docs/integrations.md](docs/integrations.md) has the install steps, MCP setup and caveats for each agent.

## Quick start

Create a file, overwrite one, and remove one in a single atomic batch:

```bash
open-write apply <<'JSON'
{"ops": [
  {"op": "create",    "path": "src/hello.txt", "content": "hello\nworld\n"},
  {"op": "overwrite", "path": "notes.md",      "content": "# Notes\n"},
  {"op": "remove",    "path": "old.tmp"}
]}
JSON
```

Result (one line on stdout, shown wrapped here):

```json
{"ok":true,"id":"20261217T163852-2005","root":"/work/proj","dry_run":false,
 "files":[
  {"path":"src/hello.txt","op":"create","hash":"c3f9c8c283a2","added":2,"removed":0},
  {"path":"notes.md","op":"overwrite","hash":"4be90c11aa02","added":1,"removed":3},
  {"path":"old.tmp","op":"remove","hash":null,"added":0,"removed":14}]}
```

Guard an edit so it fails if someone else changed the file:

```bash
open-write hash notes.md
# {"ok":true,"root":"/work/proj","files":[{"path":"notes.md","hash":"4be90c11aa02","lines":1}]}

open-write apply <<'JSON'
{"ops": [{"op": "overwrite", "path": "notes.md", "content": "# New\n", "if_hash": "4be90c11aa02"}]}
JSON
```

If the file changed, the result is a `stale_file` error carrying the file's current hash and its first lines, so the agent can retry in one call.

Changed your mind? Every applied batch can be reverted:

```bash
open-write undo --dry-run   # preview the diff of what would be restored
open-write undo             # revert the newest batch (repeat to walk further back)
open-write redo             # re-apply it
open-write journal          # what is there to undo
```

Edit in place: change one value, delete lines 40 to 42, add an import (all line numbers are the original ones):

```bash
open-write apply <<'JSON'
{"ops": [
  {"op": "replace", "path": "src/app.go", "old": "timeout := 5", "new": "timeout := 30"},
  {"op": "delete_range", "path": "src/app.go", "lines": [40, 42], "expect": "// old\n// block\n// here"},
  {"op": "insert_after", "path": "src/app.go", "line": 3, "expect": "import \"fmt\"", "content": "import \"os\"\n"}]}
JSON
```

Or with a one-op shortcut, no JSON for the content:

```bash
printf '%s' '{"old":"timeout := 5","new":"timeout := 30"}' | open-write replace src/app.go
open-write hash src/app.go --lines 40-42        # -> range_hash
open-write delete-lines src/app.go --lines 40-42 --range-hash 3abebdc9c3c7
```

## Commands

| Command | What it does |
|---|---|
| `open-write apply [--root DIR] [--file FILE] [--dry-run]` | Apply a batch read from stdin, or from `FILE`. With `--dry-run`, only report, with a diff per file. |
| `create`, `overwrite`, `remove`, `replace`, `insert`, `delete-lines`, `replace-lines` | One-op shortcuts that run through `apply`. See the [reference](docs/reference.md#shortcut-commands). |
| `open-write undo [ID] [--force] [--dry-run]` | Revert the newest applied batch, or the named one. Refuses with `modified_since` if a file changed since, unless `--force`. |
| `open-write redo [ID] [--force] [--dry-run]` | Re-apply what an undo reverted. |
| `open-write journal [ID] [--full]` | List the journal (newest first), or show one entry's files. Read-only. |
| `open-write hash PATH... [--lines A-B] [--full] [--root DIR]` | Print the hash and line count of files, and of a line range. |
| `open-write mcp [--root DIR]` | Run an MCP server on stdin and stdout with the same commands as tools. See [As an MCP server](#as-an-mcp-server). |
| `open-write help` | Print every command, op, field and error code as one line of JSON. |
| `open-write version` | Print the version (`--version` works too). |

Every command prints one JSON line and exits with a code that tells you what kind of problem occurred:

| Exit | Meaning |
|---|---|
| 0 | Success. |
| 1 | An op failed validation. Nothing was written. |
| 2 | Bad invocation or invalid batch JSON. Nothing was written. |
| 3 | Policy refusal: outside the root, denied path, or symlink. Nothing was written. |
| 4 | I/O or journal failure. If writing had begun, the batch was rolled back. |

Agents should branch on the `code` string of each error, not on the exit code or message.

## Safety model

- **Root.** Every path is relative to the workspace root, found from `--root`, then the batch's `root`, then by walking up from the current directory to the nearest `.git` (a directory or a file) or `.open-write.json`, and otherwise the current directory.
- **Jail.** Paths that resolve outside the root are refused. Absolute paths are accepted only if they are inside the root.
- **Deny list.** `.git`, `.open-write` and `.open-write.json` (in any letter case) and `.env`, `.env.*` are never written, at any depth.
- **Symlinks.** A symlink anywhere below the root, in the path or in a parent directory, is refused for every op, including `content_file`.
- **Size limits.** 32 MiB per batch, 64 MiB per file (`max_file_bytes` in the config changes the file limit).
- **Journal.** `.open-write/journal/<id>/` holds a copy of each file's previous content, owner-only. In a git repository, `.open-write/` is added to `.gitignore`.
- **Lock.** Real writes, `undo` and `redo` hold `.open-write/lock`; a second writer waits up to 10 seconds, then fails with `locked`. `hash`, `--dry-run` and `journal` never wait.

open-write protects against mistakes made through open-write. It is not a sandbox against a hostile caller: other shell commands can still touch anything the user can.

## Releasing

`scripts/release.sh VERSION` (from a clean tree) builds darwin and linux binaries for amd64 and arm64 into `dist/`, stamps the version, writes `dist/SHA256SUMS` and prints the `git tag` and `gh release create` commands. It publishes nothing itself.

## Status

This is milestones 1 to 4 of the [design](docs/superpowers/specs/2026-12-17-open-write-design.md), plus word, regex and glob `replace`, the MCP server and [multi-agent support](docs/superpowers/specs/2026-12-18-multi-agent-support-design.md); everything in them is built.

## More

- [Reference](docs/reference.md): the full batch format, results, error codes and rules.
- [Integrations](docs/integrations.md): Codex, Gemini CLI, Cursor and GitHub Copilot, with instructions, MCP setup and hooks.
- [Guide for AI agents](docs/agents.md): recipes, retry handling and a snippet to paste into `CLAUDE.md` or `AGENTS.md`.
- [Claude Code skill](skills/open-write/SKILL.md): teaches an agent when and how to use open-write. Install it with the plugin (see Install), or by hand with `mkdir -p ~/.claude/skills/open-write && cp skills/open-write/SKILL.md ~/.claude/skills/open-write/`.
- Tests: `go test ./...` runs the unit tests, the end-to-end suite in `test/integration/`, which drives the real binary, and `test/integrations/`, which checks the agent files, hooks and docs. After editing `skills/open-write/SKILL.md`, run `scripts/sync-integrations.sh`.

## License

[MIT](LICENSE)
