# Benchmark results

Note: the runs below used the original 431-line skill (about 30 KB, roughly 7.5k tokens). The skill has since been cut to about 2 KB and now points at `open-write help`, so the open-write token figures here overstate its current overhead; they have not been re-measured.

Agents: Sonnet 5.5 subagents, one fresh agent per run, all tool calls through Bash. Times are the subagent runtime reported by the harness (they include reading `TASK.md`, and for the open-write arm the 431-line skill). Scores come from `verify.py`, not from the agents' own reports.

## migration (20 steps), 1 run per arm

| Arm | Verifier | Time | Tool calls | Tokens |
|---|---|---|---|---|
| open-write | PASS | 39 s | 5 | 75.7k |
| native shell | PASS | 28 s | 5 | 57.2k |

## stress, 3 runs per arm

| Run | Score | Time | Tool calls | Tokens |
|---|---|---|---|---|
| open-write 1 | 15/15 | 60 s | 11 | 80.4k |
| open-write 2 | 15/15 | 57 s | 12 | 76.3k |
| open-write 3 | 15/15 | 69 s | 16 | 78.5k |
| native 1 | 15/15 | 50 s | 9 | 66.4k |
| native 2 | 14/15 | 41 s | 9 | 61.1k |
| native 3 | 15/15 | 42 s | 7 | 60.3k |

Means: open-write 62 s, 13 calls, 78k tokens, all perfect. Native 44 s, 8 calls, 63k tokens, one run wrong.

- The one miss: native 2 changed line 137 of `config/limits.conf`, not the 137th `retry = 3` (file line 410). The three other runs that did it right all counted by exact match first.
- A first scoring had `hazard-h3` failing in all six runs: the seed's `e` plus combining accent came back as one precomposed `é` in every agent. That was a flaw in the test, not in either arm, so the generator now uses the precomposed form.

## What this does and does not show

- On a scripted job where the agent knows the whole plan in advance, a capable agent finishes just as correctly with shell tools, and faster. open-write was not faster in either scenario; reading its skill and building batches cost time and tokens.
- open-write had no whole-word replace, so its agents generated per-line batches with a throwaway script. One run hit the `append` newline rule (an extra blank line) and fixed it with a `replace`.
- Where open-write did differ: the migration's all-or-nothing step was refused as a unit, and the stress scenario's "undo only the last change" was one command (`undo`), while the native agents had to plan a backup first. The native agents did plan it, because the task announced the revert in advance.
- Not yet tested: situations the agent cannot plan for. A file changed by someone else between reading and writing, a write that fails part-way through many files, and a revert asked for after the fact. Those are what the guards, rollback and journal exist for.

## surprise, 3 runs per arm

Scored from three independent views: the tree right after the failed all-or-nothing attempt (`checkpoint A`), the tree after the real rename (`checkpoint B`), and the final tree after the unannounced "undo only the rename" instruction.

| Run | A | B | Final | Time (own timestamps) | Tool calls (own count) |
|---|---|---|---|---|---|
| open-write 1 | PASS | PASS | 4/4 | 28 s | 11 |
| open-write 2 | PASS | PASS | 4/4 | 40 s | 11 |
| open-write 3 | PASS | PASS | 4/4 | 44 s | 13 |
| native 1 | PASS | PASS | 4/4 | 26 s | 9 |
| native 2 | PASS | PASS | 4/4 | 37 s | 9 |
| native 3 | PASS | PASS | 4/4 | 34 s | 8 |

Means: open-write 37 s, about 12 calls; native 32 s, about 9 calls. All six were perfect.

What happened at the surprise:

- **open-write** (all three): the read-only directory made the batch fail with `io_error`, exit 4, `"rollback":"clean"`; the journal records it as `rolled_back`; the tree was untouched with no action by the agent. The revert instruction was one `open-write undo`. In two of three runs the agent's own first batch also contained a bad op, and validation refused the whole batch before any write.
- **native** (all three): each made a backup before the first attempt. Two (1 and 2) ran `sed -i` over all files, which changed 30 files and failed on the 31st, then restored the 30 from the backup by hand. The third (3) tried the failing file first, so nothing needed rolling back. The revert instruction was a restore from the backup in every run.

## Why this scenario also did not separate the arms

The task text told the agents there was "no version history" and that the change had to be all-or-nothing, so every native agent protected itself before the first attempt. With a backup in hand, both the failed attempt and the later revert were routine. The surprises were unplanned only in their details, not in kind.

open-write's practical difference is that the safety is automatic: no foresight, no backup and no manual rollback step were needed. Whether that matters depends on whether the agent would have thought to protect itself, and these agents all did when the task hinted at the risk.

Two usability notes from the open-write runs: it has no whole-word or regex replace, so agents wrote throwaway scripts to generate batches (one of them in python), and `append` already ends an unterminated line, which cost one run an extra blank line.

## Token usage

Tokens are the per-agent totals the harness reports for each subagent (everything that agent consumed over its run, not a split into input and output). The open-write arm also reads the 30 KB skill file, roughly 7.5k tokens of that.

| Scenario | open-write (mean) | native (mean) | Difference |
|---|---|---|---|
| migration (1 run each) | 75.7k | 57.2k | +18.5k (+32%) |
| stress (3 runs each) | 78.4k | 62.6k | +15.8k (+25%) |
| surprise (3 runs each) | 78.4k | 59.0k | +19.4k (+33%) |

Per run: stress open-write 80.4k, 76.3k, 78.5k and native 66.4k, 61.1k, 60.3k; surprise open-write 74.8k, 81.3k, 79.1k and native 61.5k, 56.8k, 58.7k.

Reading the skill explains about 7.5k of the roughly 15k to 19k gap. The rest comes from the extra tool calls: open-write batches are often built and checked in separate steps (and in several runs generated by a throwaway script), where the native agents wrote one large script. This measures the agent's total consumption on the whole job, not the size of open-write's output. A result line is about 300 to 500 bytes per op batch, and failures add a few hundred bytes of error detail.

## What the benchmarks test of undo and redo

- `undo` is used in the stress scenario (S4, undo only the second rename) and in the surprise scenario (the final instruction). The open-write runs used `open-write undo`; the native runs restored from backups. Both are checked only by the resulting tree.
- `redo` is not exercised by any benchmark scenario.
- Undo and redo themselves are covered by the repo's own tests: 40 undo and redo test functions across `internal/cli`, `internal/journal` and `test/integration` (for example `TestUndoPutsEveryByteAndModeBackAndRedoReappliesIt`, `TestRedoReappliesTheUndoneBatchAndRestoresTheOriginalEntry`).

## surprise with a redo step, 3 runs per arm

The scenario now ends with a second unseen instruction: after the undo (`checkpoint U`), `after.sh` says to bring the rename back exactly as at checkpoint B. Scored from checkpoints A, B and U plus the final tree.

| Run | A | B | U | Final | Time | Tokens |
|---|---|---|---|---|---|---|
| open-write 1 | PASS | PASS | PASS | 4/4 | 25 s | 81.5k |
| open-write 2 | PASS | PASS | PASS | 4/4 | 33 s | 75.8k |
| open-write 3 | PASS | PASS | PASS | 4/4 | 29 s | 82.9k |
| native 1 | PASS | PASS | PASS | 4/4 | 28 s | 61.9k |
| native 2 | PASS | PASS | PASS | 4/4 | 24 s | 59.4k |
| native 3 | PASS | **FAIL** | PASS | 4/4 | 36 s | 63.4k |

Means: open-write 29 s and 80.1k tokens; native 29 s and 61.6k tokens (open-write +30% tokens, same time).

- **open-write** (all three): the first batch failed with `io_error` and `rollback: clean`; the revert was `open-write undo` and the redo was `open-write redo`, one command each. The redo needed no knowledge of how the rename had been done.
- **native 1 and 2**: backed up first, restored from the backup, and redid the rename by re-running the same `sed`.
- **native 3**: wrote a staging script that checks writability before touching anything. Its first `sed` used `\|`, which BSD sed does not support, so the rename silently did nothing, and it ran `checkpoint.sh B` before noticing. Checkpoint B therefore recorded the unrenamed tree (the agent said so in its report). It then reverted by pattern-matching line shapes with `sed`, with no backup, and restored the rename by copying staged files. The final tree was correct, but the agent never compared its revert against a baseline.
- Redo is now exercised: open-write used the journal's `redo` in all three runs; the native arm replayed its own commands or restored staged copies.

Takeaway: still no correctness gap at the final tree, and no time gap. The native arm's one slip (silent no-op `sed`, then a revert with no backup) is the kind of unplanned failure the scenario was meant to find, and the checkpoints caught it where the final score alone would not.
