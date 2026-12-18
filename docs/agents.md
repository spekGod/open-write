# Using open-write as an AI agent

open-write is how you change files when quoting, partial writes and clobbering are a risk. Send it a batch of JSON, read one line of JSON back.

## When to use it

Use it to create, overwrite, edit in place or remove files, especially several at once, or when file content contains quotes, backslashes, `$`, backticks or newlines that a shell would mangle. Reading stays with `cat` and `rg`. For a change inside a file, use the edit ops (`replace`, `replace_range`, `delete_range`, `insert_after`, `append`, `prepend`) instead of rewriting the whole file. Run `open-write help` for the full list of commands, ops and error codes as one line of JSON.

## Rules to remember

- Content goes in the JSON, never in command-line arguments.
- The whole batch applies or none of it does.
- Paths are relative to the workspace root (usually the git repository root), not to your current directory.
- Read `ok` and `errors[].code`. Do not parse `msg`. Do not rely on stderr: it is always empty.
- You never need to read file content back from a result: it is never echoed. Use `hash` to check a file.

## Recipes

Always pass the batch on stdin with a quoted heredoc, so the shell does not touch it:

```bash
open-write apply <<'JSON'
{"ops": [
  {"op": "create", "path": "src/greet.py", "content": "def greet(name):\n    return f\"hello {name}\"\n"}
]}
JSON
```

**Change text in place.** `replace` needs `old` to match exactly once; it can be a single character or span lines. The guard is the match itself:

```bash
open-write apply <<'JSON'
{"ops": [{"op": "replace", "path": "src/app.go", "old": "timeout := 5", "new": "timeout := 30"}]}
JSON
```

If `old` appears several times you get `ambiguous_match` with the matches and their lines (at most 20; `matches_total` is the real count); add `"occurrence": 2` for the second one or `"occurrence": "all"` for every one.

**Change lines.** Line numbers are always the file's lines before the batch, so several edits in one batch need no arithmetic. Each needs a guard, either `expect` (the exact current text of those lines) or `range_hash` (from `open-write hash PATH --lines A-B`):

```bash
open-write apply <<'JSON'
{"ops": [
  {"op": "replace_range", "path": "a.txt", "lines": [3, 4], "expect": "old three\nold four", "content": "new three\n"},
  {"op": "delete_range", "path": "a.txt", "lines": [9, 9], "expect": "junk"},
  {"op": "insert_after", "path": "a.txt", "line": 0, "content": "# header\n"}]}
JSON
```

**Preview first.** Add `--dry-run` to see a unified diff per file and write nothing.

**Shortcuts.** `printf '%s' '{"old":"a","new":"b"}' | open-write replace PATH`, `open-write delete-lines PATH --lines 4-6 --range-hash H`, `open-write create PATH < content`.

**Rewrite a whole file safely (read, change, guard).**

```bash
open-write hash src/greet.py          # -> "hash":"9f2c1ab07d3e"
```

Then overwrite with the full new content and the hash you saw:

```bash
open-write apply <<'JSON'
{"ops": [{"op": "overwrite", "path": "src/greet.py", "content": "...new whole file...", "if_hash": "9f2c1ab07d3e"}]}
JSON
```

Every success result contains the new `hash` of each file, so a second guarded edit does not need another `hash` call.

**Copy bytes you cannot put in JSON** (binary, huge, or already on disk): `{"op":"create","path":"b.bin","content_file":"tmp/source.bin"}`. The source must be inside the root.

**Several files at once.** Put all ops in one batch. If one op fails, none is applied, and every failure is listed, so you can fix them all and retry.

**Executable script.** `{"op":"create","path":"run.sh","content":"#!/bin/sh\n...","mode":"755"}`.

**Move a file.** Create the new path with `content_file` pointing at the old one, and remove the old path, in one batch:

```json
{"ops": [
  {"op": "create", "path": "new/name.txt", "content_file": "old/name.txt"},
  {"op": "remove", "path": "old/name.txt"}
]}
```

**Undo a change.** Every applied batch is journaled, so you can take back your own work. `open-write undo` reverts the newest batch (call it again to go further back), `open-write undo --dry-run` shows the diff first, `open-write redo` puts it back, and `open-write journal` lists what exists. Undo refuses with `modified_since` if any file changed after the batch (the user or another tool edited it): do not retry with `--force` unless the user says to, because it overwrites those later changes. Only undo batches you made in this task.

## Reading failures

The exit code tells you the kind of failure; the `code` tells you what to do.

| Code | Meaning | What to do |
|---|---|---|
| `stale_file` | The file changed since your `if_hash`. | Look at `current_lines`, decide whether your edit still applies, retry with `current_hash`. |
| `no_match` | `replace`: `old` is not in the file. | Look at `candidates` (similar lines) and fix `old`: whitespace and case must match exactly. |
| `ambiguous_match` | `replace`: `old` appears more than once. | Look at `matches`, make `old` longer so it is unique, or add `occurrence`. |
| `stale_range` | The `expect` or `range_hash` guard no longer matches those lines. | Read `current_lines`, fix your line numbers or text, retry. |
| `range_out_of_bounds` | `lines` or `line` is past the end of the file. | Re-read the file's line count. |
| `overlapping_ops` | Two edits touch the same line. | Merge them into one op. |
| `binary_file` | An edit on a file with NUL bytes. | Use `overwrite` or `create` with `content_file`. |
| `already_exists` | `create` on an existing path. | Use `overwrite`, or pick another path. |
| `not_found` | `overwrite` or `remove` on a missing file, or a missing `content_file`. | Check the path (relative to the root) or use `create`. |
| `not_a_file` | The path is a directory, or a parent of it is a file. | Fix the path. |
| `denied_path` | `.git`, `.env`, open-write's own files, and anything the repo's `.open-write.json` denies or leaves out of `allow`. | Do not retry. Ask the user. |
| `outside_root` | The path leaves the workspace. | Use a path inside the root, or pass `--root`. |
| `symlink` | The path goes through a symlink. | Use the real path. open-write never follows symlinks. |
| `invalid_field`, `missing_field`, `unknown_op`, `invalid_json` | The batch is malformed (exit 2). | Fix the JSON. Common causes: `mode` as a number instead of a string, `content` and `content_file` together, an `if_hash` on `create`. |
| `too_large` | Batch over 32 MiB or file over the file limit (64 MiB unless the repo's `.open-write.json` changes it). | Split the work. |
| `io_error`, `journal_error` | Filesystem trouble (exit 4). Nothing was changed if `rollback` is `"clean"`. | Retry once; if it repeats, report it. |
| `rollback_failed` | A file could not be restored. | Stop and tell the user which paths are listed. |
| `modified_since` | `undo` or `redo`: a listed file changed after the batch. | Tell the user which files; use `--force` only if they say so. |
| `not_restorable` | `undo` or `redo`: a file was over the stored-file limit (5 MiB by default) so its old content was not kept. | It cannot be undone. Tell the user. |
| `already_reverted`, `journal_not_found` | That batch was already undone, or it is not in the journal (it keeps the newest 50 by default). | Run `open-write journal` to see what exists. |
| `locked` | Another open-write was writing for 10 seconds (exit 4). Nothing was written. | Retry once; if it repeats, report it. |

Exit 1, 2 and 3 mean nothing was written. Exit 4 with `"rollback":"clean"` also means nothing changed. If a result carries `"recovered":[...]`, open-write first rolled back a batch that an earlier crash had left half-written; your own batch then ran normally (or failed on its own merits: the result carries `recovered` either way).

## What it will not do

Writes to `.git`, `.env*`, `.open-write*`; writes outside the root; follows symlinks; touches files over the size limit (64 MiB by default). These are refused with exit 3 or 1, not worked around.

## Snippet for CLAUDE.md / AGENTS.md

For where each agent (Codex, Gemini CLI, Cursor, Copilot) reads its instructions, and how to register the MCP server, see [integrations.md](integrations.md).

```markdown
## Editing files

Use `open-write` to create, overwrite and remove files instead of heredocs, sed or echo.

- Send a JSON batch on stdin with a quoted heredoc (`open-write apply <<'JSON'`, the JSON on the next lines, then `JSON`), e.g. `{"ops":[{"op":"create","path":"a.txt","content":"..."}]}`.
- Ops: `create`, `overwrite`, `remove`, and the in-place edits `replace` (`old`, `new`), `replace_range`, `delete_range`, `insert_after`, `append`, `prepend` (just `content`, no guard; the file must exist). A `replace` also takes `"word": true` (whole word only), `"regex": true` (RE2, `$1` in `new`) and `"glob": "src/**/*.js"` in place of `path` to edit every matching file in one op. Add `"ws_tolerant": true` to a `replace` to match through whitespace differences (the result says `fuzzy`). Line edits need `expect` (exact current text) or `range_hash`; line numbers are the file's lines before the batch. Content is a JSON string (or `content_file`). Paths are relative to the repo root.
- `--dry-run` returns a diff and writes nothing.
- `open-write undo` reverts the newest batch (`--dry-run` previews it, `redo` re-applies). It refuses with `modified_since` if a file changed since; never add `--force` without the user's say-so.
- Before overwriting a file you did not just write, run `open-write hash PATH` and pass the result as `"if_hash"`.
- Output is one JSON line. Check `ok`; on failure read `errors[].code`. `stale_file` means the file changed: re-read it and retry with `current_hash`.
- Exit codes: 0 ok, 1 op failed, 2 bad batch, 3 policy refusal, 4 I/O error. Nothing is written on 1, 2 or 3.
- Never try to bypass `denied_path`, `outside_root` or `symlink`: ask the user.
```
