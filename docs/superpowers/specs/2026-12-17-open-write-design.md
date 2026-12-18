# open-write: design specification

Status: reviewed; ready for implementation planning. Date: 2026-12-17.

Every decision here was confirmed by the owner, either in design discussion or in a one-by-one review of the author's proposals on 2026-12-17. Items marked **[call]** are details the author added while applying that review; they follow from the owner's choices but have not been reviewed individually.

## 1. Intent

`open-write` is a command-line tool that AI agents call from a shell to create, modify and remove file contents safely.

Agents currently edit files with heredocs, `sed` and `echo >`. These fail in four ways, and open-write exists to remove all four:

1. **Quoting and escaping breakage.** Shell quoting corrupts content.
2. **Silent clobbering and wrong edits.** A bad pattern or stale line number changes the wrong text and nobody notices.
3. **Half-applied changes.** A multi-file change fails midway and leaves the tree inconsistent.
4. **Token waste.** Verbose tool output and re-reading files to confirm edits burn context.

### Goals

- Content never travels through shell arguments.
- Every edit either applies exactly as described or fails loudly with enough detail to retry in one call.
- A batch of operations across many files applies completely or not at all.
- Every applied batch can be undone, with or without git.
- Output is compact, stable JSON that agents parse without guessing.
- Works with any agent that can run a shell command. No framework coupling.

### Non-goals (version 1)

- Reading or searching files. Agents keep using `cat`, `rg` and so on. The single exception is the `hash` helper (section 5.7), which exists only to support edit guards.
- Directory operations as first-class ops (`mkdir`, `mv`, `cp`). Parent directories are created automatically on `create` (section 6).
- Merging, three-way diff, or conflict resolution.
- Interactive use, a text output mode, or an MCP server.
- Windows. Version 1 targets macOS and Linux.

### Anti-goals (failure even if it technically works)

- Any code path that can leave a batch half-applied without recovery.
- An edit that silently matches the wrong text.
- Output that needs a second call to find out what happened.
- Behaviour that differs depending on whether git is present.

## 2. Approaches considered

| Approach | Verdict |
|---|---|
| A. One-file exact-match replace per call | Simple and familiar, but no multi-file atomicity and quoting-prone as arguments. Kept only as the matching primitive. |
| B. Line-range edits guarded by a version hash | Precise and cheap, but line numbers drift. Kept as a secondary op set with a mandatory guard. |
| C. Batch transaction on stdin | Safest and best for multi-file work. **Chosen as the core.** Thin shortcut commands wrap it so there is one code path. |

The owner chose C with shortcuts, with A's matching and B's line ranges as op types.

## 3. Decisions summary

| Topic | Decision |
|---|---|
| Audience | Any agent with a shell |
| Scope | Write-side only, plus the `hash` helper |
| Input | Batch JSON on stdin, plus shortcut commands |
| Content transport | stdin or files, never argv |
| Output | JSON only, one object on stdout |
| Matching | Exact unique match by default; opt-in whitespace tolerance; line-range ops |
| Line-range guard | Every range op needs `range_hash` **or** `expect` (the lines' text); `if_hash` optional. `expect` needs no prior `hash` call |
| Line numbers in a batch | Refer to the file before the batch; applied bottom-up |
| Hash | sha256 over raw bytes, first 12 hex chars, `--full` for 64 |
| Undo | Always journal; `undo` reverts; undos are journaled too, so `redo` works |
| Symlinks | Refused below the root |
| Boundaries | Workspace-root jail plus optional allow/deny config |
| Exit codes | 0, 1, 2, 3, 4 (section 9) |
| Dry-run | Same result plus unified diff, writes nothing, no journal entry |

## 4. Workspace root

The root is where the jail, the config file and the journal live.

Resolution order: `--root PATH` flag, then `"root"` in the batch, then the nearest ancestor of the current directory that contains `.open-write.json` or `.git`, then the current directory. The resolved root is reported in every result.

All relative paths in a batch are relative to the root.

## 5. Commands

All commands write exactly one JSON object to stdout. Nothing is written to stderr except an unrecoverable internal error. Exit codes are in section 9.

### 5.1 `apply`

```
open-write apply [--root PATH] [--dry-run] [--file PATH]
```

Reads a batch (section 7) from stdin, or from `--file`. Applies it atomically.

### 5.2 Shortcuts

Each shortcut builds a one-operation batch and runs it through `apply`. Same code path, same result format.

```
open-write create    PATH   < raw content on stdin
open-write overwrite PATH   < raw content on stdin
open-write remove    PATH   [--if-hash H]
open-write replace   PATH   < JSON on stdin: {"old": "...", "new": "...", "occurrence": "only", "ws_tolerant": false}
open-write insert    PATH   < JSON on stdin: {"line": N, "range_hash": "...", "content": "..."}
open-write delete-lines PATH --lines A-B --range-hash H
open-write replace-lines PATH --lines A-B --range-hash H   < raw content on stdin
```

Flags common to all: `--root`, `--dry-run`, `--if-hash`. Paths are the only content allowed in argv.

### 5.3 `undo`

```
open-write undo [ID] [--force] [--dry-run]
```

Reverts the most recent applied batch, or the named entry. Section 12.

```
open-write redo [ID] [--force] [--dry-run]
```

Reverts the most recent applied undo, or the named undo entry, restoring what that undo took away. Section 12.

### 5.4 `journal`

```
open-write journal [ID] [--full] [--root DIR]
```

With no id, lists the journal entries newest first. With an id, shows that one entry with each file's `path`, net op and hashes. Hashes show 12 hex characters; `--full` shows all 64 **[call]**. There is no `--limit`: retention already caps the list at the last 50 entries **[call]**.

### 5.5 `version`

Prints `{"ok":true,"version":"..."}`. `--version` is an alias.

### 5.6 `help`

Prints a short JSON description of commands and op types, so an agent can self-discover.

### 5.7 `hash`

```
open-write hash PATH... [--lines A-B] [--full]
```

Returns the hash of each file, and optionally the hash of a line range.

- Algorithm: sha256 over the raw bytes, no normalisation of line endings or encoding. It matches exactly what the guards check.
- Display: first 12 hex characters. `--full` returns all 64.
- `--lines A-B` applies to every path given. `range_hash` covers lines A through B inclusive, including their line terminators. If B is the last line and has no terminator, none is included.
- The same function computes the `hash` field in every apply result and every guard check.
- `hash` obeys the root jail and deny list.

## 6. Paths and files

- Paths are relative to the root. Absolute paths are accepted only if they resolve inside the root.
- Every path is cleaned (`.` and `..` resolved) before any check. A path that leaves the root fails with `outside_root`.
- **Symlinks are refused entirely.** The root itself is resolved once (so a root under a symlinked directory such as macOS `/tmp` still works). Below the root, if the target or any directory component of a path is a symlink, the op fails with `symlink`. This applies to every op, including `remove`, to `content_file`, and to journal restores. The check is repeated immediately before each write to catch a link swapped in after validation.
- `create` makes missing parent directories. They are recorded in the journal and removed on undo if empty.
- Directories cannot be edited or removed. Operating on a directory fails with `not_a_file`.
- File mode is preserved on edits. `create` uses mode 0644, or the mode given in the op's `mode` field.

### Text handling

- Content in a batch is UTF-8 (JSON strings). Files may contain arbitrary bytes. Edit ops work on bytes.
- **Binary files:** edit ops on a file containing a NUL byte in its first 8 KiB fail with `binary_file`. `create`, `overwrite` and `remove` are still allowed.
- **Line endings:** a file that is uniformly CRLF or uniformly LF is treated as that style. Newlines in `old`, `new` and `content` are converted to the file's style before matching or writing. Mixed files get no conversion and exact matching.
- **Final newline:** line-range and text edits preserve whether the file ended with a newline, unless the edit touches the last line. `create` and `overwrite` write content exactly as given, adding nothing.
- **Size limits**: batch input up to 32 MiB, any single edited file up to 64 MiB, measured on the file read and on the result of edits. Exceeding either fails with `too_large`.

## 7. Batch format

```json
{
  "root": ".",
  "dry_run": false,
  "ops": [
    {"op": "create", "path": "src/new.go", "content": "package src\n"},
    {"op": "replace", "path": "src/old.go", "old": "foo(", "new": "bar("},
    {"op": "remove", "path": "tmp/scratch.txt"}
  ]
}
```

`root` and `dry_run` are optional. Command-line flags override them.

### 7.1 Op types

| `op` | Required fields | Optional fields | Meaning |
|---|---|---|---|
| `create` | `path`, `content` or `content_file` | `mode` | Create a new file. Fails with `already_exists` if present. |
| `overwrite` | `path`, `content` or `content_file` | `if_hash`, `mode` | Replace the whole file. Fails with `not_found` if absent. |
| `remove` | `path` | `if_hash` | Delete a file. Fails with `not_found` if absent. |
| `replace` | `path`, `old`, `new` | `occurrence`, `ws_tolerant`, `if_hash` | Replace matched text. |
| `replace_range` | `path`, `lines`, `range_hash` or `expect`, `content` | `if_hash` | Replace whole lines `lines[0]` through `lines[1]`. |
| `delete_range` | `path`, `lines`, `range_hash` or `expect` | `if_hash` | Delete whole lines. |
| `append` | `path`, `content` or `content_file` | `if_hash` | Add content at the end of an existing file. `not_found` if absent **[call, confirmed]**. If the file is non-empty and has no final newline, one is added first (in the file's own line-ending style); the content is otherwise written exactly as given. No range guard. |
| `prepend` | `path`, `content` or `content_file` | `if_hash` | Add content at the start of an existing file. `not_found` if absent. The content is terminated with the file's newline when it lacks one. No range guard. |
| `insert_after` | `path`, `line`, `content` | `range_hash`, `expect`, `if_hash` | Insert lines after line `line`. `line: 0` inserts at the start and takes no guard at all (a guard on line 0 would guard nothing, so it is `invalid_field`). For `line >= 1`, `range_hash` (the hash of that single line) or `expect` (that line's text) is required. |

`content_file` is a path read at apply time instead of inline `content`. It obeys the jail. Exactly one of `content` and `content_file` may be given. `replace_range`, `insert_after`, `append` and `prepend` also accept `content_file`.

### 7.2 `replace` fields

- `old`: text to find. Must be non-empty. Matched exactly (byte for byte, after the line-ending conversion in section 6).
- `new`: replacement. May be empty, which deletes the match.
- `occurrence`: `"only"` (default), a positive integer, or `"all"`.
  - `"only"`: the match must occur exactly once, else `no_match` or `ambiguous_match`.
  - integer N: replace the Nth occurrence, counted from 1.
  - `"all"`: replace every occurrence; at least one must exist.
- `ws_tolerant`: boolean, default false. See section 8.

### 7.3 Guards

- `if_hash`: the file's current 12-character hash (from `hash` or a previous result). If it differs, the op fails with `stale_file`.
- `range_hash` or `expect`: one of them is required on every `replace_range`, `delete_range` and `insert_after` (with `line >= 1`); giving both is `invalid_field`. If the hash of those lines, or their text, now differs, the op fails with `stale_range`.
- `expect` is the text of the guarded lines. It is compared byte for byte with those lines, except that a missing final newline on `expect` is tolerated. Other whitespace must match exactly. Line endings follow the file-style conversion in section 6.
- A stale failure returns the current hash and the current lines, truncated to 20 lines and 200 characters per line, so the agent can retry in one call.

### 7.4 Line semantics

- Lines are numbered from 1. A line includes its terminator. A file with no final newline has an unterminated last line. An empty file has zero lines.
- A range `[a, b]` must satisfy `1 <= a <= b <= line count`, else `range_out_of_bounds`.
- Inserted or replacement content that does not end in a newline gets one added, unless it lands at the end of a file that had no final newline. (Marked call, confirmed: content inserted into an empty file counts as landing in a text file with zero lines, so it gets its newline.)

### 7.5 Ordering and conflicts

Line numbers and text matches all refer to the file as it was **before the batch** (or before the most recent whole-file op on that path, see below). The tool applies edits bottom-up internally. Agents never track line shifts.

Rules:

- `create`, `overwrite` and `remove` are whole-file ops. Ops on one path are processed in order. Edit ops between two whole-file ops on the same path form a segment, and all edits in a segment address the content as of the start of that segment.
- Edits within one segment must not overlap. Two edits touching overlapping bytes or lines fail with `overlapping_ops`.
- A `create` followed by edits to the same path in one batch is allowed. The edits address the created content.
- A `remove` followed by `create` of the same path is allowed and acts as an overwrite for journaling.

## 8. Matching rules

### Exact matching (default)

`old` must be found byte for byte. With `occurrence: "only"`:

- zero matches: `no_match`. The error includes up to 3 nearest candidates, each as `{line, text}` so the agent can see the difference. A candidate is a window of as many lines as `old` has, scored by character-bigram Dice similarity against all of `old`, and only windows scoring at least 0.3 are listed. `text` is that window's lines, each cut to 200 characters. An `occurrence` N larger than the match count is also `no_match`, with no candidates.
- more than one match: `ambiguous_match`. The error lists the matches as `{line, ctx}` where `ctx` is the matched line plus one line of context each side, truncated. At most 20 are listed; when there were more, `matches_total` gives the real number.

### Whitespace-tolerant matching (opt-in)

Only used when the op sets `ws_tolerant: true`. Exact matching is tried first. If it finds exactly one match, that is used and `fuzzy` is false. If it finds none, the tolerant match runs.

Normalisation, applied to each line of both `old` and the file: strip leading and trailing spaces and tabs, and collapse each internal run of spaces and tabs to one space. Blank lines and their count must match. Line breaks are matched as line breaks.

The tolerant match must also be unique. On success the result reports `fuzzy: true` and the real line range matched as `matched_lines: [first, last]` **[call]** (the `lines` key already means a file's line count in `hash` results).

Re-indentation of `new`: let `Io` be the leading whitespace of the first line of `old`, and `If` the leading whitespace of the first matched file line. For each line of `new` that starts with `Io`, replace that prefix with `If`. Other lines are written as given.

## 9. Results and exit codes

### 9.1 Success

```json
{
  "ok": true,
  "id": "20261217T210500-a3f9",
  "root": "/work/proj",
  "dry_run": false,
  "files": [
    {"path": "src/new.go", "op": "create", "hash": "9f2c1ab07d3e", "added": 1, "removed": 0},
    {"path": "src/old.go", "op": "replace", "hash": "4be90c11aa02", "added": 1, "removed": 1, "fuzzy": false},
    {"path": "tmp/scratch.txt", "op": "remove", "hash": null, "added": 0, "removed": 14}
  ]
}
```

- `id` is the journal id. It is `null` for a dry-run.
- `hash` is the new file hash, so the agent can chain guarded edits without calling `hash`.
- `added` and `removed` are line counts.
- No file content is echoed.
- With `--dry-run`, `id` is `null` and each path's first `files[]` entry carries `"diff"`, a unified diff of that path's net change (later entries for the same path, and paths with no net change, carry none). Marked call, confirmed: this avoids repeating one large diff for every op on a file.

### 9.2 Failure

```json
{
  "ok": false,
  "exit": 1,
  "errors": [
    {
      "op": 1,
      "path": "src/old.go",
      "code": "ambiguous_match",
      "msg": "old text matches 3 times; use occurrence or add context",
      "matches": [
        {"line": 12, "ctx": "func foo() {"},
        {"line": 40, "ctx": "func foo() {"},
        {"line": 77, "ctx": "func foo() {"}
      ]
    }
  ]
}
```

- `op` is the zero-based index of the failing op. It is omitted for errors that are not tied to one op.
- `code` is stable and machine-readable. Agents branch on it, not on the exit code or `msg`.
- Validation reports **all** failing ops in one response, not just the first, so the agent fixes everything in one retry. Nothing is written if any op fails.
- A stale failure adds `current_hash` and `current_lines`.

### 9.3 Exit codes

| Code | Meaning |
|---|---|
| 0 | Every op applied, or a dry-run succeeded. |
| 1 | An op failed validation. Nothing was written. |
| 2 | Bad invocation or invalid batch JSON. Nothing was written. |
| 3 | Policy refusal: root jail or deny list. Nothing was written. |
| 4 | I/O error, journal error or lock failure. If writing had begun, the batch was rolled back and the result says whether rollback was clean. |

When errors fall in more than one class, the exit code is the first that applies in this order: 2, then 3, then 1.

### 9.4 Error codes

| Code | Class | Meaning |
|---|---|---|
| `invalid_json` | 2 | Batch is not valid JSON. |
| `unknown_op` | 2 | `op` value not recognised. |
| `missing_field` | 2 | A required field is absent. |
| `invalid_field` | 2 | A field has the wrong type or value. |
| `outside_root` | 3 | Path resolves outside the root. |
| `denied_path` | 3 | Path blocked by the deny list or not in the allow list. |
| `symlink` | 3 | The path or one of its directories below the root is a symlink. |
| `not_found` | 1 | File does not exist. |
| `already_exists` | 1 | `create` target exists. |
| `not_a_file` | 1 | Path is a directory or special file. |
| `no_match` | 1 | `old` not found. |
| `ambiguous_match` | 1 | `old` matched more than once. |
| `stale_file` | 1 | `if_hash` does not match. |
| `stale_range` | 1 | `range_hash` does not match. |
| `range_out_of_bounds` | 1 | Line range outside the file. |
| `overlapping_ops` | 1 | Two edits in one segment overlap. |
| `binary_file` | 1 | Edit op on a file with NUL bytes. |
| `too_large` | 1 | Input or file over the size limit. |
| `modified_since` | 1 | `undo`: a file changed after the batch. |
| `already_reverted` | 1 | `undo`: that entry is already reverted. |
| `not_restorable` | 1 | `undo`: the entry stored only a hash for a touched file. |
| `journal_not_found` | 1 | `undo`: no such entry. |
| `io_error` | 4 | Filesystem failure. |
| `journal_error` | 4 | Journal could not be written. |
| `locked` | 4 | Could not take the workspace lock in 10 seconds. |
| `rollback_failed` | 4 | Rollback after an I/O error was incomplete. The result lists the affected files. |

## 10. Atomicity and recovery

A batch applies in these phases:

1. **Parse and policy check.** Parse the JSON. Check every path against jail and deny list. Failures exit 2 or 3.
2. **Validate against a snapshot.** Read every affected file once. Run all ops in memory against the snapshot. Collect all errors. If any, exit 1 with nothing written.
3. **Dry-run stop.** If `--dry-run`, return the result with diffs. Nothing is written, no journal entry.
4. **Journal first.** Take the workspace lock. Write the journal entry in state `pending`: previous content and mode of every touched file, plus the planned new hash. fsync it. If this fails, exit 4 with nothing changed.
5. **Write.** For each file, write a temp file in the same directory, fsync it, then `rename` over the target. Create and remove are handled the same way (create via temp then rename, remove via unlink). Parent directories are created first.
6. **Commit.** Mark the journal entry `applied` with the actual new hashes. Release the lock.

Failure during step 5: roll back every file already written from the journal entry, mark the entry `rolled_back`, exit 4. If rollback itself fails, mark it `rollback_failed` and report the files.

**Crash recovery**: after taking the lock, any journal entry still `pending` is rolled back before the new command runs. A crash mid-write therefore heals on the next call. Cross-file atomicity is guaranteed by journal plus recovery, not by the filesystem. Only the commands that take the lock (below) recover; `hash`, dry runs and `journal` only read.

The rollback is checked per file against the hashes the entry recorded, so it never overwrites newer work **[call, confirmed]**: a file whose content is the batch's planned new hash is restored to its previous content (a file the batch created is removed, with the empty directories it created); a file already back at its previous content is left as it is; any other file is a conflict and is left alone. With no conflict the entry becomes `rolled_back` and the command's result carries `"recovered":["<id>"]`. With a conflict, or a file whose previous content was not stored, the entry becomes `rollback_failed`, the command does **not** run, and it fails with exit 4 and one `rollback_failed` error per such file. The entry is no longer `pending`, so the next invocation is not blocked. This heal runs before the new command validates **[call, confirmed]**, because a half-written tree can make a valid batch fail validation; so a failure result carries `recovered` too. A failed `undo` or `redo` writes nothing (it plans unlocked first, as `apply` does), and one that would change nothing writes no entry and returns `"id":null,"files":[]`.

**Concurrency**: a lock file `.open-write/lock` is taken with `flock` by every command that writes: a real `apply` (not a dry run), `undo` and `redo` (including the shortcuts, which run through `apply`). A second invocation waits up to 10 seconds, then fails with `locked`. `hash`, `--dry-run` and `journal` do not lock and never wait **[call, confirmed]**.

## 11. Safety

### Jail and symlinks

Section 6 covers resolution. Jail and symlink checks run on every path, including `content_file` and journal restores. open-write never follows a symlink below the root.

### Config file

Optional file `.open-write.json` at the root:

```json
{
  "allow": ["src/**", "docs/**"],
  "deny": ["**/*.pem", "secrets/**"],
  "max_file_bytes": 67108864,
  "journal": {"keep": 50, "max_entry_file_bytes": 5242880}
}
```

- `allow`: if present and non-empty, a path must match at least one pattern. If absent, all paths inside the root are allowed.
- `deny`: a path matching any pattern is refused. Deny wins over allow.
- Glob syntax: `*` matches within one path segment, `**` matches across segments, `?` matches one character. Patterns are relative to the root.
- Built-in denies:
  - `.git/**`, `.open-write/**` and `.open-write.json` can never be written. The config cannot weaken this.
  - `.env` and `.env.*` are denied by default. An explicit `allow` entry naming them overrides this.
- The config is read once per invocation. An invalid config fails the whole call with exit 2 and `invalid_field`.

### What agents cannot do

An agent cannot edit the config, the journal or `.git` through open-write, and cannot reach outside the root. It can still do those things through other shell commands. The jail protects against open-write mistakes, not against a hostile caller.

## 12. Undo journal

- Location: `.open-write/journal/<id>/` under the root. Id format `YYYYMMDDTHHMMSS-xxxx` with four random hex characters. Entries also carry `seq`, one higher than the highest in the journal, assigned under the lock. Ids written in the same second do not order reliably, so "newest", retention and listing use `seq`; an entry without one (written before milestone 3) sorts before all that have one, by id **[call]**.
- Each entry holds:
  - `meta.json`: kind (`apply` or `undo`), state, timestamp, the batch summary, `reverts` (for an undo entry, the id it reverted), `reverted_by` (the id of the undo entry that reverted this one, if any), and for each file: path, op, previous mode, previous hash, new hash.
  - `before/`: a copy of every touched file's previous content. A created file is recorded as "did not exist". A removed file's content is stored in full.
- Files larger than `max_entry_file_bytes` (default 5 MiB) store only their hash. Undo of a batch that touched such a file fails with `not_restorable`, listing the files, and `--force` does not override it.
- Retention: the last 50 entries (by `seq`) are kept, undo entries included. Older entries are pruned after each successful apply or undo, except that an entry still `pending` is never pruned. Undoing a pruned entry is `journal_not_found` **[call]**. A prune that fails does not fail the command: the result carries `warnings: ["could not prune old journal entries: ..."]` **[call]**.
- The `.open-write/` directory is added to `.gitignore` automatically when the root is a git repository and the line is not already present.
- Dry-run creates no entry.

### `undo`

- With no id, reverts the newest entry of kind `apply` whose state is `applied`, so repeated `undo` calls walk back through history instead of toggling **[call]**; if there is none it fails with `journal_not_found`. With an id, reverts that entry even if it is not the newest. An entry whose state is neither `applied` nor `reverted` (`pending`, `rolled_back`, `rollback_failed`) cannot be undone: `invalid_field`.
- Before reverting, every file's current hash is compared with the entry's recorded new hash. Any mismatch refuses the whole undo with `modified_since` and lists the files. `--force` skips this check.
- Undo restores contents and modes, removes files the batch created (and any now-empty parent directories it created), and restores files the batch removed.
- Undo is a batch like any other. It is atomic by the same rules as `apply`, and it writes its own journal entry of kind `undo` with `reverts` set to the target id.
- The target entry is marked `reverted` with `reverted_by` set. Undoing a `reverted` entry again fails with `already_reverted`.
- `undo --dry-run` and `redo --dry-run` run every check and return the diffs of what would be restored, writing and journaling nothing **[call, confirmed]**. `--force` and `--root` work as for the other commands.
- The result has the shape of an `apply` result (`id` is the new undo entry's), plus `"reverts":"<id>"`.
- Entries also record which files could not be stored: a file larger than the size limit has `before` empty, and undoing a batch that touched it fails with `not_restorable` (milestone 1 already stores only the hash for such files).
- State rules. Reverting an entry X (kind `apply` or `undo`) marks X `reverted` and sets `reverted_by`. If X is itself an undo entry, the entry T that X reverted becomes `applied` again with `reverted_by` cleared, and if T is an undo entry too, the entry T reverted becomes `reverted` again, and so on down the chain. This keeps every entry's state true to what is on disk.

### `redo`

- Redo is an undo of an undo entry **[call]**. `open-write redo` with no id picks the newest entry of kind `undo` that is `applied` and whose target is an `apply` entry, so a second `redo` does not undo the redo **[call]**; if there is none it fails with `journal_not_found`. With an id, it must name an undo entry, otherwise `invalid_field`.
- It runs the same checks as undo (`modified_since`, `--force`, `not_restorable`) and writes its own journal entry of kind `undo`.
- After a redo, the undo entry is marked `reverted`, and the original `apply` entry returns to state `applied` with `reverted_by` cleared, so it can be undone again.
- `undo <undo-entry-id>` is accepted as a synonym for `redo <undo-entry-id>`.
- A later `apply` does not discard redo history. If it touched the same files, redo fails with `modified_since` through the normal hash check **[call]**.

## 13. Token efficiency

- Success results echo no file content.
- Keys are short but readable. The result schema is fixed so agents learn it once.
- Diffs appear only on `--dry-run`.
- `hash` is 12 characters by default.
- Errors carry only what is needed to retry: candidates, current hash, a truncated view of current lines.
- `help` returns a compact self-description so agents need no external docs.

## 14. Implementation notes

- Language: Go. Module `github.com/spekGod/open-write`. Entry point `cmd/open-write/main.go`.
- Standard library only. Locking uses `syscall.Flock`. Glob matching is a small in-repo implementation.
- Suggested layout: `internal/batch` (parse and schema), `internal/ops` (op semantics), `internal/match` (exact and tolerant), `internal/fsx` (jail, atomic write, locking), `internal/journal`, `internal/hash`, `internal/config`, `internal/result`.
- Distribution: `go install` and GitHub release binaries for darwin and linux, amd64 and arm64.

## 15. Testing strategy

- **Table-driven unit tests** for every op, every error code and every exit class.
- **Golden JSON tests** for results, so the schema stays stable.
- **Matcher fuzzing** for exact and tolerant matching: never panic, never match twice silently, tolerant result is always unique.
- **Crash injection**: a failpoint hook (compiled in under a build tag) aborts between any two filesystem steps in phases 4 to 6. After each abort, the next invocation must leave the tree either fully before or fully after the batch.
- **Round trip property**: apply any valid batch, then undo; the tree is byte-identical to the original, including modes. Then redo; the tree is byte-identical to the post-apply state. Repeated `undo` walks back through several batches in order.
- **Hash cross-check**: `hash --full` equals `sha256sum` of the same bytes, and `--lines` equals `sha256sum` of the extracted lines.
- **Jail tests**: `..`, absolute paths, symlinked file, symlinked parent directory, symlinked root (allowed), symlink swapped in between validate and write.
- **Agent trial** before 1.0: have a real agent perform a scripted set of edit tasks with and without open-write and compare failures.

## 16. Milestones

1. **Core.** Root resolution, jail, deny list, hash helper, `create`, `overwrite`, `remove`, atomic write, journal write, JSON results.
2. **Edits.** `replace` with exact matching, line-range ops, guards (`range_hash` or `expect`), ordering and overlap rules, line-ending handling, dry-run diffs, and the shortcut commands. Shortcuts take `--range-hash` only; the `expect` guard is for `apply` and the JSON-on-stdin shortcuts, because argv carries paths only.
3. **Safety net.** `undo`, `redo`, `journal`, crash recovery, locking, retention. `journal` lists the entries newest first (`id`, `kind`, `state`, `created`, `ops`, `files` count, `reverts`, `reverted_by`); `journal ID` shows one entry with each file's `path`, `op`, `prev_hash`, `new_hash` and whether it `restorable`. Read-only, no lock **[call, confirmed]**.
4. **Polish.** Config file, `ws_tolerant`, `help`, `append` and `prepend` ops, release binaries built by a local script plus `gh release` (no CI) **[call, confirmed]**, and the Standards refactors of issue #11, done first so the new code builds on them. `journal --full` (64-character hashes, added in milestone 3) is kept and recorded here as a **[call]**.

## 17. Open questions

- A `move` op for rename. Today an agent must remove and create, losing journal clarity.
- Whether to add an MCP wrapper after version 1.
- Windows support and its rename and lock semantics.
- Config discovery in monorepos with several roots.
- Whether `undo` should support reverting single files from a batch.
