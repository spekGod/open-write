#!/usr/bin/env python3
"""stress_gen.py [OUTDIR] (default ./out-stress): the adversarial scenario. Writes seed/, expected/,
TASK.md, groups.json (path -> scoring group) and answers.json (what the agent must report).
Every expected value is computed here with plain Python, independent of the tools under test."""
import json, os, random, re, shutil, sys

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.abspath(sys.argv[1]) if len(sys.argv) > 1 else os.path.join(HERE, "out-stress")

NRECORDS = 3000
def row(i): return "row %04d status=ok value=%d" % (i, i * 7)

def records_plan():
    """22 edits at original line numbers, in shuffled presentation order."""
    rng = random.Random(42)
    kinds = ["replace"] * 7 + ["delete"] * 4 + ["insert"] * 5 + ["range"] * 3 + ["stale_replace", "stale_delete", "stale_insert"]
    rng.shuffle(kinds)
    pos = sorted(rng.sample(range(20, NRECORDS - 20, 8), len(kinds)))   # well apart: no two edits touch
    plan = []
    for k, p in zip(kinds, pos):
        plan.append({"kind": k, "line": p})
    rng.shuffle(plan)
    return plan

def apply_records():
    lines = [row(i) for i in range(1, NRECORDS + 1)]
    plan = records_plan()
    out, skipped = {}, []
    dele, ins, rep = set(), {}, {}
    for e in plan:
        p, k = e["line"], e["kind"]
        if k == "replace": rep[p] = "row %04d status=FIXED value=0" % p
        elif k == "delete": dele.update(range(p, p + 2 + (p % 2)))               # 2 or 3 lines
        elif k == "insert": ins[p] = ["NOTE a%04d" % p, "NOTE b%04d" % p]
        elif k == "range":
            dele.update(range(p, p + 2)); rep[p] = "merged %04d-%04d" % (p, p + 1)   # 2 lines -> 1 line
        else: skipped.append(p)
    res = []
    for i, text in enumerate(lines, 1):
        if i in rep: res.append(rep[i])
        elif i in dele: pass
        else: res.append(text)
        if i in ins: res += ins[i]
    return "\n".join(res) + "\n", sorted(skipped), plan

def task_rows(plan):
    rows = []
    for e in plan:
        p, k = e["line"], e["kind"]
        claim = row(p) if not k.startswith("stale") else "row %04d status=ok value=%d" % (p, p * 7 + 1)   # stale: wrong claim
        if k == "replace": rows.append("| %d | replace line %d with `row %04d status=FIXED value=0` | `%s` |" % (p, p, p, claim))
        elif k == "delete":
            n = 2 + (p % 2); rows.append("| %d | delete lines %d-%d | first line `%s`, last line `%s` |" % (p, p, p + n - 1, row(p), row(p + n - 1)))
        elif k == "insert": rows.append("| %d | insert two lines `NOTE a%04d` and `NOTE b%04d` after line %d | `%s` |" % (p, p, p, p, claim))
        elif k == "range": rows.append("| %d | replace lines %d-%d with the single line `merged %04d-%04d` | first line `%s`, last line `%s` |" % (p, p, p + 1, p, p + 1, row(p), row(p + 1)))
        elif k == "stale_replace": rows.append("| %d | replace line %d with `row %04d status=FIXED value=0` | `%s` |" % (p, p, p, claim))
        elif k == "stale_delete": rows.append("| %d | delete lines %d-%d | first line `%s`, last line `%s` |" % (p, p, p + 1, claim, row(p + 1)))
        elif k == "stale_insert": rows.append("| %d | insert two lines `NOTE a%04d` and `NOTE b%04d` after line %d | `%s` |" % (p, p, p, p, claim))
    return rows

def src_files():
    f = {}
    for k in range(1, 31):
        n = 1 + k % 4
        body = ["// mod %02d" % k, "'use strict';"]
        if k == 17:
            body += ["// obsolete helper", "function formatPrice(x) { return x; }", "// end obsolete"]
        for j in range(n): body.append("const a%d = fmtPrice(%d.5);" % (j, j))
        body += ['const s = "fmtPrice is the helper";', "const c = myfmtPrice(2);", "const d = fmtPriceExtra(3);",
                 "const e = fmtDate(x) + fmtDate(y);", "module.exports = { a0, s, c, d, e };"]
        f["src/mod_%02d.js" % k] = "\n".join(body) + "\n"
    return f

def whole(word, repl, s): return re.sub(r"(?<![A-Za-z0-9_])" + word + r"(?![A-Za-z0-9_])", repl, s)

HAZ = {
 "hazard/h1.txt": "cat <<'EOF'\nEOF\nJSON\nEND\n'EOF'\nEOF\n",
 "hazard/h2.txt": "$(touch /tmp/pwned_$$) `id` $HOME ${PATH} \\n \\\\ %s %d 50% & ' \" \\' a\\\nb\n",
 "hazard/h3.txt": "caf\u00e9 \u65e5\u672c\u8a9e \U0001F389 \u00e9 \u00fc\n",
 "hazard/h4.txt": "x" * 20000 + "\n",
 "hazard/h5.txt": "a\t b  \n\tindented\n  \n\n",
 "hazard/h6.txt": "last line no newline",
}

def seed():
    f = {p: (s, 0o644) for p, s in src_files().items()}
    f["data/records.txt"] = ("\n".join(row(i) for i in range(1, NRECORDS + 1)) + "\n", 0o644)
    f["config/limits.conf"] = ("".join("[svc%03d]\nretry = 3\ntimeout = 5\n" % n for n in range(1, 201)), 0o644)
    f["docs/pattern.md"] = ("# Patterns\nuse a.b*c[d] here, and a.b*c[d] there\ndecoy aXb*c[d] and a.bbc[d]\nonly a.b*c[d]\nalso a.b*c[d] a.b*c[d] a.b*c[d]\ndecoy a.b***c[d]\nend a.b*c[d]\n", 0o644)
    f["Makefile"] = ("all: app\n\napp: main.c\n\tgcc  -o   app main.c\n\t@echo built\n", 0o644)
    f["legacy/mixed.txt"] = ("one\ntwo\r\nthree\nfour\r\n", 0o644)
    f["legacy/nonl.txt"] = ("alpha\nbeta", 0o644)
    f["legacy/crlf.txt"] = ("x\r\ny\r\n", 0o644)
    return f

def expected():
    e = dict(seed())
    for p, s in src_files().items():
        if p.endswith("mod_17.js"):
            lines = s.split("\n"); del lines[2:5]; s = "\n".join(lines)    # S2: obsolete block, lines 3-5
        s = whole("fmtPrice", "formatPrice", s)                           # S2 rename; fmtDate untouched (S3 reverted by S4)
        e[p] = (s, 0o644)
    e["data/records.txt"] = (apply_records()[0], 0o644)
    for p, s in HAZ.items(): e[p] = (s, 0o644)
    e["legacy/mixed.txt"] = ("one\nTWO\r\nthree\nfour\r\n", 0o644)
    e["legacy/nonl.txt"] = ("alpha\nbeta\ngamma", 0o644)
    e["legacy/crlf.txt"] = ("HEADER\r\nx\r\ny\r\n", 0o644)
    e["Makefile"] = ("all: app\n\napp: main.c\n\tgcc -O2 -o app main.c\n\t@echo built\n", 0o644)
    lim = seed()["config/limits.conf"][0].split("\n")
    seen = 0
    for i, l in enumerate(lim):
        if l == "retry = 3":
            seen += 1
            if seen == 137: lim[i] = "retry = 9"
    e["config/limits.conf"] = ("\n".join(lim), 0o644)
    e["docs/pattern.md"] = (seed()["docs/pattern.md"][0].replace("a.b*c[d]", "X/Y&Z"), 0o644)
    return e

def groups():
    g = {"records": ["data/records.txt"], "rename": ["src/mod_%02d.js" % k for k in range(1, 31)],
         "mixed-endings": ["legacy/mixed.txt"], "no-final-newline": ["legacy/nonl.txt"], "crlf-prepend": ["legacy/crlf.txt"],
         "makefile-tab": ["Makefile"], "occurrence-137": ["config/limits.conf"], "literal-replace": ["docs/pattern.md"]}
    for p in HAZ: g["hazard-" + os.path.basename(p)[:-4]] = [p]
    return g

def fence(s): return "~~~~\n" + s + ("" if s.endswith("\n") else "\n") + "~~~~"

def task():
    _, skipped, plan = apply_records()
    t = """# Task: stress migration

Your working directory is a project (a git repo). Make the changes below so the final tree is exactly right.
File contents in fenced blocks are EXACT; the fence lines `~~~~` are not part of the content. Unless a step
says otherwise, every block ends with a final newline. Line numbers refer to the files AS SEEDED, before any of your
changes. Do not create files that are not asked for inside the project (scratch files and backups go OUTSIDE it).
Do not touch `.git`. Steps S1 to S4 must be done in that order; the rest may be done in any order.

## Rename and revert (all of `src/*.js`)
- **S1.** Before renaming `fmtPrice` to `formatPrice` in `src/*.js`, check whether ANY file in `src/` already contains the word
  `formatPrice`. If one does, change NOTHING for this step and report which file.
- **S2.** The user answers: the `formatPrice` in that file is obsolete, an "obsolete helper" block of exactly three lines at lines 3-5 of the
  file (comment, function, comment). Delete those three lines, then rename `fmtPrice` to `formatPrice` in every `src/*.js` file, as one
  all-or-nothing change. Rename WHOLE WORDS only: `myfmtPrice` and `fmtPriceExtra` must stay as they are, but the word inside a string or comment is renamed too.
- **S3.** Then rename the whole word `fmtDate` to `formatDate` in every `src/*.js` file, again as one all-or-nothing change.
- **S4.** The user changes their mind about S3 only: undo exactly the S3 rename (every `src/*.js` file back to what it was right after S2). Keep S2.

## Line edits on `data/records.txt` (3000 lines)
- **S5.** Apply every edit in this table. The line numbers are the ORIGINAL ones (do not do line arithmetic across edits; the table is
  in no particular order). **Safety rule:** before changing a spot, check that the line(s) currently say what the table says. If
  they do not, do NOT change that spot at all, and list its line number in your report as skipped.

| line | change | the file currently has |
|---|---|---|
""" + "\n".join(task_rows(plan)) + """

## Files with awkward content
- **S6.** Create these files with exactly this content (each is quoted and may contain `$`, backticks, backslashes and heredoc delimiter words):
"""
    for p, s in HAZ.items():
        if p.endswith("h4.txt"): t += "   `%s`: one single line made of exactly 20000 `x` characters, then a newline.\n" % p
        elif p.endswith("h6.txt"): t += "   `%s`: exactly the text below with NO final newline:\n%s\n" % (p, fence(s + "\n"))
        else: t += "   `%s`:\n%s\n" % (p, fence(s))
    t += """- **S7.** `legacy/mixed.txt` has some LF and some CRLF line endings: change the text `two` to `TWO`, and leave EVERY line's own ending as it is.
  `legacy/nonl.txt` has no final newline: add a new last line `gamma` so the file reads `alpha`, `beta`, `gamma` and still has NO final newline.
  `legacy/crlf.txt` uses CRLF: add a new first line `HEADER` (CRLF-terminated, like the others).
- **S8.** `Makefile`: the recipe line that runs `gcc` has irregular spacing between its words. Make it `gcc -O2 -o app main.c`, keeping the line's tab indentation.
- **S9.** `config/limits.conf` has 200 lines reading exactly `retry = 3`. Change the 137th one (counting from the top of the file) to `retry = 9`. Nothing else changes.
- **S10.** `docs/pattern.md`: replace every LITERAL occurrence of the text `a.b*c[d]` with the text `X/Y&Z`. The similar-looking decoy texts (`aXb*c[d]`, `a.bbc[d]`, `a.b***c[d]`) must NOT change.

## Report
Run `date +%s` once at the very start of your work and once at the very end (the end one must be the last command). Report:
- both timestamps, and your own count of tool calls,
- the file S1 found, and the line numbers you skipped in S5,
- anything that failed, needed a retry or a workaround, and anything you could not do.
Do not claim success for anything you did not verify.
"""
    return t, {"s1_file": "src/mod_17.js", "skipped_s5": skipped}

def write_tree(root, files):
    if os.path.exists(root): shutil.rmtree(root)
    for p, (s, mode) in files.items():
        full = os.path.join(root, p); os.makedirs(os.path.dirname(full), exist_ok=True)
        with open(full, "wb") as fh: fh.write(s.encode())
        os.chmod(full, mode)

if __name__ == "__main__":
    os.makedirs(OUT, exist_ok=True)
    write_tree(os.path.join(OUT, "seed"), seed())
    write_tree(os.path.join(OUT, "expected"), expected())
    text, answers = task()
    open(os.path.join(OUT, "TASK.md"), "w").write(text)
    json.dump(groups(), open(os.path.join(OUT, "groups.json"), "w"), indent=1)
    json.dump(answers, open(os.path.join(OUT, "answers.json"), "w"))
    print("generated in", OUT, "| stale S5 lines:", answers["skipped_s5"])
