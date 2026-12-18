# open-write Milestone 1 (Core) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A working `open-write` binary with `apply` (create, overwrite, remove), `hash` and `version`, applying batches atomically inside a jailed workspace root and journaling every applied batch.

**Architecture:** `cmd/open-write/main.go` calls `cli.Run`. `apply` parses a batch (`internal/batch`), validates every op against an in-memory view of the files and the policy (`internal/ops`, `internal/fsx`, `internal/config`), then executes the resulting change set: journal entry first, then temp-file-and-rename writes, rollback on any failure (`internal/journal`, `internal/apply`). All output goes through `internal/result`.

**Tech Stack:** Go 1.25, standard library only.

**Spec:** `docs/superpowers/specs/2026-12-17-open-write-design.md`

## Global Constraints

- Module `github.com/spekGod/open-write`; standard library only; macOS and Linux.
- Every command writes exactly one JSON object to stdout, compact, one line, ending in `\n`. Nothing goes to stderr except an unrecoverable internal error.
- Exit codes: 0 success; 1 op validation; 2 bad invocation or invalid batch; 3 policy (jail, deny, symlink); 4 I/O, journal or rollback failure. Mixed errors: first of 2, 3, 1 (spec section 9.3); this plan puts 4 ahead of all of them because it only mixes with others after writing began.
- Hash: sha256 over raw bytes; 12 lowercase hex chars by default, 64 with `--full`.
- Validation reports every failing op, and nothing is written if any op fails.
- Batch input limit 32 MiB (33554432 bytes); single file content limit 64 MiB (67108864 bytes); both fail with `too_large`.
- Journal at `<root>/.open-write/journal/<id>/`, id `YYYYMMDDTHHMMSS-xxxx` (UTC, 4 lowercase hex). Files over 5 MiB (5242880 bytes) store only their hash.
- Built-in deny patterns, never writable: `.git/**`, `.open-write/**`, `.open-write.json`. Default deny: `.env`, `.env.*`.
- Symlinks below the root are refused with `symlink`. The root itself is resolved with `filepath.EvalSymlinks` once.
- `create` and `overwrite` write content byte-exact (no line-ending conversion, no added newline).

## Scope of this milestone

In: root resolution, jail, built-in deny list, symlink refusal, `hash` (with `--lines`, `--full`), `apply` with `create`, `overwrite`, `remove` (including `content_file`, `mode`, `if_hash`), atomic writes, in-process rollback, journal writing (pending → applied / rolled_back), automatic `.gitignore` entry, `version`, JSON results and all error codes these touch.

Out (later milestones, per spec section 16): `replace` and line-range ops, `--dry-run`, `undo`/`redo`/`journal` commands, crash recovery on startup, locking, retention, `.open-write.json` loading, shortcuts, `help`. In this milestone, an op type from a later milestone fails with `unknown_op`, and `dry_run: true` or `--dry-run` fails with `invalid_field` and the message `dry-run is not available yet`.

## Decisions this plan makes (spec is silent)

- `mode` is a JSON string of 3 or 4 octal digits (`"0755"`, `"644"`), permission bits only (≤ 0777). Anything else is `invalid_field`.
- Built-in deny patterns are applied at any depth: `**/.git`, `**/.git/**`, `.open-write/**`, `.open-write.json`, `**/.env`, `**/.env.*`. Protecting nested `.git` and `.env` files is the intent of the spec's list.
- `content_file` obeys the jail, the symlink rule and the deny list, so secrets cannot be copied out of denied files.
- A batch with an empty `ops` array is `invalid_field`.
- `added`/`removed` in results are line counts from a line diff (`internal/diff`). For `create`, `removed` is 0. For `remove`, `added` is 0 and `hash` is `null`.
- Several ops on one path in one batch are applied in order to an in-memory state. Each op's result `hash` is the hash after that op. The journal stores one net change per path (before = state at batch start, after = final state). A path whose final state equals its start state is still journaled, so the result always has an id.

## Review Focus

1. An absolute path written with the unresolved root (`/tmp/x/a.txt` when the root resolves to `/private/tmp/x`) must be accepted as inside the root. Test in Task 4.
2. Paths `""`, `"."`, `"dir/"` (trailing slash) and paths containing NUL must fail with `invalid_field`, not panic or write to the root directory. Test in Task 6.
3. `create` then `remove` of the same path in one batch must leave no file, report both ops, and leave no stray parent directories created by the batch. Test in Task 10.
4. Content read through `content_file` containing NUL bytes and invalid UTF-8 must be written byte-identical. Test in Task 8.
5. When the root is not a git repository, applying a batch must not create a `.gitignore`. Test in Task 9.

---

### Task 1: Results, error codes and exit codes

**Files:**
- Create: `internal/result/result.go`
- Test: `internal/result/result_test.go`

**Interfaces:**
- Produces:
  - `type Code string` with constants for every code in spec section 9.4 (`InvalidJSON = "invalid_json"`, `UnknownOp`, `MissingField`, `InvalidField`, `OutsideRoot`, `DeniedPath`, `Symlink`, `NotFound`, `AlreadyExists`, `NotAFile`, `NoMatch`, `AmbiguousMatch`, `StaleFile`, `StaleRange`, `RangeOutOfBounds`, `OverlappingOps`, `BinaryFile`, `TooLarge`, `ModifiedSince`, `AlreadyReverted`, `NotRestorable`, `JournalNotFound`, `IOError`, `JournalError`, `Locked`, `RollbackFailed`).
  - `func (c Code) Class() int` returning 1, 2, 3 or 4 per section 9.4.
  - `type Error struct { Op *int `json:"op,omitempty"`; Path string `json:"path,omitempty"`; Code Code `json:"code"`; Msg string `json:"msg"`; CurrentHash string `json:"current_hash,omitempty"` }`
  - `func ExitCode(errs []Error) int` (0 when empty; otherwise 4 if any class 4, since the tree may be in a bad state; else 2 if any class 2, else 3 if any class 3, else 1). Class 4 only mixes with others after writing began (Task 10).
  - `type File struct { Path string `json:"path"`; Op string `json:"op"`; Hash *string `json:"hash"`; Added int `json:"added"`; Removed int `json:"removed"` }`
  - `type Success struct { OK bool `json:"ok"`; ID *string `json:"id"`; Root string `json:"root"`; DryRun bool `json:"dry_run"`; Files []File `json:"files"` }`
  - `type Failure struct { OK bool `json:"ok"`; Exit int `json:"exit"`; Root string `json:"root,omitempty"`; Errors []Error `json:"errors"`; Rollback string `json:"rollback,omitempty"` }` (`Root` is set whenever the root was resolved before the failure, per spec section 4) (`Rollback` is `"clean"` or `"failed"`, set only for exit 4 after writing began).
  - `func Write(w io.Writer, v any) error` (compact JSON, one line, trailing `\n`, `SetEscapeHTML(false)`).

- [ ] **Step 1: Write the failing tests**

```go
func TestExitCodePrecedence(t *testing.T) {
	cases := []struct{ codes []Code; want int }{
		{nil, 0},
		{[]Code{NotFound}, 1},
		{[]Code{NotFound, DeniedPath}, 3},
		{[]Code{DeniedPath, InvalidField, NotFound}, 2},
		{[]Code{IOError}, 4},
		{[]Code{Symlink, RollbackFailed}, 4},
	}
	for _, c := range cases {
		var errs []Error
		for _, code := range c.codes { errs = append(errs, Error{Code: code}) }
		if got := ExitCode(errs); got != c.want { t.Errorf("%v: got %d want %d", c.codes, got, c.want) }
	}
}

func TestEveryCodeHasClass(t *testing.T) // every constant's Class() is in 1..4; Symlink is 3; RollbackFailed is 4

func TestWriteIsOneCompactLine(t *testing.T) {
	var b bytes.Buffer
	_ = Write(&b, Failure{OK: false, Exit: 1, Errors: []Error{{Code: NotFound, Msg: "a<b"}}})
	want := `{"ok":false,"exit":1,"errors":[{"code":"not_found","msg":"a<b"}]}` + "\n"
	if b.String() != want { t.Fatalf("got %q", b.String()) }
}
```

- [ ] **Step 2: Run** `go test ./internal/result/` — expect FAIL (undefined names).
- [ ] **Step 3: Implement** the types and functions above in `internal/result/result.go`.
- [ ] **Step 4: Run** `go test ./internal/result/` — expect PASS.
- [ ] **Step 5: Commit** `git add internal/result && git commit -m "Add result types, error codes and exit precedence"`

---

### Task 2: Hashing and line splitting

**Files:**
- Create: `internal/text/lines.go`, `internal/hash/hash.go`
- Test: `internal/text/lines_test.go`, `internal/hash/hash_test.go`

**Interfaces:**
- Produces:
  - `func text.SplitLines(b []byte) [][]byte` — each element includes its `\n` terminator (a `\r` before it stays in the line); an unterminated last line is its own element; empty input returns zero lines.
  - `func hash.Full(b []byte) string` — 64 lowercase hex.
  - `func hash.Short(b []byte) string` — first 12 chars of `Full`.
  - `func hash.Display(b []byte, full bool) string`
  - `func hash.Range(b []byte, a, z int) ([]byte, error)` — returns the bytes of lines `a..z` inclusive (1-based); returns `ErrOutOfBounds` unless `1 <= a <= z <= len(lines)`.
  - `var hash.ErrOutOfBounds`

- [ ] **Step 1: Write the failing tests**

```go
func TestSplitLines(t *testing.T) {
	cases := map[string][]string{
		"":            {},
		"a":           {"a"},
		"a\n":         {"a\n"},
		"a\r\nb":      {"a\r\n", "b"},
		"a\n\nb\n":    {"a\n", "\n", "b\n"},
	}
	// compare string(SplitLines([]byte(in))[i]) to want[i] and lengths
}

func TestShortIs12HexOfSha256(t *testing.T) {
	if got := Short([]byte("hello\n")); got != "5891b5b522d5" { t.Fatal(got) }
	if len(Full(nil)) != 64 { t.Fatal("full length") }
}

func TestRangeIncludesTerminatorsExceptUnterminatedLast(t *testing.T) {
	b := []byte("one\ntwo\nthree")
	got, _ := Range(b, 2, 3)
	if string(got) != "two\nthree" { t.Fatalf("%q", got) }
	if _, err := Range(b, 0, 1); err != ErrOutOfBounds { t.Fatal("a=0") }
	if _, err := Range(b, 2, 4); err != ErrOutOfBounds { t.Fatal("z>len") }
	if _, err := Range(b, 3, 2); err != ErrOutOfBounds { t.Fatal("a>z") }
}
```

- [ ] **Step 2: Run** `go test ./internal/text/ ./internal/hash/` — expect FAIL.
- [ ] **Step 3: Implement** with `crypto/sha256` and `encoding/hex`.
- [ ] **Step 4: Run** the same command — expect PASS. Also run `printf 'hello\n' | shasum -a 256` and confirm it starts `5891b5b522d5`.
- [ ] **Step 5: Commit** `git commit -m "Add sha256 display hashing and line splitting"`

---

### Task 3: Glob matching and the built-in deny policy

**Files:**
- Create: `internal/config/glob.go`, `internal/config/policy.go`
- Test: `internal/config/glob_test.go`, `internal/config/policy_test.go`

**Interfaces:**
- Produces:
  - `func config.Match(pattern, rel string) bool` — `rel` uses `/` separators, relative to root. `*` matches within one segment, `?` one non-`/` char, `**` as a whole segment matches zero or more segments.
  - `type config.Policy struct { Allow, Deny []string; hard []string }`
  - `func config.Default() Policy` — `hard` = `**/.git`, `**/.git/**`, `.open-write/**`, `.open-write`, `.open-write.json`; `Deny` = `**/.env`, `**/.env.*`; `Allow` empty.
  - `func (p Policy) Check(rel string) bool` — false if any `hard` matches; else false if `Allow` non-empty and none match; else false if a `Deny` pattern matches and no `Allow` pattern names it; else true. (Milestone 4 fills `Allow`/`Deny` from `.open-write.json`; nothing here reads files.)

- [ ] **Step 1: Write the failing tests**

```go
func TestMatch(t *testing.T) {
	yes := [][2]string{
		{"*.go", "main.go"}, {"src/**", "src/a/b.go"}, {"src/**", "src"},
		{"**/.env", ".env"}, {"**/.env", "app/.env"}, {"**/.env.*", "a/.env.local"},
		{"?.txt", "a.txt"}, {"**/.git/**", ".git/config"},
	}
	no := [][2]string{
		{"*.go", "cmd/main.go"}, {"?.txt", "ab.txt"}, {"**/.env", ".envrc"},
		{"src/**", "srcx/a"},
	}
	// assert Match(p, s) for yes, !Match(p, s) for no
}

func TestDefaultPolicy(t *testing.T) {
	p := Default()
	for _, denied := range []string{".git/HEAD", ".git", "sub/.git/config", ".open-write/journal/x/meta.json", ".open-write.json", ".env", "svc/.env.prod"} {
		if p.Check(denied) { t.Errorf("%s should be denied", denied) }
	}
	for _, ok := range []string{"main.go", "docs/.envrc", "env/.gitignore", ".gitignore"} {
		if !p.Check(ok) { t.Errorf("%s should be allowed", ok) }
	}
	p.Allow = []string{".env"}
	if !p.Check(".env") { t.Error("explicit allow should override default .env deny") }
	p.Allow = []string{".git/**"}
	if p.Check(".git/HEAD") { t.Error("hard deny must not be overridable") }
}
```

Note the last block: with `Allow` non-empty, unlisted paths such as `main.go` become denied, which is the spec's allow-list semantics.

- [ ] **Step 2: Run** `go test ./internal/config/` — expect FAIL.
- [ ] **Step 3: Implement** `Match` as a recursive segment matcher (split both on `/`; `**` tries consuming 0..n segments; other segments use `path.Match`). Implement `Check` as specified.
- [ ] **Step 4: Run** — expect PASS.
- [ ] **Step 5: Commit** `git commit -m "Add glob matcher and built-in deny policy"`

---

### Task 4: Root resolution, jail and symlink refusal

**Files:**
- Create: `internal/fsx/root.go`, `internal/fsx/path.go`
- Test: `internal/fsx/root_test.go`, `internal/fsx/path_test.go`

**Interfaces:**
- Consumes: `result.Code`, `config.Policy`.
- Produces:
  - `func fsx.FindRoot(flagRoot, batchRoot, cwd string) (string, error)` — first non-empty of `flagRoot`, `batchRoot` (relative values are relative to `cwd`); otherwise walk up from `cwd` to the first directory containing `.open-write.json` or `.git` (file or directory); otherwise `cwd`. Returns `filepath.EvalSymlinks` of the choice. A root that does not exist or is not a directory returns an error the CLI maps to `invalid_field`.
  - `type fsx.Path struct { Rel string; Abs string }` — `Rel` uses `/`, `Abs` is under the resolved root.
  - `type fsx.Jail struct { Root string; RawRoots []string; Policy config.Policy }` — `RawRoots` holds the unresolved spellings of the root (the flag value and the discovered directory before `EvalSymlinks`) so absolute paths using them are accepted.
  - `func (j Jail) Resolve(p string) (Path, *result.Error)` — rejects `""`, `"."`, trailing `/`, and NUL with `InvalidField`; cleans; absolute paths must sit under `Root` or one of `RawRoots` (else `OutsideRoot`); relative paths that clean to `..` or `../…` are `OutsideRoot`; then `Policy.Check(Rel)` false → `DeniedPath`; then `CheckNoSymlink`.
  - `func (j Jail) CheckNoSymlink(p Path) *result.Error` — `os.Lstat` each component from the root down to the target; a symlink anywhere → `Symlink`; a missing component stops the walk without error.

- [ ] **Step 1: Write the failing tests** (use `t.TempDir()`, which on macOS is under a symlinked `/var`)

```go
func TestFindRootWalksUpToGit(t *testing.T)        // mkdir root/.git and root/a/b; FindRoot("", "", root/a/b) == EvalSymlinks(root)
func TestFindRootPrefersFlagThenBatch(t *testing.T) // flag beats batch; batch beats discovery
func TestFindRootFallsBackToCwd(t *testing.T)       // no markers anywhere under a temp tree → cwd

func TestResolve(t *testing.T) {
	root := t.TempDir() // unresolved spelling
	real, _ := filepath.EvalSymlinks(root)
	j := Jail{Root: real, RawRoots: []string{root}, Policy: config.Default()}
	ok := map[string]string{
		"a.txt": "a.txt", "./d/../a.txt": "a.txt",
		filepath.Join(root, "a.txt"): "a.txt", // Review Focus 1
		filepath.Join(real, "x/y.go"): "x/y.go",
	}
	bad := map[string]result.Code{
		"": result.InvalidField, ".": result.InvalidField, "dir/": result.InvalidField, "a\x00b": result.InvalidField,
		"../x": result.OutsideRoot, "/etc/passwd": result.OutsideRoot,
		".git/config": result.DeniedPath, ".env": result.DeniedPath,
	}
	// assert Rel for ok, Code for bad
}

func TestResolveRefusesSymlinks(t *testing.T) {
	// root/real/f.txt; root/link -> real; root/flink -> real/f.txt
	// Resolve("link/f.txt") and Resolve("flink") → result.Symlink
	// Resolve("real/new.txt") (does not exist) → ok
}
```

- [ ] **Step 2: Run** `go test ./internal/fsx/` — expect FAIL.
- [ ] **Step 3: Implement** in `root.go` and `path.go` as specified.
- [ ] **Step 4: Run** — expect PASS.
- [ ] **Step 5: Commit** `git commit -m "Add root discovery, path jail and symlink refusal"`

---

### Task 5: Atomic file operations

**Files:**
- Create: `internal/fsx/write.go`
- Test: `internal/fsx/write_test.go`

**Interfaces:**
- Produces:
  - `func fsx.WriteAtomic(abs string, data []byte, mode os.FileMode) error` — temp file `.ow-tmp-<8 hex>` in the same directory, write, `Sync`, `Chmod(mode)`, `Close`, `Rename`, then `Sync` the directory. Removes the temp file on any error.
  - `func fsx.MkdirParents(root, abs string) (created []string, err error)` — creates missing directories between `root` and `filepath.Dir(abs)` with mode 0755; returns the ones it created, outermost first, as absolute paths.
  - `func fsx.RemoveFile(abs string) error` — `os.Remove`, then `Sync` the directory.
  - `func fsx.RemoveEmptyDirs(dirs []string)` — removes each, innermost first, ignoring "not empty" and "not exist".

- [ ] **Step 1: Write the failing tests**

```go
func TestWriteAtomicReplacesAndSetsMode(t *testing.T) // write "a", then "bb" with 0600; content "bb", mode 0600, no .ow-tmp-* left
func TestWriteAtomicFailureLeavesOriginal(t *testing.T) // target dir made read-only (0500) → error; original content intact; no temp file
func TestMkdirParentsReportsOnlyNew(t *testing.T)     // root/a exists; MkdirParents(root, root/a/b/c/f) == [root/a/b, root/a/b/c]
func TestRemoveEmptyDirsKeepsNonEmpty(t *testing.T)
```

- [ ] **Step 2: Run** `go test ./internal/fsx/ -run 'Write|Mkdir|Remove'` — expect FAIL.
- [ ] **Step 3: Implement** as specified (random suffix from `crypto/rand`).
- [ ] **Step 4: Run** — expect PASS.
- [ ] **Step 5: Commit** `git commit -m "Add atomic write, parent creation and removal helpers"`

---

### Task 6: Batch parsing and schema validation

**Files:**
- Create: `internal/batch/batch.go`
- Test: `internal/batch/batch_test.go`

**Interfaces:**
- Consumes: `result.Error`, `result.Code`.
- Produces:
  - `const batch.MaxInput = 33554432`
  - `type batch.Op struct { Index int; Op, Path string; Content *string; ContentFile string; Mode *os.FileMode; IfHash string }`
  - `type batch.Batch struct { Root string; DryRun bool; Ops []Op }`
  - `func batch.Parse(r io.Reader) (Batch, []result.Error)` — reads at most `MaxInput+1` bytes (more → one `TooLarge` error); invalid JSON → `InvalidJSON`; unknown top-level keys and unknown op keys → `InvalidField`; missing or empty `ops` → `InvalidField`; per op: `op` missing → `MissingField`; `op` not in {`create`,`overwrite`,`remove`} → `UnknownOp`; `path` missing → `MissingField`; `create`/`overwrite` need exactly one of `content`, `content_file` (neither → `MissingField`, both → `InvalidField`); `remove` with `content`/`content_file`/`mode` → `InvalidField`; `mode` not matching `^0?[0-7]{3}$` → `InvalidField`; `if_hash` on `create` → `InvalidField`; `if_hash` not 12 lowercase hex → `InvalidField`; `dry_run: true` → `InvalidField` with msg `dry-run is not available yet`. Collects all op errors, each with `Op` set to its index.
- Path-shape checks (`""`, trailing `/`, NUL) live in `fsx.Jail.Resolve`, not here.

- [ ] **Step 1: Write the failing tests**

```go
func TestParseValidBatch(t *testing.T) // three ops from the spec's section 7 example minus replace; Ops[0].Content == "package src\n"; Ops[2].Index == 2
func TestParseCollectsAllOpErrors(t *testing.T) {
	in := `{"ops":[{"op":"create","path":"a"},{"op":"replace","path":"b","old":"x","new":"y"},{"op":"remove"}]}`
	_, errs := Parse(strings.NewReader(in))
	// want codes in order: missing_field (op 0), unknown_op (op 1), missing_field (op 2)
}
func TestParseRejects(t *testing.T) // table: not JSON → invalid_json; {"ops":[]} → invalid_field; mode "999" → invalid_field;
                                    // content and content_file both → invalid_field; unknown key "colour" → invalid_field;
                                    // dry_run true → invalid_field; if_hash "ABC" → invalid_field
func TestParseTooLarge(t *testing.T) // MaxInput+1 bytes of spaces → one too_large error
```

- [ ] **Step 2: Run** `go test ./internal/batch/` — expect FAIL.
- [ ] **Step 3: Implement** by decoding into `map[string]json.RawMessage` per op, so unknown keys and missing fields are detected without struct tags hiding them.
- [ ] **Step 4: Run** — expect PASS.
- [ ] **Step 5: Commit** `git commit -m "Add batch parsing and schema validation"`

---

### Task 7: Line diff counts

**Files:**
- Create: `internal/diff/diff.go`
- Test: `internal/diff/diff_test.go`

**Interfaces:**
- Consumes: `text.SplitLines`.
- Produces: `func diff.Counts(old, new []byte) (added, removed int)` — line-level shortest edit script (Myers); milestone 2 extends this file with unified output.

- [ ] **Step 1: Write the failing test**

```go
func TestCounts(t *testing.T) {
	cases := []struct{ a, b string; add, rem int }{
		{"", "x\ny\n", 2, 0},
		{"x\ny\n", "", 0, 2},
		{"a\nb\nc\n", "a\nB\nc\n", 1, 1},
		{"a\nb\n", "a\nb\n", 0, 0},
		{"a\nb", "a\nb\n", 1, 1}, // final newline change counts as a changed line
	}
}
```

- [ ] **Step 2: Run** `go test ./internal/diff/` — expect FAIL.
- [ ] **Step 3: Implement** Myers diff over line byte-strings, returning counts only.
- [ ] **Step 4: Run** — expect PASS.
- [ ] **Step 5: Commit** `git commit -m "Add line diff counts"`

---

### Task 8: Op validation into a change set

**Files:**
- Create: `internal/ops/plan.go`
- Test: `internal/ops/plan_test.go`

**Interfaces:**
- Consumes: `batch.Batch`, `fsx.Jail`, `fsx.Path`, `hash.Short`, `diff.Counts`, `result.*`.
- Produces:
  - `const ops.MaxFile = 67108864`
  - `type ops.State struct { Exists bool; Data []byte; Mode os.FileMode }`
  - `type ops.Change struct { Path fsx.Path; Before, After State }` — one per path, in first-seen order.
  - `type ops.ChangeSet struct { Changes []Change; Files []result.File }` — `Files` has one entry per op, in op order.
  - `func ops.Plan(b batch.Batch, j fsx.Jail) (ChangeSet, []result.Error)`

Behaviour of `Plan`:
1. For every op, `j.Resolve(op.Path)`; collect errors. For `content_file`, resolve it with the same jail and read it (`not_found`, `not_a_file`, `too_large` apply to it, with the op's index).
2. Load each path's starting `State` once with `os.Lstat` + `os.ReadFile`: directories and non-regular files → `NotAFile`; files larger than `MaxFile` → `TooLarge`. Missing file → `Exists: false`.
3. Walk ops in order over a `map[rel]State`:
   - `create`: exists → `AlreadyExists`; content larger than `MaxFile` → `TooLarge`; new state with mode from op or 0644.
   - `overwrite`: missing → `NotFound`; `if_hash` ≠ `hash.Short(current)` → `StaleFile` with `CurrentHash`; mode from op, else current mode.
   - `remove`: missing → `NotFound`; `if_hash` check as above; new state `Exists: false`.
   - After each successful op append a `result.File`: `Hash` = `hash.Short(new data)` or nil for removal; `Added`/`Removed` from `diff.Counts(prev data, new data)`.
   - A failing op leaves the state unchanged, and later ops still run so every error is reported.
4. If any error was collected, return it with an empty change set.

- [ ] **Step 1: Write the failing tests** (temp root, `Jail` from Task 4)

```go
func TestPlanCreateOverwriteRemove(t *testing.T)    // existing b.txt "old\n", c.txt; ops: create a.txt "x\n", overwrite b.txt "new\n", remove c.txt
                                                     // → 3 Changes; Files[1] Added 1 Removed 1; Files[2].Hash == nil; disk untouched
func TestPlanReportsEveryError(t *testing.T)        // create existing, overwrite missing, remove ".env", remove dir → codes
                                                     // already_exists, not_found, denied_path, not_a_file with op indexes 0..3; empty ChangeSet
func TestPlanSequentialSamePath(t *testing.T)       // create n.txt then overwrite n.txt then remove n.txt → one Change {Before !Exists, After !Exists}, 3 Files
func TestPlanIfHash(t *testing.T)                   // overwrite with wrong if_hash → stale_file, CurrentHash == hash.Short(current)
func TestPlanContentFileByteExact(t *testing.T)     // Review Focus 4: src.bin = []byte{0,0xff,'\n',0xfe}; create dst via content_file → After.Data equal
func TestPlanContentFileObeysDeny(t *testing.T)     // content_file ".env" → denied_path
func TestPlanModes(t *testing.T)                    // create without mode → 0644; with "0755" → 0755; overwrite keeps existing 0600
```

- [ ] **Step 2: Run** `go test ./internal/ops/` — expect FAIL.
- [ ] **Step 3: Implement** `Plan` as described.
- [ ] **Step 4: Run** — expect PASS.
- [ ] **Step 5: Commit** `git commit -m "Validate whole-file ops into a change set"`

---

### Task 9: Journal entries

**Files:**
- Create: `internal/journal/journal.go`
- Test: `internal/journal/journal_test.go`

**Interfaces:**
- Consumes: `ops.Change`, `hash.Full`, `fsx.WriteAtomic`.
- Produces:
  - `const journal.MaxStoredFile = 5242880`
  - `func journal.NewID(now time.Time) string` — `now.UTC().Format("20060102T150405")` + `-` + 4 hex from `crypto/rand`.
  - `type journal.FileRecord struct { Path string `json:"path"`; Existed bool `json:"existed"`; PrevMode uint32 `json:"prev_mode"`; PrevHash string `json:"prev_hash,omitempty"`; NewHash string `json:"new_hash,omitempty"`; Before string `json:"before,omitempty"`; CreatedDirs []string `json:"created_dirs,omitempty"` }` — hashes are full 64-char; `Before` is `before/<n>` or empty when not stored; `CreatedDirs` are root-relative.
  - `type journal.Meta struct { ID string `json:"id"`; Kind string `json:"kind"`; State string `json:"state"`; Created string `json:"created"`; Ops int `json:"ops"`; Files []FileRecord `json:"files"`; Reverts string `json:"reverts,omitempty"`; RevertedBy string `json:"reverted_by,omitempty"` }` — Kind `apply` here; State one of `pending`, `applied`, `rolled_back`, `rollback_failed`.
  - `func journal.Begin(root string, id string, changes []ops.Change, nOps int) (*Entry, error)` — creates `.open-write/journal/<id>/`, writes `before/<n>` for each change whose `Before.Exists` and size ≤ `MaxStoredFile`, then `meta.json` with State `pending`, all via `fsx.WriteAtomic`. Calls `EnsureGitignore(root)`.
  - `func (e *Entry) SetCreatedDirs(i int, dirs []string)`; `func (e *Entry) SetState(s string) error` (rewrites `meta.json` atomically); `func (e *Entry) Meta() Meta`.
  - `func journal.EnsureGitignore(root string) error` — only if `<root>/.git` exists: append `.open-write/` on its own line to `<root>/.gitignore` (creating it) unless a line equal to `.open-write/` or `.open-write` is present. Written with `fsx.WriteAtomic`, preserving the existing mode and adding a leading `\n` if the file does not end in one.

- [ ] **Step 1: Write the failing tests**

```go
func TestNewIDFormat(t *testing.T)               // matches ^\d{8}T\d{6}-[0-9a-f]{4}$ and starts with the UTC timestamp
func TestBeginWritesPendingEntry(t *testing.T)   // one existing file "old" and one new; meta.json State "pending", Files[0].Before "before/0" with content "old", Files[1].Existed false
func TestBeginSkipsLargeBefore(t *testing.T)     // Before.Data of MaxStoredFile+1 bytes → Before "" and PrevHash set
func TestSetStateRewritesMeta(t *testing.T)
func TestGitignoreOnlyInGitRepo(t *testing.T)    // Review Focus 5: no .git → no .gitignore; with .git → ".open-write/\n" appended once across two calls; existing "bin" (no trailing newline) becomes "bin\n.open-write/\n"
```

- [ ] **Step 2: Run** `go test ./internal/journal/` — expect FAIL.
- [ ] **Step 3: Implement** as specified. The journal directory is written directly, not through `fsx.Jail`, because the jail denies `.open-write/**` to agents, not to open-write itself.
- [ ] **Step 4: Run** — expect PASS.
- [ ] **Step 5: Commit** `git commit -m "Add journal entries and gitignore handling"`

---

### Task 10: Executing a change set with rollback

**Files:**
- Create: `internal/apply/apply.go`
- Test: `internal/apply/apply_test.go`

**Interfaces:**
- Consumes: `ops.ChangeSet`, `fsx.Jail`, `fsx.WriteAtomic`, `fsx.MkdirParents`, `fsx.RemoveFile`, `fsx.RemoveEmptyDirs`, `journal.*`.
- Produces:
  - `var apply.hook func(step int) error` — test-only seam, nil in production; called before each file step with a 0-based counter. A non-nil return is treated as an I/O failure at that step.
  - `func apply.Execute(j fsx.Jail, cs ops.ChangeSet, nOps int, now time.Time) (id string, errs []result.Error, rollback string)` — `rollback` is `""`, `"clean"` or `"failed"`.

Behaviour of `Execute`:
1. `journal.Begin`; failure → one `JournalError`, nothing written.
2. For each change in order: `j.CheckNoSymlink` again (a symlink now → stop, roll back, report `Symlink` — class 3, so this is the one case where an exit-3 error comes after writing began; the result still carries `rollback`); call `hook`; if `After.Exists`: `MkdirParents` (record dirs via `SetCreatedDirs`) then `WriteAtomic(After.Data, After.Mode)`; else if `Before.Exists`: `RemoveFile`; else nothing.
3. Any failure: roll back the changes already done in reverse (rewrite `Before.Data` with `Before.Mode` if `Before.Exists`, else remove the file if present; then `RemoveEmptyDirs` of created dirs), set state `rolled_back` or `rollback_failed`, return `IOError` (or the `Symlink` error) plus, if rollback failed, `RollbackFailed` with the paths. Rollback reads `Before.Data` from memory, not from the journal.
4. Success: `SetState("applied")`; return the id.

- [ ] **Step 1: Write the failing tests**

```go
func TestExecuteAppliesAndJournals(t *testing.T)     // create a/b/c.txt, overwrite x.txt, remove y.txt → disk matches; meta State "applied"; CreatedDirs ["a","a/b"]
func TestExecuteRollsBackOnFailure(t *testing.T) {
	// three changes; hook returns error at step 2
	// → errs[0].Code == io_error, rollback == "clean"; all three files byte-identical to before (modes too);
	//   created dirs removed; meta State "rolled_back"
}
func TestExecuteCreateThenRemoveLeavesNothing(t *testing.T) // Review Focus 3: Plan(create d/n.txt, remove d/n.txt) then Execute → no d/, no n.txt, journal applied
func TestExecuteRefusesSymlinkSwappedIn(t *testing.T)      // hook at step 0 replaces target dir with a symlink → Symlink error, rollback "clean", link target untouched
```

- [ ] **Step 2: Run** `go test ./internal/apply/` — expect FAIL.
- [ ] **Step 3: Implement** `Execute` as described.
- [ ] **Step 4: Run** — expect PASS.
- [ ] **Step 5: Commit** `git commit -m "Execute change sets atomically with rollback"`

---

### Task 11: CLI: apply, hash, version

**Files:**
- Create: `internal/cli/cli.go`, `internal/cli/apply.go`, `internal/cli/hash.go`
- Modify: `cmd/open-write/main.go` (becomes `os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Getwd))`)
- Test: `internal/cli/cli_test.go`, `cmd/open-write/main_test.go`

**Interfaces:**
- Consumes: everything above.
- Produces: `func cli.Run(args []string, stdin io.Reader, stdout io.Writer, getwd func() (string, error)) int`; `const cli.Version = "0.1.0-dev"`.

Behaviour:
- No args, unknown command, or unknown flag → `Failure` exit 2, code `invalid_field`, msg naming the problem. Flags use `flag.NewFlagSet` with `ContinueOnError` and output discarded.
- `version` / `--version` → `{"ok":true,"version":"0.1.0-dev"}` exit 0.
- `apply [--root P] [--file F] [--dry-run]`: read batch from `F` or stdin; `batch.Parse`; any errors → `Failure` with `ExitCode`. `--dry-run` → `invalid_field` (`dry-run is not available yet`). `fsx.FindRoot(flag, batch.Root, cwd)`; build `Jail` with `config.Default()` and `RawRoots` = the unresolved candidates; `ops.Plan`; errors → `Failure`. Then `apply.Execute`; errors → `Failure` exit from `ExitCode` (4 for I/O, 3 for a late symlink) with `Rollback` set; success → `Success{OK:true, ID:&id, Root:root, DryRun:false, Files:cs.Files}`.
- `hash PATH... [--lines A-B] [--full] [--root P]`: flags may come before or after paths (parse flags, then re-parse the remaining args). Output `{"ok":true,"root":R,"files":[{"path","hash","lines",...}]}` where each file has `path` (as given, cleaned to `Rel`), `hash`, `lines` (line count), and with `--lines` also `"range":[A,B]` and `range_hash`. Per-path problems (jail, deny, symlink, `not_found`, `not_a_file`, `range_out_of_bounds`) go to `errors` with `path` set, while good paths still appear in `files`; then `ok` is false and `exit` from `ExitCode`. Bad `--lines` syntax (not `A-B` with 1 ≤ A ≤ B) → exit 2. No paths → exit 2.

- [ ] **Step 1: Write the failing tests** (`cli_test.go` drives `Run` with buffers and a temp dir as cwd)

```go
func TestVersion(t *testing.T)                      // stdout == `{"ok":true,"version":"0.1.0-dev"}`+"\n", exit 0
func TestApplyEndToEnd(t *testing.T)                // git-marked temp root; apply create+overwrite+remove → exit 0; JSON ok, id matches journal regex,
                                                    // files[0].hash == hash.Short(content); .gitignore contains ".open-write/"
func TestApplyValidationWritesNothing(t *testing.T) // one good create + one remove of missing file → exit 1, the created file does not exist, no journal dir
func TestApplyPolicyExit3(t *testing.T)             // create ".env" → exit 3, code denied_path
func TestApplyBadJSONExit2(t *testing.T)
func TestApplyDryRunNotYet(t *testing.T)            // --dry-run → exit 2, msg "dry-run is not available yet"
func TestHash(t *testing.T)                         // file "one\ntwo\nthree" → hash == Short(content), lines 3; --lines 2-3 → range_hash == Short("two\nthree"); --full → 64 chars
func TestHashMixedResults(t *testing.T)             // hash ok.txt missing.txt .env → files has ok.txt; errors not_found and denied_path; exit 3
func TestUnknownCommandExit2(t *testing.T)
```

`main_test.go`: build the binary with `go build -o $TMP/open-write ./cmd/open-write`, run `printf '{"ops":[{"op":"create","path":"h.txt","content":"hi\\n"}]}' | open-write apply` in a temp dir, assert exit 0 and that stdout is one line of valid JSON. This proves the real stdin and exit-code wiring.

- [ ] **Step 2: Run** `go test ./internal/cli/ ./cmd/...` — expect FAIL.
- [ ] **Step 3: Implement** `Run` and the two commands as described; rewrite `main.go`.
- [ ] **Step 4: Run** `go test ./... && go vet ./...` — expect PASS with no vet findings.
- [ ] **Step 5: Manual check**

```bash
go build -o bin/open-write ./cmd/open-write
cd "$(mktemp -d)" && git init -q
printf '{"ops":[{"op":"create","path":"src/a.txt","content":"one\\ntwo\\n"}]}' | /path/to/bin/open-write apply; echo "exit=$?"
/path/to/bin/open-write hash src/a.txt --lines 2-2
```

Expected: first line is `{"ok":true,"id":"…","root":"…","dry_run":false,"files":[{"path":"src/a.txt","op":"create","hash":"…","added":2,"removed":0}]}` then `exit=0`; the hash call returns `lines` 2 and a `range_hash`.

- [ ] **Step 6: Commit** `git commit -m "Wire apply, hash and version commands"`

---

## Done when

- `go test ./... && go vet ./...` passes.
- The manual check in Task 11 behaves as described.
- No dependency other than the Go standard library appears in `go.mod`.
