package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func withConfig(t *testing.T, content string) string {
	t.Helper()
	dir := repo(t)
	write(t, dir, ".open-write.json", content, 0o644)
	return dir
}

func TestConfigDenyRefusesAPath(t *testing.T) {
	dir := withConfig(t, `{"deny":["secrets/**"]}`)
	out, code := run(t, dir, `x`, "create", "secrets/k.txt")
	if code != 3 || firstCode(t, out) != "denied_path" {
		t.Fatalf("exit %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets")); err == nil {
		t.Error("nothing may be written for a denied path")
	}
	if _, code := run(t, dir, `x`, "create", "ok.txt"); code != 0 {
		t.Errorf("a path outside the deny list still works, exit %d", code)
	}
}

func TestConfigAllowRestrictsToTheListedPaths(t *testing.T) {
	dir := withConfig(t, `{"allow":["src/**"]}`)
	if out, code := run(t, dir, `x`, "create", "docs/a.txt"); code != 3 || firstCode(t, out) != "denied_path" {
		t.Errorf("docs/a.txt: exit %d: %s", code, out)
	}
	if out, code := run(t, dir, `x`, "create", "src/a.txt"); code != 0 {
		t.Errorf("src/a.txt: exit %d: %s", code, out)
	}
}

func TestConfigAppliesToHashAndDryRunToo(t *testing.T) {
	dir := withConfig(t, `{"deny":["secret.txt"]}`)
	write(t, dir, "secret.txt", "s\n", 0o644)
	if out, code := run(t, dir, "", "hash", "secret.txt"); code != 3 {
		t.Errorf("hash: exit %d: %s", code, out)
	}
	if out, code := run(t, dir, `{"ops":[{"op":"remove","path":"secret.txt"}]}`, "apply", "--dry-run"); code != 3 {
		t.Errorf("dry run: exit %d: %s", code, out)
	}
}

func TestAnInvalidConfigFailsEveryCommandAndWritesNothing(t *testing.T) {
	dir := withConfig(t, `{"alow":[]}`)
	write(t, dir, "a.txt", "a\n", 0o644)
	cases := []struct {
		stdin string
		args  []string
	}{
		{lockedBatch, []string{"apply"}},
		{lockedBatch, []string{"apply", "--dry-run"}},
		{"x", []string{"create", "n.txt"}},
		{"", []string{"hash", "a.txt"}},
		{"", []string{"undo"}},
		{"", []string{"undo", "--dry-run"}},
		{"", []string{"redo"}},
		{"", []string{"journal"}},
	}
	for _, c := range cases {
		out, code := run(t, dir, c.stdin, c.args...)
		if code != 2 || firstCode(t, out) != "invalid_field" {
			t.Errorf("%v: exit %d, want 2 invalid_field: %s", c.args, code, out)
		}
	}
	for _, name := range []string{".open-write", "new.txt", "n.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s must not exist after a refused command", name)
		}
	}
}

func TestTheConfigFileItselfCanNeverBeWritten(t *testing.T) {
	dir := withConfig(t, `{"allow":[".open-write.json"]}`)
	out, code := run(t, dir, `{}`, "overwrite", ".open-write.json")
	if code != 3 || firstCode(t, out) != "denied_path" {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestConfigMaxFileBytesLimitsReadAndWrittenFiles(t *testing.T) {
	dir := withConfig(t, `{"max_file_bytes":10}`)
	write(t, dir, "big.txt", "0123456789A", 0o644)
	if out, code := run(t, dir, `{"old":"0","new":"1"}`, "replace", "big.txt"); code != 1 || firstCode(t, out) != "too_large" {
		t.Errorf("editing a file over the limit: exit %d: %s", code, out)
	}
	if out, code := run(t, dir, "0123456789A", "create", "new.txt"); code != 1 || firstCode(t, out) != "too_large" {
		t.Errorf("creating content over the limit: exit %d: %s", code, out)
	}
	if out, code := run(t, dir, "0123456789", "create", "ok.txt"); code != 0 {
		t.Errorf("content of exactly the limit is allowed: exit %d: %s", code, out)
	}
}

func TestConfigJournalKeepPrunesToThatMany(t *testing.T) {
	dir := withConfig(t, `{"journal":{"keep":2}}`)
	var ids []string
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		ids = append(ids, applyOK(t, dir, `{"ops":[{"op":"create","path":"`+name+`","content":"x"}]}`))
	}
	if n := len(entries(t, dir)); n != 2 {
		t.Fatalf("%d entries, want 2", n)
	}
	if entryDirExists(dir, ids[0]) {
		t.Error("the oldest entry must be pruned")
	}
}

func TestConfigMaxEntryFileBytesMakesALargerFileNotRestorable(t *testing.T) {
	dir := withConfig(t, `{"journal":{"max_entry_file_bytes":4}}`)
	write(t, dir, "a.txt", "0123456789", 0o644)
	applyOK(t, dir, `{"ops":[{"op":"overwrite","path":"a.txt","content":"new"}]}`)
	out, code := run(t, dir, "", "undo")
	if code != 1 || firstCode(t, out) != "not_restorable" {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestUndoRefusesAPathTheConfigNowDenies(t *testing.T) {
	dir := repo(t)
	applyOK(t, dir, `{"ops":[{"op":"create","path":"a.txt","content":"x"}]}`)
	write(t, dir, ".open-write.json", `{"deny":["a.txt"]}`, 0o644)
	out, code := run(t, dir, "", "undo")
	if code != 3 || firstCode(t, out) != "denied_path" {
		t.Errorf("exit %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); err != nil {
		t.Error("a refused undo must leave the file alone")
	}
}
