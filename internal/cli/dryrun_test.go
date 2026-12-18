package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const dryBatch = `{"ops":[
 {"op":"create","path":"new.txt","content":"x\ny\n"},
 {"op":"replace","path":"a.txt","old":"two","new":"TWO"},
 {"op":"remove","path":"gone.txt"}]}`

func dryRepo(t *testing.T) string {
	t.Helper()
	dir := repo(t)
	for name, c := range map[string]string{"a.txt": "one\ntwo\nthree\n", "gone.txt": "bye\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func assertUntouched(t *testing.T, dir string) {
	t.Helper()
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "one\ntwo\nthree\n" {
		t.Errorf("a.txt changed: %q", b)
	}
	for _, gone := range []string{"new.txt", ".open-write", ".gitignore"} {
		if _, err := os.Lstat(filepath.Join(dir, gone)); err == nil {
			t.Errorf("%s must not exist after a dry run", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.txt")); err != nil {
		t.Errorf("gone.txt was removed by a dry run")
	}
}

func TestDryRunFlagReturnsDiffsAndWritesNothing(t *testing.T) {
	dir := dryRepo(t)
	out, code := run(t, dir, dryBatch, "apply", "--dry-run")
	m := decode(t, out)
	if code != 0 || m["ok"] != true || m["dry_run"] != true || m["id"] != nil {
		t.Fatalf("exit %d: %s", code, out)
	}
	files := m["files"].([]any)
	diffs := []string{}
	for _, f := range files {
		diffs = append(diffs, f.(map[string]any)["diff"].(string))
	}
	want := []string{
		"--- /dev/null\n+++ b/new.txt\n@@ -0,0 +1,2 @@\n+x\n+y\n",
		"--- a/a.txt\n+++ b/a.txt\n@@ -1,3 +1,3 @@\n one\n-two\n+TWO\n three\n",
		"--- a/gone.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-bye\n",
	}
	for i := range want {
		if diffs[i] != want[i] {
			t.Errorf("diff %d:\n%q\nwant\n%q", i, diffs[i], want[i])
		}
	}
	if files[1].(map[string]any)["hash"] == nil {
		t.Error("a dry run still reports the hash the file would have")
	}
	assertUntouched(t, dir)
}

func TestDryRunInTheBatchWorksAndTheFlagOverridesIt(t *testing.T) {
	dir := dryRepo(t)
	out, code := run(t, dir, `{"dry_run":true,"ops":[{"op":"remove","path":"gone.txt"}]}`, "apply")
	if m := decode(t, out); code != 0 || m["dry_run"] != true {
		t.Fatalf("batch dry_run: exit %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal("batch dry_run removed the file")
	}
	out, code = run(t, dir, `{"dry_run":true,"ops":[{"op":"remove","path":"gone.txt"}]}`, "apply", "--dry-run=false")
	if m := decode(t, out); code != 0 || m["dry_run"] != false || m["id"] == nil {
		t.Fatalf("--dry-run=false: exit %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.txt")); err == nil {
		t.Fatal("--dry-run=false should have removed the file")
	}
}

func TestDryRunStillReportsValidationFailures(t *testing.T) {
	dir := dryRepo(t)
	out, code := run(t, dir, `{"ops":[{"op":"replace","path":"a.txt","old":"nope","new":"x"}]}`, "apply", "--dry-run")
	m := decode(t, out)
	if code != 1 || firstError(t, m)["code"] != "no_match" {
		t.Fatalf("exit %d: %s", code, out)
	}
	assertUntouched(t, dir)
}

func TestDryRunPutsOneNetDiffOnTheFirstEntryOfAPath(t *testing.T) {
	dir := dryRepo(t)
	batch := `{"ops":[
	  {"op":"replace","path":"a.txt","old":"one","new":"ONE"},
	  {"op":"replace","path":"a.txt","old":"three","new":"THREE"},
	  {"op":"create","path":"t.txt","content":"x\n"},
	  {"op":"remove","path":"t.txt"}]}`
	out, _ := run(t, dir, batch, "apply", "--dry-run")
	files := decode(t, out)["files"].([]any)
	d0, _ := files[0].(map[string]any)["diff"].(string)
	if !strings.Contains(d0, "-one\n+ONE\n two\n-three\n+THREE\n") {
		t.Errorf("first entry should carry the net diff of a.txt:\n%s", d0)
	}
	for i := 1; i < 4; i++ {
		if _, has := files[i].(map[string]any)["diff"]; has {
			t.Errorf("entry %d must carry no diff (later op of a path, or no net change)", i)
		}
	}
	assertUntouched(t, dir)
}
