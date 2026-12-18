package lock

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spekGod/open-write/internal/result"
)

func shortTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := Timeout
	Timeout = d
	t.Cleanup(func() { Timeout = old })
}

func TestAcquireReleaseAcquire(t *testing.T) {
	root := t.TempDir()
	release, err := Acquire(root)
	if err != nil {
		t.Fatalf("first acquire: %+v", err)
	}
	release()
	release2, err := Acquire(root)
	if err != nil {
		t.Fatalf("acquire after release: %+v", err)
	}
	release2()
	if info, serr := os.Stat(filepath.Join(root, ".open-write")); serr != nil || info.Mode().Perm() != 0o700 {
		t.Errorf(".open-write should exist with mode 0700: %v %v", info, serr)
	}
}

func TestSecondAcquireWaitsThenReportsLocked(t *testing.T) {
	shortTimeout(t, 300*time.Millisecond)
	root := t.TempDir()
	release, err := Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	start := time.Now()
	_, err = Acquire(root)
	waited := time.Since(start)
	if err == nil || err.Code != result.Locked {
		t.Fatalf("err = %+v, want locked", err)
	}
	if waited < 250*time.Millisecond {
		t.Errorf("returned after %v: it must wait for the timeout", waited)
	}
	if waited > 10*time.Second {
		t.Errorf("waited %v, far past the timeout", waited)
	}
}

func TestSecondAcquireSucceedsOnceTheFirstReleases(t *testing.T) {
	shortTimeout(t, 3*time.Second)
	root := t.TempDir()
	release, err := Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	var released atomic.Bool
	go func() {
		time.Sleep(150 * time.Millisecond)
		released.Store(true)
		release()
	}()
	release2, err := Acquire(root)
	if err != nil {
		t.Fatalf("second acquire: %+v", err)
	}
	defer release2()
	if !released.Load() {
		t.Error("the second acquire succeeded before the first was released")
	}
}

func TestAcquireRefusesASymlinkedJournalDirectory(t *testing.T) {
	root := t.TempDir()
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(root, ".open-write")); err != nil {
		t.Fatal(err)
	}
	_, err := Acquire(root)
	if err == nil || err.Code != result.JournalError {
		t.Fatalf("err = %+v, want journal_error", err)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("the lock file must not be created through the symlink: %v", entries)
	}
}

func TestReleaseIsSafeToCallTwice(t *testing.T) {
	root := t.TempDir()
	release, err := Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	release()
	release()
	release3, err := Acquire(root)
	if err != nil {
		t.Fatalf("acquire after a double release: %+v", err)
	}
	release3()
}
