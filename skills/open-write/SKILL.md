---
name: open-write
description: Change files with open-write (create, overwrite, edit in place, append, remove, atomic multi-file batches with undo) instead of heredocs, `cat >`, `sed -i`, `tee` or the built-in Write and Edit tools.
---

# open-write

Use `open-write` for every file change: new files, whole-file rewrites, edits inside a file, removals, and any change that touches several files. A batch applies completely or not at all, edits are guarded, every change is journaled, and the answer is one line of JSON. Reading stays with `cat` and `rg`.

Run `open-write help` once: it prints every command, op, field, error code and exit code as one line of JSON. That is the full reference. This page is only the rules.

```bash
open-write apply <<'JSON'
{"ops":[{"op":"replace","path":"src/a.go","old":"timeout := 5","new":"timeout := 30"}]}
JSON
```

One-op shortcuts take content on stdin: `open-write create|overwrite|append|prepend PATH`.

## Rules

- Content goes in the JSON or on stdin through a quoted heredoc (`<<'JSON'`), never in command-line arguments.
- Paths are relative to the workspace root (usually the git root), not to the current directory.
- `replace` needs `old` to match exactly once; add `"occurrence": 2` or `"all"` when it is ambiguous. `ws_tolerant: true` forgives whitespace differences. For renames, `word`, `regex` (RE2, `$1` in `new`) and `glob` (`src/**/*.js`, instead of `path`) edit many files in one op.
- Line edits need a guard: `expect` (the exact current text of those lines) or `range_hash` from `open-write hash PATH --lines A-B`. Line numbers always mean the file as it was before the batch.
- Read the result by `ok` and `errors[].code`, never by `msg`. File content is never echoed back.
- Preview any batch with `--dry-run`: a unified diff, nothing written.
- There is no move op: remove, then create.
- `open-write undo` reverts the newest batch, `redo` reapplies it, `journal` lists them. Never add `--force` unless the user says so.
- It refuses `.git`, `.env*`, paths outside the root and symlinks. Do not work around that; ask the user.
- Exit codes: 0 ok, 1 an op failed validation (nothing written), 2 bad input, 3 policy refusal, 4 I/O error (rolled back).

If `open-write` is not installed, tell the user once and meanwhile fall back to normal tools. Install: download the file for the OS and CPU (`open-write_<version>_<darwin|linux>_<amd64|arm64>`) from the latest release at https://github.com/spekGod/open-write/releases, check it against `SHA256SUMS`, `chmod +x` it and save it as `~/.local/bin/open-write`. Do not install it unasked.
