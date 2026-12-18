# open-write Milestone 2 (Edits) Implementation Plan

**Goal:** Let agents edit files in place: exact-text `replace`, line-range ops, guards, ordering rules, line endings, dry-run diffs and shortcut commands, with no slower a round trip than native `sed`/Edit.

**Architecture:** A new pure package `internal/edit` finds spans and applies byte edits. `batch` parses the new ops. `ops.Plan` turns edit ops into spans against each path's *segment base* and applies them bottom-up. `diff` gains a unified-diff writer. `cli` gains `--dry-run` and the shortcut commands, which build a one-op batch and call the same `apply` path.

**Tech stack:** Go standard library only. TDD, red before green, one vertical slice at a time.

**Spec:** `docs/superpowers/specs/2026-12-17-open-write-design.md` (amended for this milestone: sections 3, 5.2, 7.1, 7.3, 16).

## Decisions taken from the user (this milestone)

- Scope: spec Milestone 2 in full (`replace`, `replace_range`, `delete_range`, `insert_after`, dry-run diffs).
- Guard: every range op needs `range_hash` **or** `expect` (never both). `expect` = the lines' text, byte-exact, a missing final newline tolerated.
- Char-level edits: through `replace` with short `old`/`new`. No column addressing.
- Line endings (CRLF/LF conversion, spec section 6) are built now.
- All seven shortcuts in spec 5.2.
- Seams: `edit` (new), `batch`, `ops`, `diff`, `apply`, `cli`, real binary. `internal/text` is still tested only through other seams.

## My calls (marked, for review)

1. Shortcuts take `--range-hash` only. `expect` is for `apply` and the JSON-on-stdin shortcuts (`replace`, `insert`), because the spec says argv carries paths only.
2. For several edits on one file, each edit's result entry has its own `added`/`removed` (counted from its span); `hash` on every entry of that file is the file's hash after the whole segment.
3. `no_match` candidates: the up to 3 file lines with the highest character-bigram Dice score against the first line of `old`, each `{line, text}` (text cut to 200 characters), score 0 excluded.
4. `ambiguous_match` `matches[]` and `no_match` `candidates[]` are new keys on `result.Error`.
5. A `replace` whose `old` equals `new` is allowed and is a no-op on content.

## Review focus (inputs the spec implies; each gets a test in the owning task)

- Multi-byte characters inside `old` (Task 1) and in `expect` (Task 5).
- `old` that spans a line break, in a CRLF file (Task 8).
- Edit on a file with no final newline, on the last line (Task 5, 6).
- Empty file, `insert_after` line 0 (Task 6).
- Two edits touching the same line (Task 7, `overlapping_ops`).
- An edit to a file created earlier in the same batch (Task 7).

---

### Task 1: `internal/edit` text matching

**Files:** Create `internal/edit/match.go`, `internal/edit/match_test.go`.

**Produces:**
```go
type Span struct{ Start, End int }              // byte offsets, End exclusive
type Match struct{ Line int; Ctx string }       // 1-based line, matched line with 1 line context each side
func Find(data []byte, old string, occ Occurrence) (spans []Span, err *Err)
type Occurrence struct{ Kind OccKind; N int }   // OccOnly (default), OccNth, OccAll
type Err struct{ Code result.Code; Msg string; Matches []Match; Candidates []Candidate }
type Candidate struct{ Line int; Text string }
```

- [ ] Tests (table-driven): unique match returns one span; no match returns `no_match` with candidates; two matches under `only` returns `ambiguous_match` with both lines and context; `OccNth{2}` returns the 2nd; `OccNth{5}` of 2 is `no_match`; `OccAll` returns every span, none is `no_match`; overlapping occurrences (`aa` in `aaa`) are counted non-overlapping left to right; a multi-byte `old` (`café`) returns correct byte offsets; empty `old` is rejected by batch, not here.
- [ ] Run red, implement `Find` (bytes.Index loop), run green, commit.

### Task 2: batch parses the edit ops

**Files:** Modify `internal/batch/batch.go`, `batch_test.go`.

**Produces:** `batch.Op` gains `Old, New string; HasNew bool; Occurrence edit.Occurrence; Lines [2]int; HasLines bool; Line int; HasLine bool; RangeHash, Expect string`. Op names `replace`, `replace_range`, `delete_range`, `insert_after` become valid.

- [ ] Tests: each op parses with its required and optional fields; `replace` needs non-empty `old` and a `new` (empty allowed); `occurrence` accepts `"only"`, `"all"`, a positive integer, rejects `0`, `-1`, `"x"`, `1.5`; `lines` is `[a,b]` with `1 <= a <= b` else `invalid_field`; `range_hash` must be 12 lowercase hex; giving both `range_hash` and `expect`, or neither on a range op (and `insert_after` with `line >= 1`), is `invalid_field`/`missing_field` respectively; `insert_after` `line: 0` needs no guard and rejects one; `content`/`content_file` rules as for `create`; unknown key still `invalid_field`; `if_hash` allowed on all four.
- [ ] Red, implement in `parseOp`, green, commit.

### Task 3: `replace` through `ops.Plan` (tracer bullet)

**Files:** Modify `internal/ops/plan.go`, `plan_test.go`; Create `internal/edit/apply.go` only if needed.

- [ ] Tests at the `ops.Plan` seam: `replace` unique text yields the new bytes, same mode, result entry `{op:"replace", hash, added, removed}`; missing file `not_found`; directory `not_a_file`; a file with NUL in its first 8 KiB is `binary_file` (add the code to `result`, class 1); `if_hash` mismatch is `stale_file` with current hash/lines; `old` equal to `new` leaves identical bytes.
- [ ] Red, implement the minimal path (single edit per path), green, commit.

### Task 4: `occurrence`, `no_match`, `ambiguous_match` surfaced

**Files:** Modify `internal/result/result.go` (`Matches`, `Candidates` on `Error`, codes `no_match`, `ambiguous_match`), `ops/plan.go`, tests.

- [ ] Tests at `ops.Plan`: `ambiguous_match` carries `matches[]` with line and ctx; `no_match` carries up to 3 candidates (a near-miss line is listed first); `occurrence: 2` and `"all"` work; all failing ops in one batch are reported together; exit class is 1 (add to class map).
- [ ] Red, implement, green, commit.

### Task 5: line-range ops and guards

**Files:** Create `internal/edit/lines.go`, `lines_test.go`; modify `ops/plan.go`, `result` (codes `stale_range`, `range_out_of_bounds`), tests.

**Produces:** `func LineSpan(data []byte, a, b int) (Span, bool)`; `func GuardOK(data []byte, sp Span, rangeHash, expect string) bool`.

- [ ] Edit-seam tests: `LineSpan` on LF text, on a file with no final newline (last line has no terminator), on an empty file (any range out of bounds), `a>b` and `b>count` out of bounds.
- [ ] Ops-seam tests: `replace_range` with a correct `range_hash` (taken with `hash.Range`, independent oracle) replaces exactly those lines; with a correct `expect` (no trailing newline given) the same; wrong hash or wrong `expect` is `stale_range` with `current_hash` and `current_lines`; `expect` with a multi-byte character; `delete_range` removes lines; replacement `content` without trailing newline gets one added unless it lands at the end of a file that had none; out-of-range is `range_out_of_bounds`.
- [ ] Red, implement, green, commit.

### Task 6: `insert_after`

**Files:** Modify `ops/plan.go`, tests.

- [ ] Tests: `line: 0` inserts at the start with no guard, including into an empty file; `line: N` with correct `range_hash` of that single line, and with `expect`; wrong guard is `stale_range`; `line` beyond the file is `range_out_of_bounds`; insert after the unterminated last line adds the needed newline before the inserted text and keeps the file's no-final-newline status.
- [ ] Red, implement, green, commit.

### Task 7: segments, bottom-up apply, overlap

**Files:** Modify `ops/plan.go`; Create `internal/edit/apply.go`, `apply_test.go`.

**Produces:** `type Edit struct{ Span; Repl []byte; Op int }`; `func Apply(data []byte, edits []Edit) (out []byte, overlap *[2]int)` (edits sorted internally, applied from the end).

- [ ] Edit-seam tests: three edits at different positions applied once against the original offsets; two touching the same bytes report `overlapping_ops` naming both op indexes; adjacent non-overlapping edits are fine; zero-length insert at a span boundary is fine.
- [ ] Ops-seam tests: two `replace` ops on one file both address the original text; `replace_range` and `insert_after` mixed in one batch use original line numbers; overlapping ops fail `overlapping_ops` (class 1); `create` then `replace` addresses the created content; `overwrite` then `replace` addresses the overwritten content; `replace` then `overwrite` starts a new segment; result entries per op with the shared final `hash`.
- [ ] Red, implement the segment buffer in `Plan` (pending edits flushed at the next whole-file op for the path or the end of the batch), green, commit.

### Task 8: line endings

**Files:** Create `internal/edit/eol.go`, `eol_test.go`; modify `ops/plan.go`.

**Produces:** `func Style(data []byte) (crlf, uniform bool)`; `func ToStyle(s string, crlf bool) string`.

- [ ] Tests: uniform LF, uniform CRLF, mixed (not uniform), no newline at all (LF). Ops seam: in a CRLF file an `old` containing `\n` matches the `\r\n` text and `new` is written with `\r\n`; `expect` and `content` likewise; a mixed file gets exact matching only (a `\n` `old` fails `no_match`); a lone `\r` is not a line break; `hash --lines` unaffected.
- [ ] Red, implement, green, commit.

### Task 9: dry-run with unified diff

**Files:** Modify `internal/diff/diff.go` (`Unified(path string, before, after []byte) string`), `diff_test.go`, `result` (`File.Diff string` omitempty), `batch.Parse` (remove the refusal), `cli/apply.go` (honor `--dry-run` and batch `dry_run`; flag overrides), `apply` (skip writes and journal when dry), tests.

- [ ] Diff-seam tests: a change yields `--- a/path`, `+++ b/path`, `@@` hunks with 3 lines of context against a hand-written expected string; create diffs from `/dev/null`; remove to `/dev/null`; identical content yields an empty string.
- [ ] Apply-seam test: dry-run writes nothing and creates no `.open-write` directory; ops-seam: validation errors still reported.
- [ ] CLI test: `--dry-run` result has `"dry_run":true`, `"id":null`, a `diff` per changed file; the files on disk and `.gitignore` are untouched.
- [ ] Red, implement, green, commit.

### Task 10: shortcut commands

**Files:** Create `internal/cli/shortcut.go`, `shortcut_test.go`; modify `cli.go` dispatch.

Commands per spec 5.2: `create`, `overwrite`, `remove [--if-hash H]`, `replace` (JSON on stdin), `insert` (JSON on stdin), `delete-lines PATH --lines A-B --range-hash H`, `replace-lines PATH --lines A-B --range-hash H` (raw content on stdin). Common flags `--root`, `--dry-run`, `--if-hash`. Each builds a one-op `batch.Batch` and runs the existing apply pipeline.

- [ ] CLI-seam tests per command: success result shape equals the `apply` result for the same one-op batch; `create`/`overwrite` take exact stdin bytes; `replace` stdin JSON `{"old","new","occurrence"}`; `insert` stdin JSON `{"line","range_hash"|"expect","content"}`; `delete-lines`/`replace-lines` need `--lines` and `--range-hash` (missing is `missing_field`, exit 2); extra positional paths or content in argv are `invalid_field`; `--dry-run` works.
- [ ] Red, implement (one small builder per command), green, commit.

### Task 11: end-to-end battery, docs and skill

**Files:** Modify `test/integration/*` (new `edit_test.go`), `README.md`, `docs/reference.md`, `docs/agents.md`, `skills/open-write/SKILL.md` and `.claude/skills/open-write/SKILL.md` (kept byte-identical), `cmd/open-write/main_test.go` if needed.

- [ ] Real-binary tests for every op and shortcut, each result checked with the independent `sha()` oracle; failures leave the tree untouched; rollback of a mid-batch I/O error with edits; multi-file batch mixing create, replace, delete_range, remove; dry-run diff content; a 5,000-line file edited in under one second (guards against a quadratic regression).
- [ ] Update docs: new ops, `expect`, `occurrence`, error codes, shortcuts, dry-run, line endings. Skill: swap "use Edit for small edits" for open-write's replace, add an edit decision row and examples, keep the two skill copies identical (`cmp`).
- [ ] Run `go test -count=1 ./...`, `go vet ./...`, `gofmt -l .`; run every doc example against the built binary; commit.

## Closing checks

- `go test -count=1 ./...` all green; `go vet ./...` clean; `gofmt -l .` empty.
- The two skill copies and the user-level copy are byte-identical.
- Re-run the earlier agent benchmark with an in-place edit workload (native `sed` against open-write `replace`) after this lands.
