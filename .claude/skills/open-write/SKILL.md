---
name: open-write
description: Use open-write to create, overwrite, edit in place, move and remove files, and for any change that touches several files, instead of heredocs, `cat >`, `echo >`, `sed -i`, `tee`, the built-in Write tool or the built-in Edit tool. Use it whenever you are about to write whole-file content, change a value or some lines inside a file, generate or scaffold files, copy or move files, delete files, or apply a multi-file change that must succeed or fail as a unit. It takes a JSON batch on stdin (or a one-op shortcut such as `open-write replace PATH`), validates everything first, writes atomically, previews with `--dry-run`, keeps an undo journal you can walk back with `open-write undo` and `redo`, refuses `.git` and `.env`, never follows symlinks, and answers with one line of JSON. Also use it to get a file's or line range's hash (`open-write hash`) before a guarded edit.
---

# open-write: the default way to write files

`open-write` is a CLI for creating, overwriting, editing in place and removing files safely. In this session it is the **preferred tool for writing files**. Reach for it first whenever the job is "put this content in that file", "make these files", "delete these", "change this text in that file", or "move this".

It exists because shell file-writing fails in predictable ways: heredoc and quoting breakage, silent clobbering, half-written multi-file changes. open-write removes all three.

## 0. Before first use

Check it is installed and which version:

```bash
command -v open-write || ls ~/.local/bin/open-write
open-write version        # {"ok":true,"version":"0.1.0-dev"}
```

If `open-write` is not on `PATH` but `~/.local/bin/open-write` exists, call it by that full path (or `export PATH="$HOME/.local/bin:$PATH"` for the session). If it is not installed at all, do **not** silently fall back: tell the user once ("open-write is not installed; using the built-in tools") and continue the task with normal tools. Install from source: `go build -o ~/.local/bin/open-write ./cmd/open-write` in the open-write repository (Go 1.25+).

## 1. Choose the tool: decision table

| The job | Use |
|---|---|
| Create a new file | **open-write** `create` |
| Replace the whole content of a file (you have the full new content) | **open-write** `overwrite` (guard with `if_hash` when the file is not one you just wrote) |
| Several files created, changed or deleted together | **open-write**, all ops in **one** batch |
| Delete one or more files | **open-write** `remove` |
| Move or rename a file | **open-write**: there is no `move` op, so `create` with `content_file` + `remove`, in one batch (source must already exist on disk) |
| Copy a file | **open-write** `create` with `content_file` |
| Generate or scaffold a tree of files | **open-write**, one batch |
| Content with quotes, backslashes, `$`, backticks, tabs, CRLF, NUL or invalid UTF-8 | **open-write** (no shell quoting involved) |
| Read a file | `cat`, `rg`, the Read tool (open-write never reads content out) |
| Check whether a file changed | **open-write** `hash` |
| Change some text inside an existing file (one character up to many lines) | **open-write** `replace` (section 5, Editing in place) |
| Replace, delete or insert whole lines by line number | **open-write** `replace_range`, `delete_range`, `insert_after` (section 5, Editing in place) |
| See what a batch would change without writing | **open-write** `--dry-run` (returns a diff per file) |
| Take back a change you made with open-write | **open-write** `undo` (section 8), not `git checkout` or restoring by hand |
| Rewrite a small file completely | **open-write** `overwrite` |
| Create or delete a directory by itself | `mkdir`/`rmdir` (open-write works on files; directories appear as parents of created files) |
| Change file permissions only | `chmod` (or `overwrite` with `mode`, if you are rewriting anyway) |
| Anything in `.git`, `.env*`, `.open-write*` | none: refused (see section 7) |

Rule of thumb: **use open-write for every file write, whole-file or in-place.** The built-in Edit and Write tools are the fallback only when open-write is not installed.

## 2. The shortcut: always this shape

Always pass the batch on stdin through a **quoted** heredoc (`<<'JSON'`) so the shell touches nothing:

```bash
open-write apply <<'JSON'
{"ops": [
  {"op": "create", "path": "src/hello.txt", "content": "hello\nworld\n"}
]}
JSON
```

Everything inside is JSON, so **you** do the JSON escaping: `\n` newline, `\t` tab, `\"` quote, `\\` backslash. The shell does none, so `$HOME`, backticks and `!` are literal.

Result (always exactly one line on stdout, stderr empty):

```json
{"ok":true,"id":"20261217T163852-2005","root":"/work/proj","dry_run":false,"files":[{"path":"src/hello.txt","op":"create","hash":"c3f9c8c283a2","added":2,"removed":0}]}
```

Check `ok`. On failure read `errors[].code` (section 6). Do not parse `msg`.

### Piping real files in without hand-escaping

When the content already exists as text (generated, or too long or awkward to escape by hand), let a tool do the escaping and feed the batch straight in. `jq -Rs` reads the raw bytes exactly:

```bash
# content comes from a file or a command
jq -Rs '{ops:[{op:"create",path:"src/main.go",content:.}]}' < /tmp/main.go | open-write apply

# content from a command's output
some-generator | jq -Rs '{ops:[{op:"overwrite",path:"out/schema.json",content:.}]}' | open-write apply

# several files from one jq program
jq -n --rawfile a /tmp/a.txt --rawfile b /tmp/b.txt \
  '{ops:[{op:"create",path:"a.txt",content:$a},{op:"create",path:"dir/b.txt",content:$b}]}' | open-write apply
```

Without `jq`: `python3 -c 'import json,sys; print(json.dumps({"ops":[{"op":"create","path":"x.txt","content":sys.stdin.read()}]}))' < src | open-write apply`.

### `content_file`: read the content from another file

`{"op":"create","path":"b.bin","content_file":"tmp/source.bin"}` reads the bytes of another file inside the root. Use it for copies and moves, for binary data, for NUL bytes and for anything huge. It is byte-exact.

### `--file`: batch from a file instead of stdin

```bash
open-write apply --file /tmp/batch.json
```

Useful when you built the batch with other tools. `--file` may be outside the root; the *ops'* paths may not.

## 3. All the ops

Every op needs `op` and `path`. Unknown keys are an error (`invalid_field`).

| Op | Needs | Optional | Fails with |
|---|---|---|---|
| `create` | `content` **or** `content_file` | `mode` | `already_exists` if the path exists |
| `overwrite` | `content` **or** `content_file` | `mode`, `if_hash` | `not_found`, `stale_file` |
| `remove` | nothing else | `if_hash` | `not_found`, `stale_file` |
| `replace` | `old`, `new` | `occurrence`, `ws_tolerant`, `if_hash` | `no_match`, `ambiguous_match`, `overlapping_ops` |
| `replace_range` | `lines:[A,B]`, `content`, `expect` **or** `range_hash` | `if_hash` | `stale_range`, `range_out_of_bounds` |
| `delete_range` | `lines:[A,B]`, `expect` **or** `range_hash` | `if_hash` | `stale_range`, `range_out_of_bounds` |
| `insert_after` | `line` (0 = top), `content`, and a guard when `line` > 0 | `if_hash` | `stale_range`, `range_out_of_bounds` |
| `append` | `content` **or** `content_file` | `if_hash` | `not_found`, `stale_file` |
| `prepend` | `content` **or** `content_file` | `if_hash` | `not_found`, `stale_file` |

The last six are the **edit ops** (section 5, Editing in place). They need the file to exist and be text (`not_found`, `not_a_file`, `binary_file`).

### Examples

Create (parents are created automatically; default mode 0644):

```bash
open-write apply <<'JSON'
{"ops": [{"op": "create", "path": "a/b/c/new.py", "content": "print('hi')\n"}]}
JSON
```

Executable script. `mode` is an octal **string**, not a number:

```bash
open-write apply <<'JSON'
{"ops": [{"op": "create", "path": "bin/run.sh", "content": "#!/bin/sh\necho ok\n", "mode": "755"}]}
JSON
```

Empty file (`content` may be `""`, it is not "missing"):

```bash
open-write apply <<'JSON'
{"ops": [{"op": "create", "path": ".keep", "content": ""}]}
JSON
```

Overwrite (the file keeps its current mode unless you give `mode`):

```bash
open-write apply <<'JSON'
{"ops": [{"op": "overwrite", "path": "README.md", "content": "# Title\n\nNew text.\n"}]}
JSON
```

Remove (the directory it was in stays):

```bash
open-write apply <<'JSON'
{"ops": [{"op": "remove", "path": "tmp/scratch.txt"}, {"op": "remove", "path": "tmp/old.log"}]}
JSON
```

Move or rename (one atomic batch; both succeed or neither):

```bash
open-write apply <<'JSON'
{"ops": [
  {"op": "create", "path": "pkg/new_name.go", "content_file": "pkg/old_name.go"},
  {"op": "remove", "path": "pkg/old_name.go"}
]}
JSON
```

Copy:

```bash
open-write apply <<'JSON'
{"ops": [{"op": "create", "path": "config.example.yml", "content_file": "config.yml"}]}
JSON
```

Replace a file's content with another file's content:

```bash
open-write apply <<'JSON'
{"ops": [{"op": "overwrite", "path": "target.txt", "content_file": "tmp/generated.txt"}]}
JSON
```

Scaffold a small project in one shot:

```bash
open-write apply <<'JSON'
{"ops": [
  {"op": "create", "path": "svc/go.mod",   "content": "module example.com/svc\n\ngo 1.25\n"},
  {"op": "create", "path": "svc/main.go",  "content": "package main\n\nfunc main() {}\n"},
  {"op": "create", "path": "svc/Makefile", "content": "test:\n\tgo test ./...\n"},
  {"op": "create", "path": "svc/run.sh",   "content": "#!/bin/sh\ngo run .\n", "mode": "755"}
]}
JSON
```

Note the tab in the Makefile is `\t`, and JSON needs a real `\n`, not a literal backslash-n in the source.

## 4. Guarded edits: `hash` and `if_hash`

Use a guard whenever you overwrite or remove a file that you did **not** just write in this same step, or that another process might touch. The guard turns "I clobbered someone's change" into a clean, retryable error.

```bash
open-write hash src/app.py
# {"ok":true,"root":"/work/proj","files":[{"path":"src/app.py","hash":"9f2c1ab07d3e","lines":42}]}

open-write apply <<'JSON'
{"ops": [{"op": "overwrite", "path": "src/app.py", "content": "...whole new content...", "if_hash": "9f2c1ab07d3e"}]}
JSON
```

Facts:

- A hash is **12 lowercase hex characters** of the sha256 of the raw bytes. `--full` gives 64 (for you to compare; `if_hash` takes the 12-character form).
- **Chain guards for free:** every successful apply returns each file's new `hash`. Use it as the next `if_hash` without calling `hash` again.
- `hash` takes several paths: `open-write hash a.txt b.txt dir/c.txt`.
- `hash a.txt --lines 10-20` also returns `range_hash`, the hash of those lines (terminators included). Handy to detect whether a region changed. Out of range is `range_out_of_bounds`.
- Compare quickly, no jq needed: the hash is in the JSON, e.g. `open-write hash f | jq -r '.files[0].hash'`.
- Guard a `remove` the same way: `{"op":"remove","path":"x","if_hash":"…"}`.
- `if_hash` is not allowed on `create` (nothing to compare).

Read-modify-write only when you are rewriting the whole file (for example a generated one):

```bash
H=$(open-write hash notes.md | jq -r '.files[0].hash')
NEW=$(transform < notes.md)            # produce the full new content
jq -n --arg c "$NEW" --arg h "$H" '{ops:[{op:"overwrite",path:"notes.md",content:$c,if_hash:$h}]}' | open-write apply
```

Beware `$(...)` strips trailing newlines; for byte-exact content write to a temp file and use `content_file`, or `jq -Rs` from a file.

## 5. Quirks you must know

**Paths**

- Paths are relative to the **workspace root**, **not** your current directory. The root is the nearest ancestor (starting at the cwd) containing `.git` (dir or file) or `.open-write.json`, else the cwd. From `repo/sub/`, the path `a.txt` means `repo/a.txt`. Write `sub/a.txt` for the subfolder. The result's `root` tells you what it chose.
- Override with `--root DIR` (beats everything), or a `"root"` in the batch. A relative `--root` is relative to the cwd.
- Absolute paths work only when they are inside the root.
- No `~`, no `$HOME`, no globs, no `*`. One op per exact file. To delete many files, list them.
- `./a`, `d//b`, `x/../c` are cleaned. Empty path, `.`, a trailing `/`, and NUL are refused (`invalid_field`). `..` out of the root is `outside_root`.
- Directories: you cannot create or remove a directory by itself. Parents appear when you create a file in them; `remove` leaves empty directories behind. Use `rmdir` if you need them gone.

### Editing in place (the edit ops)

**`replace`**: `{"op":"replace","path":"a.go","old":"timeout := 5","new":"timeout := 30"}`. `old` is matched exactly (whitespace and case included), may be one character or span lines, and must match **exactly once**. The match is the guard: no `if_hash` needed. More than one match is `ambiguous_match` with every match (`matches[]` of `{line, ctx}`): make `old` longer, or add `"occurrence": 2` (the 2nd) or `"occurrence": "all"`. No match is `no_match` with `candidates[]` (similar windows of as many lines as `old`, `{line, text}`, listed only when reasonably similar): fix `old`. At most 20 matches are listed; `matches_total` gives the real count when there were more.

**Line ops** take `lines:[A,B]` (1-based) or `line`. They must carry exactly one guard on the lines they touch:

- `"expect": "exact text of those lines"` (lines joined with `\n`; a missing final newline is tolerated). Use this when you just read the lines.
- `"range_hash": "…"` from `open-write hash PATH --lines A-B`.

`insert_after` with `line` 0 takes no guard (a guard there is `invalid_field`). `replace_range` and `insert_after` may take `content_file` instead of `content`. `replace` accepts `"ws_tolerant": true`: if `old` is found nowhere exactly, it is retried line by line ignoring leading and trailing spaces and tabs and collapsing inner runs. The match must still be unique, `new` is re-indented to the file, and the file result carries `"fuzzy":true` and `"matched_lines":[A,B]`: check those lines. It cannot be combined with `occurrence` N or `"all"` (`invalid_field`). Use it for code you remember but not its exact indentation; otherwise stay exact.

**`append` / `prepend`**: add text at the end or start of an existing file with no guard and no line numbers. `append` ends an unterminated last line first, in the file's own newline style; `prepend` ends the text with a newline. A missing file is `not_found` (use `create`). Two `append`s to one path in one batch are `overlapping_ops`: send one with all the text. Shortcut: `printf 'tail\n' | open-write append PATH`.

A wrong guard is `stale_range`; its error carries `current_hash` and `current_lines`, so you can retry at once.

**Line numbers are always the file's lines before the batch.** Put several edits to one file in one batch with the numbers you read; never adjust for earlier edits. Two edits changing the same line are `overlapping_ops` (merge them); an `insert_after` line N may sit alongside an edit of line N (its text lands after the edited line). Edits between whole-file ops on the same path all see the same starting file.

**Newlines.** In an all-LF or all-CRLF file, write `\n` and open-write converts it to the file's style. `content` for line ops should end in `\n` when it ends with a whole line; empty `content` on `replace_range` deletes the lines. Inserting after the last line of a file with no final newline ends that line first.

```bash
open-write apply <<'JSON'
{"ops": [
  {"op": "replace", "path": "src/app.go", "old": "timeout := 5", "new": "timeout := 30"},
  {"op": "replace_range", "path": "src/app.go", "lines": [12, 13], "expect": "old one\nold two", "content": "new one\n"},
  {"op": "delete_range", "path": "src/app.go", "lines": [40, 42], "range_hash": "3abebdc9c3c7"},
  {"op": "insert_after", "path": "src/app.go", "line": 3, "expect": "import \"fmt\"", "content": "import \"os\"\n"}]}
JSON
```

**Dry run.** `open-write apply --dry-run <<'JSON' ...` validates everything and returns a unified diff per file in `files[].diff` (on each path's first entry), with `"id":null`. Nothing is written or journaled. Use it before a risky batch.

**Shortcuts** (one op, content on stdin, only the path in argv; flags `--root`, `--dry-run`, `--if-hash H`, and `--lines A-B --range-hash H` for the line ones):

```bash
printf '%s' '{"old":"timeout := 5","new":"timeout := 30"}' | open-write replace src/app.go
printf '%s' '{"line":3,"expect":"import \"fmt\"","content":"import \"os\"\n"}' | open-write insert src/app.go
open-write delete-lines src/app.go --lines 40-42 --range-hash 3abebdc9c3c7
printf 'new line\n' | open-write replace-lines src/app.go --lines 7-7 --range-hash 3abebdc9c3c7
printf '%s' 'raw content' | open-write create new.txt        # also: overwrite, remove
```

**Semantics**

- `create` fails if the file exists. `overwrite` fails if it does not. Pick the right one, or on `already_exists`/`not_found` switch ops.
- `overwrite` replaces everything; to change part of a file use the edit ops, not a whole-file rewrite. To add text at the end or start of a file, use `append` or `prepend`.
- `create` and `overwrite` write bytes exactly as given: no newline added, no CRLF conversion. If you want a final newline, put `\n` at the end. (Edit ops convert newlines to the file's own style; see Editing in place.)
- Ops run **in order**, and later ops see earlier ones' *content* (`content` and `if_hash` on the same path): `create` then `overwrite` of the same path is valid; `remove` then `create` is valid; `overwrite` after `remove` is `not_found`; `create` then `remove` leaves nothing at all.
- `content_file` is read from **disk** at validation, before any op runs. It cannot see a file created earlier in the same batch: that fails `not_found` and writes nothing. The source must already exist; in a move it can be removed in the same batch. To move a file you just created, put its text in `content` (or send two batches).
- A file and a directory cannot share a path in one batch (`create p` then `create p/q`): `not_a_file`.
- Mode is a **string** of octal digits: `"644"`, `"0755"`, `"600"`. `755` (a number), `"rwx"`, `"999"`, `"1777"` are `invalid_field`. The umask does not apply: you get exactly the mode asked.
- Size: 32 MiB per batch on stdin, 64 MiB per file (a repo's `.open-write.json` may change the file limit). Use `content_file` for bigger content (still capped by the file limit).
- `--dry-run` previews (diff per file) and writes nothing; `--dry-run=false` overrides a batch's `dry_run:true`.

**Output**

- Exactly one JSON line. No file content is ever echoed, so read files with `cat`/Read.
- `ok:true` with `files[]` in op order: each has `path` (cleaned, root-relative), `op`, `hash` (new, `null` after remove), `added`, `removed` (line counts). Edit ops count only their own change; the edits between two whole-file ops on one path share the hash the file has after the last of them. A dry run adds `diff`.
- `id` is the journal entry id (see section 8).
- stdout only; stderr is empty. Do not `2>&1` into `jq` expecting errors there.

**Atomicity**

- Everything is checked before anything is written. If any op fails, **nothing** is written, and **all** failures are listed (with `op` indexes), so fix them all and retry once.
- A failure during writing rolls everything back (`exit 4`).

## 6. Reading failures

Failure shape:

```json
{"ok":false,"exit":1,"root":"/work/proj","errors":[{"op":0,"path":"a.txt","code":"stale_file","msg":"...","current_hash":"c3f9c8c283a2","current_lines":["one","two"]}]}
```

Branch on `errors[].code`; the exit code is the worst class.

| Exit | Meaning | Written? |
|---|---|---|
| 0 | success | yes |
| 1 | an op failed validation | no |
| 2 | bad invocation or bad batch JSON | no |
| 3 | policy refusal | no |
| 4 | I/O, journal or lock failure | rolled back |

| Code | Exit | What happened and what to do |
|---|---|---|
| `stale_file` | 1 | The file changed since your `if_hash`. `current_hash` and `current_lines` (first 20 lines, 200 chars each) are in the error. Re-read the file, decide whether your edit still applies, then retry with `current_hash`. |
| `already_exists` | 1 | `create` on an existing path. If you meant to replace it, use `overwrite` (read it first, guard it). |
| `not_found` | 1 | `overwrite`/`remove` on a missing file, or a missing `content_file`. Check the path against the root (see `root`), or use `create`. |
| `not_a_file` | 1 | The path is a directory, or a parent directory in the path is actually a file. Fix the path. |
| `too_large` | 1 | Batch over 32 MiB, a file over the file limit (64 MiB by default), or an edit that would make a file over it. Split the work. |
| `range_out_of_bounds` | 1 | `hash --lines`, or an edit's `lines`/`line`, outside the file. Re-read the line count. |
| `no_match` | 1 | `replace`: `old` is not in the file. Read `candidates[]` (similar lines) and fix `old` (exact whitespace and case). |
| `ambiguous_match` | 1 | `replace`: `old` matches more than once. Read `matches[]`; lengthen `old` or add `occurrence`. |
| `stale_range` | 1 | The `expect`/`range_hash` guard does not match the lines now in the file. Use `current_lines`/`current_hash`, fix, retry. |
| `overlapping_ops` | 1 | Two edits touch the same line. Merge them into one op. |
| `binary_file` | 1 | An edit op on a file with a NUL byte near the start. Use `overwrite`/`content_file` instead. |
| `invalid_json` | 2 | Not one valid JSON object (also: trailing text after it). Check quoting and escapes. |
| `unknown_op` | 2 | Not a known op. Valid: `create`, `overwrite`, `remove`, `replace`, `replace_range`, `delete_range`, `insert_after`. |
| `missing_field` | 2 | A required field is absent (`op`, `path`, or `content`/`content_file`). |
| `invalid_field` | 2 | Wrong type or value. Common causes: `mode` as a number; `content` **and** `content_file` together; `if_hash` on `create` or not 12 lowercase hex; `content` set on a `remove`; unknown key; empty `ops`; bad flag; a path like `""`/`.`/`dir/`. |
| `outside_root` | 3 | The path leaves the workspace. Use a path inside the root, or pass the right `--root`. |
| `denied_path` | 3 | `.git`, `.env`, `.env.*`, `.open-write*`, or a pattern in the repo's `.open-write.json` `deny` (or outside its `allow`). **Do not work around it.** Tell the user. |
| `symlink` | 3 | The path, or one of its directories, is a symlink. open-write never follows symlinks. Use the real path. |
| `io_error` | 4 | Filesystem failure (permissions, disk). Look at `rollback`: `"clean"` means nothing changed. Fix the cause (permissions) and retry once. |
| `journal_error` | 4 | The undo journal could not be written (for example `.open-write` is a file or a symlink); nothing was changed. Tell the user. |
| `rollback_failed` | 4 | After a failure, or while healing a batch an earlier crash left half-written, listed files could not be restored (one error per file). **Stop**, report the paths to the user, do not retry blindly. (If it came from healing, your own batch did not run; the next call proceeds.) |
| `locked` | 4 | Another open-write held the workspace lock for 10 seconds. Nothing was written. Retry once; if it repeats, tell the user. |
| `modified_since` | 1 | `undo`/`redo`: the listed files changed after the batch. Tell the user which; use `--force` only if they say so (it overwrites those changes). |
| `not_restorable` | 1 | `undo`/`redo`: a file was over the stored-file limit (5 MiB by default), so its old content was not kept. It cannot be undone; `--force` does not help. Tell the user. |
| `already_reverted` | 1 | `undo`/`redo`: that entry was already reverted. Run `open-write journal` to see the state. |
| `journal_not_found` | 1 | `undo`/`redo`/`journal`: no such entry, or nothing to undo or redo. The journal keeps the newest 50 entries by default. |

Retry discipline: validation errors (exit 1 to 3) mean nothing changed, so it is safe to fix and resend the **same** batch. After exit 4, check `rollback` before resending.

## 7. What open-write will never do (do not fight it)

- Write to `.git/**` (any depth), `.open-write/**`, `.open-write.json`, `.env`, `.env.*` (any depth). The first three are blocked in any letter case. A `.open-write.json` in the repo may add `allow`/`deny` patterns and limits; an invalid one makes every command fail with `invalid_field` until it is fixed (tell the user, do not delete it).
- Leave the root (`..`, absolute paths elsewhere, or a sibling directory that merely shares a name prefix).
- Follow a symlink, in the file or in any parent directory, for any op, including `content_file` and `hash`.
- Edit files larger than the file limit (64 MiB by default).

If the user genuinely needs one of these, do it with normal tools **only after the user says so**, and say that you are bypassing open-write.

## 8. The journal, undo and redo

Every successful apply is recorded under `.open-write/journal/<id>/` (owner-only): a `meta.json` and `before/` copies of each changed file. In a git repository `.open-write/` is added to `.gitignore` automatically (once). This happens with or without git. The newest 50 entries are kept.

- Never edit, delete or `git add` anything in `.open-write/`. It is denied to open-write itself.
- **Take back your own change with `undo`, not with `git checkout` or by hand.**

```bash
open-write undo --dry-run     # preview: the diff of what would be restored, nothing written
open-write undo               # revert the newest batch; call again to go back further
open-write undo ID            # revert a specific older batch (ids come from `journal`)
open-write redo               # re-apply what the last undo reverted
open-write journal            # list entries, newest first: id, kind, state, ops, files
open-write journal ID         # one entry's files: path, op, prev_hash, new_hash, restorable
```

- `undo` restores contents and modes, removes files the batch created (and the empty directories it made) and brings back files it removed. It is all-or-nothing and is itself journaled, so `redo` can reverse it.
- **It refuses if a file changed after the batch** (`modified_since`, listing every such file; nothing is written). That means the user or another tool edited it. Report it; use `--force` only if the user says so, because it overwrites those later edits.
- A file over the stored-file limit (5 MiB by default) cannot be restored (`not_restorable`, even with `--force`).
- Only undo batches you made in this task. `journal` shows batches from earlier work too.
- A result with `"recovered":["<id>"]` means open-write first rolled back a batch that a crash had left half-written; your own batch then ran normally, or failed on its own merits; the field is on failures too.
- A successful result with `"warnings":[...]` means the batch applied and is undoable, but a secondary step failed (today: pruning old journal entries). Do not retry the batch; mention it to the user if it repeats.
- Writers (apply, shortcuts, undo, redo) take a lock; if another open-write holds it for 10 seconds you get `locked` (exit 4, nothing written). `hash`, `--dry-run` and `journal` never wait.
- Batches that fail validation leave no journal entry. A failed `undo`/`redo` writes nothing either; one that would change nothing returns `"id":null,"files":[]`.

## 9. Working patterns

**Several files, one intent, one batch.** Never split a refactor's file writes across several `apply` calls: one batch gives you all-or-nothing. If a later step might fail, put the risky op in the same batch.

**Verify cheaply.** After a write, you already have each file's new hash. To confirm content, `cat`/Read the file. To confirm nothing changed since, compare `open-write hash`.

**Parallel agents / worktrees.** Different files in the same workspace can be written concurrently. For files someone else might edit, always use `if_hash`. A git worktree has a `.git` *file*, which counts as a root marker.

**Big generated output.** Generate to a temp file (outside the root is fine), then either `jq -Rs … | open-write apply` or `content_file` (the source must be inside the root; copy it in first if not, e.g. with `cp` into a scratch path under the root, then remove the scratch in the same batch).

**Idempotent re-runs.** `create` fails the second time with `already_exists`. For "make sure this file has this content", check with `hash` and then `overwrite` guarded, or `remove`+`create` in one batch.

**Don't narrate the JSON to the user.** Report what changed in plain words: which files were created, overwritten or removed, and anything that failed with its code.

## 10. Quick reference

```text
open-write apply [--root DIR] [--file FILE] [--dry-run]   batch JSON on stdin (or FILE)
open-write create|overwrite|remove|replace|insert|append|prepend PATH [--if-hash H] [--dry-run]
open-write delete-lines|replace-lines PATH --lines A-B --range-hash H
open-write undo|redo [ID] [--force] [--dry-run]            walk back / forward through the journal
open-write journal [ID] [--full]                         list entries, or show one
open-write hash PATH... [--lines A-B] [--full] [--root DIR]
open-write version
open-write help                                            one JSON line: every command, op and error code

ops:   create {content|content_file, mode?}
       overwrite {content|content_file, mode?, if_hash?}
       remove {if_hash?}
       replace {old, new, occurrence? (N|"all"), if_hash?}
       replace_range {lines:[A,B], content, expect|range_hash, if_hash?}
       delete_range {lines:[A,B], expect|range_hash, if_hash?}
       insert_after {line, content, expect|range_hash (line>0), if_hash?}
       append {content|content_file, if_hash?}
       prepend {content|content_file, if_hash?}
       (replace also takes ws_tolerant?: true, which cannot be combined with occurrence N|"all")
exit:  0 ok | 1 op failed | 2 bad batch | 3 policy | 4 I/O or lock (rolled back)
codes: stale_file already_exists not_found not_a_file too_large range_out_of_bounds
       no_match ambiguous_match stale_range overlapping_ops binary_file
       invalid_json unknown_op missing_field invalid_field
       outside_root denied_path symlink
       io_error journal_error rollback_failed locked
       modified_since not_restorable already_reverted journal_not_found   (undo, redo)
limits: 32 MiB batch, 64 MiB file (default), mode is an octal string, hash is 12 hex
```

Full documentation: `docs/reference.md` and `docs/agents.md` in the open-write repository.
