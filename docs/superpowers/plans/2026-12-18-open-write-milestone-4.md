# open-write Milestone 4 (Polish) Implementation Plan

**Goal:** Finish the spec's polish list (config file, `ws_tolerant`, `help`, release binaries), add `append` and `prepend`, and first pay down the Standards findings of issue #11 so the new code builds on clean foundations.

**Architecture:** Part A is behaviour-preserving refactors of `journal`, `revert`, `apply`, `cli` and `result` (typed kinds and states, shared helpers, output types in `result`). Part B adds features: `internal/config` gains a loader; `internal/edit` gains a tolerant matcher; `batch` and `ops` gain `append` and `prepend`; `cli` gains `help`; a script builds release binaries.

**Tech stack:** Go standard library only. Test-first, one vertical slice at a time, tests only at the agreed seams.

**Spec:** `docs/superpowers/specs/2026-12-17-open-write-design.md` (amended for this milestone: section 7.1 ops table, 7.2, 16).

## Decisions taken from the user

- Scope: config file, `ws_tolerant`, `help`, release binaries (the spec's Polish list), plus the Standards refactors (issue #11) and `append`/`prepend`.
- `append` and `prepend` are two distinct ops even though `insert_after` with no `line` already inserts at the start. Both take no range guard.
- `append`/`prepend` on a missing file: `not_found`.
- `append` adds a newline first only when the file is non-empty and lacks a final one, in the file's own line-ending style. `prepend` terminates the content with the file's newline when it lacks one. Nothing else is touched.
- Release binaries: a local `scripts/release.sh` plus `gh release create`. No CI workflow.
- Refactors go first.

## My calls (marked, for review)

1. **Refactors are behaviour-preserving.** The existing suite is the safety net; a new test is written first only where behaviour changes (Tasks 3 and 4). TDD says refactoring is not part of the red-green loop, so each refactor task ends green with no new behaviour.
2. **`journal --full` stays.** It is recorded in the spec as a call instead of removed (Task 4).
3. **Timing tests** (Task 5) poll for a condition and use wide margins instead of 150 ms sleeps; no behaviour change.
4. **`ws_tolerant` is allowed on the `replace` shortcut** too, since it just forwards the op field.
5. **Config keys** are exactly the spec's: `allow`, `deny`, `max_file_bytes`, `journal.keep`, `journal.max_entry_file_bytes`. An unknown key is `invalid_field` (strict, like batches).
6. **Version** becomes a variable set by `-ldflags -X` in the release script; the default stays `0.1.0-dev`.
7. **Items from the issue not planned:** the legacy-`seq` and crash-during-recovery CLI tests (untested edges). They stay on the issue.

## Review focus (inputs the spec implies; each gets a test in the owning task)

- A config that denies a path an `undo` must restore, and a config `allow` that excludes `.open-write` (Task 6).
- An invalid or unreadable `.open-write.json`: exit 2, nothing written, also for `hash` and `--dry-run` (Task 6).
- `journal.keep` smaller than the current entry count prunes down; `0` or negative is `invalid_field` (Task 6).
- `ws_tolerant` where the tolerant match is ambiguous, where the exact match exists (so `fuzzy` is false), and on a CRLF file (Task 7).
- `append` to an empty file, to a file without a final newline, to a CRLF file, with empty content (Task 8).
- `append` then `prepend` on the same path in one batch, and either after a `remove` (Task 8).
- `help` output stays one JSON line and lists every op and command, so adding an op without updating help fails a test (Task 9).

---

## Part A: Standards refactors (issue #11)

### Task 1: Typed journal kinds and states

**Files:** Modify `internal/journal/journal.go`, `read.go`, `recover.go`; `internal/revert/revert.go`; `internal/apply/apply.go`; `internal/cli/undo.go`, `journal.go`, and tests that build entries.

**Interfaces:**
- Produces: `type Kind string` with `KindApply`, `KindUndo`; `type State string` with `StatePending`, `StateApplied`, `StateReverted`, `StateRolledBack`, `StateRollbackFailed`; `Meta.Kind Kind`, `Meta.State State`; `Begin(root, id string, changes []ops.Change, nOps int, kind Kind, reverts string)`; `apply.ExecuteKind(..., kind journal.Kind, reverts string)`. The JSON representation is unchanged (same strings).

- [ ] Step 1: Change the field types and constants; fix compile errors in production code and tests (this is a rename, no new test).
- [ ] Step 2: Run `go test -count=1 ./...`. Expected: all pass, no JSON output changed (the existing golden and integration tests are the proof).
- [ ] Step 3: Grep for remaining bare literals: `grep -rn '"apply"\|"undo"\|"pending"\|"applied"\|"reverted"\|"rolled_back"\|"rollback_failed"' internal --include=*.go | grep -v _test`. Expected: only the constant definitions and result codes.
- [ ] Step 4: Commit.

### Task 2: Shared record helpers and clearer names

**Files:** Modify `internal/journal/journal.go`, `read.go`, `recover.go`; `internal/revert/revert.go`; `internal/cli/undo.go`, `journal.go`, `apply.go`; `internal/result/result.go`.

**Interfaces:**
- Produces: `func (f FileRecord) AtNew(exists bool, hash string) bool` (a file at the batch's new content), `func (f FileRecord) Restorable() bool` (`!Existed || Before != ""`), `func (m Meta) RemoveCreatedDirs(root string)`, `func result.JournalErr(err error) []result.Error`.
- Renames: `byID`→`loadRevertable`, `same`→`sameState`, `file`→`resultFile`, `current`→`readCurrent`, `sel`→`selectEntry`, `rec`→`recoveredIDs`, `xID`/`newID`→`target`/`revertedBy`, `shown`→`abbrevHash`.
- `MarkReverted` and `setState` share one load-set-write helper.

- [ ] Step 1: Introduce each helper where it replaces duplicated code (the AtNew shape in `recover.go` and `revert.go`, the Restorable rule in `revert.go`, `cli/journal.go`, `recover.go`, the `JournalError` wrapper in about ten places, the created-dirs loop in `cli/undo.go`, and the shared state writer).
- [ ] Step 2: Apply the renames.
- [ ] Step 3: Run `go test -count=1 ./...`. Expected: all pass, unchanged output.
- [ ] Step 4: Commit.

### Task 3: Error handling that no longer hides things

**Files:** Modify `internal/revert/revert.go` (`SelectRedo`), `internal/journal/recover.go` (`RemoveCreatedDirs`), `internal/journal/journal.go` (delete `Entry.ID` and `TestEntryID` in `read_test.go`), `internal/cli/apply.go` (comments).

- [ ] Step 1: Write `TestSelectRedoReportsACorruptTarget` in `internal/revert/revert_test.go`: an undo entry whose `Reverts` target has an unparsable `meta.json`; `SelectRedo(root, "")` returns `journal_error`, not "nothing to redo". Run. Expected: FAIL.
- [ ] Step 2: In `SelectRedo` return `JournalError` on a load error other than `ErrNotFound`. Run. Expected: PASS.
- [ ] Step 3: Write `TestRemoveCreatedDirsSkipsABadRecord` in `internal/journal/recover_test.go`: two records, the first with an unsafe or missing path, the second a created empty directory; the second is still removed. Run. Expected: FAIL.
- [ ] Step 4: Change `return` to `continue`. Run. Expected: PASS.
- [ ] Step 5: Delete the dead `Entry.ID()` and its tautological test. Fix the stale comment above `runBatch` ("holds the lock from after validation through the write; an interrupted batch is healed first").
- [ ] Step 6: Simplify `runBatch` and `runRevert` only where the shared `healIfPending` already allows it, with no behaviour change. Run `go test -count=1 ./...`. Expected: PASS.
- [ ] Step 7: Commit.

### Task 4: Output types in `result`; origin bundle; spec call

**Files:** Modify `internal/result/result.go` (add `JournalSummary`, `JournalDetail`, `JournalFile`, `JournalList`, `JournalShow`), `internal/cli/journal.go`, `internal/journal/journal.go`, `internal/apply/apply.go`, `internal/journal/read.go` (`Prune`), the spec.

**Interfaces:**
- Produces: the journal command's output structs live in `internal/result` with the same JSON keys. `journal.Origin{Kind Kind; Reverts string}` replaces the `kind, reverts` pair in `Begin` and `ExecuteKind`; `Execute` stays as the apply-case wrapper over `ExecuteKind(..., journal.Origin{Kind: KindApply})`, and `Prune(root, keep)` keeps its `keep` parameter (the config supplies it in Task 6). **[Decided in the M4 review: leave the code.]**

- [ ] Step 1: Write golden tests in `internal/result/result_test.go` for a list and a detail result, with the exact expected JSON as a literal (including `"entries":[]` when empty and `files:[...]` in detail). Run. Expected: FAIL (types missing).
- [ ] Step 2: Move the structs into `result` and make `cli/journal.go` build them. Run. Expected: PASS, and the existing `journal` CLI tests still pass.
- [ ] Step 3: Introduce `Origin` (`Execute` and the `keep` parameter stay). Run `go test -count=1 ./...`. Expected: PASS.
- [ ] Step 4: Commit.

### Task 5: Test hygiene

**Files:** Modify `internal/cli/lock_test.go`, `internal/lock/lock_test.go`, `internal/journal/recover_test.go`.

- [ ] Step 1: Replace each fixed 150 ms sleep with polling for the condition (for example, wait until the second writer has attempted the lock by polling a counter or the lock file's state) and widen the upper-bound checks to at least 5x.
- [ ] Step 2: Check the `os.Chmod` error in `recover_test.go`.
- [ ] Step 3: Run `go test -count=5 ./internal/lock ./internal/cli ./internal/journal`. Expected: all pass five times.
- [ ] Step 4: Commit. Close the box in issue #11 (comment with the commit range; keep the two untested edges open).

---

## Part B: Features

### Task 6: Config file

**Files:** Create `internal/config/load.go`, `load_test.go`; modify `internal/config/policy.go`, `internal/cli/apply.go` (`openJail`), `internal/cli/hash.go`, `internal/journal/journal.go` and `read.go` (limits), `internal/ops/plan.go` (file size limit).

**Interfaces:**
- Produces: `func config.Load(root string) (Settings, *result.Error)` where `Settings{Policy Policy; MaxFileBytes int64; JournalKeep int; MaxStoredFile int64}`; defaults when the file is absent (`MaxFileBytes` 64 MiB, `JournalKeep` 50, `MaxStoredFile` 5 MiB). The file is read once per invocation. `fsx.Jail.Policy` is filled from `Settings.Policy`. An invalid file is `invalid_field`, exit 2.
- The built-in hard denies cannot be weakened; `.env` and `.env.*` are cleared by an explicit `allow` entry (existing `Policy` behaviour).

- [ ] Step 1: Write `TestLoadReadsAllowDenyAndLimits` (file with all five keys; expected `Settings` as literals). Run. Expected: FAIL.
- [ ] Step 2: Implement `Load` (strict decoding: unknown keys, wrong types, `max_file_bytes <= 0`, `journal.keep < 1` are errors with a message naming the key). Run. Expected: PASS.
- [ ] Step 3: Write `TestLoadAbsentFileGivesDefaults` and `TestLoadRejectsBadConfig` (table: unknown key, wrong type, zero keep, trailing garbage). Run, then make green.
- [ ] Step 4: CLI test (`internal/cli`): a config denying `secrets/**` refuses `create secrets/x` with `denied_path` (exit 3); a config with `allow:["src/**"]` refuses `docs/a.txt`; an invalid config fails `apply`, `--dry-run`, `hash` and `undo` with exit 2 and writes nothing. Run. Expected: FAIL.
- [ ] Step 5: Wire `Load` into `openJail` and `hash`. Run. Expected: PASS.
- [ ] Step 6: Test `max_file_bytes` (a file or content over it is `too_large`) and `journal.keep` (3 entries with keep 2 prune to 2; `max_entry_file_bytes` makes a larger file `not_restorable`). Make green by passing the settings to `ops.Plan`, `journal.Begin` and `Prune`.
- [ ] Step 7: Test an undo whose restore path a config now denies is refused (existing jail behaviour), and that `.open-write.json` itself can never be written. Run `go test -count=1 ./...`. Expected: PASS. Commit.

### Task 7: `ws_tolerant` matching

**Files:** Modify `internal/edit/match.go` (add `FindTolerant`), `internal/edit/match_test.go`, `internal/batch/batch.go` (accept `ws_tolerant: true`, drop "not supported yet"), `internal/ops/edit.go`, `internal/result/result.go` (`File` gains `Fuzzy bool json:"fuzzy,omitempty"` and `Lines *[2]int json:"lines,omitempty"` when fuzzy), `internal/cli/shortcut.go`.

**Interfaces:**
- Produces: `func FindTolerant(data []byte, old string, occ Occurrence) (spans []Span, fuzzy bool, err *Err)`. Exact matching runs first; if it finds exactly one match, that is used and `fuzzy` is false. Otherwise the tolerant match runs: strip leading and trailing spaces and tabs from each line of both texts and collapse inner runs to one space; blank lines and their count must match; the match must be unique (else `ambiguous_match`, none `no_match`). Re-indentation of `new` (spec section 8): replace the prefix `Io` (leading whitespace of the first `old` line) with `If` (that of the first matched file line) on each `new` line that starts with `Io`.

- [ ] Step 1: Write `TestTolerantFindsAcrossIndentAndSpacing` (file `\tfoo(  a,\tb)\n`, old `foo( a, b)`; one span, fuzzy true). Run. Expected: FAIL.
- [ ] Step 2: Implement the normalisation and span mapping back to real byte offsets. Run. Expected: PASS.
- [ ] Step 3: One slice each, red then green: exact match wins (`fuzzy` false); ambiguous tolerant match is `ambiguous_match` with matches listed; no tolerant match is `no_match`; blank-line count must match; CRLF file; re-indentation of `new` (table cases including a line that does not start with `Io`).
- [ ] Step 4: Batch test: `ws_tolerant: true` parses on `replace` and is `invalid_field` elsewhere; a non-bool is `invalid_field`. Ops test: the result file reports `fuzzy: true` and the real matched `lines`. Make green.
- [ ] Step 5: CLI test: `replace PATH` with `"ws_tolerant":true` on stdin works end to end; update the shortcut test that expected `invalid_field`.
- [ ] Step 6: Run `go test -count=1 ./...`; fuzz the matcher for ten seconds: `go test -fuzz=FuzzFindTolerant -fuzztime=10s ./internal/edit` (never panics, a successful tolerant result is unique). Commit.

### Task 8: `append` and `prepend`

**Files:** Modify `internal/batch/batch.go` (`opTraits`: `append` and `prepend` take content and `if_hash`, no edit fields, no mode), `internal/ops/plan.go` and `edit.go`, `internal/cli/shortcut.go` (shortcuts `append` and `prepend`, raw payload, flag `if-hash`).

**Interfaces:**
- Produces: ops `append` and `prepend`, one edit each on the edit pipeline: `append` is a zero-width edit at end of file (adding the file's newline first when the file is non-empty without a final newline); `prepend` is a zero-width edit at offset 0 with the content terminated by the file's newline. A missing file is `not_found`. Empty content is a no-op that still reports the file.

- [ ] Step 1: Batch test: `{"op":"append","path":"a","content":"x"}` parses; `line`, `lines`, `old` or `range_hash` on it is `invalid_field`; both content and `content_file` is `invalid_field`. Run. Expected: FAIL. Make green.
- [ ] Step 2: Ops tests, one at a time, each red then green: append to `a\nb\n`; to a file without a final newline (`a` becomes `a\nx`); to an empty file; to a CRLF file (uses `\r\n`); with content already ending in a newline; empty content; `not_found`; `if_hash` stale is `stale_file`.
- [ ] Step 3: Prepend likewise: to `a\n`; to an empty file; CRLF; content already terminated; content without newline gets the file's newline.
- [ ] Step 4: Sequence and conflict tests: `append` then `prepend` on one path in one batch composes; `append` after `remove` is `not_found`; `append` after an edit of the last line composes (the append lands after the edited line); two appends to one path are `overlapping_ops`. **[Decided in the M4 review.]**
- [ ] Step 5: Shortcut tests: `echo -n x | append a.txt`, `prepend a.txt`, `--if-hash`, `--dry-run` diff. Run `go test -count=1 ./...`. Commit.

### Task 9: `help`

**Files:** Create `internal/cli/help.go`, `help_test.go`; modify `internal/cli/cli.go`.

**Interfaces:**
- Produces: `open-write help` prints one JSON line: `{"ok":true,"version":"…","commands":[{"name","usage","summary"}…],"ops":[{"op","required","optional","summary"}…],"exit_codes":{"0":…,"4":…},"codes":[…]}`, built from the real tables (`shortcuts`, `batch` op traits, `result` codes) so it cannot drift.

- [ ] Step 1: Test: `help` is exactly one JSON line with `ok:true`; every name in `shortcuts` and every op in the batch traits appears; every `result` code appears in `codes`. Run. Expected: FAIL.
- [ ] Step 2: Implement from the tables (exporting a read-only list of ops and codes from `batch` and `result` as needed). Run. Expected: PASS.
- [ ] Step 3: Test that `help` takes no workspace (works outside a repo) and creates nothing. Commit.

### Task 10: Release script and version

**Files:** Create `scripts/release.sh`; modify `internal/cli/cli.go` (`Version` becomes a `var`), `cmd/open-write/main.go` if needed; `.gitignore` (`dist/`).

**Interfaces:**
- Produces: `scripts/release.sh VERSION` builds `open-write_VERSION_{darwin,linux}_{amd64,arm64}` into `dist/` with `-ldflags "-s -w -X github.com/spekGod/open-write/internal/cli.Version=VERSION"`, writes `dist/SHA256SUMS`, and prints the `gh release create vVERSION dist/* --title … --notes …` command for you to run. The script never publishes.

- [ ] Step 1: Real-binary test (in `test/integration`): build with `-ldflags -X` for a test version and assert `version` prints it. Run. Expected: FAIL (const).
- [ ] Step 2: Make `Version` a var. Run. Expected: PASS.
- [ ] Step 3: Write the script (`set -euo pipefail`, refuses a dirty tree and an invalid version). Run it for `0.0.0-test` and check that four binaries and `SHA256SUMS` exist and the host binary prints the version. Run `shasum -a 256 -c dist/SHA256SUMS`. Expected: OK for all.
- [ ] Step 4: Commit (the script, not `dist/`).

### Task 11: Real-binary tests, docs, skill, benchmark

**Files:** Modify `test/integration/` (new `polish_test.go`), `README.md`, `docs/reference.md`, `docs/agents.md`, `skills/open-write/SKILL.md` (and the two installed copies, checked with `cmp`).

- [ ] Step 1: Real-binary tests: a config denying a path plus an invalid config; `ws_tolerant` replace; `append` and `prepend` round trip with `undo`; `help` lists everything; `version` after a build with `-X`.
- [ ] Step 2: Docs: config file reference and example, `ws_tolerant` and `fuzzy`, the two new ops and shortcuts, `help`, install and release notes (`go install` and the binaries); the skill's op list, shortcut table and error section; remove the "not supported yet" and "no append" statements. Run every doc example against a fresh binary and compare.
- [ ] Step 3: Run `gofmt -l .`, `go vet ./...`, `go test -count=1 ./...`. Expected: clean and green.
- [ ] Step 4: Commit. (The benchmark and the whole-branch review are separate requests, as in the previous milestones.)
