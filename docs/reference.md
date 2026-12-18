# open-write reference

This describes version `0.1.0` (milestones 1 to 4: whole-file ops, in-place edits including `ws_tolerant`, `append` and `prepend`, whole-word, regex and glob `replace`, dry-run, shortcuts, undo and redo, the journal, locking and crash recovery, the config file, `help`, the MCP server and release binaries). The [design spec](superpowers/specs/2026-12-17-open-write-design.md) has the reasoning behind it.

- [Commands](#commands)
- [Batch format](#batch-format)
- [Ops](#ops)
- [Edit ops](#edit-ops)
- [Dry run](#dry-run)
- [Shortcut commands](#shortcut-commands)
- [Results](#results)
- [Exit codes](#exit-codes)
- [Error codes](#error-codes)
- [Workspace root and paths](#workspace-root-and-paths)
- [Deny list, symlinks and limits](#deny-list-symlinks-and-limits)
- [Atomicity and rollback](#atomicity-and-rollback)
- [Locking and crash recovery](#locking-and-crash-recovery)
- [The journal](#the-journal)

## Commands

All commands print exactly one line of JSON to stdout, end it with a newline, and print nothing to stderr.

### `open-write apply`

```
open-write apply [--root DIR] [--file FILE] [--dry-run]
```

Reads a batch from stdin, or from `FILE` when `--file` is given (stdin is then ignored), validates it, and applies it.

| Flag | Meaning |
|---|---|
| `--root DIR` | Use `DIR` as the workspace root. Beats the batch's `root` and discovery. A relative `DIR` is taken from the current directory. |
| `--file FILE` | Read the batch from `FILE`. A missing or unreadable file is `invalid_field` (exit 2). |
| `--dry-run` | Validate and report, write nothing. Beats the batch's `dry_run` either way: `--dry-run=false` forces a real run. See [Dry run](#dry-run). |

Unknown flags are `invalid_field`.

### `open-write hash`

```
open-write hash PATH... [--lines A-B] [--full] [--root DIR]
```

Prints the hash and line count of each file. Flags may come before or after the paths. At least one path is required.

| Flag | Meaning |
|---|---|
| `--lines A-B` | Also print the hash of lines `A` to `B` (1-based, inclusive, `1 <= A <= B`). Line terminators are part of the lines. |
| `--full` | Print 64-character hashes instead of 12. |
| `--root DIR` | As for `apply`. |

```json
{"ok":true,"root":"/work/proj","files":[
  {"path":"a.txt","hash":"c3f9c8c283a2","lines":2,"range":[1,1],"range_hash":"2c8b08da5ce6"}]}
```

- `hash` is sha256 over the file's raw bytes, shown as the first 12 hex characters. Nothing is normalised, so it is exactly what `if_hash` checks.
- `lines` counts lines. An unterminated last line counts as a line; an empty file has 0 lines.
- A malformed `--lines` (not `A-B` in plain digits, so no sign or spaces; `A < 1`, `A > B`, or empty) is `invalid_field`, exit 2. A range past the end of the file is `range_out_of_bounds` for that path.
- Problems are reported per path in `errors` while good paths still appear in `files`. `ok` is then `false` and `exit` is the most serious class (see [exit codes](#exit-codes)).
- `hash` reads only. It creates no journal and no `.gitignore`.

### `open-write undo` and `open-write redo`

```
open-write undo [ID] [--force] [--dry-run] [--root DIR]
open-write redo [ID] [--force] [--dry-run] [--root DIR]
```

`undo` reverts a journaled batch: every file goes back to its content and mode from before the batch, files the batch created are removed (and the empty directories it created), and files it removed come back. The id may come before or after the flags; two ids are `invalid_field`.

- With no `ID`, `undo` reverts the newest `apply` entry that is `applied`, so repeated calls walk back through history (entries written in the same second are ordered exactly). With nothing to revert it fails with `journal_not_found`. With an `ID` it reverts that entry even if it is not the newest.
- An entry already reverted is `already_reverted`. An entry that is `pending`, `rolled_back` or `rollback_failed` cannot be reverted and is `invalid_field` (a `rollback_failed` batch may have changed some files; `journal ID` shows which). An unknown or pruned id is `journal_not_found`.
- **Safety check.** Every file must still hold what the batch wrote. If any does not, the whole undo is refused with `modified_since`, one error per file, and nothing is written. `--force` skips this check and restores anyway.
- A file whose previous content was over the stored-file limit (5 MiB by default; only its hash was kept) makes the undo fail with `not_restorable`. `--force` does not override this.
- Paths go through the jail again: a symlink swapped in since, or a path the deny list now blocks, is refused.
- It is atomic, like `apply`: all files are restored or none. It takes the workspace lock and heals a crashed batch first (see [Locking and crash recovery](#locking-and-crash-recovery)). Like `apply`, it checks everything before it takes the lock, so an undo that fails (`journal_not_found`, `modified_since`, ...) writes nothing, not even `.open-write/`.
- If every file already holds what the undo would restore (for example after `--force` on files you restored by hand), the undo changes nothing: it returns `ok` with `"id":null` and `"files":[]`, writes no entry, and the target stays as it was.
- The undo is itself a journal entry (`kind` `undo`, `reverts` set to the id it reverted), and the entry it reverted becomes `reverted` with `reverted_by`. A line `.open-write/` that open-write added to `.gitignore` stays.
- `--dry-run` runs every check and returns the diffs of what would be restored. It writes and journals nothing, and does not take the lock.

`redo` re-applies what an undo reverted: it is an undo of an undo entry. With no `ID` it picks the newest undo entry that is `applied` and did not itself revert an undo entry, so a second `redo` does not undo the first; with nothing to redo it is `journal_not_found`. With an `ID` it must name an undo entry (an `apply` id is `invalid_field`). After a redo the undo entry is `reverted` and the original batch is `applied` again, so it can be undone again. `undo UNDO_ID` does the same as `redo UNDO_ID`. A later `apply` does not discard redo history: if it touched the same files, `redo` fails with `modified_since`.

The result has the shape of an `apply` result (`id` is the new entry's, `files[].op` is `overwrite`, `create` or `remove`, whichever it takes to restore the file) plus `"reverts":"<id>"`.

```json
{"ok":true,"id":"20261218T101502-9c1e","root":"/work/proj","dry_run":false,"reverts":"20261218T101455-77af",
 "files":[{"path":"src/a.txt","op":"overwrite","hash":"c3f9c8c283a2","added":1,"removed":1}]}
```

### `open-write journal`

```
open-write journal [ID] [--full] [--root DIR]
```

Reads the journal. It never takes the lock, never heals, and creates nothing.

With no `ID` it lists the entries, newest first (by sequence number, not by id):

```json
{"ok":true,"root":"/work/proj","entries":[
  {"id":"20261218T101502-9c1e","kind":"undo","state":"applied","created":"2026-12-18T10:15:02Z","ops":1,"files":1,"reverts":"20261218T101455-77af"},
  {"id":"20261218T101455-77af","kind":"apply","state":"reverted","created":"2026-12-18T10:14:55Z","ops":2,"files":2,"reverted_by":"20261218T101502-9c1e"}]}
```

`entries` is `[]` when there is no journal. With an `ID` it shows that entry's files:

```json
{"ok":true,"root":"/work/proj","entry":{"id":"20261218T101455-77af","kind":"apply","state":"reverted","created":"2026-12-18T10:14:55Z","ops":2,
 "reverted_by":"20261218T101502-9c1e",
 "files":[{"path":"a.txt","op":"overwrite","prev_hash":"2c8b08da5ce6","new_hash":"c3f9c8c283a2","restorable":true}]}}
```

`prev_hash` is absent for a created file and `new_hash` for a removed one. `--full` prints 64-character hashes. `restorable` is `false` only for a file whose previous content was over the stored-file limit (5 MiB by default). An unknown id is `journal_not_found`.

### `open-write mcp`

`open-write mcp [--root DIR]` runs a Model Context Protocol server on stdin and stdout, for agents that have no shell or want typed tools. It speaks protocol version `2025-06-18`, one JSON-RPC message per line, and exits when stdin closes. Tools: `apply` (the arguments are the batch, `{"ops":[...],"dry_run":bool}`), `undo` and `redo` (`id`, `force`, `dry_run`), `journal` (`id`, `full`), `hash` (`paths`, `lines` as `"A-B"`, `full`) and `help`. Each tool runs the matching command and returns its one JSON line as text; `isError` is true when the command failed (exit code not 0), so the agent reads the same `ok` and `errors[].code` as from the shell. `--root` is passed to every tool; without it the root is found from the server's working directory. Bad protocol input is a JSON-RPC error, not a tool result. The server writes nothing but protocol messages to stdout. Register it with `claude mcp add open-write -- open-write mcp`.

### `open-write version`

Prints `{"ok":true,"version":"0.1.0"}`. `--version` is the same.

### `open-write help`

Prints one JSON line describing the tool: `commands` (name, usage and summary, shortcuts included), `ops` (each op's summary and its `required` and `optional` fields; `a|b` means one of the two), `exit_codes`, `fields` (the shape of every op field, such as `lines` being an array like `[3,5]`), `codes` (every error code) and `version`. The sets of command names, op names and error codes come from the same tables the commands run from, and tests fail if they drift; the usage strings, summaries and field lists are written by hand. `help` needs no workspace, reads no config (so it and `version` work even when `.open-write.json` is invalid) and writes nothing. Any argument is `invalid_field`.

### Bad invocations

No command, an unknown command, or an unknown flag gives exit 2 with `invalid_field`. The shortcut names are commands. `help` takes no arguments.

## Batch format

```json
{
  "root": "/optional/workspace/root",
  "ops": [
    {"op": "create", "path": "src/a.txt", "content": "text\n", "mode": "644"}
  ]
}
```

| Key | Meaning |
|---|---|
| `ops` | Required. A non-empty array of op objects. |
| `root` | Optional string. The workspace root (see [root discovery](#workspace-root-and-paths)). |
| `dry_run` | Optional boolean. `true` validates and reports without writing. See [Dry run](#dry-run). |

Any other top-level key is `invalid_field`. A wrong-typed value (including `null`) is `invalid_field`, never ignored. Whitespace and key order do not matter, and only one JSON document is allowed: anything after the closing brace is `invalid_json`.

## Ops

Each op is an object with `op` and `path` plus the fields below. Unknown keys are `invalid_field`.

| Field | Used by | Meaning |
|---|---|---|
| `op` | all | `create`, `overwrite`, `remove` or one of the [edit ops](#edit-ops). Anything else is `unknown_op`. |
| `path` | all | File path, relative to the root (or absolute inside it). |
| `content` | create, overwrite | The new content as a JSON string. May be `""` (an empty file). |
| `content_file` | create, overwrite | Read the content from this file instead. Same path rules as `path`. |
| `mode` | create, overwrite | Octal permissions as a string: `"644"`, `"0755"`, `"600"`. |
| `if_hash` | overwrite, remove | Fail with `stale_file` unless the file's current 12-character hash equals this (lowercase hex). |

`create` and `overwrite` take exactly one of `content` and `content_file`. `remove` takes neither, nor `mode`. `if_hash` is not allowed on `create`. A missing required field is `missing_field`; a wrong type or value is `invalid_field`.

### `create`

Makes a new file. Fails with `already_exists` if the path exists. Missing parent directories are created (mode 0755). The file's mode is `mode`, or 0644, whatever the umask.

### `overwrite`

Replaces the whole content of an existing file. Fails with `not_found` if it does not exist. The file keeps its current mode unless `mode` is given.

### `remove`

Deletes a file. Fails with `not_found` if it does not exist. Parent directories are left in place.

### Rules that apply to all ops

- **Sequence.** Ops on the same path run in order against the evolving state: `create` then `overwrite` then `remove` is valid, `remove` then `create` is valid, `overwrite` after `remove` is `not_found`. A `create` followed by `remove` of the same path leaves nothing behind, not even the directories the batch created.
- **Validation is complete.** Every op is checked in memory, and all failures are reported together, each with the zero-based index of its op. If any fail, nothing is written and no journal entry is made.
- **Content is exact.** Bytes are written as given: no newline, line-ending or encoding changes. `content_file` may hold NUL bytes or invalid UTF-8. It is read from disk when the batch is validated, before any op runs, so it cannot refer to a file created earlier in the same batch (`not_found`). There is no `move` op: a move is `create` with `content_file` plus `remove`. Edit ops may follow `create` or `overwrite` of the same path in one batch (see [Edit ops](#edit-ops)).
- **Conflicts.** A file and a directory cannot share a path inside one batch (`create p` then `create p/q`): the later op fails with `not_a_file`.

## Edit ops

Edit ops change part of an existing file in place. Nothing is rewritten that you did not name, and the file keeps its mode.

| Op | Fields | What it does |
|---|---|---|
| `replace` | `path` or `glob`, `old`, `new`, optional `occurrence`, `word`, `regex` | Replaces the text `old` with `new`. `old` may span lines and may be as small as one character. |
| `replace_range` | `lines`, `content`, a guard | Replaces lines `A` to `B` with `content`. Empty `content` deletes them. |
| `delete_range` | `lines`, a guard | Deletes lines `A` to `B`. |
| `insert_after` | `line`, `content`, a guard when `line` > 0 | Inserts `content` after line `N`. `line` 0 inserts at the top. |
| `append` | `content` | Adds `content` at the end of the file, exactly as given. No guard. |
| `prepend` | `content` | Adds `content` at the start of the file. No guard. |

Extra fields: `if_hash` (whole-file guard, as for `overwrite`), `lines` (`[A, B]`, 1-based, `A <= B`), `line` (integer, 0 up to the line count), `range_hash` or `expect` (the line guard, below), `occurrence`, and the `replace`-only fields `ws_tolerant`, `word`, `regex` (booleans) and `glob` (a string); see below. `replace_range` and `insert_after` take their text as `content` or `content_file` (exactly one, as for `create`). `replace` and `delete_range` take no content, `append` and `prepend` take `content` or `content_file` and optionally `if_hash` (and nothing else), and no edit op takes `mode`. Wrong or missing fields are `invalid_field` or `missing_field` (exit 2).

**`replace` matching.** `old` is matched exactly, byte for byte, and must be non-empty. By default it must match exactly once. `occurrence` picks otherwise: a positive integer N (the Nth match, counted from 1, non-overlapping, left to right) or `"all"`. No match is `no_match`, with up to three `candidates` (`{line, text}`): windows of as many lines as `old` has, most similar first, listed only when reasonably similar (a Dice score of at least 0.3 on character pairs), so a multi-line `old` shows you the line that differs. An `occurrence` N larger than the number of matches is also `no_match`, with no candidates. More than one match without `occurrence` is `ambiguous_match`, with the matches as `{line, ctx}` (a line either side of each). At most 20 are listed; if there were more, `matches_total` says how many. `old` equal to `new` is allowed and changes nothing.

**`word` and `regex`.** `"word": true` matches `old` as literal text only where the byte before and after it is not a letter, digit or underscore (an edge of `old` that is itself punctuation needs no check), so renaming `fmtPrice` leaves `myfmtPrice` alone. `"regex": true` reads `old` as a Go RE2 pattern with no implicit flags (`(?m)` and `(?s)` work inline); `$1`, `${name}` and `$$` in `new` expand from the match, and empty matches are ignored. With both, the pattern is wrapped in word boundaries. `occurrence` works as for literal text (default: exactly one match). An invalid pattern is `invalid_field`. Newlines in `old` and `new` take the line endings of a uniformly LF or CRLF file, as for any replace. Neither combines with `ws_tolerant` (`invalid_field`).

**`glob`.** Instead of `path`, a `replace` may carry `glob`, such as `src/**/*.js`: one op edits every file the pattern matches. Segments use `path.Match` rules (`*`, `?`, `[a-z]`); a whole segment `**` matches any number of directories, and a trailing `**` matches every file below. The pattern is relative and may not contain `..`. Only files on disk at planning time match (not files an earlier op of the same batch creates). Deny-listed paths, symlinks, binary files, files over the size limit and files where `old` finds nothing are left alone without error; if no file qualifies the op fails with `no_match`. `occurrence` defaults to `"all"` here; an explicit `"only"` or number applies to each file and fails the whole batch (for example `ambiguous_match`, with that file's `path`) as usual. The result has one `files` entry per edited file, and the whole batch is still all or nothing, journaled as one entry.

**`ws_tolerant`.** With `"ws_tolerant": true`, a `replace` whose `old` finds nothing exactly is retried line by line: leading and trailing spaces and tabs are ignored and each inner run of spaces and tabs counts as one space. The lines (blank ones included) must be equal, the match must be unique, and it covers whole lines (plus the final newline if `old` ends with one). Exact matching always goes first: one exact match is used as is, and several exact matches are still `ambiguous_match`. When the tolerant match was used, `new` is re-indented to the file's indentation (blank lines get none), and the file result carries `"fuzzy":true` and `"matched_lines":[A,B]`, the real lines it matched. `ws_tolerant` together with `occurrence` N or `"all"` is `invalid_field`; `"occurrence":"only"` is fine.

**`append` and `prepend`.** `append` writes `content` at the very end, byte for byte; if the file is not empty and its last line has no newline, that line is ended first, with the file's own newline (CRLF in a CRLF file). `prepend` writes `content` at the very start and ends it with the file's newline if it lacks one. Nothing else in the file is touched. Empty `content` changes nothing. A missing file is `not_found`; `append` and `prepend` do not create files (use `create`). They compose with other edits in one batch: an `append` and a `prepend` on one path both apply, and an `append` after an edit of the last line lands after it. Two appends to one path in one batch are `overlapping_ops`: send one `append` with all the text. Both are journaled and undoable like any edit.

**Line guard.** Range ops, and `insert_after` with `line` above 0, must carry exactly one of:

- `range_hash`: the 12-character hash of exactly the targeted lines (for `insert_after`, line `line`), from `open-write hash PATH --lines A-B`.
- `expect`: the text of those lines, exact, lines joined with `\n`. A missing final newline on the last line is tolerated.

`insert_after` at `line` 0 takes no guard (giving one is `invalid_field`). A mismatch is `stale_range`, with the guarded range's `current_hash` and `current_lines`. Lines outside the file are `range_out_of_bounds`.

**Line numbers refer to the file as it was before the edits.** Edits between whole-file ops (`create`, `overwrite`, `remove`) on one path all address the same starting content, so you never do line arithmetic and the order of edits does not matter. `if_hash` is checked against that starting content. Two ops that change the same line are `overlapping_ops` (reported on the later one, naming the earlier). Several matches of a single `occurrence: "all"` may share a line. Inserting at a point strictly inside another edit, or two inserts at the same point, also overlap. An `insert_after` line N does not change line N, so it may be combined with an edit of line N: the inserted text lands after the edited line. `errors[]` is in op order.

**Line endings.** In a file that is entirely LF or entirely CRLF, newlines in `old`, `new`, `content` and `expect` are converted to the file's style, so you can always write `\n`. Mixed files, files with no newline, and a lone `\r` are left as written. `create` and `overwrite` are never converted. Added lines get the file's terminator, except at the end of a file that has none; `insert_after` the unterminated last line ends that line first. Inserting into an empty file adds the newline too.

**Other rules.** The file must exist (`not_found`), be a regular file (`not_a_file`) and not binary: a NUL byte in the first 8 KiB is `binary_file`. Policy applies as for any op (`.env` soft-denied, `.git` and symlinks refused, root jail). Edits are journaled like every other op.

**Results.** Each edit op has its own entry in `files[]`: `added` and `removed` count the lines that op alone changed (diffed over the lines it touches), and the edits between two whole-file ops on one path all report the same `hash`, the file's state after the last of them.

```json
{"ops":[
  {"op":"replace","path":"src/app.go","old":"timeout := 5","new":"timeout := 30"},
  {"op":"delete_range","path":"src/app.go","lines":[40,42],"range_hash":"3abebdc9c3c7"},
  {"op":"insert_after","path":"src/app.go","line":10,"expect":"import \"fmt\"","content":"import \"os\"\n"}]}
```

## Dry run

`--dry-run` (or `"dry_run": true` in the batch) runs the whole validation and reports what would happen, without touching the disk: no files, no journal, no `.open-write` directory, no `.gitignore` change. The result has `"dry_run":true` and `"id":null`. Each path's first `files[]` entry carries `diff`, a unified diff of that path's net change (`a/PATH` and `b/PATH`, `/dev/null` for a file that does not exist before or after). Later entries for the same path, and paths with no net change, carry no diff. Binary content shows as `Binary files a/x and b/x differ`. Failures are reported exactly as in a real run, with the same exit codes.

## Shortcut commands

One-op commands for the common cases. Each builds a one-op batch and runs it through `apply`, so results, errors and exit codes are identical. Only the path is on the command line; content comes from stdin, byte for byte, so quoting never matters. Flags may come before or after the path.

| Command | Stdin | Flags |
|---|---|---|
| `create PATH` | the file content | `--root`, `--dry-run` |
| `overwrite PATH` | the file content | `--root`, `--dry-run`, `--if-hash H` |
| `remove PATH` | none | `--root`, `--dry-run`, `--if-hash H` |
| `replace PATH` | JSON object: `old`, `new`, optionally `occurrence`, `word`, `regex`, `if_hash` | `--root`, `--dry-run`, `--if-hash H` |
| `insert PATH` | JSON object: `line`, `content`, `range_hash` or `expect` | `--root`, `--dry-run`, `--if-hash H` |
| `delete-lines PATH` | none | `--lines A-B`, `--range-hash H`, `--root`, `--dry-run`, `--if-hash H` |
| `replace-lines PATH` | the new lines | `--lines A-B`, `--range-hash H`, `--root`, `--dry-run`, `--if-hash H` |
| `append PATH` | the text to add | `--root`, `--dry-run`, `--if-hash H` |
| `prepend PATH` | the text to add | `--root`, `--dry-run`, `--if-hash H` |

The JSON given to `replace` and `insert` must not contain `op` or `path`, and `if_hash` may be given once, in JSON or as a flag. The line shortcuts take the guard as `--range-hash` only; use `apply` for `expect`.

## Results

### Success

```json
{"ok":true,"id":"20261217T163852-2005","root":"/work/proj","dry_run":false,
 "files":[
  {"path":"src/a.txt","op":"create","hash":"c3f9c8c283a2","added":2,"removed":0},
  {"path":"old.txt","op":"remove","hash":null,"added":0,"removed":14}]}
```

- `id` is the journal entry id (`YYYYMMDDTHHMMSS-xxxx`). It is `null` when the batch left every file as it was: nothing was written and no entry was made.
- `warnings` appears only when the command succeeded but something secondary failed, today only pruning old journal entries (the batch is applied and still undoable). It is a list of messages; do not parse them.
- `recovered` appears only when this run first rolled back an interrupted batch; it lists the ids, on success and on failure results alike (see [Locking and crash recovery](#locking-and-crash-recovery)).
- `reverts` appears on `undo` and `redo` results: the id of the entry reverted.
- `files` has one entry per op, in op order, with the path cleaned relative to the root.
- `hash` is the file's new 12-character hash, so it can be fed straight into the next `if_hash`. It is `null` after a `remove`.
- `added` and `removed` are line counts of the change. They come from a shortest edit script for ordinary edits. Rewrites of more than about 2,000 changed lines are counted by comparing the lines each side has, which is exact unless a large block was only moved.
- File content is never echoed.

### Failure

```json
{"ok":false,"exit":1,"root":"/work/proj","errors":[
  {"op":0,"path":"a.txt","code":"stale_file","msg":"file changed since if_hash was taken",
   "current_hash":"c3f9c8c283a2","current_lines":["one","two"]}]}
```

| Field | Meaning |
|---|---|
| `exit` | The process exit code. |
| `root` | The resolved workspace root, when one was determined. |
| `errors[].op` | Zero-based index of the failing op. Omitted when not tied to one op. |
| `errors[].path` | The path concerned, as written in the op. |
| `errors[].code` | A stable code. Branch on this. |
| `errors[].msg` | A human-readable message. Do not parse it. |
| `errors[].current_hash`, `current_lines` | On `stale_file`: the file's current hash and its first 20 lines. On `stale_range`: the hash and lines of the guarded range. Terminators removed, each line cut to 200 characters. Retry with the hash. |
| `errors[].matches`, `matches_total` | On `ambiguous_match`: up to 20 matches as `{line, ctx}`; `matches_total` is the real count when more than 20. |
| `errors[].candidates` | On `no_match` (text not found): up to three similar windows as `{line, text}`. |
| `rollback` | Present when writing had begun: `"clean"` or `"failed"`. |

Messages may change between versions; codes will not.

## Exit codes

| Exit | Meaning | Written? |
|---|---|---|
| 0 | Success. | Yes |
| 1 | An op failed validation (`not_found`, `already_exists`, `stale_file`, `not_a_file`, `no_match`, `ambiguous_match`, `stale_range`, `range_out_of_bounds`, `overlapping_ops`, `binary_file`, `too_large`, `modified_since`, `already_reverted`, `not_restorable`, `journal_not_found`). | No |
| 2 | Bad invocation or invalid batch (`invalid_json`, `unknown_op`, `missing_field`, `invalid_field`). | No |
| 3 | Policy refusal (`outside_root`, `denied_path`, `symlink`). | No |
| 4 | I/O, journal or lock failure (`io_error`, `journal_error`, `rollback_failed`, `locked`). | Rolled back |

When errors of several classes occur together, the exit code is the most serious: 4, then 2, then 3, then 1.

## Error codes

| Code | Exit | Meaning |
|---|---|---|
| `invalid_json` | 2 | The input is not exactly one valid JSON object (including trailing data after it). |
| `unknown_op` | 2 | `op` is not a known op. |
| `missing_field` | 2 | A required field is absent. |
| `invalid_field` | 2 | A field has the wrong type or value, or the invocation is wrong. |
| `outside_root` | 3 | The path resolves outside the root. |
| `denied_path` | 3 | The path is on the deny list. |
| `symlink` | 3 | The path, or a directory below the root in it, is a symlink. |
| `not_found` | 1 | The file does not exist (also a missing `content_file`). |
| `already_exists` | 1 | `create` target exists. |
| `not_a_file` | 1 | The path is a directory or special file, or a parent of it is a file. |
| `stale_file` | 1 | `if_hash` does not match. |
| `range_out_of_bounds` | 1 | `hash --lines`, or an edit's `lines` or `line`, is outside the file. |
| `no_match` | 1 | `replace`: `old` (or the Nth occurrence) is not in the file. Carries `candidates`. |
| `ambiguous_match` | 1 | `replace`: `old` matches more than once and no `occurrence` was given. Carries `matches`. |
| `stale_range` | 1 | The `range_hash` or `expect` guard does not match the lines now in the file. Carries `current_hash`, `current_lines`. |
| `overlapping_ops` | 1 | Two edits touch the same line. Reported on the later op. |
| `binary_file` | 1 | An edit op on a file with a NUL byte in its first 8 KiB. |
| `too_large` | 1 | The batch is over 32 MiB, or a file or `content_file` is over the file limit (64 MiB, or `max_file_bytes`), or an edit would make a file larger than that. |
| `modified_since` | 1 | `undo` or `redo`: a file changed after the batch. One error per file; `--force` overrides. |
| `already_reverted` | 1 | `undo` or `redo`: that entry was already reverted. |
| `not_restorable` | 1 | `undo` or `redo`: a file's previous content was over 5 MiB and only its hash was kept. `--force` does not override. |
| `journal_not_found` | 1 | `undo`, `redo` or `journal`: no such entry (or nothing to undo or redo). |
| `locked` | 4 | Another open-write held the workspace lock for 10 seconds. Nothing was written. |
| `io_error` | 4 | A filesystem operation failed. |
| `journal_error` | 4 | The journal could not be written; nothing was changed. |
| `rollback_failed` | 4 | After a failure, or while healing an interrupted batch, a file could not be restored. One error per file, with its `path`. |


## Config file

An optional `.open-write.json` at the workspace root changes the policy and the limits. Every key is optional. It is read once per invocation. An unknown key, a wrong type, trailing data, a non-object, or a limit below 1 is `invalid_field` (exit 2), and then every command that uses the workspace refuses to run until the file is fixed (`version` and `help` read no config, so they still work). An `allow` or `deny` pattern that is empty or malformed (an unclosed `[`, a trailing `\`) is `invalid_field` too. The file must be a regular file, not a symlink, and it is never writable through open-write.

```json
{
  "allow": ["src/**", "docs/**"],
  "deny": ["**/*.pem", "secrets/**"],
  "max_file_bytes": 67108864,
  "journal": {"keep": 50, "max_entry_file_bytes": 5242880}
}
```

| Key | Meaning | Default |
|---|---|---|
| `allow` | If non-empty, a path must match at least one pattern. An entry that names `.env` or `.env.*` lifts their default deny. | empty: every path inside the root |
| `deny` | A path matching any pattern is refused with `denied_path` (exit 3). Deny wins over allow. | none |
| `max_file_bytes` | Largest file open-write reads or writes, in bytes. | 64 MiB |
| `journal.keep` | Number of journal entries kept. | 50 |
| `journal.max_entry_file_bytes` | Largest file whose copy the journal keeps; larger files keep only a hash. | 5 MiB |

Patterns are relative to the root: `*` matches within one path segment, `**` across segments, `?` one character. `.git`, `.open-write` and `.open-write.json` can never be written, whatever the config says.

## Workspace root and paths

The root is the first of:

1. `--root DIR`
2. `root` in the batch
3. The nearest directory, from the current directory upward, that contains `.git` (a directory or a file, so worktrees count) or `.open-write.json`
4. The current directory

It is resolved to its real path and reported as `root`. All relative paths are relative to the root, not to the current directory. Absolute paths are accepted only if they are inside the root; either spelling of the root works (for example `/var/...` and `/private/var/...` on macOS).

Paths are cleaned (`./a`, `d//b`, `x/../c` are fine). These are `invalid_field`: an empty path, `.`, a path ending in `/`, and a path containing a NUL byte. `..` that climbs out is `outside_root`. A root that does not exist or is not a directory is `invalid_field`.

## Deny list, symlinks and limits

Never writable, at any depth, whatever the letter case of the first group:

- `.git` and everything under it
- `.open-write` and everything under it, and `.open-write.json`
- `.env` and `.env.*` (case-sensitive; an `allow` entry in the [config file](#config-file) lifts this)

Names that only resemble these (`.gitignore`, `.github/`, `.envrc`, `environment.txt`) are fine. `content_file` follows the same rules, so a secret cannot be copied out through it.

open-write never follows a symlink below the root, whether the link is the file or one of its parent directories, and whether it points inside or outside the root. This applies to every op, to `content_file`, to `hash`, and again immediately before each write and each rollback step. The root itself may be reached through a symlink.

| Limit | Value |
|---|---|
| Batch input | 32 MiB |
| File read or written | 64 MiB (`max_file_bytes`) |
| File copy kept in the journal | 5 MiB (`journal.max_entry_file_bytes`; larger files keep only their hash) |

## Atomicity and rollback

1. **Validate.** Every op is checked against the files on disk and the policy. Nothing is written yet. A batch that fails here writes nothing, not even `.open-write/`. The one exception: when a crashed batch is waiting, it is healed first (see [Locking and crash recovery](#locking-and-crash-recovery)), because a half-written tree can make a valid batch fail validation.
2. **Lock and validate again.** A real run takes the [workspace lock](#locking-and-crash-recovery) and checks the batch a second time, against whatever the previous writer left.
3. **Journal.** An entry is created in `pending` state, holding a copy of every file about to change. If that fails: `journal_error`, nothing changed.
4. **Write.** Each file is written to a temporary file in its own directory, synced, and renamed into place, so a reader never sees a half-written file. Removals are synced too.
5. **Finish.** The entry becomes `applied`, and the journal is pruned to its newest `journal.keep` entries (50 by default).

If step 4 or 5 fails, completed steps are undone in reverse from the saved copies, directories the batch created are removed, and the entry becomes `rolled_back`. The result has `exit` 4, `io_error` (or `journal_error`) and `"rollback":"clean"`. If a file cannot be restored, the result has `"rollback":"failed"` and one `rollback_failed` error per such file; the entry becomes `rollback_failed`.

## Locking and crash recovery

Every command that writes takes an exclusive lock on `.open-write/lock` (`flock`): a real `apply`, the shortcuts, `undo` and `redo`. A second one waits up to 10 seconds, then fails with `locked` (exit 4) and writes nothing. `hash`, `--dry-run` and `journal` only read: they never take the lock and never wait. A batch that fails validation takes it only when an interrupted batch is waiting (see below).

A batch killed in the middle (power loss, `kill -9`) leaves its journal entry `pending`. The next writer rolls it back before doing anything else, and reports it as `"recovered":["<id>"]`. The rollback checks each file against the hashes the entry recorded, so it never overwrites newer work:

- a file holding the batch's new content is restored (a created file is removed, with the empty directories the batch made);
- a file already holding its previous content is left as it is;
- any other file is left alone and reported as `rollback_failed`, and so is a file whose previous content was over 5 MiB.

This heal happens before the new batch is validated, so it also happens when that batch then fails: the failure result carries `recovered` too, and so does a `rollback_failed` failure for the entries healed before the conflict.

With no conflict the entry becomes `rolled_back`. With a conflict it becomes `rollback_failed`, that command does not run (exit 4, one `rollback_failed` per file), and the next invocation proceeds normally. Reads (`hash`, `--dry-run`, `journal`) never heal: they show the tree as the crash left it, and `journal` lists the entry as `pending`.

## The journal

```
.open-write/journal/<id>/
  meta.json
  before/0, before/1, ...   previous content of each changed file
```

Directories are mode 0700 and files 0600. `meta.json`:

```json
{"id":"20261217T163852-2005","kind":"apply","state":"applied","created":"2026-12-17T16:38:52Z","ops":3,"seq":7,
 "files":[{"path":"a.txt","op":"overwrite","existed":true,"prev_mode":420,
           "prev_hash":"<64 hex>","new_hash":"<64 hex>","before":"before/0","created_dirs":["d"]}]}
```

- `kind` is `apply`, or `undo` for an entry written by `undo` or `redo`; an undo entry has `reverts` (the id it reverted). `seq` numbers the entries (one more than the highest), which is how "newest" is decided.
- `state` is `pending`, `applied`, `reverted` (an undo or redo reverted it; the entry then has `reverted_by`), `rolled_back` or `rollback_failed`.
- One record per path, in first-use order. `op` is the net effect: `create`, `overwrite` or `remove`. A batch that leaves every path exactly as it was (an identical `overwrite`, a `replace` of text with itself, an empty `append`, a file created then removed) writes no entry: its result has `"id":null` and the next `undo` reverts the previous real batch.
- `before` is omitted for created files and for files over 5 MiB, which keep only `prev_hash`.
- `created_dirs` lists the parent directories the batch created, root-relative.
- Batches that fail validation, policy or parsing leave no entry. Every other apply does, in git repositories or not.
- In a git repository, `.open-write/` is added to `.gitignore` once (the file is created if needed, an existing file keeps its mode).

- **Retention.** The newest 50 entries are kept (`journal.keep` in the [config file](#config-file) changes this), undo entries included. Older ones are deleted after each successful `apply`, `undo` or `redo`, except a `pending` one. Undoing a deleted entry is `journal_not_found`. Batches that fail do not prune. A journal directory with no `meta.json` (left by a crash while the entry was being created) is deleted at the same time.
- **Damage.** An entry whose `meta.json` cannot be parsed makes `apply`, `undo`, `redo` and `journal` fail with `journal_error` (exit 4) rather than skip it, so lost undo history is never hidden. Delete that entry's directory under `.open-write/journal/` to continue.
