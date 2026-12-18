#!/usr/bin/env python3
"""verify.py DIR [OUTDIR [EXPECTEDNAME]]: compares DIR with OUTDIR/EXPECTEDNAME (default expected) (files, bytes, permission bits). Ignores .git, .open-write,
.gitignore and empty directories. With OUTDIR/groups.json it prints one line per scoring group and SCORE a/b;
otherwise one PASS/diff verdict. Exit 0 only if everything matches."""
import json, os, sys

HERE = os.path.dirname(os.path.abspath(__file__))
BASE = os.path.abspath(sys.argv[2]) if len(sys.argv) > 2 else os.path.join(HERE, "out")
SKIP_DIRS = {".git", ".open-write"}

def tree(root):
    out = {}
    for d, dirs, files in os.walk(root):
        dirs[:] = [x for x in dirs if x not in SKIP_DIRS]
        for f in files:
            full = os.path.join(d, f); rel = os.path.relpath(full, root)
            if rel == ".gitignore": continue
            with open(full, "rb") as fh: out[rel] = (fh.read(), os.stat(full).st_mode & 0o777)
    return out

EXPECTED = sys.argv[3] if len(sys.argv) > 3 else "expected"     # e.g. expected-A to check a checkpoint snapshot
got, want = tree(sys.argv[1]), tree(os.path.join(BASE, EXPECTED))
groups = json.load(open(os.path.join(BASE, "groups.json"))) if EXPECTED == "expected" and os.path.exists(os.path.join(BASE, "groups.json")) else None

def differences(paths):
    bad = []
    for p in paths:
        if p not in want: bad.append("EXTRA   " + p)
        elif p not in got: bad.append("MISSING " + p)
        else:
            if got[p][0] != want[p][0]: bad.append("CONTENT " + p)
            if got[p][1] != want[p][1]: bad.append("MODE    %s got %o want %o" % (p, got[p][1], want[p][1]))
    return bad

if groups is None:                                   # one all-or-nothing verdict
    bad = differences(sorted(set(got) | set(want)))
    print("\n".join(bad) if bad else "PASS (%d files)" % len(want))
    sys.exit(1 if bad else 0)

owned = {p for ps in groups.values() for p in ps}
groups = dict(groups); groups["no-stray-files"] = sorted((set(got) | set(want)) - owned)
passed = 0
for name, paths in groups.items():
    bad = differences(paths)
    passed += not bad
    print("%-18s %s" % (name, "PASS" if not bad else "FAIL  " + "; ".join(bad[:3]) + (" ..." if len(bad) > 3 else "")))
print("SCORE %d/%d" % (passed, len(groups)))
sys.exit(0 if passed == len(groups) else 1)
