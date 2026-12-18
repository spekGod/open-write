# open-write Milestone 3 (Safety net) Implementation Plan

**Goal:** Make every batch recoverable and every writer safe: a workspace lock, healing of a batch interrupted by a crash, `undo`, `redo`, a `journal` command, and a bounded journal.

**Architecture:** A new `internal/lock` package takes the `flock`. `internal/journal` grows ordering (`seq`), entry listing and loading, state transitions, retention and crash recovery. A new `internal/revert` package turns a journal entry into the change set that undoes it, which `apply` then executes like any batch (journal first, atomic writes, rollback). `cli` gains `undo`, `redo`, `journal` and wires the lock and recovery into the writers.

**Tech stack:** Go standard library only (`syscall.Flock`). TDD, red before green, one vertical slice at a time.

**Spec:** `docs/superpowers/specs/2026-12-17-open-write-design.md`, amended for this milestone (sections 10, 11, 12, 16).

## Decisions taken from the user (this milestone)

- Scope: spec Milestone 3 in full: lock, crash recovery, `undo`, `redo`, `journal`, retention. (Hash-only storage of files over 5 MiB and `not_restorable` already exist from milestone 1; undo reports them.)
- `journal` lists entries, and `journal ID` shows one entry's files. Read-only.
- Only writers lock and recover (real `apply` and the shortcuts, `undo`, `redo`). `hash`, `--dry-run` and `journal` never lock.
- Crash recovery is hash-checked per file; it never overwrites newer work. The result carries `"recovered":[ids]`.
- `undo` and `redo` accept `--dry-run`.
- Seams: existing `journal`, `apply`, `cli`, `result`, `fsx`, the real binary, plus two new ones, `lock` and `revert`.

## My calls (marked, for review)

1. **`seq` for ordering.** Ids written in the same second do not sort reliably, and "undo the newest" must be exact, so each entry gets `meta.seq` (highest + 1, under the lock). Entries from before this milestone have none and sort first, by id. Retention and `journal` use it too.
2. **`redo` with no id** picks the newest applied undo entry whose target is an `apply` entry, so a second `redo` does not undo the redo.
3. **State rules** for chains of undo and redo are the recursive rule in spec section 12 (reverting an undo entry re-applies what it reverted, all the way down).
4. **Unrecoverable recovery** (a conflicting file, or a file whose previous content was not stored): the entry becomes `rollback_failed`, the new command does not run, exit 4 with one `rollback_failed` error per file. It is not retried by the next invocation.
5. **Undo refuses entries that are not `applied`/`reverted`** (`pending`, `rolled_back`, `rollback_failed`) with `invalid_field`; an unknown or pruned id and "nothing to undo" are `journal_not_found`.
6. **Undo re-resolves every recorded path through the jail** (so a symlink swapped in since, or a path now denied, is refused as for any op), and skips records that need no change.
7. **The lock timeout** is a variable (10s by default) so tests can shorten it; the one real-binary test that waits the full 10s is skipped under `go test -short`.
8. **Pruning** never removes a `pending` entry, and never the entry it was just asked to keep (the newest 50 by `seq`).

## Review focus (inputs the spec implies; each gets a test in the owning task)

- Two applies in the same second, then `undo` (Task 2, Task 5).
- A crash after the first of several files was written, and one of the files edited by hand since (Task 4).
- Undo of a batch that created files in new directories, and of one that removed a file (Task 5).
- Undo after the file was edited (`modified_since`), with `--force` (Task 5).
- Undo, redo, undo again, and `undo` of a redo entry by id (Task 6).
- A file over 5 MiB touched by the batch (Task 5).
- Two writers at once, and a reader (`hash`, dry-run) while a writer holds the lock (Task 3).
- 51 entries: the oldest is pruned and its undo is `journal_not_found` (Task 8).

---

### Task 1: `internal/lock`

**Files:** Create `internal/lock/lock.go`, `internal/lock/lock_test.go`.

**Produces:**
```go
var Timeout = 10 * time.Second
// Acquire takes the exclusive workspace lock at root/.open-write/lock, creating .open-write (0700)
// if needed. It polls every 50ms until Timeout, then returns a result.Error with code Locked.
func Acquire(root string) (release func(), err *result.Error)
```

- [ ] Tests: acquire then release then acquire again works; a second `Acquire` while the first is held returns `locked` after `Timeout` (set to 200ms in the test) and does not return early; the second succeeds as soon as the first releases (released from a goroutine at 100ms, `Timeout` 2s); a `.open-write` that is a symlink is refused with `journal_error`; `release` is safe to call twice.
- [ ] Run red, implement with `syscall.Flock(LOCK_EX|LOCK_NB)`, run green, commit.

### Task 2: journal ordering, loading and state transitions

**Files:** Modify `internal/journal/journal.go`; create `internal/journal/read.go`, `internal/journal/read_test.go`; extend `journal_test.go`.

**Produces:**
```go
// Meta gains Seq int `json:"seq"`.
func Begin(root, id string, changes []ops.Change, nOps int, kind, reverts string) (*Entry, error) // kind "apply"|"undo"; assigns Seq
func List(root string) ([]Meta, error)                  // newest first by Seq (entries without seq first-oldest, by id)
func Load(root, id string) (Meta, error)                // errors.Is(err, ErrNotFound) when absent
func (e *Entry) ID() string
func StoredBefore(root string, m Meta, f FileRecord) ([]byte, bool, error) // content copy; ok false if not stored
// MarkReverted applies the state rules of spec section 12: X reverted by newID, then the chain.
func MarkReverted(root, xID, newID string) error
var ErrNotFound = errors.New("journal entry not found")
```

- [ ] Tests (through `Begin`/`List`/`Load`): `Begin` twice in the same second assigns increasing `seq` and `List` returns the later first even when its id sorts earlier; an entry written without `seq` sorts before those with it; `Load` of a missing id is `ErrNotFound`; `kind` and `reverts` are recorded; `StoredBefore` returns stored content and `ok=false` for a hash-only file.
- [ ] State rules, table-driven on journal fixtures: revert an apply A with U1 → A reverted by U1; revert U1 with U2 → U1 reverted, A applied (`reverted_by` cleared); revert U2 with U3 → U2 reverted, U1 applied, A reverted by U1 again.
- [ ] Run red, implement, run green, commit.

### Task 3: the lock around writers, and `apply` result changes

**Files:** Modify `internal/cli/apply.go` (the shared `runBatch`), `internal/result/result.go`; tests in `internal/cli/lock_test.go` and `test/integration/lock_test.go`.

**Produces:** `result.Success` gains `Recovered []string json:"recovered,omitempty"` and `Reverts string json:"reverts,omitempty"`. `runBatch` takes the lock for a real run, after validation succeeds and before `apply.Execute`, and releases it afterwards. A dry run, `hash` and failures that stop before writing never lock.

- [ ] Tests: while another process holds `flock` on `.open-write/lock`, a real `apply` waits then fails with `locked` (exit 4, nothing written); `--dry-run` and `hash` succeed immediately in the same situation; the lock is released after a successful run and after a failed one. Unit seam: `lock.Timeout` set to 200ms. Integration: one test with the full 10s wait, skipped under `-short`.
- [ ] Run red, implement, run green, commit.

### Task 4: crash recovery

**Files:** Create `internal/journal/recover.go`, `recover_test.go`; modify `internal/cli/apply.go`.

**Produces:**
```go
// Recover rolls back every pending entry under root, oldest first, with the per-file hash check of
// spec section 10. recovered lists the ids healed cleanly; errs has one rollback_failed per file left.
func Recover(j fsx.Jail) (recovered []string, errs []result.Error)
```
`runBatch` (real runs) calls `Recover` after taking the lock; on `errs` it fails with exit 4 and does not apply; on success it adds `Recovered` to the result.

- [ ] Tests, each on a hand-built pending entry (`Begin` without finishing, files written to match the crash point): batch interrupted after file 1 of 3 (file 1 at new content, 2 and 3 untouched) is restored and the entry becomes `rolled_back`; created file removed and its created directories removed; removed file restored; a file edited by hand since (neither previous nor new hash) is left alone, the entry becomes `rollback_failed`, one `rollback_failed` error names it; a file whose previous content was not stored (over 5 MiB) and which needs restoring is `rollback_failed`; two pending entries are healed oldest first; an `applied` entry is never touched; a symlink swapped in at a recorded path is refused.
- [ ] CLI seam: a workspace with a pending entry: the next `apply` heals it and reports `"recovered":["<id>"]`; `hash` and `--dry-run` do not heal; a conflicting file makes the next `apply` fail with exit 4 and write nothing, and the one after that proceeds.
- [ ] Run red, implement, run green, commit.

### Task 5: `internal/revert` and `undo`

**Files:** Create `internal/revert/revert.go`, `revert_test.go`; `internal/cli/undo.go`, `undo_test.go`; modify `internal/apply/apply.go` (`ExecuteKind`).

**Produces:**
```go
// Plan builds the change set that reverts entry m: each file goes from its current state to the
// state before the batch. Errors are modified_since (unless force), not_restorable, and path errors.
func Plan(j fsx.Jail, m journal.Meta, force bool) (ops.ChangeSet, []result.Error)
func Select(root, id string) (journal.Meta, *result.Error) // id "" = newest applied apply entry
func apply.ExecuteKind(j fsx.Jail, cs ops.ChangeSet, nOps int, now time.Time, kind, reverts string) (id string, errs []result.Error, rollback string)
// Execute(j, cs, nOps, now) becomes ExecuteKind(..., "apply", "").
```
`open-write undo [ID] [--force] [--dry-run] [--root DIR]`: lock, recover, `Select`, `Plan`, execute as kind `undo` with `Reverts` set, `MarkReverted`, remove the directories the batch created if now empty, then prune (Task 8). Result is an apply-shaped `Success` with `Reverts`.

- [ ] Tests: undo of an overwrite restores content and mode; of a create removes the file and the directories the batch created but not ones that already existed; of a remove restores the file; of a multi-file batch is all-or-nothing (a read-only directory forces a rollback); `modified_since` lists every changed file and writes nothing, `--force` overrides it; a file over 5 MiB makes `not_restorable`, `--force` does not override; `already_reverted`; unknown id and nothing-to-undo are `journal_not_found`; a `rolled_back` entry is `invalid_field`; two applies in the same second, then `undo` reverts the second, then `undo` the first; the undo is itself an entry (`kind` undo, `reverts`), journaled and visible to `journal`; `--dry-run` returns diffs, checks `modified_since`, writes and journals nothing.
- [ ] Run red, implement, run green, commit.

### Task 6: `redo`

**Files:** Create `internal/cli/redo.go`, `redo_test.go`; extend `revert`.

**Produces:** `open-write redo [ID] [--force] [--dry-run] [--root DIR]` (no id: newest applied undo entry whose target is an `apply` entry; with an id it must name an undo entry, else `invalid_field`). `undo UNDO_ID` where the id names an undo entry behaves as `redo UNDO_ID`.

- [ ] Tests: apply, undo, redo restores the batch and the original entry is `applied` again; a second `redo` finds nothing (`journal_not_found`) and does not undo the redo; undo, redo, undo walks back again; `undo <redo-entry-id>` re-undoes and sets the chain states per the spec rule (check `journal ID` output after Task 7, and the metas now); a later apply on the same files makes `redo` fail with `modified_since`; `redo` with an apply id is `invalid_field`.
- [ ] Run red, implement, run green, commit.

### Task 7: `journal` command

**Files:** Create `internal/cli/journal.go`, `journal_test.go`.

**Produces:** `open-write journal [--root DIR]` prints `{"ok":true,"root":R,"entries":[{"id","kind","state","created","ops","files":N,"reverts","reverted_by"}]}` newest first, `entries` is `[]` when empty. `open-write journal ID` prints `{"ok":true,"root":R,"entry":{...same, "files":[{"path","op","prev_hash","new_hash","restorable"}]}}` with 12-character hashes (`--full` for 64). An unknown id is `journal_not_found`. Never locks or recovers.

- [ ] Tests: empty journal; three entries in order by `seq`; undo entries show `reverts`, reverted ones show `reverted_by`; detail shows each file; `restorable` is false for a hash-only file; unknown id; a pending entry is listed as `pending`; works while another process holds the lock.
- [ ] Run red, implement, run green, commit.

### Task 8: retention

**Files:** Modify `internal/journal/read.go` (`Prune`), `internal/cli/apply.go`, `internal/cli/undo.go`; tests in `journal` and `cli`.

**Produces:** `func Prune(root string, keep int) error` removes the oldest entries beyond `keep` by `seq`, never a `pending` one. Called with 50 after every successful apply, undo and redo.

- [ ] Tests: 51 applies leave 50 entries and the oldest directory is gone; its `undo ID` is `journal_not_found`; a `pending` entry is never pruned; undo entries count toward the 50; a failed (validation or rolled-back) batch does not prune.
- [ ] Run red, implement, run green, commit.

### Task 9: end to end, docs, skill

**Files:** `test/integration/safety_test.go`; modify `README.md`, `docs/reference.md`, `docs/agents.md`, `skills/open-write/SKILL.md` and its two byte-identical copies.

- [ ] Real-binary tests with independent expected values: apply a mixed batch (create, edit, remove), `undo`, assert the tree is byte-identical to the start (using `snapshot`/`sameSnapshot` and modes), `redo`, assert it equals the after state, `undo` twice in a row walks back two batches; a hand-made crashed entry heals on the next `apply`; two concurrent applies both succeed and leave a consistent journal; `journal` output matches the history; 60 sequential applies leave 50 entries.
- [ ] Docs: the new commands, flags, results, error codes (`modified_since`, `already_reverted`, `not_restorable`, `journal_not_found`, `locked` move out of "planned"), the lock and recovery rules, retention, the state rules. The skill's section 8 loses "undo, redo and journal are not built yet" and gains the commands; run every example against the built binary.
- [ ] Run `go test -count=1 ./...`, `go vet ./...`, `gofmt -l .`, commit.

### Closing checks

- Re-run the agent benchmark with an undo step (open-write `undo` against native `git checkout`/a copy).
- Whole-branch code review (Standards and Spec) before the PR.
