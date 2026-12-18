#!/usr/bin/env python3
"""gen.py [OUTDIR] (default ./out): builds the benchmark: seed/, expected/ and TASK.md. Expected values are computed here with
plain Python string operations, independent of open-write and of the shell tools under test."""
import os, shutil, sys

HERE = os.path.dirname(os.path.abspath(__file__))
BASE = os.path.abspath(sys.argv[1]) if len(sys.argv) > 1 else os.path.join(HERE, "out")

def seed_files():
    f = {}
    f["package.json"] = ('{\n  "name": "shop",\n  "version": "1.0.0",\n  "scripts": {\n    "start": "node src/server.js"\n  }\n}\n', 0o644)
    f["index.html"] = ('<!doctype html>\n<html>\n<head>\n  <title>Shop</title>\n  <meta charset="utf-8">\n</head>\n<body>\n  <h1>Shop</h1>\n</body>\n</html>\n', 0o644)
    f["src/server.js"] = ("""const express = require('express');
const db = require('./db');
const { fmt } = require('./utils');
const app = express();
const PORT = 3000;
const HOST = 'localhost:3000';

app.use(express.json());

app.get('/health', (req, res) => {
  res.send('ok');
});

app.get('/', (req, res) => {
  res.send(`Shop on ${HOST}`);
});

  db.connect(  host,   port )

// DEBUG-START
console.log('debug: ' + process.env.NODE_ENV);
// DEBUG-END

app.listen(PORT, () => console.log(`listening on ${PORT}`));
""", 0o644)
    f["src/utils.js"] = ("function fmt(n) {\n  return n.toFixed(2);\n}\nmodule.exports = { fmt };\n", 0o644)
    f["src/styles.css"] = ("body { margin: 0; }\nh1 { color: #333; }\n.btn { padding: 4px; }\n", 0o644)
    f["config/app.yaml"] = ("name: shop\ndebug: true\nhttp:\n  timeout: 30\ndb:\n  timeout: 30\ncache:\n  timeout: 30\n", 0o644)
    f["scripts/deploy.sh"] = ('#!/bin/sh\nPORT=3000\necho "deploying on $PORT"\n', 0o755)
    f["README.md"] = ("# Shop\n\nA small shop.\n", 0o644)
    f["legacy/notes.txt"] = ("Notes\r\nTODO: remove\r\nend\r\n", 0o644)
    f["old/temp1.log"] = ("log one\n", 0o644)
    f["old/temp2.log"] = ("log two\n", 0o644)
    f["old/cache.json"] = ('{"k": 1}\n', 0o644)
    f["src/middleware/auth.js"] = ("module.exports = (req, res, next) => (req.headers.authorization ? next() : res.sendStatus(401));\n", 0o644)
    return f

NEW_CSS = """/* v1.1 theme */
body { margin: 0; font: 16px/1.4 "Helvetica Neue", sans-serif; }
h1::after { content: "\\201C"; color: #c00; }
.btn { padding: 8px 16px; border: 1px solid #333; }
a[href^='http']::before { content: '$'; }
"""
NEW_FILES = {
    "src/routes/orders.js": """const express = require('express');
const router = express.Router();
router.get('/', (req, res) => res.json({ orders: [], note: "it's \\"empty\\"" }));
router.post('/', (req, res) => res.status(201).json({ id: `o_${Date.now()}`, total: '$0.00' }));
module.exports = router;
""",
    "src/routes/users.js": """const express = require('express');
const router = express.Router();
const re = /^\\w+@\\w+\\.com$/;
router.get('/:id', (req, res) => res.json({ id: req.params.id, ok: re.test('a@b.com') }));
module.exports = router;
""",
    "tests/orders.test.js": """const test = require('node:test');
const assert = require('node:assert');
test('orders total', () => {
  const msg = `total=${'$'}0.00 path=C:\\\\temp`;
  assert.strictEqual(msg.length > 0, true);
});
""",
}
README_ADD = """
## Migration

Run `npm run migrate` to apply 'v1.1' changes. Costs are in $ and paths use C:\\temp.
"""

def expected():
    e = {p: v for p, v in seed_files().items()}
    def txt(p): return e[p][0]
    def put(p, s, mode=None): e[p] = (s, mode if mode is not None else e[p][1])
    # 1-2 package.json
    s = txt("package.json").replace('"version": "1.0.0"', '"version": "1.1.0"')
    s = s.replace('"start": "node src/server.js"', '"start": "node src/server.js",\n    "test": "node --test"')
    put("package.json", s)
    # 3-7, 18 server.js (line numbers refer to the original)
    orig = txt("src/server.js").split("\n")  # orig[i-1] is line i
    out = []
    for i, line in enumerate(orig, 1):
        if i in (20, 21, 22):
            continue                       # step 5: delete lines 20-22
        if i in (10, 11, 12):
            if i == 10:                    # step 4: replace lines 10-12
                out += ["app.get('/health', (req, res) => {", "  const body = { status: 'ok' };", "  res.json(body);", "});"]
            continue
        out.append(line)
        if i == 2:
            out.append("const cors = require('cors');")   # step 6: insert after line 2
    s = "\n".join(out)
    s = s.replace("3000", "8080")                           # step 3: every occurrence
    s = s.replace("db.connect(  host,   port )", "db.connect(host, port, { pool: 5 })")   # step 7
    s = s.replace("require('./utils')", "require('./lib/utils')")                          # step 18
    put("src/server.js", s)
    # 8-9 utils.js, then 18 move to src/lib/utils.js
    u = "'use strict';\n" + txt("src/utils.js") + "module.exports.version = '1.1.0';\n"
    e["src/lib/utils.js"] = (u, 0o644)
    del e["src/utils.js"]
    # 10 yaml
    y = txt("config/app.yaml").replace("debug: true", "debug: false")
    first = y.index("  timeout: 30"); second = y.index("  timeout: 30", first + 1)
    y = y[:second] + "  timeout: 60" + y[second + len("  timeout: 30"):]
    put("config/app.yaml", y)
    # 11 index.html
    h = txt("index.html").replace("<title>Shop</title>", "<title>Shop v1.1</title>")
    lines = h.split("\n"); lines.insert(4, '  <link rel="stylesheet" href="styles.css">'); put("index.html", "\n".join(lines))
    # 12 css
    put("src/styles.css", NEW_CSS)
    # 13 new files
    for p, c in NEW_FILES.items(): e[p] = (c, 0o644)
    # 14 remove old/
    for p in ("old/temp1.log", "old/temp2.log", "old/cache.json"): del e[p]
    # 15 CRLF notes
    put("legacy/notes.txt", "Notes\r\nDONE: removed\r\nend\r\nmigrated\r\n")
    # 16 deploy.sh keeps 0755
    put("scripts/deploy.sh", txt("scripts/deploy.sh").replace("PORT=3000", "PORT=8080"))
    # 17 README
    put("README.md", txt("README.md") + README_ADD)
    # 19 atomic failure: package.json unchanged by it.  20 auth.js removed then restored: unchanged.
    return e

def write_tree(root, files):
    if os.path.exists(root): shutil.rmtree(root)
    for p, (s, mode) in files.items():
        full = os.path.join(root, p); os.makedirs(os.path.dirname(full), exist_ok=True)
        with open(full, "wb") as fh: fh.write(s.encode())
        os.chmod(full, mode)

def fence(s): return "~~~~\n" + s + ("" if s.endswith("\n") else "\n") + "~~~~"

TASK = """# Task: migrate the shop web app to v1.1

Your working directory is a small web project (a git repo). Make the changes below, in any order that
suits you, so the final tree is exactly right. File contents given in fenced blocks are EXACT (the
fence lines `~~~~` are not part of the content; every block ends with a final newline).
Line numbers always refer to the file AS SEEDED, before any of your changes.
Do not create any other files inside the project (scratch files go outside it). Do not touch `.git`.

1. `package.json`: change version `1.0.0` to `1.1.0`.
2. `package.json`: add a second script `"test": "node --test"` after the `start` script (4-space indent, add the comma to the start line).
3. `src/server.js`: every occurrence of `3000` becomes `8080`.
4. `src/server.js`: replace lines 10-12 (the `/health` handler) with:
""" + fence("app.get('/health', (req, res) => {\n  const body = { status: 'ok' };\n  res.json(body);\n});\n") + """
5. `src/server.js`: delete lines 20-22 (the DEBUG-START..DEBUG-END block). Leave every other line, blank ones included.
6. `src/server.js`: insert the line `const cors = require('cors');` after line 2.
7. `src/server.js`: the call `db.connect(host, port)` is written with irregular spacing (line 18). Replace it with `db.connect(host, port, { pool: 5 })`, keeping the line's 2-space indent.
8. `src/utils.js`: add the line `'use strict';` at the very top.
9. `src/utils.js`: add the line `module.exports.version = '1.1.0';` at the very end.
10. `config/app.yaml`: `debug: true` becomes `debug: false`; the SECOND `timeout: 30` in the file (the one under `db:`) becomes `timeout: 60`; the other two stay.
11. `index.html`: `<title>Shop</title>` becomes `<title>Shop v1.1</title>`, and insert the line `  <link rel="stylesheet" href="styles.css">` (2-space indent) after line 4.
12. `src/styles.css`: replace the whole file with exactly:
""" + fence(NEW_CSS) + """
   BEFORE you apply step 12, preview it as a diff WITHOUT changing the file, and report the number of lines added and removed.
13. Create these new files with exactly this content:
""" + "\n".join("   `%s`:\n%s" % (p, fence(c)) for p, c in NEW_FILES.items()) + """
14. Delete `old/temp1.log`, `old/temp2.log` and `old/cache.json`.
15. `legacy/notes.txt` uses CRLF line endings: keep them everywhere. Change the text `TODO: remove` to `DONE: removed`, and add a new last line `migrated` (with a CRLF terminator).
16. `scripts/deploy.sh`: `PORT=3000` becomes `PORT=8080`. The file's executable permission (0755) must be kept.
17. `README.md`: append this at the end (it starts with a blank line):
""" + fence(README_ADD) + """
18. Move `src/utils.js` to `src/lib/utils.js` (same content as it has after steps 8 and 9, and `src/utils.js` must no longer exist), and in `src/server.js` change `require('./utils')` to `require('./lib/utils')`.
19. All-or-nothing check: try to do these two changes as ONE atomic change: (a) `package.json`: change the name `"shop"` to `"shop-v2"`; (b) `README.md`: replace the text `NOPE_NOT_PRESENT` with `x`. Part (b) cannot succeed because that text is not in the file. Afterwards `package.json` must still say `"name": "shop"` (the whole change must have been refused).
20. Delete `src/middleware/auth.js`, then bring it back so that it is byte-identical to what it was just before you deleted it. (You may keep any backups OUTSIDE the project directory.)

When finished, run `date +%s` once at the very start of your work and once at the very end, and report:
- the two timestamps, and your own count of tool calls,
- the diff line counts from step 12,
- anything that failed, needed a retry or a workaround, and anything you could not do.
Do not claim success for anything you did not verify.
"""

if __name__ == "__main__":
    write_tree(os.path.join(BASE, "seed"), seed_files())
    write_tree(os.path.join(BASE, "expected"), expected())
    open(os.path.join(BASE, "TASK.md"), "w").write(TASK)
    os.makedirs(BASE, exist_ok=True) if False else None
    print("generated in", BASE)
