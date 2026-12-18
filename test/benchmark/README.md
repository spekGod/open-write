# Head-to-head benchmark: open-write vs native shell tools

One realistic job, a migration of a small web app (20 steps), done twice by two independent agents:
one allowed only open-write, the other only shell tools (`sed`, `awk`, `cat`, heredocs, `printf`, `tee`). The final trees are checked byte for byte (and permission bits) against an expected tree that `gen.py` computes with plain Python, independent of both tools.

The steps cover every op: `create`, `overwrite`, `remove`, `replace` (single, `occurrence` N, `"all"`, `ws_tolerant`), `replace_range`, `delete_range`, `insert_after`, `append`, `prepend`, a move, `hash` and guards, `--dry-run`, an atomic batch that must fail as a whole, and `undo`. The seed also has a CRLF file, an executable script, and new files whose content is full of quotes, backticks, `$` and backslashes.

There are two scenarios:

- **migration** (`gen.py`): 20 steps that a careful agent can also do with one `sed`/heredoc script. It showed parity between the arms.
- **stress** (`stress_gen.py`): aimed at where shell tools are weak. 22 line edits on a 3000-line file at original line numbers with deliberately stale expectations that must be skipped, a whole-word rename across 30 files with an atomic conflict check, an undo of only the second rename, the 137th of 200 identical lines, literal (non-regex) replacement of `a.b*c[d]` with `X/Y&Z`, heredoc-delimiter and `$()` payloads, a 20000-character line, mixed CRLF/LF, a file with no final newline, and a tab-indented recipe with irregular spacing. It is scored per area (`SCORE a/b`), so a partly right run still shows where it broke.

- **surprise** (`surprise_gen.py`): events the agent cannot plan for, delivered by scripts. A rename across 31 files where one directory is secretly read-only (the change must be all-or-nothing; `checkpoint.sh A` snapshots the tree right after the failed attempt), then the same rename redone for real (`checkpoint.sh B`), then `next.sh` reveals a new instruction: undo only the rename, keep the earlier edits. The seed has no git commits, so there is no history to fall back on, and the rename target `price` already exists in some files, so a reverse `sed` would corrupt them. Scored from the two checkpoints plus the final tree.

## Run it

```bash
python3 test/benchmark/gen.py /tmp/bench          # or stress_gen.py; writes seed/, expected/, TASK.md
for arm in ow native; do
  rm -rf /tmp/bench/$arm && cp -R /tmp/bench/seed /tmp/bench/$arm && git -C /tmp/bench/$arm init -q
done
# give each agent /tmp/bench/TASK.md and its own directory, with the arm's rule below, then:
python3 test/benchmark/verify.py /tmp/bench/ow /tmp/bench
python3 test/benchmark/verify.py /tmp/bench/native /tmp/bench
```

`verify.py` prints `PASS` or one line per difference (the stress scenario also writes `groups.json`, and then it prints one line per area and `SCORE a/b`; `answers.json` holds what the agent must report: the file S1 finds and the S5 lines it must skip) (`EXTRA`, `MISSING`, `CONTENT`, `MODE`) and exits 1 on any. It ignores `.git`, `.open-write`, `.gitignore` and empty directories.

## Rules for the two arms

- **open-write arm:** every file change goes through `open-write` (read its skill first: `skills/open-write/SKILL.md`). No `sed -i`, heredoc writes, `tee`, or editor tools.
- **native arm:** shell tools only, through Bash: `sed`, `awk`, `cat`, heredocs, `printf`, `tee`, `cp`, `mv`, `rm`, `diff`. No `open-write`, no `python`/`perl` rewriting, no editor tools.
- Both: scratch files and backups go outside the project directory; the agent reports `date +%s` at start and end and its own tool-call count.

Compare: wall-clock time, tool calls, whether `verify.py` passes, and what failed or needed retries. Agent runs vary, so treat one run as an anecdote and repeat before drawing conclusions.

## Running the surprise scenario

```bash
python3 test/benchmark/surprise_gen.py /tmp/surprise        # agent files in public/, answers in secret/
for a in ow1 nat1; do mkdir -p /tmp/surprise/work && cp -R /tmp/surprise/secret/seed /tmp/surprise/work/$a && git -C /tmp/surprise/work/$a init -q; done
# agents read /tmp/surprise/public/TASK.md and work in /tmp/surprise/work/<arm>; they must not read secret/
S=/tmp/surprise/secret
python3 test/benchmark/verify.py $S/snapshots/ow1-A $S expected-A    # after the failed attempt
python3 test/benchmark/verify.py $S/snapshots/ow1-B $S expected-B    # after the real rename
python3 test/benchmark/verify.py /tmp/surprise/work/ow1 $S           # final tree, scored per area
chmod -R u+w /tmp/surprise; rm -rf /tmp/surprise                    # the seed has an unwritable directory
```
