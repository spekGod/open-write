package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

// holdLock takes the workspace flock from outside the binary, as another writer would.
func holdLock(t *testing.T, w *workspace) {
	t.Helper()
	if err := os.MkdirAll(w.abs(".open-write"), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(w.abs(".open-write/lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
}

// The binary waits the full 10 seconds, so this one is skipped under -short.
func TestApplyWaitsTenSecondsForTheLockThenReportsLocked(t *testing.T) {
	if testing.Short() {
		t.Skip("waits the full 10s lock timeout")
	}
	w := newWorkspace(t, true)
	holdLock(t, w)
	start := time.Now()
	o := w.run(batch(create("new.txt", "x")), "apply")
	wantFail(t, o, 4, "locked")
	if d := time.Since(start); d < 9*time.Second || d > 15*time.Second {
		t.Errorf("gave up after %v, want about 10s", d)
	}
	if w.exists("new.txt") {
		t.Error("nothing may be written when the lock is not won")
	}
}

func TestReadersAndDryRunsIgnoreTheLock(t *testing.T) {
	w := newWorkspace(t, true)
	w.write("a.txt", "one\n", 0o644)
	holdLock(t, w)
	start := time.Now()
	wantOK(t, w.run(batch(create("new.txt", "x")), "apply", "--dry-run"))
	if o := w.run("", "hash", "a.txt"); o.Code != 0 {
		t.Errorf("hash exit %d: %s", o.Code, o.Raw)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("readers took %v while another writer held the lock", d)
	}
}

func TestConcurrentWritersAreSerialisedAndBothSucceed(t *testing.T) {
	w := newWorkspace(t, true)
	const n = 6
	var wg sync.WaitGroup
	outs := make([]Outcome, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			outs[i] = w.run(batch(create(fmt.Sprintf("f%d.txt", i), fmt.Sprintf("v%d\n", i))), "apply")
		}(i)
	}
	wg.Wait()
	for i, o := range outs {
		if o.Code != 0 {
			t.Fatalf("writer %d: exit %d: %s", i, o.Code, o.Raw)
		}
		if got := w.mustRead(fmt.Sprintf("f%d.txt", i)); got != fmt.Sprintf("v%d\n", i) {
			t.Errorf("f%d.txt = %q", i, got)
		}
	}
	entries, err := os.ReadDir(filepath.Join(w.dir, ".open-write", "journal"))
	if err != nil || len(entries) != n {
		t.Errorf("journal has %d entries (%v), want %d", len(entries), err, n)
	}
}

// Two writers racing to change the same guarded line: exactly one wins, the other is told.
func TestConcurrentGuardedEditsNeverClobber(t *testing.T) {
	w := newWorkspace(t, true)
	w.write("a.txt", "one\ntwo\nthree\n", 0o644)
	var wg sync.WaitGroup
	outs := make([]Outcome, 2)
	for i, repl := range []string{"AAA", "BBB"} {
		wg.Add(1)
		go func(i int, repl string) {
			defer wg.Done()
			outs[i] = w.run(batch(jsonOp("replace", "a.txt", "old", "two", "new", repl)), "apply")
		}(i, repl)
	}
	wg.Wait()
	ok, failed := 0, 0
	for _, o := range outs {
		switch o.Code {
		case 0:
			ok++
		case 1:
			failed++
			wantFail(t, o, 1, "no_match")
		default:
			t.Fatalf("unexpected exit %d: %s", o.Code, o.Raw)
		}
	}
	if ok != 1 || failed != 1 {
		t.Fatalf("ok=%d failed=%d, want one winner and one no_match", ok, failed)
	}
	if got := w.mustRead("a.txt"); got != "one\nAAA\nthree\n" && got != "one\nBBB\nthree\n" {
		t.Errorf("a.txt = %q", got)
	}
}
