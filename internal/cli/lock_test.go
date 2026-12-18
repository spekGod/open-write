package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spekGod/open-write/internal/lock"
)

const lockedBatch = `{"ops":[{"op":"create","path":"new.txt","content":"x"}]}`

func heldLock(t *testing.T, dir string) func() {
	t.Helper()
	release, err := lock.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	old := lock.Timeout
	lock.Timeout = 200 * time.Millisecond
	t.Cleanup(func() { lock.Timeout = old; release() })
	return release
}

func TestApplyWhileAnotherWriterHoldsTheLockFailsLocked(t *testing.T) {
	dir := repo(t)
	heldLock(t, dir)
	out, code := run(t, dir, lockedBatch, "apply")
	m := decode(t, out)
	if code != 4 || m["ok"] != false {
		t.Fatalf("exit %d: %s", code, out)
	}
	if errs := m["errors"].([]any); errs[0].(map[string]any)["code"] != "locked" {
		t.Errorf("errors = %v, want locked", errs)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); err == nil {
		t.Error("nothing may be written when the lock is not taken")
	}
}

func TestShortcutsAreWritersToo(t *testing.T) {
	dir := repo(t)
	heldLock(t, dir)
	out, code := run(t, dir, "x", "create", "new.txt")
	if code != 4 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); err == nil {
		t.Error("create must not write while the lock is held")
	}
}

func TestReadersNeverWaitForTheLock(t *testing.T) {
	dir := dryRepo(t)
	heldLock(t, dir)
	lock.Timeout = 5 * time.Second // a reader that waited at all would take this long
	start := time.Now()
	out, code := run(t, dir, dryBatch, "apply", "--dry-run")
	if code != 0 {
		t.Errorf("dry-run exit %d: %s", code, out)
	}
	out, code = run(t, dir, "", "hash", "a.txt")
	if code != 0 {
		t.Errorf("hash exit %d: %s", code, out)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("readers took %v: they must not wait for the lock", d)
	}
}

func TestTheLockIsReleasedAfterSuccessAndAfterFailure(t *testing.T) {
	dir := repo(t)
	for _, c := range []struct {
		stdin string
		code  int
	}{
		{lockedBatch, 0},
		{`{"ops":[{"op":"remove","path":"missing.txt"}]}`, 1}, // validation failure
	} {
		if _, code := run(t, dir, c.stdin, "apply"); code != c.code {
			t.Fatalf("exit %d, want %d", code, c.code)
		}
		release, err := lock.Acquire(dir)
		if err != nil {
			t.Fatalf("lock still held after exit %d: %+v", c.code, err)
		}
		release()
	}
}

// Validation must see the state the lock holder left, or a guarded edit could clobber it.
func TestValidationHappensAfterTheLockIsTaken(t *testing.T) {
	dir := dryRepo(t)
	release := heldLock(t, dir)
	lock.Timeout = 5 * time.Second
	type res struct {
		out  string
		code int
	}
	done := make(chan res)
	go func() {
		out, code := run(t, dir, `{"ops":[{"op":"replace","path":"a.txt","old":"two","new":"TWO"}]}`, "apply")
		done <- res{out, code}
	}()
	// Give the apply time to pass its first validation and start waiting. If it is slower, the
	// test passes without proving the point; it can never fail because of this.
	time.Sleep(150 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	release()
	r := <-done
	m := decode(t, r.out)
	if r.code != 1 || m["errors"].([]any)[0].(map[string]any)["code"] != "no_match" {
		t.Fatalf("exit %d: %s; the replace must be validated against what the lock holder wrote", r.code, r.out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "one\nthree\n" {
		t.Errorf("a.txt = %q, must keep the lock holder's content", b)
	}
}

func TestAFailingBatchDoesNotWaitForOrCreateTheLock(t *testing.T) {
	dir := repo(t)
	start := time.Now()
	if _, code := run(t, dir, `{"ops":[{"op":"remove","path":"missing.txt"}]}`, "apply"); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".open-write")); err == nil {
		t.Error("a failed validation must leave no .open-write")
	}
	heldLock(t, dir)
	lock.Timeout = 5 * time.Second // a batch that waited at all would take this long
	if _, code := run(t, dir, `{"ops":[{"op":"remove","path":"missing.txt"}]}`, "apply"); code != 1 {
		t.Errorf("with the lock held a validation failure is still exit 1, got %d", code)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v: a failing batch must not wait for the lock", d)
	}
}
