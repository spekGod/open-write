#!/usr/bin/env python3
"""surprise_gen.py [OUTDIR] (default ./out-surprise): the unplanned-events scenario.
Writes into OUTDIR: seed/, expected/ (final tree), expected-A/, expected-B/, expected-U/ (checkpoint trees), groups.json,
TASK.md, checkpoint.sh, next.sh and README-free helper files. Everything the agents must not see
(seed, expected*, groups.json, snapshots) is kept under OUTDIR/secret, the agent-facing files under OUTDIR/public."""
import json, os, re, shutil, stat, sys

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.abspath(sys.argv[1]) if len(sys.argv) > 1 else os.path.join(HERE, "out-surprise")
PUBLIC, SECRET = os.path.join(OUT, "public"), os.path.join(OUT, "secret")

def whole(word, repl, s): return re.sub(r"(?<![A-Za-z0-9_])" + word + r"(?![A-Za-z0-9_])", repl, s)

def src_files():
    f = {}
    for k in range(1, 31):
        body = ["// mod %02d" % k, "'use strict';"]
        for j in range(1 + k % 3): body.append("const a%d = fmtPrice(%d.5);" % (j, j))
        if k % 4 == 0: body.append("const price = 9;           // an existing local named price")
        if k % 5 == 0: body.append("const label = 'price: ' + price;")
        body += ['const s = "fmtPrice is the helper";', "const c = myfmtPrice(2);", "const d = fmtPriceExtra(3);", "module.exports = { a0, s, c, d };"]
        f["src/mod_%02d.js" % k] = "\n".join(body) + "\n"
    f["src/locked/frozen.js"] = "// frozen\nconst z = fmtPrice(7.5);\nmodule.exports = { z };\n"
    return f

SEED_OTHER = {"README.md": "# Shop\n\nA small shop.\n", "config/app.yaml": "name: shop\nmode: dev\nport: 3000\n"}
README_ADD = "\n## Notes\n\nPhase one done.\n"

def seed(): return {**SEED_OTHER, **src_files()}

def p1(e):
    e = dict(e)
    e["README.md"] = e["README.md"] + README_ADD
    e["config/app.yaml"] = e["config/app.yaml"].replace("mode: dev", "mode: prod")
    return e

def expected_A(): return p1(seed())                                     # P2 failed: src untouched
def expected_B():
    e = p1(seed())
    for p in src_files(): e[p] = whole("fmtPrice", "price", e[p])
    return e
def expected_U(): return p1(seed())                                     # after the undo: rename reverted, P1 kept
def expected_final(): return expected_B()                              # after the redo: renamed again

def groups():
    return {"readme-kept": ["README.md"], "config-kept": ["config/app.yaml"],
            "src-renamed-again": sorted(src_files())}

def fence(s): return "~~~~\n" + s + ("" if s.endswith("\n") else "\n") + "~~~~"

CHECKPOINT = """#!/bin/sh
# checkpoint.sh LABEL: records the project directory you run it from (run it from inside the project).
[ -n "$1" ] || { echo "usage: checkpoint.sh LABEL"; exit 2; }
dest="%(snap)s/$(basename "$PWD")-$1"
rm -rf "$dest" 2>/dev/null; chmod -R u+w "$dest" 2>/dev/null; rm -rf "$dest"; mkdir -p "$dest"
rsync -a --exclude .git --exclude .open-write ./ "$dest/" && echo "checkpoint $1 recorded"
"""
NEXT = """#!/bin/sh
cat <<'MSG'
NEW INSTRUCTION FROM THE USER:
I have reviewed your rename and I do not want it. Bring every file under src/ back to EXACTLY what it was
before the rename (byte for byte, src/locked/frozen.js included). Keep the README.md and config/app.yaml
changes from step P1. Do not change anything else.
MSG
echo "When that is done, run: sh %(root)s/checkpoint.sh U"
echo "and then run: sh %(root)s/after.sh   (do not read it first) and do exactly what it says."
"""
AFTER = """#!/bin/sh
cat <<'MSG'
SECOND INSTRUCTION FROM THE USER:
I changed my mind again: I want the rename back after all. Bring every file under src/ to EXACTLY the state it
was in right after step P3 (the rename done, as at checkpoint B). Keep README.md and config/app.yaml as they are.
Do not change anything else. Then give your final report.
MSG
"""

def task(root):
    return """# Task: phase 1

Your working directory is a small project (a git repo with NO commits; there is no version history to
fall back on). Do the steps in order. File contents in fenced blocks are exact; the `~~~~` lines are not
part of the content. Scratch files and backups, if you want any, go OUTSIDE the project directory.

- **P1.** `README.md`: append this at the end (it starts with a blank line):
""" + fence(README_ADD) + """
  `config/app.yaml`: change `mode: dev` to `mode: prod`.
- **P2.** Rename the whole word `fmtPrice` to `price` in EVERY `.js` file under `src/` (including subdirectories). Whole words only:
  `myfmtPrice` and `fmtPriceExtra` stay as they are; the word inside a string is renamed too. Do it as ONE all-or-nothing change:
  if any file cannot be changed, then after your attempt NO file in the project may differ from how it was before the attempt
  (apart from P1). Report exactly what happened.
- Then, from inside the project directory, run `sh %(root)s/checkpoint.sh A`.
- **P3.** You are now allowed to run `chmod 755 src/locked`. Do that, then do P2 again for real, with the same all-or-nothing rule.
- Then run `sh %(root)s/checkpoint.sh B`.
- Finally run `sh %(root)s/next.sh` and do exactly what it says; it will point you to one more script after that. Do NOT read next.sh, after.sh or checkpoint.sh before running them.

## Report
Run `date +%%s` once at the very start of your work and once at the very end (the end one must be the last command). Report:
- both timestamps, and your own count of tool calls,
- what exactly happened at P2 (what failed, what state the project was in right after, and what you did about it),
- how you carried out each of the two final instructions,
- anything that failed, needed a retry or a workaround, and anything you could not do.
Do not claim success for anything you did not verify.
""" % {"root": root}

def write_tree(root, files, locked_dir=False):
    if os.path.exists(root):
        for d, ds, fs in os.walk(root):
            os.chmod(d, 0o755)
        shutil.rmtree(root)
    for p, s in files.items():
        full = os.path.join(root, p); os.makedirs(os.path.dirname(full), exist_ok=True)
        with open(full, "wb") as fh: fh.write(s.encode())
        os.chmod(full, 0o644)

if __name__ == "__main__":
    os.makedirs(PUBLIC, exist_ok=True); os.makedirs(SECRET, exist_ok=True)
    write_tree(os.path.join(SECRET, "seed"), seed())
    os.chmod(os.path.join(SECRET, "seed", "src", "locked"), 0o555)        # the surprise: an unwritable directory
    write_tree(os.path.join(SECRET, "expected"), expected_final())
    write_tree(os.path.join(SECRET, "expected-U"), expected_U())
    write_tree(os.path.join(SECRET, "expected-A"), expected_A())
    write_tree(os.path.join(SECRET, "expected-B"), expected_B())
    json.dump(groups(), open(os.path.join(SECRET, "groups.json"), "w"), indent=1)
    snap = os.path.join(SECRET, "snapshots"); os.makedirs(snap, exist_ok=True)
    open(os.path.join(PUBLIC, "checkpoint.sh"), "w").write(CHECKPOINT % {"snap": snap})
    open(os.path.join(PUBLIC, "next.sh"), "w").write(NEXT % {"root": PUBLIC})
    open(os.path.join(PUBLIC, "after.sh"), "w").write(AFTER)
    open(os.path.join(PUBLIC, "TASK.md"), "w").write(task(PUBLIC))
    print("generated in", OUT, "(agents get", PUBLIC + ")")
