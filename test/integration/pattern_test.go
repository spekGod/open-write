package integration

import (
	"encoding/json"
	"testing"
)

// Whole-word, regex and glob replace, through the real binary.

func globJSON(pattern, old, new string, kv ...any) string {
	m := map[string]any{"op": "replace", "glob": pattern, "old": old, "new": new}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func TestGlobWordRenameAcrossFilesThenUndo(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("src/a.js", "fmtPrice(1); myfmtPrice(2)\n", 0o644)
	w.write("src/ui/b.js", "export { fmtPrice }\n", 0o644)
	w.write("src/ui/c.js", "nothing to rename\n", 0o644)
	w.write("notes.txt", "fmtPrice stays\n", 0o644)
	w.write(".env", "fmtPrice=1\n", 0o600)

	o := w.apply(globJSON("src/**/*.js", "fmtPrice", "formatPrice", "word", true))
	wantOK(t, o)
	for rel, want := range map[string]string{
		"src/a.js":    "formatPrice(1); myfmtPrice(2)\n",
		"src/ui/b.js": "export { formatPrice }\n",
		"src/ui/c.js": "nothing to rename\n",
		"notes.txt":   "fmtPrice stays\n",
		".env":        "fmtPrice=1\n",
	} {
		if got := w.mustRead(rel); got != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	if len(o.R.Files) != 2 {
		t.Errorf("files = %+v, want the two edited files", o.R.Files)
	}

	wantOK(t, w.run("", "undo"))
	if got := w.mustRead("src/a.js"); got != "fmtPrice(1); myfmtPrice(2)\n" {
		t.Errorf("after undo src/a.js = %q", got)
	}
	if got := w.mustRead("src/ui/b.js"); got != "export { fmtPrice }\n" {
		t.Errorf("after undo src/ui/b.js = %q", got)
	}
}

func TestRegexReplaceUsesCaptureGroups(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.txt", "retry = 3\ntimeout = 30\n", 0o644)
	wantOK(t, w.apply(replaceJSON("a.txt", `(\w+) = (\d+)`, "$1: $2", "regex", true, "occurrence", "all")))
	if got := w.mustRead("a.txt"); got != "retry: 3\ntimeout: 30\n" {
		t.Errorf("a.txt = %q", got)
	}
}

func TestGlobWithNoMatchingFileFailsAndWritesNothing(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.js", "nothing\n", 0o644)
	o := w.apply(globJSON("*.js", "foo", "bar"))
	wantFail(t, o, 1, "no_match")
	if w.exists(".open-write") {
		t.Error("a failed batch must not create .open-write")
	}
}

func TestGlobOpIsRejectedWhenMisused(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.js", "foo\n", 0o644)
	wantFail(t, w.apply(globJSON("*.js", "foo", "bar", "path", "a.js")), 2, "invalid_field")
	wantFail(t, w.apply(replaceJSON("a.js", "(", "x", "regex", true)), 2, "invalid_field")
	wantFail(t, w.apply(globJSON("../*.js", "foo", "bar")), 2, "invalid_field")
	if got := w.mustRead("a.js"); got != "foo\n" {
		t.Errorf("a.js = %q, want untouched", got)
	}
}

func TestGlobIsAllOrNothingWhenOneEditFails(t *testing.T) {
	w := newWorkspace(t, false)
	w.write("a.js", "foo\n", 0o644)
	w.write("b.js", "foo\n", 0o644)
	// the second op needs a file that does not exist, so the glob edits must not land
	o := w.apply(globJSON("*.js", "foo", "bar"), replaceJSON("missing.js", "x", "y"))
	wantFail(t, o, 1, "not_found")
	if w.mustRead("a.js") != "foo\n" || w.mustRead("b.js") != "foo\n" {
		t.Error("a failed batch must leave every file as it was")
	}
}
