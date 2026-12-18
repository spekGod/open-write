# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

open-write is a Go CLI (`github.com/spekGod/open-write`, standard library only, macOS and Linux) that AI agents call from a shell to create, overwrite, edit in place and remove files safely. It reads a JSON batch on stdin, validates all of it before writing, writes atomically with rollback, keeps an always-on undo journal, enforces a workspace-root jail and a deny list, and prints exactly one JSON line. `README.md` has the overview; `docs/reference.md` is the behaviour reference; `docs/superpowers/specs/2026-12-17-open-write-design.md` is the design authority (milestone plans are beside it in `plans/`).

## Edit files with open-write, not the built-in tools

This repo's own tool is the required way to change files here, including this file. Use it instead of the Write and Edit tools, heredocs, `cat >`, `echo >`, `sed -i` or `tee`. A hook in `.claude/settings.json` reminds you of this on every Write, Edit and shell file write (it never blocks). The skill at `skills/open-write/SKILL.md` is deliberately short: it holds the rules and points at `open-write help` for every op, field and error code. The essentials:

```bash
~/.local/bin/open-write apply <<'JSON'          # several ops, all or nothing
{"ops":[{"op":"replace","path":"a.go","old":"x := 1","new":"x := 2"}]}
JSON
printf 'text\n' | ~/.local/bin/open-write create|overwrite|append|prepend PATH
~/.local/bin/open-write hash PATH [--lines A-B]  # hash for if_hash / range_hash guards
~/.local/bin/open-write apply --dry-run          # diff, writes nothing
~/.local/bin/open-write undo                     # never add --force without the user's say-so
```

- It may not be on `PATH`; call `~/.local/bin/open-write`. If it is missing, tell the user once, then fall back to normal tools.
- Edit ops need the file to exist and be text. Line edits need a guard (`expect` or `range_hash`); line numbers refer to the file before the batch. Read results by `ok` and `errors[].code`, never `msg`.
- It refuses `.git`, `.env*`, `.open-write*`, paths outside the root and symlinks. Do not work around that; ask the user.
- The installed binary is built from source. After changing Go code, rebuild before trusting it: `go build -o ~/.local/bin/open-write ./cmd/open-write`.
- Reading stays with `cat`/`rg`. `.open-write/` (journal and lock) is runtime state in the workspace; never edit it.

## Commands

```bash
go build -o bin/open-write ./cmd/open-write      # bin/ and dist/ are gitignored
gofmt -l .                                       # must print nothing
go vet ./...
go test -count=1 ./...                           # unit tests plus the end-to-end suite (about 30 s)
go test -count=1 ./internal/ops -run TestPlanAppend            # one package, one test
go test -count=1 ./test/integration -run TestWsTolerant        # one end-to-end test
go test -fuzz=FuzzFindTolerant -fuzztime=10s ./internal/edit   # fuzz the tolerant matcher
scripts/release.sh 0.2.0                         # builds dist/ for darwin+linux x amd64+arm64; refuses a dirty tree; prints the gh command, publishes nothing
```

`test/integration` builds the real binary in `TestMain` and drives it with real stdin and exit codes; expected values there come from the spec, not from the code.

## Architecture

A command flows `internal/cli` -> `batch` (parse and schema-check) -> `ops` (plan against disk and policy, no writes) -> `apply` (journal first, then atomic writes, rollback on failure). The pieces that only make sense across files:

- **Two-pass planning.** `cli.runBatch` plans unlocked first (so a failing batch writes nothing, not even `.open-write`), then takes `.open-write/lock`, heals any interrupted batch via `journal.Recover`, and plans again under the lock before `apply.Execute`. Writers lock; `hash`, `--dry-run` and `journal` never do. `undo`/`redo` (`cli.runRevert`, `internal/revert`) use the same shape.
- **Edit pipeline.** `ops.planEdit` turns each edit op into byte `edit.Edit`s against the file as it was at the start of the segment (the run of edits between whole-file ops on one path); `edit.Apply` applies them together and reports overlaps. That is why line numbers never shift inside a batch. `internal/edit` is pure (no I/O). `batch.opTraits` is the one table saying which ops exist, take content, take `mode`, or take line fields; `ops.resolveEdit` dispatches the edit ops.
- **Journal** (`internal/journal`): `.open-write/journal/<id>/{meta.json,before/N}`, written before any file is touched. Entries are ordered by `Seq`, not id. A batch that changes nothing writes no entry (result `id` is `null`). Undo and redo are themselves journal entries.
- **Config** (`internal/config`): `.open-write.json` is loaded in `cli.openJail` and travels on `fsx.Jail` (`Policy` plus `Limits`). An invalid config makes every workspace command exit 2; `version` and `help` read none.
- **Output contract** (`internal/result`): one JSON line, stable error `Code`s (`result.Codes` must list every constant; a test enforces it), and exit codes 0 ok, 1 op validation, 2 bad input, 3 policy, 4 I/O/journal/lock, with precedence 4, 2, 3, 1.
- **Pattern replace.** `replace` with `word`/`regex` goes through `edit.FindPattern`; `glob` is expanded by `ops.expandGlob` into one plain replace op per qualifying file on disk before planning, so everything after that is unchanged. `internal/glob` is the pure matcher.
- **MCP** (`internal/mcp`) is a thin JSON-RPC layer: each tool builds an argv and runs `cli.Run` through a `Runner`, so a tool can never behave differently from its command. `cli.runMCP` owns stdout for protocol traffic.
- **`help`** is built from the real tables (`batch.OpNames`, `shortcuts`, `result.Codes`); its usage strings, summaries and field lists are hand-written, so update `internal/cli/help.go` when an op, flag or command changes.

## Working rules for this repo

- Development is test-first with the `/tdd` skill (red before green, vertical slices, tests only at agreed seams). Changes stay surgical; do not over-complicate.
- Any ambiguity or question goes to the user, who has the final say. Do not assume.
- Do not push, merge or open PRs unless asked. Do not fix issues a review finds until the user says which. Never enable auto-merge.
- Behaviour changes need the docs updated in the same change: `README.md`, `docs/reference.md`, `docs/agents.md`, and `skills/open-write/SKILL.md`. `skills/open-write/SKILL.md` is the canonical skill: edit only that, then run `scripts/sync-integrations.sh` to regenerate `.claude/skills/open-write/SKILL.md` and the per-agent files under `integrations/` (`--check` lists stale ones, and `go test` fails if any are). The user-level copy `~/.claude/skills/open-write/SKILL.md` is outside the repo: keep it byte-identical by hand (`cmp`). Run doc examples against a fresh binary before committing them.
- macOS shell: BSD `sed -i ''` (no `0,/re/`); zsh `echo` mangles `\n`. Use `python3` heredocs for multi-edit changes in scripts.
- Adding or changing an agent integration (`integrations/<agent>/`): put hand-written parts in `integrations/src/` (`hook-core.sh` is shared detection; each `hook-<agent>.sh` is that agent's tail, and the generator inlines both so a user can copy one directory), add the generated file to `scripts/sync-integrations.sh`, add the agent to `agentHooks` and `hookScripts` in `test/integrations/hook_test.go`, check formats against the vendor's current docs, and update `docs/integrations.md` and regenerate `site/integrations.html`. A reminder hook must never block (always exit 0); if an agent's hook cannot add model-visible text without blocking, ship none and say so.
- Commit messages end with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`; PR bodies end with `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.

## Releasing

Only when the user asks, and never publish (tag, `gh release create`, push to a release) without being told to. Versions are plain semver without a `v` (the tag adds it). The user merges PRs; `main` needs a code-owner approval, so every step that changes files goes through a PR.

1. Start from an up-to-date `main`, a clean tree, and `gofmt -l .`, `go vet ./...` and `go test -count=1 ./...` all clean.
2. Get VERSION from the user if they did not give one. Do not guess it.
3. In a release PR, set `version` in `.claude-plugin/plugin.json` and `integrations/gemini/gemini-extension.json` to VERSION (a test fails if they differ) and update the install text in the docs if it names a version. Leave `Version = "0.1.0-dev"` in `internal/cli/cli.go`: the release script stamps the real version at build time.
4. After that PR is merged, pull `main` and run `scripts/release.sh VERSION`. It refuses a dirty tree, builds the four binaries and `SHA256SUMS` into `dist/` (gitignored) and publishes nothing.
5. Verify before offering to publish: `(cd dist && shasum -c SHA256SUMS)`, and the build for this machine prints VERSION from `version`.
6. Report what was built and the exact `git tag` and `gh release create vVERSION dist/* --repo spekGod/open-write` commands, with short release notes, and wait for the user to say publish.
7. After publishing, check the release lists all four binaries and `SHA256SUMS`. Rebuild `~/.local/bin/open-write` only if the user asks.

The Claude Code plugin is the repository root: `.claude-plugin/plugin.json`, `.claude-plugin/marketplace.json`, `skills/` and `hooks/`. Run `claude plugin validate .` after changing any of them, and keep the skill's three copies byte-identical.
